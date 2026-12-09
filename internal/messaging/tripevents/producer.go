package tripevents

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	domain "github.com/Argon573/template/internal/domain/trip"
)

const EventTypeCompleted = "trip.completed"

type writer interface {
	WriteMessages(ctx context.Context, messages ...kafka.Message) error
}

type metrics interface {
	RecordPublishDuration(ctx context.Context, destination string, seconds float64)
	IncEventPublished(ctx context.Context, eventType, result string)
}

type TripCompletedEvent struct {
	EventID    string    `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     string    `json:"trip_id"`
	UserID     string    `json:"user_id"`
	DriverID   string    `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

type Producer struct {
	writer  writer
	topic   string
	metrics metrics
}

func New(writer writer, topic string, metrics metrics) *Producer {
	return &Producer{writer: writer, topic: topic, metrics: metrics}
}

func (p *Producer) PublishTripCompleted(ctx context.Context, value domain.Trip) error {
	if value.FinishedAt == nil {
		return fmt.Errorf("completed trip has no finished_at")
	}
	eventID := uuid.NewString()
	event := TripCompletedEvent{
		EventID:    eventID,
		EventType:  EventTypeCompleted,
		TripID:     value.ID.String(),
		UserID:     value.UserID.String(),
		DriverID:   value.DriverID.String(),
		Price:      value.Price,
		StartedAt:  value.StartedAt.UTC(),
		FinishedAt: value.FinishedAt.UTC(),
		OccurredAt: time.Now().UTC(),
	}
	body, err := json.Marshal(event)
	if err != nil {
		p.metrics.IncEventPublished(ctx, EventTypeCompleted, "error")
		return fmt.Errorf("marshal trip completed event: %w", err)
	}

	ctx, span := otel.Tracer("github.com/Argon573/template/internal/messaging/tripevents").Start(
		ctx,
		"publish trip.completed",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.destination.name", p.topic)),
	)
	defer span.End()

	started := time.Now()
	err = p.writer.WriteMessages(ctx, kafka.Message{
		Topic: p.topic,
		Key:   []byte(value.ID.String()),
		Value: body,
		Headers: []kafka.Header{
			{Key: "event_type", Value: []byte(EventTypeCompleted)},
			{Key: "event_id", Value: []byte(eventID)},
			{Key: "content-type", Value: []byte("application/json")},
		},
	})
	p.metrics.RecordPublishDuration(ctx, p.topic, time.Since(started).Seconds())
	if err != nil {
		p.metrics.IncEventPublished(ctx, EventTypeCompleted, "error")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("publish trip completed event: %w", err)
	}
	p.metrics.IncEventPublished(ctx, EventTypeCompleted, "ok")
	return nil
}
