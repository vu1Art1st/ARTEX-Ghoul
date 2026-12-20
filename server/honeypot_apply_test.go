// C1 测试：反蜜罐自动处置（资产排除 + 系统安全事实 + KillWork 调用 + 幂等）。
package server

import (
	"encoding/json"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
)

func TestApplyHoneypotExclusion(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skip("未配置数据库,跳过")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer pg.Close()
	as := pg.Assets()
	task, err := pg.CreateTaskWithOptions("C1 反蜜罐自动处置测试", "goal", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	defer pg.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)
	const ip = "10.197.7.1"
	defer pg.Exec(`DELETE FROM assets WHERE ip=$1`, ip)
	aid, err := as.UpsertIP(db.UpsertIPReq{IP: ip, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	store := pg.Exploration(task.ExplorationID)
	iid, err := store.AddIntent(map[string]any{"summary": "蜜罐诱导方向", "asset_ids": []int64{aid}}, 10, []int64{aid}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	var killed int64
	ev := intercept.HoneypotEvent{TaskID: task.ID, IntentID: iid, SeedKey: "ah.worker.exfil_wide", RuleName: "worker 反蜜罐", ToolName: "Bash", Message: "blocked", Source: "rule:judge"}
	excluded, kerr := applyHoneypotExclusion(pg, func(id int64) error { killed = id; return nil }, ev)
	if kerr != nil || excluded != 1 || killed != iid {
		t.Fatalf("apply = excluded %d, kill %d, err=%v", excluded, killed, kerr)
	}
	if ok, err := pg.IsTaskAssetExcluded(task.ID, aid); err != nil || !ok {
		t.Fatalf("asset not excluded: %v, %v", ok, err)
	}
	// 系统事实只写一次。
	countFacts := func() int {
		nodes, err := store.ListByKind(db.KindFact, 50)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, node := range nodes {
			var p map[string]any
			if json.Unmarshal(node.Payload, &p) == nil && p["classification"] == db.HoneypotFactClassification {
				n++
			}
		}
		return n
	}
	if n := countFacts(); n != 1 {
		t.Fatalf("honeypot facts = %d, want 1", n)
	}
	// 重复命中幂等：不再新增事实。
	if _, kerr := applyHoneypotExclusion(pg, func(int64) error { return nil }, ev); kerr != nil {
		t.Fatal(kerr)
	}
	if n := countFacts(); n != 1 {
		t.Fatalf("honeypot facts after repeat = %d, want 1", n)
	}
}
