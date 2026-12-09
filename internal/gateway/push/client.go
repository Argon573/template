package push

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pushv1 "github.com/Argon573/template/internal/generated/push/v1"
)

type Config struct {
	Address string
	Timeout time.Duration
}

type Client struct {
	conn    *grpc.ClientConn
	client  pushv1.PushServiceClient
	timeout time.Duration
	log     logger
	metrics metrics
}

type logger interface {
	WarnContext(ctx context.Context, msg string, args ...any)
	ErrorContext(ctx context.Context, msg string, args ...any)
}

type metrics interface {
	RecordClientDuration(ctx context.Context, method, status string, seconds float64)
}

func New(cfg Config, log logger, metrics metrics) (*Client, error) {
	conn, err := grpc.NewClient(
		cfg.Address,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
	)
	if err != nil {
		return nil, fmt.Errorf("create push grpc client: %w", err)
	}
	return &Client{
		conn:    conn,
		client:  pushv1.NewPushServiceClient(conn),
		timeout: cfg.Timeout,
		log:     log,
		metrics: metrics,
	}, nil
}

func (c *Client) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	started := time.Now()
	_, err := c.client.SendPush(callCtx, &pushv1.SendPushRequest{
		RequestId:   uuid.NewString(),
		RecipientId: driverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{
			"trip_id": tripID.String(),
		},
	})
	code := status.Code(err)
	c.metrics.RecordClientDuration(ctx, "SendPush", code.String(), time.Since(started).Seconds())
	if err == nil {
		return nil
	}

	args := []any{"grpc_code", code.String(), "trip_id", tripID.String(), "error", err}
	switch code {
	case codes.Unavailable:
		c.log.WarnContext(ctx, "push service unavailable", args...)
	case codes.DeadlineExceeded:
		c.log.WarnContext(ctx, "push request deadline exceeded", args...)
	case codes.ResourceExhausted:
		c.log.WarnContext(ctx, "push service resource exhausted", args...)
	default:
		c.log.ErrorContext(ctx, "push request failed", args...)
	}
	return fmt.Errorf("send push: %w", err)
}

func (c *Client) Close() error {
	return c.conn.Close()
}
