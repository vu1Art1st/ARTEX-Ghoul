// Ported from IcebergN2026/artex-ld@f89a374 agent/planner_domain_templates_test.go（B2）
// 适配：本仓库为无 DB 的单元测试，校验五领域模板种子与执行模式识别。
package agent

import (
	"strings"
	"testing"
)

func TestDomainTemplateSeeds(t *testing.T) {
	p := PlannerDomainSeeds()
	if len(p) != 5 {
		t.Fatalf("PlannerDomainSeeds = %d, want 5", len(p))
	}
	for name, body := range p {
		if name == "" || strings.TrimSpace(body) == "" {
			t.Fatalf("planner domain seed %q empty", name)
		}
		if !strings.Contains(body, "{{.Goal}}") {
			t.Fatalf("planner domain seed %q missing {{.Goal}}", name)
		}
	}
	w := WorkerDomainSeeds()
	if len(w) != 5 {
		t.Fatalf("WorkerDomainSeeds = %d, want 5", len(w))
	}
	for _, seed := range w {
		if seed.NKey == "" || strings.TrimSpace(seed.Body) == "" {
			t.Fatalf("worker domain seed %q empty", seed.NKey)
		}
	}
}

func TestExecutionModeMergedDetection(t *testing.T) {
	cases := []struct {
		goal string
		want ExecutionMode
	}{
		{"验证 example.com 的 RCE 漏洞", ExecutionModeFoothold},
		{"只验证漏洞，仅复现 RCE，不需要 getshell", ExecutionModeVulnerabilityOnly},
		{"只验证 RCE 并建立反弹 Shell", ExecutionModeFoothold},
		{"vulnerability only: confirm the upload bug", ExecutionModeVulnerabilityOnly},
	}
	for _, c := range cases {
		if got := ExecutionModeFromGoal(c.goal); got != c.want {
			t.Fatalf("ExecutionModeFromGoal(%q) = %q, want %q", c.goal, got, c.want)
		}
	}
	// 本仓库既有入口保持 ExecutionModeDefault 语义不变。
	if got := detectExecutionMode("只验证漏洞，不需要 getshell"); got != ExecutionModeVulnerabilityOnly {
		t.Fatalf("detectExecutionMode vulnerability-only = %q", got)
	}
	if got := detectExecutionMode("验证 RCE"); got != ExecutionModeDefault {
		t.Fatalf("detectExecutionMode default = %q", got)
	}
	if executionModeBlock(ExecutionModeVulnerabilityOnly) == "" {
		t.Fatal("executionModeBlock(vulnerability_only) empty")
	}
}
