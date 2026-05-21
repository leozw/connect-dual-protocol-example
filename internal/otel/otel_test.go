package otel

import (
	"context"
	"testing"
)

// TestSetup_WorksWithoutCollector proves the "no collector, no problem"
// path: `make run-server` without OTEL_EXPORTER_OTLP_ENDPOINT must work
// and shut down cleanly. The trace SDK is still installed (so trace_id
// flows through context) — only the OTLP exporter is omitted.
func TestSetup_WorksWithoutCollector(t *testing.T) {
	shutdown, err := Setup(context.Background(), "", "test-service")
	if err != nil {
		t.Fatalf("Setup with empty endpoint should succeed, got: %v", err)
	}
	if shutdown == nil {
		t.Fatal("shutdown must not be nil")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("noop shutdown should succeed, got: %v", err)
	}
}
