package middleware

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	grpcCodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type metrics interface {
	RecordServerDuration(ctx context.Context, method, status string, seconds float64)
}

func Recover(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (response any, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.ErrorContext(ctx, "grpc panic recovered",
					"method", info.FullMethod,
					"panic", recovered,
					"stack", string(debug.Stack()),
				)
				err = status.Error(grpcCodes.Internal, "internal server error")
			}
		}()
		return handler(ctx, request)
	}
}

func Logging(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		started := time.Now()
		response, err := handler(ctx, request)
		code := status.Code(err)
		args := []any{
			"method", info.FullMethod,
			"grpc_code", code.String(),
			"duration_ms", time.Since(started).Milliseconds(),
		}
		if err != nil {
			args = append(args, "error", err)
		}
		if code == grpcCodes.Internal {
			log.ErrorContext(ctx, "grpc request handled", args...)
		} else {
			log.InfoContext(ctx, "grpc request handled", args...)
		}
		return response, err
	}
}

func Tracing() grpc.UnaryServerInterceptor {
	tracer := otel.Tracer("github.com/Argon573/template/internal/grpc/middleware")
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx, span := tracer.Start(ctx, info.FullMethod,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attribute.String("rpc.method", info.FullMethod)),
		)
		defer span.End()
		response, err := handler(ctx, request)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, status.Code(err).String())
		}
		return response, err
	}
}

func Metrics(m metrics) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		started := time.Now()
		response, err := handler(ctx, request)
		m.RecordServerDuration(ctx, info.FullMethod, status.Code(err).String(), time.Since(started).Seconds())
		return response, err
	}
}
