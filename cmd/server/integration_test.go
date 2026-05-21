package main

import (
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
	"github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1/examplev1connect"
)

// Integration tests for cmd/server.
//
// The point of this file: prove that the SAME binary, behind the SAME
// handler, answers every RPC across every supported protocol. We hit
// `newHandler` directly (same function main() uses) and wrap it in an
// httptest.Server configured for HTTP/1.1 + cleartext HTTP/2 — exactly
// the protocol mix `make run-server` produces.

const testToken = "integration-test-token"

// testServer spins up a server that mirrors `cmd/server/main.go` and
// returns its base URL plus a cleanup func that t.Cleanup will call.
func testServer(t *testing.T) string {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config{
		addr:        "ignored-in-tests",
		authToken:   testToken,
		serviceName: "integration-test",
		// otelEndpoint left empty → noop providers, no collector required.
	}
	handler, err := newHandler(cfg, logger)
	if err != nil {
		t.Fatalf("newHandler: %v", err)
	}

	srv := httptest.NewUnstartedServer(handler)
	// Same Protocols stack the real server uses (see main.go).
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	protos.SetUnencryptedHTTP2(true)
	srv.Config.Protocols = protos
	srv.Start()
	t.Cleanup(srv.Close)

	return srv.URL
}

// protoCase enumerates (name, ClientOption set, http.Client) for each
// transport+protocol combo. The h2c client is required only for gRPC.
type protoCase struct {
	name    string
	options []connect.ClientOption
	httpFn  func() *http.Client
}

func protocols() []protoCase {
	// h2c builds a client that speaks cleartext HTTP/2 with prior knowledge.
	// Required for gRPC, and for Connect's bidi streams (which only run over
	// HTTP/2). We do NOT also enable HTTP/1.1 here — adding SetHTTP1(true)
	// would make the transport prefer HTTP/1.1 for cleartext URLs and break
	// the prior-knowledge upgrade gRPC depends on. gRPC-Web rides plain
	// HTTP/1.1 via the default client.
	h2c := func() *http.Client {
		p := new(http.Protocols)
		p.SetUnencryptedHTTP2(true)
		return &http.Client{Transport: &http.Transport{Protocols: p}}
	}
	return []protoCase{
		{name: "connect", options: nil, httpFn: h2c}, // h2c covers bidi too
		{name: "grpc", options: []connect.ClientOption{connect.WithGRPC()}, httpFn: h2c},
		{name: "grpcweb", options: []connect.ClientOption{connect.WithGRPCWeb()}, httpFn: func() *http.Client { return http.DefaultClient }},
	}
}

func newTestClient(p protoCase, baseURL string) examplev1connect.GreeterServiceClient {
	opts := append([]connect.ClientOption{
		connect.WithInterceptors(&bearerAuth{token: testToken}),
	}, p.options...)
	return examplev1connect.NewGreeterServiceClient(p.httpFn(), baseURL, opts...)
}

// bearerAuth stamps the test token on every outbound call. The production
// CLI client carries an equivalent interceptor — we duplicate it here
// rather than export it, to keep cmd/client and cmd/server independent.
type bearerAuth struct{ token string }

func (b *bearerAuth) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		req.Header().Set("Authorization", "Bearer "+b.token)
		return next(ctx, req)
	}
}

func (b *bearerAuth) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		conn.RequestHeader().Set("Authorization", "Bearer "+b.token)
		return conn
	}
}

func (b *bearerAuth) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// TestRPCxProtocolMatrix is the central proof of this repo: each RPC works
// across each supported protocol, against one binary, on one port.
func TestRPCxProtocolMatrix(t *testing.T) {
	baseURL := testServer(t)

	for _, p := range protocols() {
		t.Run(p.name, func(t *testing.T) {
			client := newTestClient(p, baseURL)

			t.Run("greet (unary)", func(t *testing.T) {
				resp, err := client.Greet(t.Context(), connect.NewRequest(&v1.GreetRequest{
					Name: "Leo", Language: "pt-BR",
				}))
				if err != nil {
					t.Fatalf("Greet: %v", err)
				}
				if got := resp.Msg.GetGreeting(); got != "Olá, Leo!" {
					t.Errorf("greeting = %q, want %q", got, "Olá, Leo!")
				}
			})

			t.Run("greet stream (server-streaming)", func(t *testing.T) {
				stream, err := client.GreetStream(t.Context(), connect.NewRequest(&v1.GreetStreamRequest{
					Name: "Leo", Language: "pt-BR", Count: 3,
				}))
				if err != nil {
					t.Fatalf("GreetStream: %v", err)
				}
				defer func() { _ = stream.Close() }()
				var got int
				for stream.Receive() {
					got++
				}
				if err := stream.Err(); err != nil {
					t.Fatalf("stream.Err: %v", err)
				}
				if got != 3 {
					t.Errorf("received %d messages, want 3", got)
				}
			})

			t.Run("greet batch (client-streaming)", func(t *testing.T) {
				// gRPC-Web does NOT support client-streaming (no half-close
				// on browser HTTP/1.1). Skip — that's the documented
				// gRPC-Web limitation, not a bug here.
				if p.name == "grpcweb" {
					t.Skip("gRPC-Web does not support client-streaming")
				}

				stream := client.GreetBatch(t.Context())
				for _, n := range []string{"Leo", "Hugo", "Ana"} {
					if err := stream.Send(&v1.GreetBatchRequest{Name: n, Language: "pt-BR"}); err != nil {
						t.Fatalf("Send: %v", err)
					}
				}
				resp, err := stream.CloseAndReceive()
				if err != nil {
					t.Fatalf("CloseAndReceive: %v", err)
				}
				if got := resp.Msg.GetCount(); got != 3 {
					t.Errorf("count = %d, want 3", got)
				}
				if got := len(resp.Msg.GetGreetings()); got != 3 {
					t.Errorf("greetings len = %d, want 3", got)
				}
			})

			t.Run("greet chat (bidi)", func(t *testing.T) {
				// gRPC-Web does NOT support full bidi either. Same reason.
				if p.name == "grpcweb" {
					t.Skip("gRPC-Web does not support bidirectional streaming")
				}

				stream := client.GreetChat(t.Context())
				for _, n := range []string{"Leo", "Hugo", "Ana"} {
					if err := stream.Send(&v1.GreetChatRequest{Name: n, Language: "pt-BR"}); err != nil {
						t.Fatalf("Send: %v", err)
					}
					msg, err := stream.Receive()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						t.Fatalf("Receive: %v", err)
					}
					if !strings.HasPrefix(msg.GetGreeting(), "Olá, ") {
						t.Errorf("unexpected greeting %q", msg.GetGreeting())
					}
				}
				if err := stream.CloseRequest(); err != nil {
					t.Fatalf("CloseRequest: %v", err)
				}
				// Drain remaining responses so the stream closes via EOF
				// rather than RST_STREAM — keeps server logs clean.
				for {
					_, err := stream.Receive()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						t.Fatalf("drain Receive: %v", err)
					}
				}
			})
		})
	}
}

// TestValidationFailure proves the validate interceptor maps protovalidate
// rule violations to connect.CodeInvalidArgument.
func TestValidationFailure(t *testing.T) {
	baseURL := testServer(t)
	client := newTestClient(protocols()[0], baseURL) // Connect: same handler behind.

	_, err := client.Greet(t.Context(), connect.NewRequest(&v1.GreetRequest{
		Name:     "", // violates min_len: 1
		Language: "pt-BR",
	}))
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
	if got := connect.CodeOf(err); got != connect.CodeInvalidArgument {
		t.Errorf("code = %v, want %v", got, connect.CodeInvalidArgument)
	}
}

// TestUnauthenticated proves the authn middleware rejects missing tokens
// at the HTTP layer — before any RPC interceptor or handler runs.
func TestUnauthenticated(t *testing.T) {
	baseURL := testServer(t)

	// Build a client WITHOUT the bearer interceptor.
	client := examplev1connect.NewGreeterServiceClient(http.DefaultClient, baseURL)

	_, err := client.Greet(t.Context(), connect.NewRequest(&v1.GreetRequest{
		Name: "Leo", Language: "pt-BR",
	}))
	if err == nil {
		t.Fatal("expected unauthenticated error, got nil")
	}
	if got := connect.CodeOf(err); got != connect.CodeUnauthenticated {
		t.Errorf("code = %v, want %v", got, connect.CodeUnauthenticated)
	}
}
