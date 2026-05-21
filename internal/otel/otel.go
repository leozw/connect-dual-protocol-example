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

// Setup configures the global OTel providers.
//
// Two things are ALWAYS configured, regardless of `endpoint`:
//
//   - The W3C TraceContext + Baggage propagator (so traceparent headers
//     are extracted by otelconnect).
//   - A real SDK TracerProvider (so spans have valid SpanContexts and the
//     trace_id propagates into structured logs). When `endpoint` is empty
//     the tracer simply has no batcher — spans are created and discarded
//     after End(), with no exporter buffer to grow.
//
// The MeterProvider is only installed when `endpoint` is set: metrics
// without an exporter just accumulate dropped data and offer little value.
//
//   - endpoint: OTLP/gRPC collector address (e.g. "otel-collector:4317").
//     An empty string keeps tracing on (no export) and metrics off.
//   - serviceName: populates the resource attribute service.name.
//
// Returns a ShutdownFunc you should defer in main, plus any setup error.
func Setup(ctx context.Context, endpoint, serviceName string) (ShutdownFunc, error) {
	// Propagator first — independent of exporters, needed for incoming
	// traceparent extraction.
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	// Plain resource with just service.name. We don't merge with
	// resource.Default() because the SDK's default uses a different
	// semconv schema URL and the merge would fail. A production setup
	// typically adds host.name, k8s.* and friends here — kept minimal
	// for didactic clarity.
	res := resource.NewWithAttributes(
		semconv.SchemaURL,
		semconv.ServiceName(serviceName),
	)

	// --- Traces (always on) ----------------------------------------------
	traceOpts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	if endpoint != "" {
		traceExporter, err := otlptracegrpc.New(ctx,
			otlptracegrpc.WithEndpoint(endpoint),
			otlptracegrpc.WithInsecure(), // dev/local — flip to WithTLSCredentials in prod
		)
		if err != nil {
			return nil, fmt.Errorf("build otlp trace exporter: %w", err)
		}
		traceOpts = append(traceOpts, sdktrace.WithBatcher(traceExporter))
	}
	tracerProvider := sdktrace.NewTracerProvider(traceOpts...)
	otel.SetTracerProvider(tracerProvider)

	// --- Metrics (only with endpoint) ------------------------------------
	var meterShutdown ShutdownFunc = noopShutdown
	if endpoint != "" {
		metricExporter, err := otlpmetricgrpc.New(ctx,
			otlpmetricgrpc.WithEndpoint(endpoint),
			otlpmetricgrpc.WithInsecure(),
		)
		if err != nil {
			_ = tracerProvider.Shutdown(ctx)
			return nil, fmt.Errorf("build otlp metric exporter: %w", err)
		}
		meterProvider := sdkmetric.NewMeterProvider(
			sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter)),
			sdkmetric.WithResource(res),
		)
		otel.SetMeterProvider(meterProvider)
		meterShutdown = meterProvider.Shutdown
	}

	return func(ctx context.Context) error {
		return errors.Join(
			tracerProvider.Shutdown(ctx),
			meterShutdown(ctx),
		)
	}, nil
}
