// 本仓为 P17 审批旁路保留策略补充的用例（非源文件直搬）：环境变量的解析与关闭语义。
package server

import "testing"

func TestSideApprovalRetentionDays(t *testing.T) {
	cases := []struct {
		env  string
		want int
	}{
		{"", defaultSideApprovalRetentionDays},
		{"7", 7},
		{"0", 0},
		{"-1", -1},
		{"abc", defaultSideApprovalRetentionDays},
	}
	for _, tc := range cases {
		t.Setenv(settingSideApprovalRetentionEnv, tc.env)
		if got := sideApprovalRetentionDays(); got != tc.want {
			t.Fatalf("%s=%q → %d, want %d", settingSideApprovalRetentionEnv, tc.env, got, tc.want)
		}
	}
}

func TestSideApprovalRetentionRespectsLegacyEnvName(t *testing.T) {
	t.Setenv(settingSideApprovalRetentionEnv, "")
	t.Setenv("ARTEX_SIDE_APPROVAL_RETENTION_DAYS", "14")
	if got := sideApprovalRetentionDays(); got != 14 {
		t.Fatalf("legacy ARTEX_ name not honoured: got %d, want 14", got)
	}
}
