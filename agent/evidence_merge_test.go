package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestG45FindingDedupMergeAndEvidenceProjection(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("g45-merge-%d.example.test", suffix)
	assetID, err := d.Assets().UpsertRootDomain(db.UpsertRootDomainReq{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Assets().DeleteByIDs([]int64{assetID}) })
	task, err := d.CreateTask("g45 dedup", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)

	workers := []string{"worker-1", "worker-2", "worker-3"}
	results := make([]string, 0, len(workers))
	for i, worker := range workers {
		intentID, err := store.AddIntent(map[string]any{"summary": "check login sqli " + worker}, 5, []int64{assetID}, "planner")
		if err != nil {
			t.Fatal(err)
		}
		ts := NewToolSet(store, worker)
		ts.SetTaskID(task.ID)
		ts.SetAssetStore(d.Assets(), d.Companies())
		body, _ := json.Marshal(map[string]any{
			"vulnclass": "sqli", "name": "login SQL injection", "severity": "low",
			"summary":   fmt.Sprintf("login sqli proof from %s", worker),
			"evidence":  fmt.Sprintf("curl http://example.test/login?id=1 HTTP/1.1 200 OK proof-%d", i+1),
			"intent_id": intentID, "asset_ids": []int64{assetID},
		})
		text, isErr := callToolText(t, ts.addFinding(), string(body))
		if isErr || !strings.Contains(text, "finding recorded:") {
			t.Fatalf("%s report rejected: %s", worker, text)
		}
		results = append(results, text)
	}
	for i, text := range results {
		if i == 0 && strings.Contains(text, "merged_duplicate") {
			t.Fatalf("first report should create finding, got %s", text)
		}
		if i > 0 && !strings.Contains(text, "merged_duplicate") {
			t.Fatalf("report %d should merge as duplicate, got %s", i+1, text)
		}
	}
	// Effective finding count must not inflate from 3 workers reporting the same bug.
	findings, err := store.ListByKind(db.KindFinding, 20)
	if err != nil || len(findings) != 1 {
		t.Fatalf("finding node count=%d err=%v, want 1", len(findings), err)
	}
	var findingRows int
	if err := d.QueryRow(`SELECT count(*) FROM findings WHERE task_id=$1`, task.ID).Scan(&findingRows); err != nil || findingRows != 1 {
		t.Fatalf("findings rows=%d err=%v, want 1", findingRows, err)
	}
	var findingID int64
	if err := d.QueryRow(`SELECT id FROM findings WHERE task_id=$1`, task.ID).Scan(&findingID); err != nil {
		t.Fatal(err)
	}
	f, err := d.GetFinding(findingID)
	if err != nil || f == nil {
		t.Fatalf("GetFinding: %v", err)
	}
	for _, want := range []string{"proof-1", "proof-2", "proof-3"} {
		if !strings.Contains(f.Evidence, want) {
			t.Fatalf("merged evidence missing %q: %s", want, f.Evidence)
		}
	}
	if strings.Count(f.Evidence, "二次确认") != 2 {
		t.Fatalf("merged evidence confirmations=%d want 2", strings.Count(f.Evidence, "二次确认"))
	}
	var audits []map[string]any
	if err := json.Unmarshal(f.EvidenceAudit, &audits); err != nil {
		t.Fatalf("evidence_audit parse: %v (%s)", err, f.EvidenceAudit)
	}
	if len(audits) != 2 {
		t.Fatalf("evidence_audit entries=%d want 2: %s", len(audits), f.EvidenceAudit)
	}
	actors := map[string]bool{}
	for _, a := range audits {
		if a["event"] != "duplicate_merge" {
			t.Fatalf("audit event wrong: %#v", a)
		}
		if actor, _ := a["actor"].(string); actor != "" {
			actors[actor] = true
		}
		if digest, _ := a["evidence_sha256"].(string); digest == "" {
			t.Fatalf("audit missing evidence_sha256: %#v", a)
		}
	}
	if !actors["worker-2"] || !actors["worker-3"] {
		t.Fatalf("source workers missing from evidence audit: %v", actors)
	}
	var nodePayload map[string]any
	if err := json.Unmarshal(findings[0].Payload, &nodePayload); err != nil {
		t.Fatal(err)
	}
	sources, _ := nodePayload["source_workers"].([]any)
	if len(sources) != 3 || nodePayload["merged_reports"] != float64(2) {
		t.Fatalf("finding node sources/merged_reports wrong: %#v", nodePayload)
	}

	// Planner projection distinguishes reported_unverified vs verified/only-proven goals.
	ts := NewToolSet(store, "planner")
	ts.SetTaskID(task.ID)
	ts.SetAssetStore(d.Assets(), d.Companies())
	overview := ts.graphOverviewData()
	fl, _ := overview["finding_list"].([]map[string]any)
	if len(fl) != 1 || fl[0]["report_status"] != "reported_unverified" || fl[0]["verification_status"] != "unverified" {
		t.Fatalf("unverified finding projection wrong: %#v", fl)
	}
	fv, _ := overview["finding_verification"].(map[string]any)
	if fmt.Sprint(fv["reported_unverified"]) != fmt.Sprintf("[%d]", findings[0].ID) {
		t.Fatalf("finding_verification unverified list wrong: %#v", fv)
	}
	if err := d.SetFindingVerificationStatus(findingID, "verified", 3, "verified fixture evidence"); err != nil {
		t.Fatal(err)
	}
	overview = ts.graphOverviewData()
	fl, _ = overview["finding_list"].([]map[string]any)
	if len(fl) != 1 || fl[0]["report_status"] != "verified" || fl[0]["verification_status"] != "verified" {
		t.Fatalf("verified finding projection wrong: %#v", fl)
	}

	// Goal marked met without CommitGoalProof = reported_unverified.
	unprovenGoal, err := store.AddGoal(map[string]any{"text": "goal proven only by text report"}, "human")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetNodeState(unprovenGoal, "met"); err != nil {
		t.Fatal(err)
	}
	// Goal with an audited CommitGoalProof binding the saved evidence = goal_proven.
	provenGoal, err := store.AddGoal(map[string]any{"text": "goal with committed proof"}, "human")
	if err != nil {
		t.Fatal(err)
	}
	evidenceFact, err := store.AddNode(db.KindFact, map[string]any{"summary": "flag retrieved", "detail": "flag{verified_saved_result}"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.GoalProofSnapshot(context.Background(), provenGoal, evidenceFact)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CommitGoalProof(context.Background(), snapshot, true, "planner", "saved flag matches goal"); err != nil {
		t.Fatal(err)
	}
	overview = ts.graphOverviewData()
	goals, _ := overview["goals"].([]map[string]any)
	byID := map[int64]map[string]any{}
	for _, g := range goals {
		if id, ok := anyToInt64(g["id"]); ok {
			byID[id] = g
		}
	}
	if byID[unprovenGoal]["proof_status"] != "reported_unverified" {
		t.Fatalf("unproven met goal status wrong: %#v", byID[unprovenGoal])
	}
	if byID[provenGoal]["proof_status"] != "goal_proven" {
		t.Fatalf("proven goal status wrong: %#v", byID[provenGoal])
	}
	gv, _ := overview["goal_verification"].(map[string]any)
	if fmt.Sprint(gv["goal_proven"]) != fmt.Sprintf("[%d]", provenGoal) || fmt.Sprint(gv["reported_unverified"]) != fmt.Sprintf("[%d]", unprovenGoal) {
		t.Fatalf("goal_verification lists wrong: %#v", gv)
	}
	if cur, err := store.GoalProofCurrent(context.Background(), provenGoal); err != nil || !cur {
		t.Fatalf("proven goal current proof=%v err=%v", cur, err)
	}
	if cur, err := store.GoalProofCurrent(context.Background(), unprovenGoal); err != nil || cur {
		t.Fatalf("unproven goal current proof=%v err=%v", cur, err)
	}
}

func TestG45FindingEndpointActorStructuredIdentity(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("g45-endpoint-%d.example.test", suffix)
	assetID, err := d.Assets().UpsertRootDomain(db.UpsertRootDomainReq{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Assets().DeleteByIDs([]int64{assetID}) })
	task, err := d.CreateTask("g45 endpoint identity", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	report := func(worker, name, vulnclass, endpoint, actor, evidence string) string {
		t.Helper()
		ts := NewToolSet(store, worker)
		ts.SetTaskID(task.ID)
		ts.SetAssetStore(d.Assets(), d.Companies())
		body, _ := json.Marshal(map[string]any{
			"vulnclass": vulnclass, "name": name, "severity": "low", "summary": name,
			"evidence": evidence, "endpoint": endpoint, "actor": actor,
			"asset_ids": []int64{assetID},
		})
		text, isErr := callToolText(t, ts.addFinding(), string(body))
		if isErr || !strings.Contains(text, "finding recorded:") {
			t.Fatalf("report rejected: %s", text)
		}
		return text
	}
	// Same asset + vuln_class + endpoint + actor merges even with different names/workers.
	first := report("w1", "login SQL injection", "sqli", "/login", "anonymous", "curl http://example.test/login HTTP/1.1 200 OK a")
	second := report("w2", "auth bypass via SQLi", "sqli", "/login", "anonymous", "curl http://example.test/login HTTP/1.1 200 OK b")
	if strings.Contains(first, "merged_duplicate") || !strings.Contains(second, "merged_duplicate") {
		t.Fatalf("structured duplicate merge wrong: first=%s second=%s", first, second)
	}
	if text := report("w3", "login XSS", "xss", "/login", "anonymous", "curl http://example.test/login HTTP/1.1 200 OK c"); strings.Contains(text, "merged_duplicate") {
		t.Fatalf("different vuln_class must not merge: %s", text)
	}
	if text := report("w4", "admin SQL injection", "sqli", "/login", "admin", "curl http://example.test/login HTTP/1.1 200 OK d"); strings.Contains(text, "merged_duplicate") {
		t.Fatalf("different actor must not merge: %s", text)
	}
	findings, _ := store.ListByKind(db.KindFinding, 20)
	if len(findings) != 3 {
		t.Fatalf("structured identity findings=%d want 3", len(findings))
	}
}
