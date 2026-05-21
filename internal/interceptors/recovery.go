// Package interceptors collects the server-side wiring that wraps every RPC
// handler in this repo. There are two categories here:
//
//  1. RPC interceptors (Recovery, Logging) — implement connect.Interceptor
//     and run inside the Connect framework, one per call. They wrap the
//     server handler and have access to typed connect.Request/Response.
//
//  2. HTTP middleware (Auth) — wraps the entire http.Handler from outside.
//     It runs BEFORE Connect parses the request body, so it can reject
//     unauthenticated calls without paying for deserialization.
//
// See README.md in this directory for the rationale behind the chain order.
package interceptors

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"

	"connectrpc.com/connect"
)

// Recovery converts a handler panic into a connect.CodeInternal error.
// Without this, a panic would crash the goroutine, drop the request, and
// abort the connection — confusing to clients and to operators.
//
// It also logs the stack trace at ERROR level so the cause is visible.
type Recovery struct {
	logger *slog.Logger
}

// NewRecovery returns a Recovery interceptor that logs to the given slog logger.
func NewRecovery(logger *slog.Logger) *Recovery {
	return &Recovery{logger: logger}
}

// WrapUnary recovers panics in unary handlers.
func (r *Recovery) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (resp connect.AnyResponse, err error) {
		defer func() {
			if p := recover(); p != nil {
				err = r.handle(ctx, req.Spec().Procedure, p)
			}
		}()
		return next(ctx, req)
	}
}

// WrapStreamingClient is a deliberate pass-through: Recovery is server-side
// only. If the same interceptor were registered on a client, we would not
// want it silently swallowing client-side panics — the caller would prefer
// the program to crash and be fixed.
func (r *Recovery) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler recovers panics in streaming handlers
// (server-, client-, and bidi-streaming).
func (r *Recovery) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = r.handle(ctx, conn.Spec().Procedure, p)
			}
		}()
		return next(ctx, conn)
	}
}

func (r *Recovery) handle(ctx context.Context, procedure string, p any) error {
	r.logger.ErrorContext(ctx, "handler panic",
		slog.String("procedure", procedure),
		slog.Any("panic", p),
		slog.String("stack", string(debug.Stack())),
	)
	// Return a generic message to the client; the stack lives in logs only.
	return connect.NewError(connect.CodeInternal, errors.New("internal server error"))
}
