// 本仓库自带（非源文件）：验证 GHOUL_PLANNER_HANDOFF=legacy 的回退读写是移植前的
// 语义（旧列 version/todos 的版本 CAS），与 v2 行互不干扰。
//
// 已知取舍（写进 plan 的 B5 风险）：v2 提交只写 v2 列，不维护旧列，因此从 v2 回退到
// legacy 后，最近一次 v2 交接的待办不可见（旧列为空）；待办是可由图重新推导的草稿。
package db

import (
	"testing"
)

func TestPlannerHandoffLegacyFallbackRoundTripsOldColumns(t *testing.T) {
	d, err := Open(testDSN(t)) // 移植适配：本仓库统一用 GHOUL_TEST_PG_DSN（未设置即跳过）
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	task, err := d.CreateTask("legacy fallback", "keep the pre-port handoff readable", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	if legacy, err := d.LoadPlannerHandoffLegacy(ctx, task.ID); err != nil || legacy != nil {
		t.Fatalf("empty legacy load: %+v %v", legacy, err)
	}
	// 首次写入（expected<=0）创建版本 1，重复首次写入报冲突。
	version, err := d.SavePlannerHandoffLegacy(ctx, task.ID, 0, []PlannerHandoffTodo{{Content: "first", Status: "pending"}})
	if err != nil || version != 1 {
		t.Fatalf("first legacy save: %d %v", version, err)
	}
	if _, err = d.SavePlannerHandoffLegacy(ctx, task.ID, 0, []PlannerHandoffTodo{{Content: "again", Status: "pending"}}); err != ErrPlannerHandoffConflict {
		t.Fatalf("expected conflict on duplicate first write, got %v", err)
	}
	// 版本 CAS：错误版本冲突，正确版本递增。
	if _, err = d.SavePlannerHandoffLegacy(ctx, task.ID, version+1, nil); err != ErrPlannerHandoffConflict {
		t.Fatalf("expected conflict, got %v", err)
	}
	next, err := d.SavePlannerHandoffLegacy(ctx, task.ID, version, []PlannerHandoffTodo{{ID: "legacy-1", Content: "second", Status: "in_progress"}})
	if err != nil || next != version+1 {
		t.Fatalf("legacy save: %d %v", next, err)
	}
	legacy, err := d.LoadPlannerHandoffLegacy(ctx, task.ID)
	if err != nil || legacy == nil || legacy.Version != next || len(legacy.Content.Todos) != 1 || legacy.Content.Todos[0].Content != "second" {
		t.Fatalf("legacy round trip: %+v %v", legacy, err)
	}
	if legacy.Content.FormatVersion != PlannerHandoffFormatVersion {
		t.Fatalf("legacy content format: %+v", legacy.Content)
	}
}
