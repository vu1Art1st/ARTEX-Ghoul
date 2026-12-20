// C5 测试：证据等级设置（平台可信链路写入；兼容既有分级与 0.1.8 词表；拒绝未知值）。
package db

import "testing"

func TestSetFindingEvidenceGrade(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	var id int64
	if err := d.QueryRow(`INSERT INTO findings(vulnclass, name, severity, summary, evidence)
VALUES ('C5-GRADE','等级测试','low','summary','evidence') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM findings WHERE id=$1`, id)
	if err := d.SetFindingEvidenceGrade(id, "remote_target_observed"); err != nil {
		t.Fatal(err)
	}
	f, err := d.GetFinding(id)
	if err != nil || f == nil || f.EvidenceGrade != "remote_target_observed" {
		t.Fatalf("grade not persisted: %+v err=%v", f, err)
	}
	// 既有平台分级同样接受。
	if err := d.SetFindingEvidenceGrade(id, "replay"); err != nil {
		t.Fatal(err)
	}
	// 未知等级拒绝，不落库。
	if err := d.SetFindingEvidenceGrade(id, "bogus"); err == nil {
		t.Fatal("unknown grade should be rejected")
	}
	if err := d.SetFindingEvidenceGrade(999999999, "unverified"); err == nil {
		t.Fatal("missing finding should error")
	}
}
