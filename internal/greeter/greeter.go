// Package greeter implements the elven.example.v1.GreeterService in memory.
//
// Each method is a tiny example of one connect-go RPC kind:
//
//	Greet        — unary (one request, one response)
//	GreetStream  — server-streaming (one request, many responses)
//	GreetBatch   — client-streaming (many requests, one response)
//	GreetChat    — bidirectional streaming (many in, many out, interleaved)
//
// There is no domain logic on purpose — the value of this file is in seeing
// the four handler shapes side-by-side.
package greeter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	v1 "github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1"
	"github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1/examplev1connect"
)

// defaultStreamInterval is how long the server waits between successive
// server-streamed messages. Long enough to be visible in the demo, short
// enough not to slow tests (tests use Count=1 so the interval never fires).
const defaultStreamInterval = 200 * time.Millisecond

// Service is a stateless implementation of GreeterServiceHandler.
//
// Embedding UnimplementedGreeterServiceHandler keeps us forward-compatible:
// if a new RPC is added to greeter.proto, this file still compiles — the new
// method returns connect.CodeUnimplemented until we override it.
type Service struct {
	examplev1connect.UnimplementedGreeterServiceHandler

	now            func() time.Time
	streamInterval time.Duration
}

// Option mutates a Service at construction time. Optional config goes here
// instead of in New() so the common-case caller writes greeter.New().
type Option func(*Service)

// WithClock injects a clock — pin it to a fixed time in tests for stable
// `generated_at` assertions.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithStreamInterval overrides the per-frame pause used by GreetStream.
// Pass 0 to make tests instant.
func WithStreamInterval(d time.Duration) Option { return func(s *Service) { s.streamInterval = d } }

// New builds a Service with sensible defaults. Override via Options.
func New(opts ...Option) *Service {
	s := &Service{
		now:            time.Now,
		streamInterval: defaultStreamInterval,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Greet — unary. One request in, one response out. The simplest RPC.
//
// Connect's connect.Request[T] wrapper exposes headers/trailers via
// req.Header() and req.Trailer(); the request body is req.Msg.
func (s *Service) Greet(_ context.Context, req *connect.Request[v1.GreetRequest]) (*connect.Response[v1.GreetResponse], error) {
	return connect.NewResponse(&v1.GreetResponse{
		Greeting:    greetingFor(req.Msg.GetName(), req.Msg.GetLanguage()),
		GeneratedAt: timestamppb.New(s.now()),
	}), nil
}

// GreetStream — server-streaming. The handler receives one request and
// writes many responses by calling stream.Send repeatedly. Returning nil
// (or an error) closes the stream.
//
// We sleep briefly between sends so the client observes each frame arriving
// live, not buffered. In production you'd push without artificial delays —
// here it's a teaching choice that makes streaming visible to humans.
func (s *Service) GreetStream(
	ctx context.Context,
	req *connect.Request[v1.GreetStreamRequest],
	stream *connect.ServerStream[v1.GreetStreamResponse],
) error {
	in := req.Msg
	for i := uint32(0); i < in.GetCount(); i++ {
		if err := ctx.Err(); err != nil {
			// Caller cancelled or deadline elapsed — bail out.
			return err
		}
		if err := stream.Send(&v1.GreetStreamResponse{
			Greeting:    fmt.Sprintf("%s (%d/%d)", greetingFor(in.GetName(), in.GetLanguage()), i+1, in.GetCount()),
			GeneratedAt: timestamppb.New(s.now()),
		}); err != nil {
			return err
		}
		// Pace successive frames; skip the pause after the last message.
		if i+1 < in.GetCount() && s.streamInterval > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(s.streamInterval):
			}
		}
	}
	return nil
}

// GreetBatch — client-streaming. The handler reads messages until the client
// half-closes (stream.Receive returns false) then returns one aggregate.
//
// The protovalidate interceptor has already validated every message we pull
// off the stream, so we can trust their fields without re-checking here.
func (s *Service) GreetBatch(
	_ context.Context,
	stream *connect.ClientStream[v1.GreetBatchRequest],
) (*connect.Response[v1.GreetBatchResponse], error) {
	var greetings []string
	for stream.Receive() {
		msg := stream.Msg()
		greetings = append(greetings, greetingFor(msg.GetName(), msg.GetLanguage()))
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.GreetBatchResponse{
		Count:     uint32(len(greetings)),
		Greetings: greetings,
	}), nil
}

// GreetChat — bidirectional streaming. Receive/Send happen independently;
// here we keep it simple — read one, write one, until the client half-closes.
// A real chat-like RPC could fan in/out concurrently with two goroutines.
//
// On EOF from the client we return nil to half-close the response stream.
func (s *Service) GreetChat(
	_ context.Context,
	stream *connect.BidiStream[v1.GreetChatRequest, v1.GreetChatResponse],
) error {
	for {
		msg, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := stream.Send(&v1.GreetChatResponse{
			Greeting:    greetingFor(msg.GetName(), msg.GetLanguage()),
			GeneratedAt: timestamppb.New(s.now()),
		}); err != nil {
			return err
		}
	}
}

// greetingFor picks a salutation for a given language tag. The set is small
// and hard-coded — this is a reference repo, not an i18n framework. Unknown
// tags fall through to English. protovalidate has already constrained the
// tag to a well-formed BCP-47-ish form before we see it.
func greetingFor(name, language string) string {
	salutation := "Hello"
	switch language {
	case "pt", "pt-BR", "pt-PT":
		salutation = "Olá"
	case "es", "es-ES", "es-AR":
		salutation = "Hola"
	case "fr", "fr-FR":
		salutation = "Bonjour"
	case "de", "de-DE":
		salutation = "Hallo"
	case "it", "it-IT":
		salutation = "Ciao"
	case "ja", "ja-JP":
		salutation = "こんにちは"
	}
	return fmt.Sprintf("%s, %s!", salutation, name)
}
