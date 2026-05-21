package interceptors

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	v1 "github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1"
)

// fakeStreamingHandlerConn is the smallest connect.StreamingHandlerConn we
// need to drive the streaming interceptors in tests. Only Spec() is read.
type fakeStreamingHandlerConn struct {
	connect.StreamingHandlerConn // embed for default no-op methods
	spec                         connect.Spec
}

func (f *fakeStreamingHandlerConn) Spec() connect.Spec { return f.spec }

// =============================================================================
// Recovery
// =============================================================================

func TestRecovery_UnaryPanicBecomesCodeInternal(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	r := NewRecovery(logger)

	panicy := func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		panic("kaboom")
	}
	wrapped := r.WrapUnary(panicy)

	_, err := wrapped(context.Background(), connect.NewRequest(&v1.GreetRequest{
		Name: "x", Language: "en",
	}))
	if err == nil {
		t.Fatal("expected error from panic recovery, got nil")
	}
	if got := connect.CodeOf(err); got != connect.CodeInternal {
		t.Errorf("code = %v, want %v", got, connect.CodeInternal)
	}
	// We log the panic and a stack trace — verify both made it.
	if logged := logBuf.String(); !strings.Contains(logged, "handler panic") ||
		!strings.Contains(logged, "kaboom") {
		t.Errorf("log missing expected fields, got: %s", logged)
	}
}

func TestRecovery_UnaryNoPanicPassesThrough(t *testing.T) {
	r := NewRecovery(slog.New(slog.NewTextHandler(io.Discard, nil)))
	want := connect.NewResponse(&v1.GreetResponse{Greeting: "ok"})
	next := func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		return want, nil
	}
	got, err := r.WrapUnary(next)(context.Background(), connect.NewRequest(&v1.GreetRequest{}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != want {
		t.Errorf("response not passed through (got %v, want %v)", got, want)
	}
}

func TestRecovery_StreamingHandlerPanicBecomesCodeInternal(t *testing.T) {
	r := NewRecovery(slog.New(slog.NewTextHandler(io.Discard, nil)))
	conn := &fakeStreamingHandlerConn{spec: connect.Spec{Procedure: "/test/Method"}}

	panicy := func(context.Context, connect.StreamingHandlerConn) error {
		panic("kaboom-stream")
	}
	err := r.WrapStreamingHandler(panicy)(context.Background(), conn)
	if err == nil {
		t.Fatal("expected error from streaming panic recovery, got nil")
	}
	if got := connect.CodeOf(err); got != connect.CodeInternal {
		t.Errorf("code = %v, want %v", got, connect.CodeInternal)
	}
}

func TestRecovery_StreamingClientIsPassthrough(t *testing.T) {
	r := NewRecovery(slog.New(slog.NewTextHandler(io.Discard, nil)))
	called := false
	next := func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		called = true
		return nil
	}
	r.WrapStreamingClient(next)(context.Background(), connect.Spec{})
	if !called {
		t.Error("Recovery.WrapStreamingClient must call next (passthrough)")
	}
}

// =============================================================================
// Logging
// =============================================================================

func TestLogging_UnaryOKLogsRpcOk(t *testing.T) {
	var buf bytes.Buffer
	// JSON handler so we can assert on keys precisely.
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	l := NewLogging(logger)

	next := func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		return connect.NewResponse(&v1.GreetResponse{Greeting: "hi"}), nil
	}
	_, err := l.WrapUnary(next)(context.Background(), connect.NewRequest(&v1.GreetRequest{}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `"msg":"rpc.ok"`) {
		t.Errorf("expected rpc.ok log, got: %s", out)
	}
	if !strings.Contains(out, `"code":"ok"`) {
		t.Errorf("expected code=ok, got: %s", out)
	}
	if !strings.Contains(out, `"level":"INFO"`) {
		t.Errorf("expected INFO level, got: %s", out)
	}
}

func TestLogging_UnaryErrorLogsRpcError(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	l := NewLogging(logger)

	next := func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("bad"))
	}
	_, err := l.WrapUnary(next)(context.Background(), connect.NewRequest(&v1.GreetRequest{}))
	if err == nil {
		t.Fatal("expected error to propagate")
	}
	out := buf.String()
	if !strings.Contains(out, `"msg":"rpc.error"`) {
		t.Errorf("expected rpc.error log, got: %s", out)
	}
	if !strings.Contains(out, `"code":"invalid_argument"`) {
		t.Errorf("expected code=invalid_argument, got: %s", out)
	}
	if !strings.Contains(out, `"level":"WARN"`) {
		t.Errorf("expected WARN level, got: %s", out)
	}
}

// =============================================================================
// Auth middleware
// =============================================================================

func TestAuthMiddleware_TokenChecks(t *testing.T) {
	const correct = "correct-token"

	// Inner handler — runs only when auth passes.
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	wrapped := NewAuthMiddleware(correct).Wrap(inner)

	tests := []struct {
		name       string
		authHeader string
		wantStatus int
	}{
		{"missing header", "", http.StatusUnauthorized},
		{"wrong scheme", "Basic abc", http.StatusUnauthorized},
		{"wrong token", "Bearer wrong-token", http.StatusUnauthorized},
		{"correct token", "Bearer correct-token", http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/elven.example.v1.GreeterService/Greet", nil)
			if tt.authHeader != "" {
				req.Header.Set("Authorization", tt.authHeader)
			}
			// Connect-style content type so authn produces a Connect error
			// response (status comes from the connect code mapping).
			req.Header.Set("Content-Type", "application/json")

			rec := httptest.NewRecorder()
			wrapped.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body: %s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
		})
	}
}
