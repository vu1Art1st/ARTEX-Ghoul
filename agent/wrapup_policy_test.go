// 本仓为补的 worker 收尾自检策略用例（非源文件直搬）：后台覆盖与幂等去重。
package agent

import (
	"strings"
	"testing"
)

func TestWrapupSelfCheckAppliedToAdminOverride(t *testing.T) {
	prev := WrapupOverride
	t.Cleanup(func() { WrapupOverride = prev })
	WrapupOverride = func(agentKey string) (string, bool) {
		if agentKey == "worker" {
			return "自定义收尾词：把结论写回。", true
		}
		return "", false
	}
	got := wrapupSettlement("worker", nil).Prompt
	if !strings.HasPrefix(got, "自定义收尾词：把结论写回。") {
		t.Fatalf("覆盖文案应原样保留在开头:\n%s", got)
	}
	if !strings.Contains(got, "【结束前对照自检】") {
		t.Fatalf("覆盖文案也应拼自检段:\n%s", got)
	}
	// 管理员把自检段自己写进覆盖值时不重复拼。
	WrapupOverride = func(agentKey string) (string, bool) {
		if agentKey == "worker" {
			return "自定义收尾词：【结束前对照自检】已手写。", true
		}
		return "", false
	}
	if got := wrapupSettlement("worker", nil).Prompt; strings.Count(got, "【结束前对照自检】") != 1 {
		t.Fatalf("自检段被重复拼接:\n%s", got)
	}
}

func TestWrapupSelfCheckNotAppliedWhenPromptEmpty(t *testing.T) {
	prev := WrapupOverride
	t.Cleanup(func() { WrapupOverride = prev })
	WrapupOverride = func(agentKey string) (string, bool) { return "   ", true }
	if got := withWrapupPolicy("worker", "   "); got != "   " {
		t.Fatalf("空正文不应被拼成只有策略段: %q", got)
	}
}
