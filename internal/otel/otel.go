// Package otel provides a minimal OpenTelemetry bootstrap for the example
// server. It is opinionated for this repo:
//
//   - OTLP/gRPC exporters only (no stdout, no zipkin).
//   - One TracerProvider and one MeterProvider per process.
//   - W3C TraceContext + Baggage propagation.
//
// If `endpoint` is empty, Setup is a no-op — the OTel SDK keeps its default
// no-op providers. This keeps `go run ./cmd/server` usable in dev without
// a collector to point at.
package otel

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// ShutdownFunc gracefully flushes spans and metrics on exit. Pass a context
// with a short deadline — the demo uses 5s.
type ShutdownFunc func(context.Context) error

// noopShutdown is returned when OTel is disabled. Defined once to avoid a
// closure allocation per call.
func noopShutdown(context.Context) error { return nil }

// Setup configures the global OTel providers if `endpoint` is non-empty.
//
//   - endpoint: OTLP/gRPC collector address (e.g. "otel-collector:4317").
//     An empty string leaves OTel as no-op and returns a no-op shutdown.
//   - serviceName: populates the resource attribute service.name.
//
// Returns a ShutdownFunc you should defer in main, plus any setup error.
func Setup(ctx context.Context, endpoint, serviceName string) (ShutdownFunc, error) {
	if endpoint == "" {
		// No collector configured — leave the SDK at its default no-op state.
		// This makes `go run ./cmd/server` usable without spinning up a stack.
		return noopShutdown, nil
	}

	res, err := resource.Merge(resource.Default(), resource.NewWithAttributes(
		semconv.SchemaURL,
		semconv.ServiceName(serviceName),
	))
	if err != nil {
		return nil, fmt.Errorf("build otel resource: %w", err)
	}

	// --- Traces ----------------------------------------------------------
	traceExporter, err := otlptracegrpc.New(ctx,
		otlptracegrpc.WithEndpoint(endpoint),
		otlptracegrpc.WithInsecure(), // dev/local — flip to WithTLSCredentials in prod
	)
	if err != nil {
		return nil, fmt.Errorf("build otlp trace exporter: %w", err)
	}
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(traceExporter),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tracerProvider)

	// --- Metrics ---------------------------------------------------------
	metricExporter, err := otlpmetricgrpc.New(ctx,
		otlpmetricgrpc.WithEndpoint(endpoint),
		otlpmetricgrpc.WithInsecure(),
	)
	if err != nil {
		// Don't leak the trace exporter if metric setup fails.
		_ = tracerProvider.Shutdown(ctx)
		return nil, fmt.Errorf("build otlp metric exporter: %w", err)
	}
	meterProvider := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter)),
		sdkmetric.WithResource(res),
	)
	otel.SetMeterProvider(meterProvider)

	// --- Propagators -----------------------------------------------------
	// W3C trace-context lets us join with traces from upstream Connect
	// clients; baggage carries cross-cutting key/value pairs (tenant id, etc.).
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	return func(ctx context.Context) error {
		return errors.Join(
			tracerProvider.Shutdown(ctx),
			meterProvider.Shutdown(ctx),
		)
	}, nil
}
