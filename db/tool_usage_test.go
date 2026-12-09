package db

import "testing"

func TestToolUsageLedger(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) - skipping", err)
	}
	defer d.Close()

	const (
		toolA = "zz_test_tool_usage_a"
		toolB = "zz_test_tool_usage_b"
	)
	cleanup := func() {
		_, _ = d.Exec(`DELETE FROM tool_usage WHERE tool_key IN ($1,$2)`, toolA, toolB)
	}
	cleanup()
	defer cleanup()

	rows := []*ToolUsage{
		{ToolKey: toolA, AgentKey: "worker", TaskID: 991, ExplorationID: 5, IntentID: 7},
		{ToolKey: toolA, AgentKey: "planner", TaskID: 992, ExplorationID: 6},
		{ToolKey: toolA, AgentKey: "chatbot", SessionID: "conv-1"},
		{ToolKey: toolB, AgentKey: "worker", TaskID: 991},
	}
	for _, row := range rows {
		if err := d.InsertToolUsage(row); err != nil {
			t.Fatalf("insert %s: %v", row.ToolKey, err)
		}
	}

	counts, err := d.ToolUsageCounts()
	if err != nil {
		t.Fatal(err)
	}
	if got := counts[toolA]; got != 3 {
		t.Errorf("%s calls: want 3, got %d", toolA, got)
	}
	if got := counts[toolB]; got != 1 {
		t.Errorf("%s calls: want 1, got %d", toolB, got)
	}
}

// Ported from sharenjun/ARTEX-main@cf084b8 db/tool_usage.go（B1）：插入回填 id，
// 调用结束后回填 outcome，汇总按 工具/角色/结果 维度给出。
func TestToolUsageLedgerRecordsOutcome(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) - skipping", err)
	}
	defer d.Close()

	const tool = "zz_test_tool_usage_outcome"
	cleanup := func() { _, _ = d.Exec(`DELETE FROM tool_usage WHERE tool_key=$1`, tool) }
	cleanup()
	defer cleanup()

	row := &ToolUsage{ToolKey: tool, AgentKey: "worker", TaskID: 991}
	if err := d.InsertToolUsage(row); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if row.ID <= 0 {
		t.Fatalf("插入账本行必须回填 id，得到 %d", row.ID)
	}
	if err := d.FinishToolUsage(row.ID, "error"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	rows, err := d.ToolUsageByAgent(991)
	if err != nil {
		t.Fatal(err)
	}
	var found *ToolUsageSummary
	for i := range rows {
		if rows[i].Tool == tool {
			found = &rows[i]
		}
	}
	if found == nil {
		t.Fatalf("汇总缺少账本行: %+v", rows)
	}
	if found.Outcome != "error" || found.Calls != 1 || found.Agent != "worker" {
		t.Fatalf("汇总不符: %+v", *found)
	}
}
