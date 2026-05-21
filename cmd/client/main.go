// Package main is the example CLI client.
//
// ============================================================================
// THE WHOLE POINT OF THIS BINARY IS THE FOLLOWING THREE LINES:
//
//	client := examplev1connect.NewGreeterServiceClient(httpClient, baseURL)                          // Connect (default)
//	client := examplev1connect.NewGreeterServiceClient(httpClient, baseURL, connect.WithGRPC())      // gRPC
//	client := examplev1connect.NewGreeterServiceClient(httpClient, baseURL, connect.WithGRPCWeb())   // gRPC-Web
//
// Everything else in this file — the RPC call sites (`client.Greet`,
// `client.GreetStream`, `client.GreetBatch`, `client.GreetChat`) — is
// IDENTICAL across the three. The wire protocol is selected at client
// construction; the call sites never change.
//
// That is the value proposition of Connect: write your domain code once,
// pick the wire protocol per deployment or per consumer (browser/mobile/
// service-mesh).
// ============================================================================
//
// Usage:
//
//	client <protocol> <rpc> [flags]
//
//	protocols: connect | grpc | grpcweb
//	rpcs:      greet   | stream | batch | chat
//
//	# unary
//	client connect greet --name=Leo --lang=pt-BR
//	client grpc    greet --name=Leo --lang=pt-BR
//	client grpcweb greet --name=Leo --lang=pt-BR
//
//	# server-streaming (one request, N responses)
//	client connect stream --name=Leo --lang=pt-BR --count=5
//
//	# client-streaming (N requests, one response)
//	client connect batch --names=Leo,Hugo,Ana --lang=pt-BR
//
//	# bidi-streaming (N requests interleaved with N responses)
//	client connect chat --names=Leo,Hugo,Ana --lang=pt-BR
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1"
	"github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1/examplev1connect"
)

func main() {
	if len(os.Args) < 3 {
		usage()
		os.Exit(2)
	}
	proto := os.Args[1]
	cmd := os.Args[2]
	args := os.Args[3:]

	baseURL := envOr("EXAMPLE_BASE_URL", "http://localhost:8080")
	token := envOr("EXAMPLE_AUTH_TOKEN", "dev-token-please-change-me")

	client, err := newClient(proto, baseURL, token)
	if err != nil {
		fail(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	switch cmd {
	case "greet":
		err = runGreet(ctx, client, args)
	case "stream":
		err = runStream(ctx, client, args)
	case "batch":
		err = runBatch(ctx, client, args)
	case "chat":
		err = runChat(ctx, client, args)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fail(err)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: client <connect|grpc|grpcweb> <greet|stream|batch|chat> [flags]")
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
	os.Exit(1)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// newClient is the ONLY function in this binary that varies by protocol.
// Read it carefully — it is the entire "three protocols, one client" story.
//
// All three branches return the same generated GreeterServiceClient
// interface; nothing downstream cares which one was constructed.
func newClient(proto, baseURL, token string) (examplev1connect.GreeterServiceClient, error) {
	auth := &authInterceptor{token: token}

	switch proto {
	case "connect":
		// Connect protocol — Connect's native framing. Works over HTTP/1.1
		// AND HTTP/2; we pick H2C here so all four RPC kinds (including
		// bidi GreetChat, which Connect supports over HTTP/2 only) work
		// uniformly under this subcommand. NOTE: we do not also enable
		// SetHTTP1(true) — that would make the transport prefer HTTP/1.1
		// for cleartext URLs and break the prior-knowledge H2 upgrade.
		// The `curl` step in `make demo` proves the HTTP/1.1 path independently.
		protos := new(http.Protocols)
		protos.SetUnencryptedHTTP2(true)
		h2Client := &http.Client{Transport: &http.Transport{Protocols: protos}}
		return examplev1connect.NewGreeterServiceClient(
			h2Client,
			baseURL,
			connect.WithInterceptors(auth),
		), nil

	case "grpc":
		// gRPC requires HTTP/2. We build an http.Client whose Transport
		// speaks cleartext HTTP/2 (h2c) via stdlib http.Protocols (the
		// modern replacement for golang.org/x/net/http2/h2c).
		protos := new(http.Protocols)
		protos.SetUnencryptedHTTP2(true)
		h2cClient := &http.Client{Transport: &http.Transport{Protocols: protos}}
		return examplev1connect.NewGreeterServiceClient(
			h2cClient,
			baseURL,
			connect.WithGRPC(),
			connect.WithInterceptors(auth),
		), nil

	case "grpcweb":
		// gRPC-Web is framed over HTTP/1.1 — no special transport needed.
		return examplev1connect.NewGreeterServiceClient(
			http.DefaultClient,
			baseURL,
			connect.WithGRPCWeb(),
			connect.WithInterceptors(auth),
		), nil

	default:
		return nil, fmt.Errorf("unknown protocol %q (want connect|grpc|grpcweb)", proto)
	}
}

// authInterceptor stamps a bearer token on every outbound RPC. It exists
// here in the client for visibility — in a real consumer you'd factor it
// out into a shared package alongside the other client-side concerns.
type authInterceptor struct{ token string }

func (a *authInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		req.Header().Set("Authorization", "Bearer "+a.token)
		return next(ctx, req)
	}
}

func (a *authInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		conn.RequestHeader().Set("Authorization", "Bearer "+a.token)
		return conn
	}
}

// Server-side passthrough — this interceptor is registered on the client.
func (a *authInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// ===========================================================================
// The four RPC call sites. NOTHING below this line is protocol-aware.
// Whichever client newClient returned, the same code drives all four RPC kinds.
// ===========================================================================

func runGreet(ctx context.Context, client examplev1connect.GreeterServiceClient, args []string) error {
	fs := flag.NewFlagSet("greet", flag.ExitOnError)
	name := fs.String("name", "Leo", "name to greet")
	lang := fs.String("lang", "pt-BR", "language tag")
	_ = fs.Parse(args)

	resp, err := client.Greet(ctx, connect.NewRequest(&v1.GreetRequest{
		Name:     *name,
		Language: *lang,
	}))
	if err != nil {
		return err
	}
	fmt.Printf("[unary] %s (at %s)\n",
		resp.Msg.GetGreeting(),
		resp.Msg.GetGeneratedAt().AsTime().Format(time.RFC3339),
	)
	return nil
}

func runStream(ctx context.Context, client examplev1connect.GreeterServiceClient, args []string) error {
	fs := flag.NewFlagSet("stream", flag.ExitOnError)
	name := fs.String("name", "Leo", "name to greet")
	lang := fs.String("lang", "pt-BR", "language tag")
	count := fs.Uint("count", 5, "number of greetings to receive (1..10)")
	_ = fs.Parse(args)

	stream, err := client.GreetStream(ctx, connect.NewRequest(&v1.GreetStreamRequest{
		Name:     *name,
		Language: *lang,
		Count:    uint32(*count),
	}))
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()

	for stream.Receive() {
		// Print timestamps so the demo viewer can see frames arriving live.
		fmt.Printf("[server-stream %s] %s\n",
			time.Now().Format("15:04:05.000"),
			stream.Msg().GetGreeting(),
		)
	}
	return stream.Err()
}

func runBatch(ctx context.Context, client examplev1connect.GreeterServiceClient, args []string) error {
	fs := flag.NewFlagSet("batch", flag.ExitOnError)
	names := fs.String("names", "Leo,Hugo,Ana", "comma-separated names")
	lang := fs.String("lang", "pt-BR", "language tag")
	_ = fs.Parse(args)

	stream := client.GreetBatch(ctx)
	// strings.SplitSeq (Go 1.24+) avoids the intermediate slice that Split
	// would allocate — small thing, but the modern idiom.
	for n := range strings.SplitSeq(*names, ",") {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if err := stream.Send(&v1.GreetBatchRequest{Name: n, Language: *lang}); err != nil {
			return err
		}
	}
	// CloseAndReceive half-closes the request stream and waits for the
	// server's single response — the defining shape of client-streaming.
	resp, err := stream.CloseAndReceive()
	if err != nil {
		return err
	}
	fmt.Printf("[client-stream] %d greetings:\n", resp.Msg.GetCount())
	for i, g := range resp.Msg.GetGreetings() {
		fmt.Printf("  %d. %s\n", i+1, g)
	}
	return nil
}

func runChat(ctx context.Context, client examplev1connect.GreeterServiceClient, args []string) error {
	fs := flag.NewFlagSet("chat", flag.ExitOnError)
	names := fs.String("names", "Leo,Hugo,Ana", "comma-separated names to send")
	lang := fs.String("lang", "pt-BR", "language tag")
	_ = fs.Parse(args)

	stream := client.GreetChat(ctx)
	// Lockstep send/receive keeps the demo readable. A "true" bidi consumer
	// could fan send and receive into two goroutines for full concurrency.
	for n := range strings.SplitSeq(*names, ",") {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if err := stream.Send(&v1.GreetChatRequest{Name: n, Language: *lang}); err != nil {
			return err
		}
		msg, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		fmt.Printf("[bidi %s] %s\n", time.Now().Format("15:04:05.000"), msg.GetGreeting())
	}
	// Half-close the request side. The server's loop sees io.EOF on its
	// next Receive and returns nil, which closes the response stream.
	if err := stream.CloseRequest(); err != nil {
		return err
	}
	// Drain remaining responses until the server signals EOF. In lockstep
	// mode there are usually none — but draining (instead of slamming
	// CloseResponse) avoids RST_STREAM CANCEL appearing in server logs.
	for {
		_, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
