// Ported from sharenjun/ARTEX-main@cf084b8（B9 归并判断融合）的等价断言，
// 改写为本仓库的包内测试：建议池 → 裁决 → 否定记忆闭环。
package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFindingCaseSuggestionRejectionBecomesPermanentBlock(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	task, err := d.CreateTask("finding suggestion reject", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	marker := fmt.Sprintf("__finding_suggest_reject_%d__", time.Now().UnixNano())
	var ids []int64
	for i := 0; i < 2; i++ {
		id, addErr := d.AddFinding(task.ID, 0, marker, fmt.Sprintf("finding %d", i), SeverityHigh,
			"same root cause", "shared evidence", "test", nil)
		if addErr != nil {
			t.Fatalf("AddFinding[%d]: %v", i, addErr)
		}
		ids = append(ids, id)
		defer d.DeleteFinding(id)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_case_suggestions WHERE task_id=$1`, task.ID) })
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM finding_case_blocks WHERE left_id=$1 AND right_id=$2`, ids[0], ids[1])
	})

	ctx := context.Background()
	suggestionID, err := d.SuggestFindingCase(ctx, task.ID, ids[1], ids[0], "同一缺陷", "同一入口与同一根因")
	if err != nil {
		t.Fatalf("SuggestFindingCase: %v", err)
	}
	pending, err := d.FindingCaseSuggestions(task.ID)
	if err != nil || len(pending) != 1 || pending[0].State != "pending" {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	if pending[0].LeftID != ids[0] || pending[0].RightID != ids[1] {
		t.Fatalf("建议必须按 id 升序落库: %+v", pending[0])
	}

	caseID, err := d.ResolveFindingCaseSuggestion(ctx, suggestionID, false)
	if err != nil || caseID != 0 {
		t.Fatalf("reject caseID=%d err=%v", caseID, err)
	}
	var blocked int
	if err := d.QueryRow(`SELECT count(*) FROM finding_case_blocks WHERE left_id=$1 AND right_id=$2`, ids[0], ids[1]).Scan(&blocked); err != nil || blocked != 1 {
		t.Fatalf("否决必须写入否定记忆: blocked=%d err=%v", blocked, err)
	}
	left, err := d.FindingCaseSuggestions(task.ID)
	if err != nil || len(left) != 0 {
		t.Fatalf("已裁决建议不应再出现在待审核列表: %+v err=%v", left, err)
	}
	if _, err := d.SuggestFindingCase(ctx, task.ID, ids[0], ids[1], "再次建议", "重复"); err == nil ||
		!strings.Contains(err.Error(), "人工已否决") {
		t.Fatalf("被否决的组合必须拒绝再次建议, err=%v", err)
	}
}

func TestFindingCaseSuggestionAcceptMergesLikeManual(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	task, err := d.CreateTask("finding suggestion accept", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	marker := fmt.Sprintf("__finding_suggest_accept_%d__", time.Now().UnixNano())
	var ids []int64
	for i := 0; i < 2; i++ {
		id, addErr := d.AddFinding(task.ID, 0, marker, fmt.Sprintf("finding %d", i), SeverityHigh,
			"same root cause", "shared evidence", "test", nil)
		if addErr != nil {
			t.Fatalf("AddFinding[%d]: %v", i, addErr)
		}
		ids = append(ids, id)
		defer d.DeleteFinding(id)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_case_suggestions WHERE task_id=$1`, task.ID) })

	ctx := context.Background()
	suggestionID, err := d.SuggestFindingCase(ctx, task.ID, ids[0], ids[1], "同一缺陷", "同一入口与同一根因")
	if err != nil {
		t.Fatal(err)
	}
	caseID, err := d.ResolveFindingCaseSuggestion(ctx, suggestionID, true)
	if err != nil || caseID <= 0 {
		t.Fatalf("accept caseID=%d err=%v", caseID, err)
	}
	defer d.DeleteFindingCase(ctx, caseID)
	item, err := d.GetFindingCase(ctx, caseID)
	if err != nil || item == nil || item.Count != 2 {
		t.Fatalf("接受建议后应形成 2 条成员的漏洞组: %+v err=%v", item, err)
	}
}

func TestDistinctFindingStatsCountsCasesAsOneDefect(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	task, err := d.CreateTask("distinct finding stats", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	marker := fmt.Sprintf("__distinct_stats_%d__", time.Now().UnixNano())
	var ids []int64
	for i := 0; i < 3; i++ {
		id, addErr := d.AddFinding(task.ID, 0, marker, fmt.Sprintf("finding %d", i), SeverityHigh,
			"summary", "evidence", "test", nil)
		if addErr != nil {
			t.Fatalf("AddFinding[%d]: %v", i, addErr)
		}
		ids = append(ids, id)
		defer d.DeleteFinding(id)
	}
	ctx := context.Background()
	caseID, err := d.MergeFindingCase(ctx, task.ID, ids[:2], "同一缺陷", "同根因", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteFindingCase(ctx, caseID)

	stats, err := d.DistinctFindingStats(fmt.Sprintf("%d", task.ID))
	if err != nil {
		t.Fatal(err)
	}
	// 3 条上报 → 归并后 2 个实际缺陷（一组 + 一条独立）。
	// 归并组尚未做等级评估（severity 为空）时按「待评估」计，而不是直接取成员最高等级——
	// 这正是源侧 DistinctFindingStats 的语义，避免把未评估的组混进等级分布。
	if stats.Reports != 3 || stats.Total != 2 || stats.High != 1 || stats.Unassessed != 1 {
		t.Fatalf("distinct stats=%+v", stats)
	}
}
