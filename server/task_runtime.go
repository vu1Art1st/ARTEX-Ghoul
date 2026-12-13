// Ported from RuoJi6/ARTEX@c556195 server/task_runtime.go
// Helpers for the accumulated actual-runtime clock used by the one-shot
// no-result checkpoint (pauses, queue time and closed schedule windows excluded).
package server

import "time"

// taskRunSeconds returns accumulated runtime plus the still-open segment, but
// only while the task is actually executing (running, not paused, not queued).
func taskRunSeconds(active, segmentStarted, now int64, status string, paused, queued bool) int64 {
	if active < 0 {
		active = 0
	}
	if status == "running" && !paused && !queued && segmentStarted > 0 && now > segmentStarted {
		return active + now - segmentStarted
	}
	return active
}

// finalizeTaskRunSeconds mirrors the database transition for deterministic unit
// tests and callers that need to reason about a segment without a live database.
func finalizeTaskRunSeconds(active, segmentStarted, now int64) (int64, int64) {
	if active < 0 {
		active = 0
	}
	if segmentStarted > 0 && now > segmentStarted {
		active += now - segmentStarted
	}
	return active, 0
}

// noResultRemaining returns how much actual runtime is left before the one-shot
// no-result checkpoint fires (<=0 means the checkpoint is due).
func noResultRemaining(seconds int, state taskLifecycleState, now int64) time.Duration {
	runtime := taskRunSeconds(state.ActiveRunSeconds, state.RunSegmentStartedAt, now, state.Status, state.Paused, state.Queued)
	elapsed := max(int64(0), runtime-state.NoResultBaseSeconds)
	remaining := max(int64(0), int64(seconds)-elapsed)
	return time.Duration(remaining) * time.Second
}
