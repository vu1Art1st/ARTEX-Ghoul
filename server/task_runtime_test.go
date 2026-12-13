// Ported from RuoJi6/ARTEX@c556195 server/engine_no_result_test.go (subset).
package server

import (
	"testing"
	"time"
)

func TestNoResultRemaining(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state taskLifecycleState
		want  time.Duration
	}{
		{"running", taskLifecycleState{Status: "running", ActiveRunSeconds: 20, RunSegmentStartedAt: 100}, 10 * time.Second},
		{"paused", taskLifecycleState{Status: "running", ActiveRunSeconds: 20, RunSegmentStartedAt: 100, Paused: true}, 40 * time.Second},
		{"queued", taskLifecycleState{Status: "running", ActiveRunSeconds: 20, RunSegmentStartedAt: 100, Queued: true}, 40 * time.Second},
		{"revived", taskLifecycleState{Status: "running", ActiveRunSeconds: 200, NoResultBaseSeconds: 200, RunSegmentStartedAt: 100}, 30 * time.Second},
		{"due", taskLifecycleState{Status: "running", ActiveRunSeconds: 60}, 0},
		{"overdue", taskLifecycleState{Status: "running", ActiveRunSeconds: 1000}, 0},
		{"no segment", taskLifecycleState{Status: "running"}, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := noResultRemaining(60, tc.state, 130); got != tc.want {
				t.Fatalf("remaining=%s, want %s", got, tc.want)
			}
		})
	}
}

func TestFinalizeTaskRunSeconds(t *testing.T) {
	if active, started := finalizeTaskRunSeconds(10, 100, 130); active != 40 || started != 0 {
		t.Fatalf("finalize = %d/%d, want 40/0", active, started)
	}
	if active, started := finalizeTaskRunSeconds(10, 0, 130); active != 10 || started != 0 {
		t.Fatalf("no segment = %d/%d, want 10/0", active, started)
	}
}
