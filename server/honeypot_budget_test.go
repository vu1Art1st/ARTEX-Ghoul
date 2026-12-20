// B12 测试：消耗型蜜罐阈值策略（默认关闭，可配）。
package server

import "testing"

func TestHoneypotBudgetAction(t *testing.T) {
	cfg := HoneypotBudgetConfig{Enabled: false, VulnRounds: 3, AssetRounds: 9}
	if got := HoneypotBudgetAction(cfg, 5, 20); got != "" {
		t.Fatalf("disabled should return empty, got %q", got)
	}
	cfg.Enabled = true
	if got := HoneypotBudgetAction(cfg, 2, 8); got != "" {
		t.Fatalf("under thresholds = %q", got)
	}
	if got := HoneypotBudgetAction(cfg, 3, 2); got != "pause" {
		t.Fatalf("vuln threshold = %q, want pause", got)
	}
	if got := HoneypotBudgetAction(cfg, 1, 9); got != "stop" {
		t.Fatalf("asset threshold = %q, want stop", got)
	}
}
