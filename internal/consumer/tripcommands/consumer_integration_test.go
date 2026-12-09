//go:build integration

package tripcommands

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/segmentio/kafka-go"

	kafkainfra "github.com/Argon573/template/internal/infra/kafka"
	"github.com/Argon573/template/internal/infra/postgres/transaction"
	repotrip "github.com/Argon573/template/internal/repository/trip"
	createuc "github.com/Argon573/template/internal/usecase/trip/create"
)

type integrationTripMetrics struct{}

func (integrationTripMetrics) IncCreated(context.Context) {}

type integrationConsumerMetrics struct{}

func (integrationConsumerMetrics) IncCommandConsumed(context.Context, string) {}
func (integrationConsumerMetrics) SetConsumerLag(int64)                       {}

func TestCommandFromBrokerCreatesTrip(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	brokers := os.Getenv("BROKER_BROKERS")
	topic := os.Getenv("TRIP_COMMANDS_TOPIC")
	dlqTopic := os.Getenv("TRIP_COMMANDS_DLQ_TOPIC")
	if databaseURL == "" || brokers == "" || topic == "" || dlqTopic == "" {
		t.Fatal("DATABASE_URL, BROKER_BROKERS, TRIP_COMMANDS_TOPIC and TRIP_COMMANDS_DLQ_TOPIC are required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "TRUNCATE processed_commands, trip_status_history, trips RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	repository := repotrip.New(pool)
	tx := transaction.New(pool, 3*time.Second)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	create := createuc.New(repository, tx, log, integrationTripMetrics{})
	handler := NewHandler(create, repository, tx)
	brokerList := strings.Split(brokers, ",")
	reader := kafkainfra.NewReader(brokerList, topic, "trip-service-integration-"+uuid.NewString())
	writer := kafkainfra.NewWriter(brokerList)
	defer writer.Close()
	consumer := NewConsumer(reader, writer, handler, dlqTopic, log, integrationConsumerMetrics{})
	consumer.Start(ctx)
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		consumer.Stop(stopCtx)
	}()

	driverID := uuid.New()
	command := CreateTripCommand{
		CommandID:  uuid.NewString(),
		UserID:     uuid.NewString(),
		DriverID:   driverID.String(),
		StartPoint: Coordinates{Latitude: 59.9398, Longitude: 30.3146},
		EndPoint:   Coordinates{Latitude: 59.929, Longitude: 30.3626},
		Price:      1450,
		IssuedAt:   time.Now().UTC(),
	}
	body, err := json.Marshal(command)
	if err != nil {
		t.Fatalf("marshal command: %v", err)
	}
	if err := writer.WriteMessages(ctx, kafka.Message{
		Topic: topic,
		Key:   []byte(driverID.String()),
		Value: body,
	}); err != nil {
		t.Fatalf("write command: %v", err)
	}

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var count int
		err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM trips WHERE driver_id = $1", driverID).Scan(&count)
		if err != nil {
			t.Fatalf("query trip: %v", err)
		}
		if count == 1 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("trip was not created before timeout")
		case <-ticker.C:
		}
	}
}
