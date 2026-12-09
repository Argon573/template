package tripcommands

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"

	domain "github.com/Argon573/template/internal/domain/trip"
)

type createStub struct {
	called int
	value  *domain.Trip
}

func (s *createStub) Execute(context.Context, domain.CreateParams) (*domain.Trip, error) {
	s.called++
	return s.value, nil
}

type repositoryStub struct {
	processed bool
	saved     bool
}

func (s *repositoryStub) IsCommandProcessed(context.Context, uuid.UUID) (bool, error) {
	return s.processed, nil
}

func (s *repositoryStub) SaveProcessedCommand(context.Context, uuid.UUID, uuid.UUID) error {
	s.saved = true
	return nil
}

type txStub struct{}

func (txStub) Do(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func TestHandlerCreateAndDuplicate(t *testing.T) {
	body := validCommand()
	create := &createStub{value: &domain.Trip{ID: uuid.New()}}
	repository := &repositoryStub{}
	handler := NewHandler(create, repository, txStub{})

	result, err := handler.Process(context.Background(), body)
	if err != nil || result != ResultOK {
		t.Fatalf("create result=%s err=%v", result, err)
	}
	if create.called != 1 || !repository.saved {
		t.Fatalf("create calls=%d saved=%v", create.called, repository.saved)
	}

	repository.processed = true
	repository.saved = false
	result, err = handler.Process(context.Background(), body)
	if err != nil || result != ResultDuplicate {
		t.Fatalf("duplicate result=%s err=%v", result, err)
	}
	if create.called != 1 || repository.saved {
		t.Fatalf("duplicate create calls=%d saved=%v", create.called, repository.saved)
	}
}

type readerStub struct {
	committed []kafka.Message
}

func (*readerStub) FetchMessage(context.Context) (kafka.Message, error) {
	return kafka.Message{}, errors.New("unused")
}

func (r *readerStub) CommitMessages(_ context.Context, messages ...kafka.Message) error {
	r.committed = append(r.committed, messages...)
	return nil
}

func (*readerStub) Close() error {
	return nil
}

type dlqWriterStub struct {
	messages []kafka.Message
}

func (w *dlqWriterStub) WriteMessages(_ context.Context, messages ...kafka.Message) error {
	w.messages = append(w.messages, messages...)
	return nil
}

type messageHandlerStub struct{}

func (messageHandlerStub) Process(_ context.Context, body []byte) (Result, error) {
	if string(body) == "bad" {
		return "", errors.New("bad message")
	}
	return ResultOK, nil
}

type consumerMetricsStub struct {
	results []string
}

func (m *consumerMetricsStub) IncCommandConsumed(_ context.Context, result string) {
	m.results = append(m.results, result)
}

func (*consumerMetricsStub) SetConsumerLag(int64) {}

func TestBadMessageGoesToDLQAndNextCommits(t *testing.T) {
	reader := &readerStub{}
	writer := &dlqWriterStub{}
	metrics := &consumerMetricsStub{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	consumer := NewConsumer(reader, writer, messageHandlerStub{}, "trip.commands.v1.dlq", log, metrics)

	consumer.process(context.Background(), kafka.Message{
		Topic:         "trip.commands.v1",
		Partition:     2,
		Offset:        10,
		HighWaterMark: 12,
		Key:           []byte("driver"),
		Value:         []byte("bad"),
	})
	consumer.process(context.Background(), kafka.Message{
		Topic:         "trip.commands.v1",
		Partition:     2,
		Offset:        11,
		HighWaterMark: 12,
		Key:           []byte("driver"),
		Value:         []byte("good"),
	})

	if len(writer.messages) != 1 || len(reader.committed) != 2 {
		t.Fatalf("dlq=%d committed=%d", len(writer.messages), len(reader.committed))
	}
	headers := make(map[string]string)
	for _, header := range writer.messages[0].Headers {
		headers[header.Key] = string(header.Value)
	}
	for _, key := range []string{
		"dlq.reason",
		"dlq.error",
		"dlq.original_topic",
		"dlq.original_partition",
		"dlq.original_offset",
		"dlq.occurred_at",
	} {
		if headers[key] == "" {
			t.Fatalf("missing header %s: %+v", key, headers)
		}
	}
	if len(metrics.results) != 2 || metrics.results[0] != "dlq" || metrics.results[1] != "ok" {
		t.Fatalf("metric results: %+v", metrics.results)
	}
}

func validCommand() []byte {
	commandID := uuid.NewString()
	userID := uuid.NewString()
	driverID := uuid.NewString()
	issuedAt := time.Now().UTC().Format(time.RFC3339)
	return []byte(`{"command_id":"` + commandID + `","user_id":"` + userID + `","driver_id":"` + driverID + `","start_point":{"latitude":59.9398,"longitude":30.3146},"end_point":{"latitude":59.929,"longitude":30.3626},"price":1450,"issued_at":"` + issuedAt + `"}`)
}
