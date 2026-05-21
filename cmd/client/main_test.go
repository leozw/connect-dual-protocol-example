package main

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	v1 "github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1"
)

func TestNewClient_UnknownProtocolFails(t *testing.T) {
	if _, err := newClient("invalid", "http://localhost", "token"); err == nil {
		t.Error("expected error for unknown protocol, got nil")
	}
}

// TestNewClient_AllProtocols covers each per-protocol branch without hitting
// the network — we just verify a non-nil client is built for each.
func TestNewClient_AllProtocols(t *testing.T) {
	for _, proto := range []string{"connect", "grpc", "grpcweb"} {
		t.Run(proto, func(t *testing.T) {
			client, err := newClient(proto, "http://localhost", "test-token")
			if err != nil {
				t.Fatalf("newClient(%q): %v", proto, err)
			}
			if client == nil {
				t.Errorf("newClient(%q) returned nil client", proto)
			}
		})
	}
}

func TestEnvOr(t *testing.T) {
	t.Setenv("EXAMPLE_CLIENT_KEY", "set")
	if got := envOr("EXAMPLE_CLIENT_KEY", "def"); got != "set" {
		t.Errorf("envOr set = %q, want set", got)
	}
	if got := envOr("EXAMPLE_NOT_SET_XX", "def"); got != "def" {
		t.Errorf("envOr unset = %q, want def", got)
	}
}

// TestAuthInterceptor_StampsBearerHeader proves the client interceptor
// stamps the Authorization header onto outbound unary requests. We drive
// the interceptor directly (no network) and capture the mutated request.
func TestAuthInterceptor_StampsBearerHeader(t *testing.T) {
	a := &authInterceptor{token: "abc123"}

	var captured connect.AnyRequest
	next := func(_ context.Context, r connect.AnyRequest) (connect.AnyResponse, error) {
		captured = r
		return connect.NewResponse(&v1.GreetResponse{}), nil
	}

	req := connect.NewRequest(&v1.GreetRequest{Name: "x", Language: "en"})
	if _, err := a.WrapUnary(next)(context.Background(), req); err != nil {
		t.Fatalf("WrapUnary: %v", err)
	}
	if got := captured.Header().Get("Authorization"); got != "Bearer abc123" {
		t.Errorf("Authorization = %q, want %q", got, "Bearer abc123")
	}
}
