package db

import (
	"context"
	"testing"
)

func TestFindingProofMetadata(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	tk, err := d.CreateTask("proof metadata test", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(tk.ID)
	es := d.Exploration(tk.ExplorationID)
	nodeID, err := es.AddNode(KindFinding, map[string]any{"summary": "x", "severity": "high"}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	fid, err := d.AddFinding(tk.ID, nodeID, "XSS", "reflected xss", "high", "summary", "poc", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := d.GetFinding(fid)
	if err != nil || f == nil {
		t.Fatalf("get finding: %v %+v", err, f)
	}
	if f.PoELevel != 0 || f.VerificationStatus != VerificationUnverified || f.ReportState != FindingReportNone ||
		f.Counterevidence != "" || f.ConfidenceRationale != "" || f.VerificationNote != "" {
		t.Fatalf("unexpected defaults: %+v", f)
	}
	if err := d.SetFindingVerificationStatus(fid, "bogus", 1, ""); err == nil {
		t.Fatal("invalid verification status accepted")
	}
	if err := d.SetFindingVerificationStatus(fid, VerificationUnverified, 9, ""); err == nil {
		t.Fatal("invalid poe level accepted")
	}
	if err := d.SetFindingVerificationStatus(fid, VerificationVerified, 3, "bound quote verified"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetFindingReportState(fid, "bogus"); err == nil {
		t.Fatal("invalid report state accepted")
	}
	if n, err := d.SetFindingReportState(fid, FindingReportSubmitted); err != nil || n != 1 {
		t.Fatalf("SetFindingReportState: n=%d err=%v", n, err)
	}
	f, _ = d.GetFinding(fid)
	if f.PoELevel != 3 || f.VerificationStatus != VerificationVerified || f.VerificationNote != "bound quote verified" || f.ReportState != FindingReportSubmitted {
		t.Fatalf("fields not persisted: %+v", f)
	}
	var mirrored string
	if err := d.QueryRow(`SELECT COALESCE(payload->>'report_state','') FROM exploration_nodes WHERE id=$1`, nodeID).Scan(&mirrored); err != nil || mirrored != FindingReportSubmitted {
		t.Fatalf("node payload mirror: %q err=%v", mirrored, err)
	}
	res, err := d.SetFindingReportStates(context.Background(), []int64{fid, 999999999}, FindingReportAccepted)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || !res[0].Found || !res[0].Changed || res[0].From != FindingReportSubmitted || res[1].Found {
		t.Fatalf("batch results: %+v", res)
	}
	again, err := d.SetFindingReportStates(context.Background(), []int64{fid}, FindingReportAccepted)
	if err != nil || len(again) != 1 || again[0].Changed {
		t.Fatalf("idempotent batch: %+v err=%v", again, err)
	}
	if _, err := d.SetFindingReportStates(context.Background(), []int64{fid}, "bogus"); err == nil {
		t.Fatal("bulk invalid report state accepted")
	}
}
