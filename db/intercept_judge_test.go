// B10 测试：规则级 judge / fallback_action / seed_key / tool_names / signal 的存储与 CHECK 扩展。
package db

import "testing"

func TestInterceptRuleJudgeFields(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	const name = "B10 judge 规则"
	rule, err := d.CreateInterceptRuleExtended(name, "tool_input", "regex", `\(hostname\)`, "judge", "宽匹配交模型", 500, true, false, 60, "deny",
		"deny", "seed_b10_judge", []string{"Bash", "shell_exec"}, []string{"worker"}, []string{"worker拦截"})
	if err != nil {
		t.Fatalf("CreateInterceptRuleExtended: %v", err)
	}
	defer d.DeleteInterceptRule(rule.ID)
	if rule.Action != "judge" || rule.FallbackAction != "deny" || rule.SeedKey != "seed_b10_judge" {
		t.Fatalf("rule fields = %+v", rule)
	}
	if len(rule.ToolNames) != 2 || rule.ToolNames[0] != "Bash" {
		t.Fatalf("tool_names = %v", rule.ToolNames)
	}
	// signal 匹配类型可用。
	sig, err := d.CreateInterceptRuleExtended(name+"-signal", "tool_input", "signal", "identity+egress", "deny", "", 400, true, false, 60, "deny",
		"ask", "", nil, nil, []string{"worker"})
	if err != nil {
		t.Fatalf("signal rule: %v", err)
	}
	defer d.DeleteInterceptRule(sig.ID)
	// 更新保留新字段。
	upd, err := d.UpdateInterceptRuleExtended(rule.ID, name, "tool_input", "regex", `\(whoami\)`, "judge", "msg2", 500, true, false, 60, "deny",
		"ask", "seed_b10_judge", nil, nil, nil)
	if err != nil {
		t.Fatalf("UpdateInterceptRuleExtended: %v", err)
	}
	if upd.FallbackAction != "ask" || len(upd.ToolNames) != 0 {
		t.Fatalf("updated = %+v", upd)
	}
	// 默认 fallback_action 为 ask。
	def, err := d.CreateInterceptRuleWithMeta(name+"-default", "tool_input", "regex", "x", "judge", "", 0, true, false, 60, "deny", nil, nil)
	if err != nil {
		t.Fatalf("default judge rule: %v", err)
	}
	defer d.DeleteInterceptRule(def.ID)
	if def.FallbackAction != "ask" {
		t.Fatalf("default fallback = %q, want ask", def.FallbackAction)
	}
	// decision_source 显式回写（用于区分 rule:judge / rule+judge-preask）。
	id, err := d.CreateInterceptPending(rule.ID, 0, "", "worker", "Bash", []byte(`{}`), "pending")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM intercept_pending WHERE id=$1`, id)
	if err := d.SetInterceptDecisionSource(id, "rule:judge"); err != nil {
		t.Fatal(err)
	}
	var src string
	if err := d.QueryRow(`SELECT decision_source FROM intercept_pending WHERE id=$1`, id).Scan(&src); err != nil || src != "rule:judge" {
		t.Fatalf("decision_source = %q, %v", src, err)
	}
}
