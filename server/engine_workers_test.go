// Ported from RuoJi6/ARTEX@c556195 server/engine_workers_test.go
// 本仓库只保留调度计数与取消语义的用例（源侧另测 LLM 重试与流式中间态），
// 差异见 docs/plans/ruoji6-artex-absorption.md 的 B2 偏差记录。
package server

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

// Ported from RuoJi6/ARTEX@c556195 server/engine_workers.go (worker_count policy).
func TestResolveWorkerCount(t *testing.T) {
	cases := []struct {
		name     string
		override int
		global   int
		want     int
	}{
		{"override wins", 4, 3, 4},
		{"follow global", 0, 6, 6},
		{"zero global falls back to default", 0, 0, defaultWorkers},
		{"negative override follows global", -2, 5, 5},
		{"override clamped to max", db.MaxTaskWorkerCount + 10, 3, db.MaxTaskWorkerCount},
		{"global clamped to max", 0, db.MaxTaskWorkerCount + 1, db.MaxTaskWorkerCount},
	}
	for _, tc := range cases {
		if got := resolveWorkerCount(tc.override, tc.global); got != tc.want {
			t.Errorf("%s: resolveWorkerCount(%d,%d) = %d, want %d", tc.name, tc.override, tc.global, got, tc.want)
		}
	}
}
