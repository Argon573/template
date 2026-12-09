package telemetry

import (
	"context"
	"fmt"
	"sync/atomic"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type RPCMetrics struct {
	serverDuration metric.Float64Histogram
	clientDuration metric.Float64Histogram
}

func (m *RPCMetrics) RecordServerDuration(ctx context.Context, method, status string, seconds float64) {
	m.serverDuration.Record(ctx, seconds, metric.WithAttributes(
		attribute.String("rpc.method", method),
		attribute.String("rpc.grpc.status_code", status),
	))
}

func (m *RPCMetrics) RecordClientDuration(ctx context.Context, method, status string, seconds float64) {
	m.clientDuration.Record(ctx, seconds, metric.WithAttributes(
		attribute.String("rpc.method", method),
		attribute.String("rpc.grpc.status_code", status),
	))
}

type MessagingMetrics struct {
	publishDuration  metric.Float64Histogram
	eventsPublished  metric.Int64Counter
	commandsConsumed metric.Int64Counter
	consumerLag      atomic.Int64
}

func (m *MessagingMetrics) RecordPublishDuration(ctx context.Context, destination string, seconds float64) {
	m.publishDuration.Record(ctx, seconds, metric.WithAttributes(
		attribute.String("messaging.destination.name", destination),
	))
}

func (m *MessagingMetrics) IncEventPublished(ctx context.Context, eventType, result string) {
	m.eventsPublished.Add(ctx, 1, metric.WithAttributes(
		attribute.String("event_type", eventType),
		attribute.String("result", result),
	))
}

func (m *MessagingMetrics) IncCommandConsumed(ctx context.Context, result string) {
	m.commandsConsumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *MessagingMetrics) SetConsumerLag(lag int64) {
	m.consumerLag.Store(lag)
}

func newLab4Metrics(meter metric.Meter) (*RPCMetrics, *MessagingMetrics, error) {
	serverDuration, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, nil, fmt.Errorf("create rpc.server.duration metric: %w", err)
	}
	clientDuration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, nil, fmt.Errorf("create rpc.client.duration metric: %w", err)
	}
	publishDuration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, nil, fmt.Errorf("create messaging.publish.duration metric: %w", err)
	}
	eventsPublished, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, nil, fmt.Errorf("create tripgo.events.published metric: %w", err)
	}
	commandsConsumed, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, nil, fmt.Errorf("create tripgo.commands.consumed metric: %w", err)
	}

	messaging := &MessagingMetrics{
		publishDuration:  publishDuration,
		eventsPublished:  eventsPublished,
		commandsConsumed: commandsConsumed,
	}
	_, err = meter.Int64ObservableGauge(
		"tripgo.consumer.lag",
		metric.WithInt64Callback(func(_ context.Context, observer metric.Int64Observer) error {
			observer.Observe(messaging.consumerLag.Load())
			return nil
		}),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("create tripgo.consumer.lag metric: %w", err)
	}

	return &RPCMetrics{
		serverDuration: serverDuration,
		clientDuration: clientDuration,
	}, messaging, nil
}
