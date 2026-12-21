package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

func baaUpdateReport(t *testing.T, s *Server, nodeID int64, extra string) (string, bool) {
	t.Helper()
	in := fmt.Sprintf(`{"finding_id":%d,"report":%q%s}`, nodeID, validHTTPDeliveryReport("测试证据"), extra)
	res, err := s.toolUpdateFindingReport().Call(context.Background(), json.RawMessage(in), &actool.ToolContext{})
	if err != nil {
		t.Fatal(err)
	}
	return res.Flatten(), res.IsError
}

func TestBaaFindingVerificationAssessment(t *testing.T) {
	s, f, req := trafficEvidenceServer(t)
	seedServerEvidenceFlow(t, s, "a", []byte("HTTP/1.1 200 OK\nuser   admin:\tx7\nend of dump"))
	bind := fmt.Sprintf(`{"traffic_refs":[{"traffic_id":"a","role":"proof"}]}`)
	if w := req("POST", fmt.Sprintf("/api/exploration/findings/%d/traffic", f.FindingID), bind); w.Code != 200 {
		t.Fatalf("bind proof: %d %s", w.Code, w.Body.String())
	}
	msg, isErr := baaUpdateReport(t, s, f.NodeID, `,"poe_level":3,"evidence_quotes":["user admin:  x7"]`)
	if isErr || !strings.Contains(msg, "verification: verified (POE L3)") {
		t.Fatalf("unexpected result err=%v msg=%q", isErr, msg)
	}
	status, poe, note := storedBaaVerification(t, s, f.FindingID)
	if status != db.VerificationVerified || poe != 3 || note != "" {
		t.Fatalf("stored status=%s poe=%d note=%q", status, poe, note)
	}
	msg, isErr = baaUpdateReport(t, s, f.NodeID, `,"poe_level":3,"evidence_quotes":["not-in-body-123"]`)
	if isErr || !strings.Contains(msg, "verification: unverified") {
		t.Fatalf("missing quote result err=%v msg=%q", isErr, msg)
	}
	status, _, note = storedBaaVerification(t, s, f.FindingID)
	if status != db.VerificationUnverified || !strings.Contains(note, "quote not found") {
		t.Fatalf("stored status=%s note=%q", status, note)
	}
	if _, isErr := baaUpdateReport(t, s, f.NodeID, `,"poe_level":9`); !isErr {
		t.Fatal("out-of-range poe_level accepted")
	}
}

func storedBaaVerification(t *testing.T, s *Server, findingID int64) (status string, poe int, note string) {
	t.Helper()
	if err := s.m.pg.QueryRow(`SELECT verification_status, poe_level, verification_note FROM findings WHERE id=$1`, findingID).Scan(&status, &poe, &note); err != nil {
		t.Fatal(err)
	}
	return
}

func TestBaaVerificationColumnsAndDefaults(t *testing.T) {
	s, f, _ := trafficEvidenceServer(t)
	var n int
	if err := s.m.pg.QueryRow(`SELECT count(*) FROM information_schema.columns
		WHERE table_name='findings' AND column_name IN ('poe_level','verification_status','verification_note','report_state','counterevidence','confidence_rationale')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("expected 6 proof metadata columns, found %d", n)
	}
	status, poe, note := storedBaaVerification(t, s, f.FindingID)
	if status != db.VerificationUnverified || poe != 0 || note != "" {
		t.Fatalf("new row defaults: status=%s poe=%d note=%q", status, poe, note)
	}
	got, err := s.m.pg.GetFinding(f.FindingID)
	if err != nil || got == nil || got.ReportState != db.FindingReportNone || got.Counterevidence != "" || got.ConfidenceRationale != "" {
		t.Fatalf("new row metadata: %v %+v", err, got)
	}
}
