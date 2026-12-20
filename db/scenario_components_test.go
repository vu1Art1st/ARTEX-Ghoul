// B13 测试：场景独立组件注册/校验/角色过滤/专属工具禁用与类别持久化。
package db

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestScenarioComponentsCatalogAndPrompt(t *testing.T) {
	cat := ScenarioComponentCatalog()
	if len(cat) < 4 {
		t.Fatalf("catalog too small: %d", len(cat))
	}
	// 校验：未知组件拒绝，重复去重保序。
	if _, err := NormalizeScenarioComponentKeys([]string{"nope"}); err == nil {
		t.Fatal("unknown component should be rejected")
	}
	norm, err := NormalizeScenarioComponentKeys([]string{" evidence_quality ", "web_fingerprint", "evidence_quality"})
	if err != nil || len(norm) != 2 || norm[0] != "evidence_quality" || norm[1] != "web_fingerprint" {
		t.Fatalf("normalize = %v, %v", norm, err)
	}
	// 角色过滤：screenshot_evidence 仅 worker。
	if wp := ScenarioComponentsPrompt([]string{"screenshot_evidence"}, "worker"); !strings.Contains(wp, "页面截图取证") {
		t.Fatalf("worker prompt missing worker component: %q", wp)
	}
	if pp := ScenarioComponentsPrompt([]string{"screenshot_evidence"}, "planner"); pp != "" {
		t.Fatalf("planner should not get worker-only component: %q", pp)
	}
	// 未配置（空）→ 旧提示词不变。
	if p := ScenarioComponentsPrompt(nil, "worker"); p != "" {
		t.Fatalf("empty keys must render nothing: %q", p)
	}
	// 专属工具禁用：只启用 nuclei_scanning 时，截图工具被隐藏；空 keys 全部可见。
	disabled := ScenarioDisabledExclusiveTools([]string{"nuclei_scanning"})
	if disabled["scan_with_nuclei"] || !disabled["capture_finding_screenshot"] {
		t.Fatalf("disabled tools = %v", disabled)
	}
	if ScenarioDisabledExclusiveTools(nil) != nil {
		t.Fatal("empty keys must not disable any tools")
	}
}

func TestScenarioComponentsCategoryPersistence(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	cat, err := d.CreateTaskCategory(fmt.Sprintf("B13 组件测试类别 %d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM task_categories WHERE id=$1`, cat.ID)
	if err := d.SetTaskCategoryScenarioComponents(cat.ID, []string{"web_fingerprint", "evidence_quality"}); err != nil {
		t.Fatalf("SetTaskCategoryScenarioComponents: %v", err)
	}
	keys, err := d.GetTaskCategoryScenarioComponents(cat.ID)
	if err != nil || len(keys) != 2 {
		t.Fatalf("Get = %v, %v", keys, err)
	}
	byName, err := d.GetTaskCategoryScenarioComponentsByName(cat.Name)
	if err != nil || len(byName) != 2 {
		t.Fatalf("by name = %v, %v", byName, err)
	}
	// ListTaskCategories 扫描包含 scenario_components。
	list, err := d.ListTaskCategories()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range list {
		if c.ID == cat.ID {
			found = len(c.ScenarioComponents) == 2
		}
	}
	if !found {
		t.Fatal("listed category scenario_components not populated")
	}
	// 未知组件拒绝且不落库。
	if err := d.SetTaskCategoryScenarioComponents(cat.ID, []string{"bogus"}); err == nil {
		t.Fatal("unknown component should be rejected")
	}
}
