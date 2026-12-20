// B13 测试：场景组件专属工具过滤。
package agent

import (
	"context"
	"encoding/json"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestFilterScenarioExclusiveTools(t *testing.T) {
	mk := func(name string) actool.CoreTool {
		return writeTool(name, "test", obj(map[string]any{}), func(context.Context, json.RawMessage) (actool.Result, error) {
			return actool.Result{}, nil
		})
	}
	tools := []actool.CoreTool{mk("scan_with_nuclei"), mk("capture_finding_screenshot"), mk("other_tool")}
	// 未配置（空）→ 原样返回。
	if got := filterScenarioExclusiveTools(tools, nil); len(got) != 3 {
		t.Fatalf("empty keys filtered tools: %d", len(got))
	}
	// 只启用 web_fingerprint（不含 tool 组件）→ 专属工具被隐藏，other_tool 保留。
	got := filterScenarioExclusiveTools(tools, []string{"web_fingerprint"})
	if len(got) != 1 || got[0].Name() != "other_tool" {
		names := make([]string, 0, len(got))
		for _, tl := range got {
			names = append(names, tl.Name())
		}
		t.Fatalf("filtered tools = %v, want [other_tool]", names)
	}
	// 启用全部含专属工具的组件 → 工具保留。
	all := []string{"nuclei_scanning", "screenshot_evidence"}
	if got := filterScenarioExclusiveTools(tools, all); len(got) != 3 {
		t.Fatalf("all components should keep all tools, got %d", len(got))
	}
}
