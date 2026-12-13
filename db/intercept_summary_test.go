// Ported from RuoJi6/ARTEX@c556195（P18 审批轻量汇总）的层内验证。
package db

import (
	"strconv"
	"testing"
)

func TestInterceptPendingSummary(t *testing.T) {
	d, task, _ := caseTestDB(t)
	taskID := strconv.FormatInt(task.ID, 10)
	before, err := d.CountPendingIntercepts()
	if err != nil {
		t.Fatal(err)
	}
	id1, err := d.CreateInterceptPending(0, 0, taskID, "worker-a", "bash", []byte(`{"cmd":"ls"}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	id2, err := d.CreateInterceptPending(0, 0, taskID, "worker-b", "bash", []byte(`{"cmd":"id"}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.DecideInterceptPending(id1, "denied")
		_ = d.DecideInterceptPending(id2, "denied")
	})

	after, err := d.CountPendingIntercepts()
	if err != nil {
		t.Fatal(err)
	}
	if after != before+2 {
		t.Fatalf("global pending count = %d, want %d", after, before+2)
	}
	summary, err := d.TaskPendingInterceptSummary(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Count != 2 || len(summary.AgentNames) != 2 {
		t.Fatalf("task summary = %+v, want count 2 + 2 agents", summary)
	}
	// 决定后计数下降，汇总与真实 pending 行保持一致。
	if err := d.DecideInterceptPending(id1, "allowed"); err != nil {
		t.Fatal(err)
	}
	summary, err = d.TaskPendingInterceptSummary(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Count != 1 {
		t.Fatalf("after decide count = %d, want 1", summary.Count)
	}
}
