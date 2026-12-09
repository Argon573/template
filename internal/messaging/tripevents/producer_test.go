package tripevents

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"

	domain "github.com/Argon573/template/internal/domain/trip"
)

type writerStub struct {
	message kafka.Message
	err     error
}

func (w *writerStub) WriteMessages(_ context.Context, messages ...kafka.Message) error {
	w.message = messages[0]
	return w.err
}

type metricsStub struct {
	result string
}

func (*metricsStub) RecordPublishDuration(context.Context, string, float64) {}

func (m *metricsStub) IncEventPublished(_ context.Context, _, result string) {
	m.result = result
}

func TestPublishTripCompleted(t *testing.T) {
	writer := &writerStub{}
	metrics := &metricsStub{}
	producer := New(writer, "trip.events.v1", metrics)
	finishedAt := time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	value := domain.Trip{
		ID:         uuid.New(),
		UserID:     uuid.New(),
		DriverID:   uuid.New(),
		Price:      1450,
		StartedAt:  finishedAt.Add(-18 * time.Minute),
		FinishedAt: &finishedAt,
	}

	if err := producer.PublishTripCompleted(context.Background(), value); err != nil {
		t.Fatalf("PublishTripCompleted: %v", err)
	}
	if writer.message.Topic != "trip.events.v1" || string(writer.message.Key) != value.ID.String() {
		t.Fatalf("topic/key: %s %s", writer.message.Topic, writer.message.Key)
	}
	headers := make(map[string]string)
	for _, header := range writer.message.Headers {
		headers[header.Key] = string(header.Value)
	}
	if headers["event_type"] != EventTypeCompleted || headers["content-type"] != "application/json" {
		t.Fatalf("headers: %+v", headers)
	}
	if _, err := uuid.Parse(headers["event_id"]); err != nil {
		t.Fatalf("event_id header: %v", err)
	}
	var event TripCompletedEvent
	if err := json.Unmarshal(writer.message.Value, &event); err != nil {
		t.Fatalf("body: %v", err)
	}
	if event.EventID != headers["event_id"] || event.TripID != value.ID.String() || event.FinishedAt != finishedAt {
		t.Fatalf("event: %+v", event)
	}
	if metrics.result != "ok" {
		t.Fatalf("metric result: %s", metrics.result)
	}
}
