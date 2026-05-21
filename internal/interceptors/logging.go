package interceptors

import (
	"context"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel/trace"
)

// Logging emits one structured log line per RPC: procedure, duration, and
// connect status code. When OpenTelemetry is wired up (see internal/otel),
// the active span's trace_id is included so logs can be joined with traces
// in Tempo/Loki by trace_id.
//
// All output goes through slog — point its Handler at JSON in main() to get
// machine-readable logs.
type Logging struct {
	logger *slog.Logger
}

// NewLogging returns a Logging interceptor that writes to the given slog logger.
func NewLogging(logger *slog.Logger) *Logging {
	return &Logging{logger: logger}
}

// WrapUnary logs the procedure, duration, and code of each unary RPC.
func (l *Logging) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		start := time.Now()
		resp, err := next(ctx, req)
		l.log(ctx, req.Spec().Procedure, time.Since(start), err)
		return resp, err
	}
}

// WrapStreamingClient is a pass-through. Logging is registered on the server
// side; client-side instrumentation belongs in the client process.
func (l *Logging) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler logs the procedure, duration, and code of each
// streaming RPC (server-, client-, or bidi-streaming).
func (l *Logging) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		start := time.Now()
		err := next(ctx, conn)
		l.log(ctx, conn.Spec().Procedure, time.Since(start), err)
		return err
	}
}

func (l *Logging) log(ctx context.Context, procedure string, dur time.Duration, err error) {
	// connect.CodeOf(nil) returns CodeUnknown, so emit a friendlier "ok"
	// on the success path and the actual code only when there is an error.
	code := "ok"
	if err != nil {
		code = connect.CodeOf(err).String()
	}

	attrs := []slog.Attr{
		slog.String("procedure", procedure),
		slog.Duration("duration", dur),
		slog.String("code", code),
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		attrs = append(attrs, slog.String("trace_id", sc.TraceID().String()))
	}
	if err != nil {
		attrs = append(attrs, slog.String("error", err.Error()))
		l.logger.LogAttrs(ctx, slog.LevelWarn, "rpc.error", attrs...)
		return
	}
	l.logger.LogAttrs(ctx, slog.LevelInfo, "rpc.ok", attrs...)
}
