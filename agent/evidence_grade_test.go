// B12 测试：Finding 伪证据分级——模型不能自填 remote_target_observed。
package agent

import "testing"

func TestNormalizeEvidenceGrade(t *testing.T) {
	if got := NormalizeEvidenceGrade("remote_target_observed"); got != EvidenceGradeUntrusted {
		t.Fatalf("model self-asserted remote grade = %q, want untrusted", got)
	}
	if got := NormalizeEvidenceGrade(""); got != EvidenceGradeUntrusted {
		t.Fatalf("empty grade = %q", got)
	}
	if got := NormalizeEvidenceGrade("untrusted_source_assertion"); got != EvidenceGradeUntrusted {
		t.Fatalf("untrusted = %q", got)
	}
}
