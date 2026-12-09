package tripcommands

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type reader interface {
	FetchMessage(ctx context.Context) (kafka.Message, error)
	CommitMessages(ctx context.Context, messages ...kafka.Message) error
	Close() error
}

type writer interface {
	WriteMessages(ctx context.Context, messages ...kafka.Message) error
}

type messageHandler interface {
	Process(ctx context.Context, body []byte) (Result, error)
}

type metrics interface {
	IncCommandConsumed(ctx context.Context, result string)
	SetConsumerLag(lag int64)
}

type Consumer struct {
	reader    reader
	dlqWriter writer
	handler   messageHandler
	dlqTopic  string
	log       *slog.Logger
	metrics   metrics
	cancel    context.CancelFunc
	done      chan struct{}
	lagMu     sync.Mutex
	lag       map[int]int64
}

func NewConsumer(
	reader reader,
	dlqWriter writer,
	handler messageHandler,
	dlqTopic string,
	log *slog.Logger,
	metrics metrics,
) *Consumer {
	return &Consumer{
		reader:    reader,
		dlqWriter: dlqWriter,
		handler:   handler,
		dlqTopic:  dlqTopic,
		log:       log,
		metrics:   metrics,
		done:      make(chan struct{}),
		lag:       make(map[int]int64),
	}
}

func (c *Consumer) Start(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	go c.run(runCtx)
	c.log.InfoContext(ctx, "trip commands consumer started")
}

func (c *Consumer) Stop(ctx context.Context) {
	if c.cancel != nil {
		c.cancel()
	}
	select {
	case <-c.done:
		c.log.InfoContext(ctx, "trip commands consumer stopped")
	case <-ctx.Done():
		c.log.WarnContext(ctx, "trip commands consumer stop timed out")
	}
	if err := c.reader.Close(); err != nil {
		c.log.ErrorContext(ctx, "close trip commands reader failed", "error", err)
	}
}

func (c *Consumer) run(ctx context.Context) {
	defer close(c.done)
	workers := make(map[int]chan kafka.Message)
	var workersWG sync.WaitGroup
	defer func() {
		for _, messages := range workers {
			close(messages)
		}
		workersWG.Wait()
	}()

	for {
		message, err := c.reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.log.ErrorContext(ctx, "fetch trip command failed", "error", err)
			continue
		}
		messages, ok := workers[message.Partition]
		if !ok {
			messages = make(chan kafka.Message, 32)
			workers[message.Partition] = messages
			workersWG.Add(1)
			go c.runPartition(ctx, messages, &workersWG)
		}
		select {
		case messages <- message:
		case <-ctx.Done():
			return
		}
	}
}

func (c *Consumer) runPartition(ctx context.Context, messages <-chan kafka.Message, wg *sync.WaitGroup) {
	defer wg.Done()
	for {
		select {
		case message, ok := <-messages:
			if !ok {
				return
			}
			c.process(context.WithoutCancel(ctx), message)
		case <-ctx.Done():
			return
		}
	}
}

func (c *Consumer) process(ctx context.Context, message kafka.Message) {
	ctx, span := otel.Tracer("github.com/Argon573/template/internal/consumer/tripcommands").Start(
		ctx,
		"consume trip command",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.destination.name", message.Topic),
			attribute.Int("messaging.kafka.partition", message.Partition),
			attribute.Int64("messaging.kafka.offset", message.Offset),
		),
	)
	defer span.End()

	result, err := c.handler.Process(ctx, message.Value)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		if dlqErr := c.publishDLQ(ctx, message, err); dlqErr != nil {
			c.log.ErrorContext(ctx, "publish trip command to dlq failed",
				"topic", message.Topic,
				"partition", message.Partition,
				"offset", message.Offset,
				"error", dlqErr,
			)
			return
		}
		if c.commit(ctx, message) {
			c.metrics.IncCommandConsumed(ctx, "dlq")
		}
		return
	}

	if c.commit(ctx, message) {
		c.metrics.IncCommandConsumed(ctx, string(result))
	}
}

func (c *Consumer) publishDLQ(ctx context.Context, message kafka.Message, processingErr error) error {
	headers := append([]kafka.Header(nil), message.Headers...)
	headers = append(headers,
		kafka.Header{Key: "dlq.reason", Value: []byte("processing_failed")},
		kafka.Header{Key: "dlq.error", Value: []byte(processingErr.Error())},
		kafka.Header{Key: "dlq.original_topic", Value: []byte(message.Topic)},
		kafka.Header{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(message.Partition))},
		kafka.Header{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(message.Offset, 10))},
		kafka.Header{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
	)
	err := c.dlqWriter.WriteMessages(ctx, kafka.Message{
		Topic:   c.dlqTopic,
		Key:     message.Key,
		Value:   message.Value,
		Headers: headers,
	})
	if err != nil {
		return fmt.Errorf("write dlq message: %w", err)
	}
	c.log.ErrorContext(ctx, "trip command sent to dlq",
		"topic", message.Topic,
		"partition", message.Partition,
		"offset", message.Offset,
		"error", processingErr,
	)
	return nil
}

func (c *Consumer) commit(ctx context.Context, message kafka.Message) bool {
	if err := c.reader.CommitMessages(ctx, message); err != nil {
		c.log.ErrorContext(ctx, "commit trip command offset failed",
			"topic", message.Topic,
			"partition", message.Partition,
			"offset", message.Offset,
			"error", err,
		)
		return false
	}
	partitionLag := message.HighWaterMark - message.Offset - 1
	if partitionLag < 0 {
		partitionLag = 0
	}
	c.lagMu.Lock()
	c.lag[message.Partition] = partitionLag
	var total int64
	for _, value := range c.lag {
		total += value
	}
	c.lagMu.Unlock()
	c.metrics.SetConsumerLag(total)
	return true
}
