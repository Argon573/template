package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
	"go.opentelemetry.io/otel/trace"
)

type Config struct {
	ServiceName string
	Endpoint    string
	Protocol    string
	Sampler     string
	LogLevel    string
}

type Provider struct {
	Logger           *slog.Logger
	TracerProvider   *sdktrace.TracerProvider
	MeterProvider    *sdkmetric.MeterProvider
	TripMetrics      *TripMetrics
	HTTPMetrics      *HTTPMetrics
	PositionMetrics  *PositionMetrics
	RPCMetrics       *RPCMetrics
	MessagingMetrics *MessagingMetrics
}

type TripMetrics struct {
	created   metric.Int64Counter
	completed metric.Int64Counter
}

func (m *TripMetrics) IncCreated(ctx context.Context) {
	m.created.Add(ctx, 1)
}

func (m *TripMetrics) IncCompleted(ctx context.Context) {
	m.completed.Add(ctx, 1)
}

type HTTPMetrics struct {
	Active metric.Int64UpDownCounter
}

func (m *HTTPMetrics) IncActive(ctx context.Context, method, route string) {
	m.Active.Add(ctx, 1, metric.WithAttributes(
		attribute.String("http.request.method", method),
		attribute.String("http.route", route),
	))
}

func (m *HTTPMetrics) DecActive(ctx context.Context, method, route string) {
	m.Active.Add(ctx, -1, metric.WithAttributes(
		attribute.String("http.request.method", method),
		attribute.String("http.route", route),
	))
}

type PositionMetrics struct {
	positionsSaved   metric.Int64Counter
	staleChecks      metric.Int64Counter
	positionRequests metric.Int64Counter
	requestDuration  metric.Float64Histogram
	queueSize        atomic.Int64
	workersActive    atomic.Int64
}

func (m *PositionMetrics) IncPositionsSaved(ctx context.Context) {
	m.positionsSaved.Add(ctx, 1)
}

func (m *PositionMetrics) IncStaleCheck(ctx context.Context, result string) {
	m.staleChecks.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *PositionMetrics) IncPositionRequest(ctx context.Context, result string) {
	m.positionRequests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *PositionMetrics) RecordPositionRequestDuration(ctx context.Context, seconds float64, result string) {
	m.requestDuration.Record(ctx, seconds, metric.WithAttributes(attribute.String("result", result)))
}

func (m *PositionMetrics) SetQueueSize(_ context.Context, size int64) {
	m.queueSize.Store(size)
}

func (m *PositionMetrics) IncWorkersActive(_ context.Context) {
	m.workersActive.Add(1)
}

func (m *PositionMetrics) DecWorkersActive(_ context.Context) {
	m.workersActive.Add(-1)
}

func New(ctx context.Context, cfg Config) (*Provider, error) {
	logger := newLogger(cfg.ServiceName, cfg.LogLevel)

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceNamespace("tripgo"),
			semconv.DeploymentEnvironment("local"),
		),
		resource.WithFromEnv(),
	)
	if err != nil {
		return nil, fmt.Errorf("create resource: %w", err)
	}

	endpoint := strings.TrimPrefix(cfg.Endpoint, "http://")
	endpoint = strings.TrimPrefix(endpoint, "https://")

	traceExporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpoint(endpoint),
		otlptracehttp.WithInsecure(),
	)
	if err != nil {
		return nil, fmt.Errorf("create trace exporter: %w", err)
	}

	tpOpts := []sdktrace.TracerProviderOption{
		sdktrace.WithBatcher(traceExporter),
		sdktrace.WithResource(res),
	}
	if s := samplerFromName(cfg.Sampler); s != nil {
		tpOpts = append(tpOpts, sdktrace.WithSampler(s))
	}
	tp := sdktrace.NewTracerProvider(tpOpts...)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	metricExporter, err := otlpmetrichttp.New(ctx,
		otlpmetrichttp.WithEndpoint(endpoint),
		otlpmetrichttp.WithInsecure(),
	)
	if err != nil {
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create metric exporter: %w", err)
	}

	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter, sdkmetric.WithInterval(5*time.Second))),
		sdkmetric.WithResource(res),
	)
	otel.SetMeterProvider(mp)

	meter := mp.Meter(cfg.ServiceName)

	created, err := meter.Int64Counter("tripgo.trips.created")
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create trips.created metric: %w", err)
	}

	completed, err := meter.Int64Counter("tripgo.trips.completed")
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create trips.completed metric: %w", err)
	}

	active, err := meter.Int64UpDownCounter("http.server.active_requests")
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create active_requests metric: %w", err)
	}

	posMetrics := &PositionMetrics{}

	posMetrics.positionsSaved, err = meter.Int64Counter("tripgo.positions.saved")
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create positions.saved metric: %w", err)
	}

	posMetrics.staleChecks, err = meter.Int64Counter("tripgo.stale_checks")
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create stale_checks metric: %w", err)
	}

	posMetrics.positionRequests, err = meter.Int64Counter("tripgo.position_requests")
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create position_requests metric: %w", err)
	}

	posMetrics.requestDuration, err = meter.Float64Histogram(
		"tripgo.position_requests.duration",
		metric.WithUnit("s"),
	)
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create position_requests.duration metric: %w", err)
	}

	_, err = meter.Int64ObservableGauge(
		"tripgo.position_requests.queue.size",
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(posMetrics.queueSize.Load())
			return nil
		}),
	)
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create queue.size metric: %w", err)
	}

	_, err = meter.Int64ObservableGauge(
		"tripgo.position_requests.workers.active",
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(posMetrics.workersActive.Load())
			return nil
		}),
	)
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("create workers.active metric: %w", err)
	}

	rpcMetrics, messagingMetrics, err := newLab4Metrics(meter)
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, err
	}

	slog.SetDefault(logger)

	return &Provider{
		Logger:         logger,
		TracerProvider: tp,
		MeterProvider:  mp,
		TripMetrics: &TripMetrics{
			created:   created,
			completed: completed,
		},
		HTTPMetrics: &HTTPMetrics{
			Active: active,
		},
		PositionMetrics:  posMetrics,
		RPCMetrics:       rpcMetrics,
		MessagingMetrics: messagingMetrics,
	}, nil
}

func (p *Provider) Shutdown(ctx context.Context) error {
	var firstErr error
	if err := p.MeterProvider.Shutdown(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := p.TracerProvider.Shutdown(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func samplerFromName(name string) sdktrace.Sampler {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "always_on":
		return sdktrace.AlwaysSample()
	case "always_off":
		return sdktrace.NeverSample()
	case "traceidratio":
		return sdktrace.TraceIDRatioBased(1.0)
	case "parentbased_always_on":
		return sdktrace.ParentBased(sdktrace.AlwaysSample())
	case "parentbased_always_off":
		return sdktrace.ParentBased(sdktrace.NeverSample())
	case "parentbased_traceidratio":
		return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(1.0))
	default:
		return nil
	}
}

func newLogger(serviceName, level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})
	base := slog.New(handler).With("service", serviceName)
	return slog.New(&traceHandler{Handler: base.Handler()})
}

type traceHandler struct {
	slog.Handler
}

func (h *traceHandler) Handle(ctx context.Context, record slog.Record) error {
	span := trace.SpanFromContext(ctx)
	sc := span.SpanContext()
	if sc.IsValid() {
		record.AddAttrs(
			slog.String("trace_id", sc.TraceID().String()),
			slog.String("span_id", sc.SpanID().String()),
		)
	} else {
		record.AddAttrs(
			slog.String("trace_id", ""),
			slog.String("span_id", ""),
		)
	}
	return h.Handler.Handle(ctx, record)
}

func (h *traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceHandler{Handler: h.Handler.WithAttrs(attrs)}
}

func (h *traceHandler) WithGroup(name string) slog.Handler {
	return &traceHandler{Handler: h.Handler.WithGroup(name)}
}
