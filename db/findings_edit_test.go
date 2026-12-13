// Ported from RuoJi6/ARTEX@c556195（P14 漏洞编辑）的层内验证。
package db

import (
	"strings"
	"testing"
)

func TestFindingEditableFields(t *testing.T) {
	d, _, _ := caseTestDB(t)

	id, err := d.AddFinding(0, 0, "sqli", "name", "high", "summary", "evidence", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = d.DeleteFinding(id) }()

	if n, err := d.SetFindingSummary(id, "new summary"); err != nil || n != 1 {
		t.Fatalf("SetFindingSummary = %d, %v", n, err)
	}
	if n, err := d.SetFindingEvidence(id, "new evidence"); err != nil || n != 1 {
		t.Fatalf("SetFindingEvidence = %d, %v", n, err)
	}
	if n, err := d.SetFindingReport(id, "# report"); err != nil || n != 1 {
		t.Fatalf("SetFindingReport = %d, %v", n, err)
	}
	if n, err := d.SetFindingRemark(id, "  备注  "); err != nil || n != 1 {
		t.Fatalf("SetFindingRemark = %d, %v", n, err)
	}
	got, err := d.GetFinding(id)
	if err != nil || got == nil {
		t.Fatalf("GetFinding = %v, %v", got, err)
	}
	if got.Summary != "new summary" || got.Evidence != "new evidence" || got.Report != "# report" {
		t.Fatalf("fields not persisted: summary=%q evidence=%q report=%q", got.Summary, got.Evidence, got.Report)
	}
	if got.Remark != "备注" {
		t.Fatalf("remark = %q, want trimmed 备注", got.Remark)
	}
	// 手工编辑报告后，报告版本应与证据版本对齐（不再显示"报告过期"）。
	if got.ReportEvidenceVersion != got.EvidenceVersion {
		t.Fatalf("report version %d != evidence version %d", got.ReportEvidenceVersion, got.EvidenceVersion)
	}
	// 超长备注必须被拒绝，且原值不被覆盖。
	long := strings.Repeat("字", MaxFindingRemarkRunes+1)
	if _, err := d.SetFindingRemark(id, long); err == nil {
		t.Fatal("overlong remark must be rejected")
	}
	if again, _ := d.GetFinding(id); again == nil || again.Remark != "备注" {
		t.Fatal("rejected remark must not overwrite the stored one")
	}
}
