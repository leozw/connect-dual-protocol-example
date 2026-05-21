package greeter

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/elven-works/connect-dual-protocol-example/gen/go/elven/example/v1"
)

// fixedClock pins the timestamp so generated_at assertions are stable.
var fixedClock = func() time.Time { return time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC) }

// TestGreet covers the unary path and the language switch behind it.
// The streaming methods (GreetStream/GreetBatch/GreetChat) are exercised end-
// to-end by cmd/server/integration_test.go, which builds a real handler via
// httptest.Server and hits them across every protocol.
func TestGreet(t *testing.T) {
	tests := []struct {
		name             string
		req              *v1.GreetRequest
		expectedGreeting string
	}{
		{"portuguese br", &v1.GreetRequest{Name: "Leo", Language: "pt-BR"}, "Olá, Leo!"},
		{"portuguese", &v1.GreetRequest{Name: "Hugo", Language: "pt"}, "Olá, Hugo!"},
		{"english", &v1.GreetRequest{Name: "Sam", Language: "en"}, "Hello, Sam!"},
		{"spanish ar", &v1.GreetRequest{Name: "Ana", Language: "es-AR"}, "Hola, Ana!"},
		{"french", &v1.GreetRequest{Name: "Cam", Language: "fr"}, "Bonjour, Cam!"},
		{"german de", &v1.GreetRequest{Name: "Max", Language: "de-DE"}, "Hallo, Max!"},
		{"italian", &v1.GreetRequest{Name: "Mia", Language: "it"}, "Ciao, Mia!"},
		{"japanese", &v1.GreetRequest{Name: "Yui", Language: "ja"}, "こんにちは, Yui!"},
		{"unknown language falls back to english", &v1.GreetRequest{Name: "Pat", Language: "ru-RU"}, "Hello, Pat!"},
	}

	svc := New(WithClock(fixedClock))
	ctx := context.Background()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := svc.Greet(ctx, connect.NewRequest(tt.req))
			if err != nil {
				t.Fatalf("Greet returned error: %v", err)
			}
			if got := resp.Msg.GetGreeting(); got != tt.expectedGreeting {
				t.Errorf("greeting = %q, want %q", got, tt.expectedGreeting)
			}
			if got := resp.Msg.GetGeneratedAt().AsTime(); !got.Equal(fixedClock()) {
				t.Errorf("generated_at = %v, want %v", got, fixedClock())
			}
		})
	}
}

// TestGreetingFor isolates the language switch from the Connect plumbing.
// Same coverage as TestGreet for the language paths, but at half the cost
// per iteration — useful when adding new languages.
func TestGreetingFor(t *testing.T) {
	tests := []struct {
		language string
		want     string
	}{
		{"pt-BR", "Olá, Leo!"},
		{"pt", "Olá, Leo!"},
		{"en", "Hello, Leo!"},
		{"es-AR", "Hola, Leo!"},
		{"fr-FR", "Bonjour, Leo!"},
		{"de-DE", "Hallo, Leo!"},
		{"it-IT", "Ciao, Leo!"},
		{"ja-JP", "こんにちは, Leo!"},
		{"unknown", "Hello, Leo!"},
		{"", "Hello, Leo!"},
	}
	for _, tt := range tests {
		t.Run(tt.language, func(t *testing.T) {
			if got := greetingFor("Leo", tt.language); got != tt.want {
				t.Errorf("greetingFor(%q) = %q, want %q", tt.language, got, tt.want)
			}
		})
	}
}

func TestNewDefaults(t *testing.T) {
	svc := New()
	if svc.now == nil {
		t.Fatal("now func should default to time.Now")
	}
	// Calling svc.now() should not panic and should yield a reasonable time.
	if got := svc.now(); got.IsZero() {
		t.Error("default now returned zero time")
	}
	if svc.streamInterval != defaultStreamInterval {
		t.Errorf("streamInterval = %v, want %v", svc.streamInterval, defaultStreamInterval)
	}
}

func TestNewWithOptions(t *testing.T) {
	custom := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	svc := New(
		WithClock(func() time.Time { return custom }),
		WithStreamInterval(0),
	)
	if got := svc.now(); !got.Equal(custom) {
		t.Errorf("custom clock did not apply: got %v, want %v", got, custom)
	}
	if svc.streamInterval != 0 {
		t.Errorf("stream interval = %v, want 0", svc.streamInterval)
	}
}
