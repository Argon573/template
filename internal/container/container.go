package container

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	kafkago "github.com/segmentio/kafka-go"

	"github.com/Argon573/template/internal/config"
	"github.com/Argon573/template/internal/consumer/tripcommands"
	pushgateway "github.com/Argon573/template/internal/gateway/push"
	grpcserver "github.com/Argon573/template/internal/grpc/server"
	grpctrip "github.com/Argon573/template/internal/grpc/trip"
	grpcaddposition "github.com/Argon573/template/internal/grpc/trip/addposition"
	grpccreate "github.com/Argon573/template/internal/grpc/trip/create"
	grpcfinish "github.com/Argon573/template/internal/grpc/trip/finish"
	grpcget "github.com/Argon573/template/internal/grpc/trip/get"
	grpclistpositions "github.com/Argon573/template/internal/grpc/trip/listpositions"
	"github.com/Argon573/template/internal/http/middleware"
	"github.com/Argon573/template/internal/http/server"
	createhandler "github.com/Argon573/template/internal/http/trip/create"
	finishhandler "github.com/Argon573/template/internal/http/trip/finish"
	gethandler "github.com/Argon573/template/internal/http/trip/get"
	poscreatehandler "github.com/Argon573/template/internal/http/trip/position/create"
	poslisthandler "github.com/Argon573/template/internal/http/trip/position/list"
	kafkainfra "github.com/Argon573/template/internal/infra/kafka"
	"github.com/Argon573/template/internal/infra/postgres"
	"github.com/Argon573/template/internal/infra/postgres/transaction"
	"github.com/Argon573/template/internal/infra/telemetry"
	"github.com/Argon573/template/internal/messaging/tripevents"
	repotrip "github.com/Argon573/template/internal/repository/trip"
	createuc "github.com/Argon573/template/internal/usecase/trip/create"
	finishuc "github.com/Argon573/template/internal/usecase/trip/finish"
	getuc "github.com/Argon573/template/internal/usecase/trip/get"
	poscreateuc "github.com/Argon573/template/internal/usecase/trip/position/create"
	poslistuc "github.com/Argon573/template/internal/usecase/trip/position/list"
	posworker "github.com/Argon573/template/internal/worker/positions"
)

type Container struct {
	Logger      *slog.Logger
	HTTPServer  *http.Server
	GRPCServer  *grpcserver.Server
	Worker      *posworker.Worker
	Consumer    *tripcommands.Consumer
	pool        *pgxpool.Pool
	push        *pushgateway.Client
	kafkaWriter *kafkago.Writer
	telemetry   *telemetry.Provider
}

func New(ctx context.Context, cfg *config.Config) (*Container, error) {
	tel, err := telemetry.New(ctx, telemetry.Config{
		ServiceName: cfg.OTELServiceName,
		Endpoint:    cfg.OTELEndpoint,
		Protocol:    cfg.OTELProtocol,
		Sampler:     cfg.OTELTracesSampler,
		LogLevel:    cfg.LogLevel,
	})
	if err != nil {
		return nil, fmt.Errorf("telemetry: %w", err)
	}

	pool, err := postgres.NewPool(ctx, postgres.Config{
		URL:             cfg.DatabaseURL,
		MaxConns:        cfg.DatabaseMaxConns,
		MinConns:        cfg.DatabaseMinConns,
		MaxConnLifetime: cfg.DatabaseMaxConnLifetime,
		ConnectTimeout:  cfg.DatabaseConnectTimeout,
	})
	if err != nil {
		_ = tel.Shutdown(ctx)
		return nil, fmt.Errorf("postgres: %w", err)
	}

	txMgr := transaction.New(pool, cfg.DatabaseQueryTimeout)
	repo := repotrip.New(pool)

	pushClient, err := pushgateway.New(pushgateway.Config{
		Address: cfg.PushGRPCAddr,
		Timeout: cfg.PushRequestTimeout,
	}, tel.Logger, tel.RPCMetrics)
	if err != nil {
		pool.Close()
		_ = tel.Shutdown(ctx)
		return nil, fmt.Errorf("push client: %w", err)
	}

	kafkaWriter := kafkainfra.NewWriter(cfg.BrokerBrokers)
	eventProducer := tripevents.New(kafkaWriter, cfg.TripEventsTopic, tel.MessagingMetrics)

	worker := posworker.New(
		repo,
		pushClient,
		tel.Logger,
		tel.PositionMetrics,
		posworker.Config{
			CheckInterval:  cfg.PositionCheckInterval,
			StaleAfter:     cfg.PositionStaleAfter,
			Workers:        cfg.PositionWorkers,
			QueueSize:      cfg.PositionQueueSize,
			RequestTimeout: cfg.PushRequestTimeout,
		},
	)

	createUsecase := createuc.New(repo, txMgr, tel.Logger, tel.TripMetrics)
	getUsecase := getuc.New(repo, txMgr)
	finishUsecase := finishuc.New(repo, txMgr, tel.Logger, tel.TripMetrics, eventProducer)
	posCreateUsecase := poscreateuc.New(repo, txMgr, worker, tel.PositionMetrics, nil)
	posListUsecase := poslistuc.New(repo)

	apiServer := server.New(
		createhandler.New(createUsecase),
		gethandler.New(getUsecase),
		finishhandler.New(finishUsecase),
		poscreatehandler.New(posCreateUsecase),
		poslisthandler.New(posListUsecase),
		txMgr.Ping,
	)

	handler := server.NewRouter(apiServer, tel.Logger, middleware.Metrics(tel.HTTPMetrics), cfg.OTELServiceName)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	grpcService := grpctrip.New(
		grpccreate.New(createUsecase),
		grpcget.New(getUsecase),
		grpcfinish.New(finishUsecase),
		grpcaddposition.New(posCreateUsecase),
		grpclistpositions.New(posListUsecase),
	)
	grpcServer := grpcserver.New(grpcService, tel.Logger, tel.RPCMetrics)

	commandHandler := tripcommands.NewHandler(createUsecase, repo, txMgr)
	commandReader := kafkainfra.NewReader(cfg.BrokerBrokers, cfg.TripCommandsTopic, cfg.ConsumerGroup)
	commandConsumer := tripcommands.NewConsumer(
		commandReader,
		kafkaWriter,
		commandHandler,
		cfg.TripCommandsDLQTopic,
		tel.Logger,
		tel.MessagingMetrics,
	)

	return &Container{
		Logger:      tel.Logger,
		HTTPServer:  httpServer,
		GRPCServer:  grpcServer,
		Worker:      worker,
		Consumer:    commandConsumer,
		pool:        pool,
		push:        pushClient,
		kafkaWriter: kafkaWriter,
		telemetry:   tel,
	}, nil
}

func (c *Container) Close(ctx context.Context) error {
	var firstErr error
	if err := c.push.Close(); err != nil {
		firstErr = err
	}
	if err := c.kafkaWriter.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	c.pool.Close()
	if err := c.telemetry.Shutdown(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
