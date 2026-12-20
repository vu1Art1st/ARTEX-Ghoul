// Ported from IcebergN2026/artex-ld@f89a374 db/task_topology_editor_test.go（B5，节选）
// 适配：本仓库测试基建为 db 包 testDSN(t)；聚焦关系写入/图查询/事实建边。
package db

import (
	"fmt"
	"testing"
)

func TestTaskTopologyRelationAndGraph(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	// 内网渗透分类（拓扑类目门控）。
	insertedCat, err := d.SeedTaskCategoryPresetIfEmpty("内网渗透", false, 0, 0, false, "")
	if err != nil {
		t.Skipf("category seed failed (%v) — skipping", err)
	}
	if insertedCat {
		defer d.Exec(`DELETE FROM task_categories WHERE nkey=$1`, "内网渗透")
	}
	cat, err := d.GetTaskCategoryByNKey("内网渗透")
	if err != nil || cat == nil {
		t.Skipf("internal category missing (%v) — skipping", err)
	}
	task, err := d.CreateTaskWithOptions("拓扑测试", "goal", TaskCreateOptions{CategoryID: &cat.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)

	// 证据支撑的关系写入：自动建两端节点，返回最新图。证据必须指向本任务真实 fact/finding。
	es := d.Exploration(task.ExplorationID)
	factID, err := es.AddNode(KindFact, map[string]any{"summary": "证据事实"}, 0, "confirmed", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	g, err := d.RecordTaskTopologyRelation(task.ID, TopologyRelationInput{
		SrcIP: "10.0.0.5", DstIP: "10.0.0.6", Label: "nmap 扫到 445", Kind: "solid",
		EvidenceRef: fmt.Sprintf("fact:%d", factID),
	}, "test")
	if err != nil {
		t.Fatalf("RecordTaskTopologyRelation: %v", err)
	}
	if len(g.Nodes) != 2 || len(g.Edges) != 1 {
		t.Fatalf("graph nodes=%d edges=%d, want 2/1", len(g.Nodes), len(g.Edges))
	}
	if g.Edges[0].Kind != "solid" || g.Edges[0].SrcIP != "10.0.0.5" || g.Edges[0].DstIP != "10.0.0.6" {
		t.Fatalf("edge = %+v", g.Edges[0])
	}
	// TaskTopologyEditor 读回一致。
	g2, err := d.TaskTopologyEditor(task.ID)
	if err != nil || g2 == nil || len(g2.Nodes) != 2 || len(g2.Edges) != 1 {
		t.Fatalf("TaskTopologyEditor = %+v, %v", g2, err)
	}
	// 非内网地址被拒。
	if _, err := d.RecordTaskTopologyRelation(task.ID, TopologyRelationInput{
		SrcIP: "10.0.0.5", DstIP: "203.0.113.9", Label: "x", Kind: "reachable",
	}, "test"); err == nil {
		t.Fatal("expected external IP relation to be rejected")
	}
	// 事实 payload 自动建边（BuildEdgesFromFact）
	payload := map[string]any{"topology": map[string]any{
		"discovery": "arp 扫描", "src_ip": "10.0.0.6", "dst_ips": []any{"10.0.0.7"}, "kind": "reachable",
	}}
	d.BuildEdgesFromFact(task.ID, factID, payload, "worker")
	g3, err := d.TaskTopologyEditor(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(g3.Nodes) != 3 || len(g3.Edges) != 2 {
		t.Fatalf("after fact edges: nodes=%d edges=%d, want 3/2", len(g3.Nodes), len(g3.Edges))
	}
}
