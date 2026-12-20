// Ported from IcebergN2026/artex-ld@f89a374 db/review_flow_test.go（B1 审核闸门）
// 适配说明：本仓库测试基建为 db 包 testDSN(t)；本文件聚焦审核闸门状态机与 CAS。
package db

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestReviewProposedFlow(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	expID, err := d.CreateExploration("test", "审核闸门")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, expID)
	es := d.Exploration(expID)

	// 1) proposed 状态可落库（ck_node_state 含 proposed），且只被审核域查询看到。
	id, err := es.AddProposedIntent(map[string]any{
		"summary":           "送审意图",
		"executor":          "review",
		"pending_executor":  "custom-exec",
		"target_executor":   "",
	}, 7, nil, "planner")
	if err != nil {
		t.Fatalf("AddProposedIntent: %v", err)
	}
	if ok, err := es.HasProposedIntent(); err != nil || !ok {
		t.Fatalf("HasProposedIntent = %v, %v; want true", ok, err)
	}
	ns, err := es.ProposedIntents(10)
	if err != nil || len(ns) != 1 || ns[0].ID != id {
		t.Fatalf("ProposedIntents = %v (%v), want one node %d", ns, err, id)
	}
	fresh, err := es.FreshPendingIntents(10)
	if err != nil || len(fresh) != 1 {
		t.Fatalf("FreshPendingIntents = %v (%v), want one", fresh, err)
	}
	if _, err := es.AddIntent(map[string]any{"summary": "直投"}, 5, nil, "planner"); err != nil {
		t.Fatalf("AddIntent: %v", err)
	}
	// 直投 open 意图不得进入待审查询。
	ns, _ = es.ProposedIntents(10)
	if len(ns) != 1 {
		t.Fatalf("open intent leaked into proposed query: %v", ns)
	}

	// 2) 版本 CAS：错误版本必须报错且不改状态。
	if _, err := es.ApproveIntentAt(id, 99); !errors.Is(err, ErrStaleVersion) {
		t.Fatalf("ApproveIntentAt stale version err = %v, want ErrStaleVersion", err)
	}

	// 3) 预审 pass 只写标注、保持 pending、不推版本。
	if ok, err := es.SetPrescreenPassNote(id, "建议放行", 0); err != nil || !ok {
		t.Fatalf("SetPrescreenPassNote = %v, %v", ok, err)
	}
	n, err := es.GetNode(id)
	if err != nil || n == nil || n.State != "proposed" || n.ContentVersion != 0 {
		t.Fatalf("after prescreen note: node=%+v err=%v", n, err)
	}

	// 4) 驳回：保持 proposed + review_status=rejected，revision_count 递增，版本 +1。
	if _, newVer, ok, err := es.RequestRevisionAt(id, "请补充依据", 0); err != nil || !ok || newVer != 1 {
		t.Fatalf("RequestRevisionAt = newVer %d ok %v err %v", newVer, ok, err)
	}
	rej, err := es.RejectedIntents(10)
	if err != nil || len(rej) != 1 || rej[0].ID != id {
		t.Fatalf("RejectedIntents = %v (%v), want %d", rej, err, id)
	}
	if ok, _ := es.HasRejectedIntent(); !ok {
		t.Fatalf("HasRejectedIntent = false, want true")
	}
	if ok, _ := es.HasProposedIntent(); ok {
		t.Fatalf("rejected intent still counted as pending")
	}

	// 5) 驳回稿必须改动才能重送；改动后自动回 pending 并推版本。
	if _, err := es.UpdateIntent(id, 1, IntentPatch{}, "planner"); !errors.Is(err, ErrNoChange) {
		t.Fatalf("UpdateIntent no-change err = %v, want ErrNoChange", err)
	}
	ns2 := "补充后的意图"
	upd, err := es.UpdateIntent(id, 1, IntentPatch{Summary: &ns2}, "planner")
	if err != nil {
		t.Fatalf("UpdateIntent: %v", err)
	}
	if !upd.ReviewReset || upd.ContentVersion != 2 {
		t.Fatalf("UpdateIntent = %+v, want review_reset true / version 2", upd)
	}
	if _, err := es.SetPrescreenVerdict(id, "建议修订", 2); err != nil {
		t.Fatalf("SetPrescreenVerdict: %v", err)
	}

	// 6) 批准：proposed→open，pending_executor 转正为 executor，占位键清除。
	if ok, err := es.ApproveIntentAt(id, 2); err != nil || !ok {
		t.Fatalf("ApproveIntentAt = %v, %v", ok, err)
	}
	n, err = es.GetNode(id)
	if err != nil || n == nil || n.State != "open" {
		t.Fatalf("after approve node = %+v err=%v", n, err)
	}
	var p map[string]any
	if err := json.Unmarshal(n.Payload, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if p["executor"] != "custom-exec" {
		t.Fatalf("executor = %v, want custom-exec (pending_executor promoted)", p["executor"])
	}
	if _, ok := p["review_status"]; ok {
		t.Fatalf("review_status should be cleared after approve: %v", p["review_status"])
	}

	// 7) 取消（软删）：proposed 可取消并写 delete_reason。
	id2, err := es.AddProposedIntent(map[string]any{"summary": "待取消", "executor": "review"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := es.SoftDeleteIntentAt(id2, "撤回误送审", 0)
	if err != nil || sum != "待取消" {
		t.Fatalf("SoftDeleteIntentAt = %q, %v", sum, err)
	}
	n2, _ := es.GetNode(id2)
	if n2 == nil || n2.State != "deleted" || n2.DeleteReason != "撤回误送审" {
		t.Fatalf("after soft delete: %+v", n2)
	}
}

func TestTasksWithProposed(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	// 审核开启的任务
	taskOn, err := d.CreateTaskWithOptions("审核任务", "goal", TaskCreateOptions{ReviewEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM tasks WHERE id=$1`, taskOn.ID)
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, taskOn.ExplorationID)
	es := d.Exploration(taskOn.ExplorationID)
	if _, err := es.AddProposedIntent(map[string]any{"summary": "x", "executor": "review"}, 5, nil, "planner"); err != nil {
		t.Fatal(err)
	}

	// 审核关闭的任务
	taskOff, err := d.CreateTaskWithOptions("不审核任务", "goal", TaskCreateOptions{ReviewEnabled: false})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM tasks WHERE id=$1`, taskOff.ID)
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, taskOff.ExplorationID)
	esOff := d.Exploration(taskOff.ExplorationID)
	if _, err := esOff.AddProposedIntent(map[string]any{"summary": "y", "executor": "review"}, 5, nil, "planner"); err != nil {
		t.Fatal(err)
	}

	got, err := d.TasksWithProposed()
	if err != nil {
		t.Fatal(err)
	}
	if got[taskOn.ID] != 1 {
		t.Fatalf("TasksWithProposed[%d] = %d, want 1", taskOn.ID, got[taskOn.ID])
	}
	if _, ok := got[taskOff.ID]; ok {
		t.Fatalf("review-disabled task %d must not be swept", taskOff.ID)
	}
}
