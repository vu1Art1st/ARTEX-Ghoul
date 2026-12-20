// Ported from IcebergN2026/artex-ld@f89a374 server/activity_history_all_test.go（B8，节选）
// 适配：本仓库为该用例写纯函数测试（不依赖 DB）。
package server

import "testing"

func TestParseActivitySessionAll(t *testing.T) {
	f, ok := parseActivitySession("all")
	if !ok {
		t.Fatal(`parseActivitySession("all") not ok`)
	}
	if f.Worker != "" || f.NodeID != nil || f.Main || f.MainSeg != nil {
		t.Fatalf("all filter must be zero filter, got %+v", f)
	}
	// 既有会话键行为不变。
	if f, ok := parseActivitySession("plan"); !ok || f.Worker != "planner" {
		t.Fatalf("plan = %+v ok=%v", f, ok)
	}
	if _, ok := parseActivitySession("bogus"); ok {
		t.Fatal("bogus session should be rejected")
	}
}
