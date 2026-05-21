package main

import (
	"testing"
	"time"
)

func TestEnvOr(t *testing.T) {
	t.Setenv("EXAMPLE_TEST_KEY", "set-value")
	if got := envOr("EXAMPLE_TEST_KEY", "default"); got != "set-value" {
		t.Errorf("envOr with set var = %q, want set-value", got)
	}

	t.Setenv("EXAMPLE_TEST_EMPTY", "")
	if got := envOr("EXAMPLE_TEST_EMPTY", "default"); got != "default" {
		t.Errorf("envOr with empty var = %q, want default", got)
	}

	if got := envOr("DEFINITELY_NOT_SET_42", "default"); got != "default" {
		t.Errorf("envOr with missing var = %q, want default", got)
	}
}

func TestEnvDurationOr(t *testing.T) {
	t.Setenv("TEST_DUR", "5s")
	if got := envDurationOr("TEST_DUR", time.Minute); got != 5*time.Second {
		t.Errorf("envDurationOr with valid = %v, want 5s", got)
	}

	t.Setenv("TEST_DUR", "not-a-duration")
	if got := envDurationOr("TEST_DUR", time.Minute); got != time.Minute {
		t.Errorf("envDurationOr with invalid = %v, want default (1m)", got)
	}

	t.Setenv("TEST_DUR", "")
	if got := envDurationOr("TEST_DUR", time.Minute); got != time.Minute {
		t.Errorf("envDurationOr with empty = %v, want default (1m)", got)
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("ADDR", ":9999")
	t.Setenv("EXAMPLE_AUTH_TOKEN", "custom-token")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "collector:4317")
	t.Setenv("OTEL_SERVICE_NAME", "myservice")
	t.Setenv("SHUTDOWN_TIMEOUT", "20s")

	cfg := configFromEnv()
	if cfg.addr != ":9999" {
		t.Errorf("addr = %q, want :9999", cfg.addr)
	}
	if cfg.authToken != "custom-token" {
		t.Errorf("authToken = %q, want custom-token", cfg.authToken)
	}
	if cfg.otelEndpoint != "collector:4317" {
		t.Errorf("otelEndpoint = %q, want collector:4317", cfg.otelEndpoint)
	}
	if cfg.serviceName != "myservice" {
		t.Errorf("serviceName = %q, want myservice", cfg.serviceName)
	}
	if cfg.shutdownTimeout != 20*time.Second {
		t.Errorf("shutdownTimeout = %v, want 20s", cfg.shutdownTimeout)
	}
}

func TestConfigFromEnvDefaults(t *testing.T) {
	// t.Setenv with empty unsets after the test, but we want to test from
	// a clean slate. Use UnsetEnv via Setenv to empty (envOr falls back).
	for _, k := range []string{"ADDR", "EXAMPLE_AUTH_TOKEN", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_SERVICE_NAME", "SHUTDOWN_TIMEOUT"} {
		t.Setenv(k, "")
	}
	cfg := configFromEnv()
	if cfg.addr != ":8080" {
		t.Errorf("default addr = %q, want :8080", cfg.addr)
	}
	if cfg.serviceName != "connect-dual-protocol-example" {
		t.Errorf("default serviceName = %q, want connect-dual-protocol-example", cfg.serviceName)
	}
	if cfg.shutdownTimeout != 10*time.Second {
		t.Errorf("default shutdownTimeout = %v, want 10s", cfg.shutdownTimeout)
	}
}
