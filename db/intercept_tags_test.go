// Ported from IcebergN2026/artex-ld@f89a374 server/intercept_filter_test.go / db/intercept_test.go（B6，节选）
// 适配：本仓库测试基建为 db 包 testDSN(t)；聚焦 tags/agents 写入与标签批处理。
package db

import "testing"

func TestInterceptRuleTagsAndAgents(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	const name = "B6 测试规则"
	rule, err := d.CreateInterceptRuleWithMeta(name, "tool_name", "string", "test_tool", "deny", "msg", 1000, true, false, 60, "deny",
		[]string{"t1", "t2"}, []string{"planner"})
	if err != nil {
		t.Fatalf("CreateInterceptRuleWithMeta: %v", err)
	}
	defer d.DeleteInterceptRule(rule.ID)
	if len(rule.Tags) != 2 || len(rule.Agents) != 1 || rule.Agents[0] != "planner" {
		t.Fatalf("rule meta = %+v", rule)
	}
	// 空 agents 归一为 ["all"]。
	rule2, err := d.CreateInterceptRuleWithMeta(name+"-2", "tool_name", "string", "x", "allow", "", 10, true, false, 60, "deny", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteInterceptRule(rule2.ID)
	if len(rule2.Agents) != 1 || rule2.Agents[0] != "all" {
		t.Fatalf("empty agents = %v, want [all]", rule2.Agents)
	}

	// 标签批量操作：附加/重命名/设 agents/移除。
	if n, err := d.BatchUpdateInterceptRuleTags([]int64{rule.ID}, []string{"t3"}, true); err != nil || n != 1 {
		t.Fatalf("BatchUpdate append = %d, %v", n, err)
	}
	got, _ := d.ListInterceptRules()
	var tags []string
	for _, r := range got {
		if r.ID == rule.ID {
			tags = r.Tags
		}
	}
	if len(tags) != 3 {
		t.Fatalf("after append tags = %v, want 3", tags)
	}
	if n, err := d.SetInterceptAgentsForTag("t1", []string{"worker"}); err != nil || n < 1 {
		t.Fatalf("SetInterceptAgentsForTag = %d, %v", n, err)
	}
	if n, err := d.RenameInterceptTagInRules("t1", "t1-renamed"); err != nil || n < 1 {
		t.Fatalf("RenameInterceptTagInRules = %d, %v", n, err)
	}
	if n, err := d.RemoveInterceptTagFromRules("t2"); err != nil || n < 1 {
		t.Fatalf("RemoveInterceptTagFromRules = %d, %v", n, err)
	}
	// 未分类规则追加标签。
	createdLegacy, err := d.CreateInterceptRule(name+"-legacy", "tool_name", "string", "y", "allow", "", 0, true, false, 60, "deny")
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteInterceptRule(createdLegacy.ID)
	if n, err := d.TagUntaggedInterceptRules("untagged-tag"); err != nil || n < 1 {
		t.Fatalf("TagUntaggedInterceptRules = %d, %v", n, err)
	}
}
