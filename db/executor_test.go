// Ported from IcebergN2026/artex-ld@f89a374 db/custom_executor_dispatch_test.go（B3，节选）
// 适配：本仓库测试基建为 db 包 testDSN(t)；聚焦 executor_key 与执行器领取路由。
package db

import "testing"

func TestExecutorKeyAndDispatch(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	const key = "b3_exec_test"
	defer d.DeleteAgent(key)
	if _, err := d.CreateAgent(key, "B3 执行器", "test"); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	// 设置 executor_key + planner_controlled。
	if err := d.SetAgentExecutorKey(key, "b3_exec_key"); err != nil {
		t.Fatalf("SetAgentExecutorKey: %v", err)
	}
	if err := d.SetAgentPlannerControlled(key, false); err != nil {
		t.Fatalf("SetAgentPlannerControlled: %v", err)
	}
	a, err := d.GetAgentByExecutorKey("b3_exec_key")
	if err != nil || a == nil || a.Key != key || a.PlannerControlled {
		t.Fatalf("GetAgentByExecutorKey = %+v, %v", a, err)
	}
	if err := d.CheckExecutorKey("b3_exec_key"); err != nil {
		t.Fatalf("CheckExecutorKey: %v", err)
	}
	if err := d.CheckExecutorKey("nope_not_registered"); err == nil {
		t.Fatal("CheckExecutorKey(unregistered) = nil, want error")
	}
	// 内置 agent 禁止声明。
	if err := d.SetAgentExecutorKey("worker", "x"); err == nil {
		t.Fatal("SetAgentExecutorKey(worker) = nil, want error")
	}

	expID, err := d.CreateExploration("test", "执行器路由")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, expID)
	es := d.Exploration(expID)

	// custom proposed 意图：进入 DispatchFrontier，但不进入默认 Frontier。
	id, err := es.AddNode(KindIntent, map[string]any{"summary": "custom 方向", "executor": "b3_exec_key"}, 9, "proposed", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := es.DispatchFrontier(20)
	if err != nil || len(fr) != 1 || fr[0].ID != id {
		t.Fatalf("DispatchFrontier = %v (%v), want [%d]", fr, err, id)
	}
	if def, err := es.Frontier(20); err != nil || len(def) != 0 {
		t.Fatalf("Frontier = %v (%v), want empty (proposed custom must not leak to default workers)", def, err)
	}
	assigned, err := es.AssignedIntents(20)
	if err != nil || len(assigned) != 1 {
		t.Fatalf("AssignedIntents = %v (%v), want 1", assigned, err)
	}
	if ok, err := es.HasCustomExecutorIntentActive("b3_exec_key"); err != nil || !ok {
		t.Fatalf("HasCustomExecutorIntentActive = %v, %v; want true", ok, err)
	}
	if ok, err := es.HasPendingUncontrolledCustomIntent(); err != nil || !ok {
		t.Fatalf("HasPendingUncontrolledCustomIntent = %v, %v; want true (planner_controlled=false)", ok, err)
	}
	if ok, err := es.HasExecutorDispatchWork(); err != nil || !ok {
		t.Fatalf("HasExecutorDispatchWork = %v, %v; want true", ok, err)
	}

	// 原子领取：proposed → running，owner=exec:<key>；重复领取失败。
	ok, err := es.ClaimExecutorIntent(id, "proposed", "b3_exec_key", "exec:b3_exec_key")
	if err != nil || !ok {
		t.Fatalf("ClaimExecutorIntent = %v, %v", ok, err)
	}
	if ok, _ := es.ClaimExecutorIntent(id, "proposed", "b3_exec_key", "exec:b3_exec_key"); ok {
		t.Fatal("second ClaimExecutorIntent succeeded, want false")
	}
	n, err := es.GetNode(id)
	if err != nil || n == nil || n.State != "running" || n.Owner != "exec:b3_exec_key" {
		t.Fatalf("after claim node = %+v, %v", n, err)
	}
	// running 仍计入 active；done 后才结束。
	if ok, err := es.HasCustomExecutorIntentActive("b3_exec_key"); err != nil || !ok {
		t.Fatalf("after claim HasCustomExecutorIntentActive = %v, %v; want true", ok, err)
	}
	if err := es.SetIntentState(id, "done"); err != nil {
		t.Fatal(err)
	}
	if ok, err := es.HasCustomExecutorIntentActive("b3_exec_key"); err != nil || ok {
		t.Fatalf("after done HasCustomExecutorIntentActive = %v, %v; want false", ok, err)
	}
}
