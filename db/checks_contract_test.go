// Ported from sharenjun/ARTEX-main@cf084b8 db/tests/checks_test.go（B4）——
// 目标检查契约与 Engagement 原子替换。原文件是 overlay 测试（//go:build ignore），
// 这里按本仓库包内测试约定落地（夹具复用 goal_proofs_test.go 的 goalProofFixture）。
package db

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestGoalContractNegativeSupportsInspectionOnly(t *testing.T) {
	for _, goalType := range []string{"inspection", "outcome"} {
		t.Run(goalType, func(t *testing.T) {
			_, _, es, g, _ := goalProofFixture(t)
			_, err := es.db.Exec(`UPDATE exploration_nodes SET payload=payload || jsonb_build_object('goal_type',$2::text) WHERE id=$1`, g, goalType)
			if err != nil {
				t.Fatal(err)
			}
			cp := Checkpoint{Result: "negative", Scope: []string{"specified login parameters"}, Evidence: "all authorized cases returned rejection", Gaps: []string{}}
			ev, err := es.AddNode(KindFact, map[string]any{"summary": "no injection in tested scope", "checkpoint": cp}, 5, "confirmed", "worker", nil)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := es.GoalProofSnapshot(context.Background(), g, ev)
			if err != nil {
				t.Fatal(err)
			}
			err = es.CommitGoalProof(context.Background(), snapshot, true, "planner", "completed prescribed check")
			if (err == nil) != (goalType == "inspection") {
				t.Fatalf("type=%s err=%v", goalType, err)
			}
		})
	}
}

func TestGoalProofContainsSavedFindingAndRejectsScopeDrift(t *testing.T) {
	d, task, es, g, _ := goalProofFixture(t)
	f, err := es.RecordFinding(context.Background(), RecordFindingInput{TaskID: task.ID, ExplorationID: es.ID(), Summary: "script accepted Origin", VulnClass: "CSRF", Severity: "high", Evidence: "Python manually supplied Cookie/Origin"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := es.GoalProofSnapshot(context.Background(), g, f.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(snapshot.Finding), "manually supplied") || !strings.Contains(string(snapshot.Finding), "traffic") {
		t.Fatal("actual saved evidence missing")
	}
	if _, err = d.Assets().AddAgentScope(task.ID, "subdomain", "new.example", "new scope", "manual"); err != nil {
		t.Fatal(err)
	}
	if err = es.CommitGoalProof(context.Background(), snapshot, true, "planner", "stale scope"); err == nil {
		t.Fatal("scope drift accepted")
	}
}

func TestGoalProofMissingEvidenceRetainedAsLead(t *testing.T) {
	d, task, es, g, _ := goalProofFixture(t)
	f, err := es.RecordFinding(context.Background(), RecordFindingInput{TaskID: task.ID, ExplorationID: es.ID(), Summary: "upload/XSS", Severity: "high"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := es.GoalProofSnapshot(context.Background(), g, f.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if err = es.CommitGoalProof(context.Background(), snapshot, true, "planner", "finding exists"); err == nil {
		t.Fatal("empty evidence supports goal")
	}
	if _, err = d.GetFinding(f.FindingID); err != nil {
		t.Fatal("lead discarded", err)
	}
}

func TestEngagementReplacementIsAtomicAndReopensGoals(t *testing.T) {
	d, task, es, g, ev := goalProofFixture(t)
	snapshot, err := es.GoalProofSnapshot(context.Background(), g, ev)
	if err != nil {
		t.Fatal(err)
	}
	if err = es.CommitGoalProof(context.Background(), snapshot, true, "planner", "saved"); err != nil {
		t.Fatal(err)
	}
	oldWork, err := es.AddIntent(map[string]any{"summary": "inspect old port"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	change := EngagementChange{Goal: "inspect new port only", Description: "authorized local fixture", Reason: "operator changed port", Goals: []EngagementGoal{{Text: "inspect localhost:9443", GoalType: "inspection", RequiredChecks: []string{"new port"}}}, Constraints: []Constraint{{Kind: "deny", Text: "do not access old port"}}, Scopes: []ScopeInput{{Kind: "invalid", Value: "anything"}}}
	if err = d.SetPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	if err = d.UpdateEngagement(context.Background(), task.ID, change); err == nil {
		t.Fatal("invalid scope committed")
	}
	n, _ := es.GetNode(g)
	if n == nil || n.State != "met" {
		t.Fatal("rollback lost old goals")
	}
	change.Scopes = []ScopeInput{{Kind: "ip", Value: "127.0.0.1"}}
	if err = d.UpdateEngagement(context.Background(), task.ID, change); err != nil {
		t.Fatal(err)
	}
	goals, err := es.ListByKind(KindGoal, 100)
	if err != nil || len(goals) != 1 || goals[0].State != "open" {
		t.Fatal("new contract retains old success", err)
	}
	var old json.RawMessage
	if err = d.QueryRow(`SELECT previous FROM task_engagement_audits WHERE task_id=$1`, task.ID).Scan(&old); err != nil || !strings.Contains(string(old), "verified_saved_result") && !strings.Contains(string(old), "goal_audit") {
		t.Fatal("old contract audit missing", err)
	}
	if fact, _ := es.GetNode(ev); fact == nil {
		t.Fatal("saved evidence lost")
	}
	oldNode, err := es.GetNode(oldWork)
	if err != nil || oldNode.State != "stopped" || !strings.Contains(string(oldNode.Payload), "retired_contract") {
		t.Fatal("old work not retired", err)
	}
	if reopened, err := es.ReopenIntent(oldWork); err != nil || reopened {
		t.Fatal("old authorization revived", err)
	}
}
