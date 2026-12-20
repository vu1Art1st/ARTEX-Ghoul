// B13 测试：场景组件 API 工具与提示词后缀。
package server

import "testing"

func TestScenarioPromptSuffixNilDB(t *testing.T) {
	if got := scenarioPromptSuffix(nil, "内网渗透", "worker"); got != "" {
		t.Fatalf("nil db suffix = %q", got)
	}
}
