// A3 测试：消耗型阈值引擎接线（默认关闭、连续3轮暂停、累计9轮停止、新证据重置、调度禁令与重置）。
package server

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestApplyHoneypotBudgetRuntime(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skip("未配置数据库,跳过")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer pg.Close()
	// 这个测试使用全局 settings 键；先快照并在结束时恢复，避免共享测试库的
	// 顺序依赖或中断残留让后续轮次默认就处于开启态。
	oldEnabled, hadEnabled, err := pg.GetSetting(settingHoneypotBudgetEnabled)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadEnabled {
			_ = pg.SetSetting(settingHoneypotBudgetEnabled, oldEnabled)
			return
		}
		_, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, settingHoneypotBudgetEnabled)
	})
	if _, err := pg.Exec(`DELETE FROM settings WHERE key=$1`, settingHoneypotBudgetEnabled); err != nil {
		t.Fatal(err)
	}

	as := pg.Assets()
	task, err := pg.CreateTaskWithOptions("A3 预算阈值测试", "goal", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	defer pg.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)
	defer pg.Exec(`DELETE FROM task_asset_budget WHERE task_id=$1`, task.ID)
	const ip = "10.196.7.1"
	defer pg.Exec(`DELETE FROM assets WHERE ip=$1`, ip)
	aid, err := as.UpsertIP(db.UpsertIPReq{IP: ip, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	store := pg.Exploration(task.ExplorationID)
	iid, err := store.AddIntent(map[string]any{"summary": "无进展方向", "asset_ids": []int64{aid}}, 10, []int64{aid}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	var activityKind string
	emit := func(a db.Activity) { activityKind = a.Kind }

	// 默认关闭：不写预算、不改变调度。
	applyHoneypotBudget(pg, emit, task.ID, iid)
	if f, _ := store.Frontier(10); len(f) != 1 {
		t.Fatalf("disabled budget must not block frontier, got %d", len(f))
	}
	if err := pg.SetBool(settingHoneypotBudgetEnabled, true); err != nil {
		t.Fatal(err)
	}
	// 第 1、2 轮无证据：不触发。
	applyHoneypotBudget(pg, emit, task.ID, iid)
	applyHoneypotBudget(pg, emit, task.ID, iid)
	if f, _ := store.Frontier(10); len(f) != 1 {
		t.Fatalf("pause should not trigger before 3 rounds, frontier=%d", len(f))
	}
	// 第 3 轮：pause（写系统事实+activity；Frontier 过滤该资产意图）。
	applyHoneypotBudget(pg, emit, task.ID, iid)
	if activityKind != "honeypot_budget" {
		t.Fatalf("expected honeypot_budget activity, got %q", activityKind)
	}
	if f, err := store.Frontier(10); err != nil || len(f) != 0 {
		t.Fatalf("paused asset intent must be filtered from frontier: %v err=%v", f, err)
	}
	if ex, _ := store.ExcludedAssetIDs(); !ex[aid] {
		t.Fatal("paused asset must appear in blocked asset ids")
	}
	// 有新证据的意图结束：连续轮次清零（累计保留），且不重复触发。
	factID, err := store.AddNode(db.KindFact, map[string]any{"summary": "真实新证据"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Exec(`INSERT INTO exploration_edges(exploration_id, src_id, rel, dst_id) VALUES ($1,$2,'yields',$3)`, task.ExplorationID, iid, factID); err != nil {
		t.Fatal(err)
	}
	activityKind = ""
	applyHoneypotBudget(pg, emit, task.ID, iid)
	if ok, _ := pg.IntentYieldedEvidence(iid); !ok {
		t.Fatal("yields evidence should be detected")
	}
	activityKind = ""
	// 再次无证据需要重新累计 3 轮才 pause。删除 yields 证据边模拟下一意图无产出。
	if _, err := pg.Exec(`DELETE FROM exploration_edges WHERE src_id=$1 AND rel='yields'`, iid); err != nil {
		t.Fatal(err)
	}
	applyHoneypotBudget(pg, emit, task.ID, iid) // streak 1
	applyHoneypotBudget(pg, emit, task.ID, iid) // streak 2
	if activityKind != "" {
		t.Fatalf("pause should reset after evidence; activity=%q", activityKind)
	}
	applyHoneypotBudget(pg, emit, task.ID, iid) // streak 3 → pause again
	if activityKind != "honeypot_budget" {
		t.Fatalf("expected pause after 3 fresh no-evidence rounds, got %q", activityKind)
	}
	// 继续到累计 9 轮 → stop（仅跨越时触发一次）。
	activityKind = ""
	for i := 0; i < 3; i++ {
		applyHoneypotBudget(pg, emit, task.ID, iid)
	}
	if activityKind != "honeypot_budget" {
		t.Fatalf("expected stop activity at cumulative 9, got %q", activityKind)
	}
	activityKind = ""
	applyHoneypotBudget(pg, emit, task.ID, iid)
	if activityKind != "" {
		t.Fatalf("stop/pause should not repeat after threshold, got %q", activityKind)
	}
	var stopped bool
	if err := pg.QueryRow(`SELECT stopped FROM task_asset_budget WHERE task_id=$1 AND asset_id=$2`, task.ID, aid).Scan(&stopped); err != nil || !stopped {
		t.Fatalf("stopped = %v, err=%v", stopped, err)
	}
	// 手工重置解除禁令。
	if err := pg.ResetAssetBudget(task.ID, aid); err != nil {
		t.Fatal(err)
	}
	if ex, _ := store.ExcludedAssetIDs(); ex[aid] {
		t.Fatal("reset should clear blocked asset")
	}
}
