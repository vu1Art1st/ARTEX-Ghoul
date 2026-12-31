package server

import (
	"errors"
	"testing"
	"time"
)

func TestPlannerErrorRetryBackoff(t *testing.T) {
	t.Parallel()
	want := []time.Duration{
		time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}
	for attempt, expected := range want {
		if got := plannerErrorRetryBackoff(attempt); got != expected {
			t.Fatalf("attempt=%d backoff=%v want %v", attempt, got, expected)
		}
	}
	if got := plannerErrorRetryBackoff(-3); got != time.Second {
		t.Fatalf("negative attempt backoff=%v want 1s", got)
	}
}

func TestPlannerErrorRetryable(t *testing.T) {
	t.Parallel()
	retryable := []string{
		`openai: status 503: {"error":{"code":"no_healthy_account","message":"all accounts are temporarily unavailable"}}`,
		`openai: status 400: {"error":{"code":"model_unavailable","message":"model is unavailable on every account (per-model cooldown)"}}`,
		`openai: status 503: internal server error`,
		`dial tcp: connection reset by peer`,
	}
	for _, message := range retryable {
		if !plannerErrorRetryable(errors.New(message)) {
			t.Errorf("expected planner retry for %q", message)
		}
	}
	notRetryable := []string{
		`openai: status 402: insufficient_quota`,
		`openai: status 400: invalid request parameter`,
		`openai: status 400: context length exceeded`,
		`openai: status 401: invalid api key`,
	}
	for _, message := range notRetryable {
		if plannerErrorRetryable(errors.New(message)) {
			t.Errorf("unexpected planner retry for %q", message)
		}
	}
	if plannerErrorRetryable(nil) {
		t.Fatal("nil error must not be retryable")
	}
}
