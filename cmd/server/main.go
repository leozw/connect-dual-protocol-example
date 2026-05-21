// Package main is the example dual-protocol Connect server.
//
// One binary, one port, three protocols. Read main() top-to-bottom:
// config -> logger -> otel -> handler -> http.Server with H2C -> shutdown.
//
// The actual mux/interceptor/middleware wiring lives in newHandler so the
// integration test can build the exact same handler against an
// httptest.Server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"connectrpc.com/grpcreflect"
	"connectrpc.com/otelconnect"
	"connectrpc.com/validate"

	"github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1/examplev1connect"
	"github.com/elven-works/connect-dual-protocol-example/internal/greeter"
	"github.com/elven-works/connect-dual-protocol-example/internal/interceptors"
	otelboot "github.com/elven-works/connect-dual-protocol-example/internal/otel"
)

// config captures everything main reads from the environment. Keeping it in
// a single struct lets the integration test build a handler with a known
// config without touching os.Environ.
type config struct {
	addr            string
	authToken       string
	otelEndpoint    string
	serviceName     string
	shutdownTimeout time.Duration
}

func configFromEnv() config {
	return config{
		addr:            envOr("ADDR", ":8080"),
		authToken:       envOr("EXAMPLE_AUTH_TOKEN", "dev-token-please-change-me"),
		otelEndpoint:    os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		serviceName:     envOr("OTEL_SERVICE_NAME", "connect-dual-protocol-example"),
		shutdownTimeout: envDurationOr("SHUTDOWN_TIMEOUT", 10*time.Second),
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDurationOr(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg := configFromEnv()

	// signal.NotifyContext cancels ctx on SIGINT/SIGTERM. defer stop() restores
	// the default signal handlers when main returns.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// OTel is opt-in: empty OTEL_EXPORTER_OTLP_ENDPOINT keeps providers no-op.
	shutdownOTel, err := otelboot.Setup(ctx, cfg.otelEndpoint, cfg.serviceName)
	if err != nil {
		logger.Error("otel setup failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() {
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownOTel(shCtx); err != nil {
			logger.Error("otel shutdown error", slog.String("error", err.Error()))
		}
	}()

	handler, err := newHandler(cfg, logger)
	if err != nil {
		logger.Error("build handler failed", slog.String("error", err.Error()))
		os.Exit(1)
	}

	// http.Protocols (Go 1.24+) replaces golang.org/x/net/http2/h2c. SetHTTP1
	// keeps Connect-over-HTTP/1.1 (curl-friendly) working alongside the
	// cleartext HTTP/2 (h2c) that gRPC requires.
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	protos.SetUnencryptedHTTP2(true)

	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           handler,
		Protocols:         protos,
		ReadHeaderTimeout: 10 * time.Second, // anti-slowloris
	}

	go func() {
		logger.Info("server listening", slog.String("addr", cfg.addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", slog.String("error", err.Error()))
		}
	}()

	<-ctx.Done()
	logger.Info("shutdown signal received")

	sdCtx, cancel := context.WithTimeout(context.Background(), cfg.shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sdCtx); err != nil {
		logger.Error("graceful shutdown failed", slog.String("error", err.Error()))
	}
	logger.Info("shutdown complete")
}

// newHandler assembles the entire HTTP-level stack for this server. The
// integration test calls this same function to build a handler against an
// httptest.Server, so changes here are exercised end-to-end automatically.
//
// Structure (top of the dispatch tree down):
//
//	top mux                                                (path routing)
//	├─ /healthz, /readyz                                   (PUBLIC — probes do not carry auth)
//	└─ /                                                   (everything else)
//	    └─ authn middleware                                (HTTP-level auth)
//	        └─ protected mux                               (path routing)
//	            └─ Connect handler + reflection + gRPC health
//	                + connect.WithInterceptors(recovery → otelconnect → logging → validate)
//	                    └─ greeter.Service                 (business logic)
//
// The split exists because Kubernetes / load-balancer probes cannot inject
// bearer tokens — gating /healthz behind authn would break them.
func newHandler(cfg config, logger *slog.Logger) (http.Handler, error) {
	// Build the Connect interceptor chain — outermost first. otelconnect's
	// constructor returns (*Interceptor, error); the others are plain values.
	//
	// WithTrustRemote tells otelconnect to honour the W3C `traceparent`
	// header on incoming requests, threading the upstream trace_id into the
	// server's span. By default otelconnect ignores remote trace context —
	// the safe choice for internet-facing services where untrusted callers
	// could spoof trace IDs. Trust it here because authn gates the surface
	// and the goal of this repo is to demonstrate end-to-end propagation.
	otelInt, err := otelconnect.NewInterceptor(otelconnect.WithTrustRemote())
	if err != nil {
		return nil, fmt.Errorf("build otelconnect interceptor: %w", err)
	}
	// Order is outermost first:
	//   recovery → otelconnect → logging → validate → handler
	// otelconnect runs OUTSIDE logging so that logging.log() observes the
	// span otelconnect created on the context — that's what surfaces the
	// W3C trace_id in structured logs. The cost (logging duration excludes
	// otelconnect's setup ~microseconds) is negligible.
	chain := connect.WithInterceptors(
		interceptors.NewRecovery(logger),
		otelInt,
		interceptors.NewLogging(logger),
		validate.NewInterceptor(),
	)

	// --- Protected mux: requires auth ----------------------------------
	protected := http.NewServeMux()

	// The generated handler serves Connect, gRPC, and gRPC-Web on the same
	// path. Protocol is selected at request time from the Content-Type
	// header — Connect handlers don't need three separate registrations.
	svc := greeter.New()
	protected.Handle(examplev1connect.NewGreeterServiceHandler(svc, chain))

	// gRPC server reflection — both v1 and v1alpha. Older grpcurl, Postman,
	// and BloomRPC versions still ask for v1alpha by default.
	reflector := grpcreflect.NewStaticReflector(examplev1connect.GreeterServiceName)
	protected.Handle(grpcreflect.NewHandlerV1(reflector))
	protected.Handle(grpcreflect.NewHandlerV1Alpha(reflector))

	// gRPC health-check protocol — grpc-health-probe and k8s gRPC probes
	// hit this. Tools can be configured to send auth headers; the simple
	// HTTP probes below are the unauthenticated path.
	checker := grpchealth.NewStaticChecker(examplev1connect.GreeterServiceName)
	protected.Handle(grpchealth.NewHandler(checker))

	// --- Top mux: dispatches probes (public) vs everything else (auth) -
	top := http.NewServeMux()
	top.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	top.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	top.Handle("/", interceptors.NewAuthMiddleware(cfg.authToken).Wrap(protected))

	return top, nil
}
