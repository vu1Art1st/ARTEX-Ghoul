package db

import (
	"context"
	"testing"
)

// A goal proved from a newly reported finding must remain valid when the
// asynchronous finding verifier later confirms it. The status upgrade is not
// an evidence change, and completion must not reject or churn because of it.
func TestGoalProofSurvivesFindingConfirmation(t *testing.T) {
	d, task, es, goal, _ := goalProofFixture(t)
	ctx := context.Background()
	finding, err := es.RecordFinding(ctx, RecordFindingInput{
		TaskID: task.ID, ExplorationID: es.ID(), Summary: "path traversal read flag",
		VulnClass: "path traversal", Severity: "high", Evidence: "GET /files?name=../flag.txt -> flag{verified_saved_result}",
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := es.GoalProofSnapshot(ctx, goal, finding.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if err = es.CommitGoalProof(ctx, snapshot, true, "planner", "finding proves path traversal"); err != nil {
		t.Fatal(err)
	}
	digestBefore := completionDigestNow(t, d, task.ID)
	if _, err = d.Exec(`UPDATE findings SET status=$1 WHERE id=$2`, FindingConfirmed, finding.FindingID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`UPDATE exploration_nodes SET state='confirmed' WHERE id=$1`, finding.NodeID); err != nil {
		t.Fatal(err)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := es.currentGoalProof(ctx, tx, goal)
	tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("confirmed finding invalidated the existing goal proof")
	}
	digestAfter := completionDigestNow(t, d, task.ID)
	if digestBefore != digestAfter {
		t.Fatal("finding confirmation changed the completion snapshot digest")
	}
}

func completionDigestNow(t *testing.T, d *DB, taskID int64) string {
	t.Helper()
	ctx := context.Background()
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	input, digest, err := completionInput(ctx, tx, taskID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !input.GoalsMet || !input.Eligible {
		t.Fatalf("completion input not eligible: goalsMet=%v eligible=%v", input.GoalsMet, input.Eligible)
	}
	return digest
}
