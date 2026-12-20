// B12 测试：反蜜罐资产排除 + 系统事实 + 三处调度硬约束（Frontier/DispatchFrontier/Claim）。
package db

import (
	"encoding/json"
	"testing"
)

func TestHoneypotExclusionDispatchConstraints(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	as := d.Assets()
	task, err := d.CreateTaskWithOptions("B12 反蜜罐排除测试", "goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)
	const ip1, ip2 = "10.198.7.1", "10.198.7.2"
	defer d.Exec(`DELETE FROM assets WHERE ip IN ($1,$2)`, ip1, ip2)
	a1, err := as.UpsertIP(UpsertIPReq{IP: ip1, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := as.UpsertIP(UpsertIPReq{IP: ip2, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	store := d.Exploration(task.ExplorationID)
	// 两个意图分别绑定 a1 / a2（anchors）。
	i1, err := store.AddIntent(map[string]any{"summary": "方向一", "asset_ids": []int64{a1}}, 10, []int64{a1}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	i2, err := store.AddIntent(map[string]any{"summary": "方向二", "asset_ids": []int64{a2}}, 9, []int64{a2}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	// 排除前两个意图都可派发/领取。
	if f, err := store.Frontier(10); err != nil || len(f) != 2 {
		t.Fatalf("Frontier before exclusion = %d, %v", len(f), err)
	}
	if f, err := store.DispatchFrontier(10); err != nil || len(f) != 2 {
		t.Fatalf("DispatchFrontier before exclusion = %d, %v", len(f), err)
	}
	// 写入资产排除 + 系统事实（同事务）。
	if err := d.ExcludeTaskAsset(task.ID, a1, i1, "canary_exfiltration", "evt-1", "system/guard"); err != nil {
		t.Fatalf("ExcludeTaskAsset: %v", err)
	}
	if ok, err := d.IsTaskAssetExcluded(task.ID, a1); err != nil || !ok {
		t.Fatalf("IsTaskAssetExcluded = %v, %v", ok, err)
	}
	ex, err := store.ExcludedAssetIDs()
	if err != nil || !ex[a1] || ex[a2] {
		t.Fatalf("ExcludedAssetIDs = %v, %v", ex, err)
	}
	// 系统事实已写入（classification/reason/asset_excluded/retryable）。
	nodes, err := store.ListByKind(KindFact, 20)
	if err != nil {
		t.Fatal(err)
	}
	foundFact := false
	for _, n := range nodes {
		var p map[string]any
		if err := json.Unmarshal(n.Payload, &p); err != nil {
			continue
		}
		if p["classification"] == HoneypotFactClassification && p["reason"] == HoneypotFactReason {
			if p["asset_excluded"] == true && p["retryable"] == false {
				foundFact = true
			}
		}
	}
	if !foundFact {
		t.Fatalf("system honey-pot fact not found in %d facts", len(nodes))
	}
	// 另建一个 proposed+executor 的意图（绑定被排除资产），验证 claimNext 原子复核。
	i3, err := store.AddNode("intent", map[string]any{"summary": "自定义执行器方向", "executor": "explorer", "asset_ids": []int64{a1}}, 8, "proposed", "planner", []int64{a1})
	if err != nil {
		t.Fatal(err)
	}
	// 硬约束 1：Frontier/DispatchFrontier 过滤掉绑定被排除资产的意图，保留其他意图。
	f, err := store.Frontier(10)
	if err != nil || len(f) != 1 || f[0].ID != i2 {
		t.Fatalf("Frontier after exclusion = %+v, err=%v", f, err)
	}
	df, err := store.DispatchFrontier(10)
	if err != nil || len(df) != 1 || df[0].ID != i2 {
		t.Fatalf("DispatchFrontier after exclusion = %+v, err=%v (i3 should be filtered too)", df, err)
	}
	// 硬约束 2：领取时原子复核仍然拒绝被排除意图（即使绕过 Frontier 直接按 id 领取）。
	if ok, err := store.ClaimIntent(i1, "worker-1"); err != nil || ok {
		t.Fatalf("ClaimIntent excluded = %v, %v (want false)", ok, err)
	}
	if ok, err := store.ClaimExecutorIntent(i3, "proposed", "explorer", "worker-1"); err != nil || ok {
		t.Fatalf("ClaimExecutorIntent excluded = %v, %v (want false)", ok, err)
	}
	if ok, err := store.ClaimIntent(i2, "worker-1"); err != nil || !ok {
		t.Fatalf("ClaimIntent allowed = %v, %v (want true)", ok, err)
	}
	// 撤销排除后原意图重新可派发（不删除事实/资产）。
	if err := d.RevokeTaskAssetExclusion(task.ID, a1, "admin"); err != nil {
		t.Fatal(err)
	}
	// i2 已领取（running），只有 i1 回到 frontier 候选。
	f, err = store.Frontier(10)
	if err != nil || len(f) != 1 || f[0].ID != i1 {
		t.Fatalf("Frontier after revoke = %+v, err=%v", f, err)
	}
}
