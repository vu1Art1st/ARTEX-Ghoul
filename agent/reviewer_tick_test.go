package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
)

func periodicReviewStub(calls *int, roles *[]string, output string, snapshots *[]string) goalReviewProvider {
	return goalReviewProvider{stream: func(ctx context.Context, req llm.CompletionRequest, yield func(llm.StreamEvent, error) bool) {
		*calls++
		*roles = append(*roles, llmrec.RoleFrom(ctx))
		if snapshots != nil {
			for _, m := range req.Messages {
				if txt := m.Text(); strings.Contains(txt, "negative_conclusions") {
					*snapshots = append(*snapshots, txt)
				}
			}
		}
		goalReviewEvents(yield, llm.StreamEvent{Type: llm.SETextDelta, Text: output}, llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"})
	}}
}

func TestPeriodicReviewerTickSkipRoleAndReviewTask(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_ORG_REVIEWER_TICK", "true")
	t.Setenv("ARTEX_ORG_REVIEWER_TICK", "")

	task, err := d.CreateTask("periodic reviewer", "obtain verified access", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	// Two duplicate open intents to exercise deterministic merge proposal.
	dup1, err := store.AddIntent(map[string]any{"summary": "same duplicate open probe"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	dup2, err := store.AddIntent(map[string]any{"summary": "same duplicate open probe"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	negativeFact, err := store.AddNode(db.KindFact, map[string]any{
		"summary":       "NEGATIVE_VECTOR_MARKER: login endpoint has no SQLi",
		"claim_type":    "negative",
		"claim_scope":   "vector_tested",
		"evidence_refs": []any{},
	}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Ensure missing-control detection sees the payload as stored.
	factNode, err := store.GetNode(negativeFact)
	if err != nil || factNode == nil {
		t.Fatal(err)
	}
	var fp map[string]any
	if err := json.Unmarshal(factNode.Payload, &fp); err != nil || !factNeedsControlReview(fp) {
		t.Fatalf("fixture negative fact not detected as missing control evidence: %#v err=%v", fp, err)
	}

	calls := 0
	var roles []string
	var snapshots []string
	output := fmt.Sprintf(`{"negative_reviews":[{"fact_id":%d,"reason":"vector_tested 否定结论缺少对照组证据"}],"duplicate_intents":[{"intent_ids":[%d,%d],"reason":"摘要重复"}],"strategy_suggestions":["从同轴枚举切到正交换轴"]}`, negativeFact, dup1, dup2)
	prov := periodicReviewStub(&calls, &roles, output, &snapshots)

	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	cfg := PeriodicReviewConfig{
		Store: store, TaskID: fmt.Sprint(task.ID), Goal: task.Goal, Provider: prov,
		Now: func() time.Time { return now }, BudgetLine: "[Task budget] remaining: tokens 900/1000",
		ActiveSlots: 1, TotalSlots: 2, StuckEvents: []string{"stuck fixture: same response repeated"},
	}
	state := NewPeriodicReviewer(0)
	if state.Interval() != DefaultReviewerTickInterval {
		t.Fatalf("default interval=%v want %v", state.Interval(), DefaultReviewerTickInterval)
	}
	res, err := state.MaybeRun(context.Background(), cfg)
	if err != nil || res == nil || !res.Skipped || res.SkipReason != "baseline_initialized" {
		t.Fatalf("first tick should initialize baseline and skip: res=%+v err=%v", res, err)
	}
	if calls != 0 {
		t.Fatalf("baseline tick called provider %d times", calls)
	}
	// Interval not yet reached: still 0 LLM calls.
	now = now.Add(5 * time.Minute)
	res, err = state.MaybeRun(context.Background(), cfg)
	if err != nil || res == nil || !res.Skipped || res.SkipReason != "interval_not_reached" || calls != 0 {
		t.Fatalf("interval-not-reached tick wrong: res=%+v err=%v calls=%d", res, err, calls)
	}
	// A new node arrives; at the next 10-minute boundary Reviewer runs once.
	newFact, err := store.AddNode(db.KindFact, map[string]any{"summary": "new positive fact after tick"}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = newFact
	now = now.Add(5 * time.Minute)
	res, err = state.MaybeRun(context.Background(), cfg)
	if err != nil {
		t.Fatalf("periodic reviewer tick failed: %v", err)
	}
	if res == nil || res.Skipped || !res.ReviewerCalled {
		t.Fatalf("expected Reviewer call with new node: %+v", res)
	}
	if calls != 1 || len(roles) != 1 || roles[0] != db.UsageRoleReviewer {
		t.Fatalf("Reviewer usage role not recorded as reviewer: calls=%d roles=%v", calls, roles)
	}
	if res.Snapshot == nil {
		t.Fatal("reviewer snapshot missing")
	}
	if len(snapshots) == 0 || !strings.Contains(snapshots[0], "negative_conclusions") || !strings.Contains(snapshots[0], "evidence_refs") || !strings.Contains(snapshots[0], "stuck_events") || !strings.Contains(snapshots[0], "slots") || !strings.Contains(snapshots[0], "budget") {
		t.Fatalf("reviewer input snapshot missing required context: %v", snapshots)
	}
	// Review task is generated for the negative fact and linked back to the Fact.
	if len(res.CreatedReviewTasks) != 1 {
		t.Fatalf("CreatedReviewTasks=%v want 1", res.CreatedReviewTasks)
	}
	reviewTaskID := res.CreatedReviewTasks[0]
	reviewNode, err := store.GetNode(reviewTaskID)
	if err != nil || reviewNode == nil || reviewNode.Kind != db.KindIntent {
		t.Fatalf("review task node missing: %v %+v", err, reviewNode)
	}
	var rp map[string]any
	if err := json.Unmarshal(reviewNode.Payload, &rp); err != nil {
		t.Fatal(err)
	}
	if rp["review_task"] != true || rp["review_type"] != "negative_conclusion" || rp["source_fact_id"] != float64(negativeFact) || !strings.Contains(fmt.Sprint(rp["summary"]), "复核否定结论") {
		t.Fatalf("review task payload wrong: %#v", rp)
	}
	edges, err := store.Edges(1000)
	if err != nil {
		t.Fatal(err)
	}
	linked := false
	for _, e := range edges {
		if e.From == negativeFact && e.Rel == db.RelDerivedFrom && e.To == reviewTaskID {
			linked = true
			break
		}
	}
	if !linked {
		t.Fatalf("review task #%d not linked back to fact #%d", reviewTaskID, negativeFact)
	}
	// Duplicate merge proposal + strategy suggestions are low-risk hints for Planner.
	hints, _ := store.ListByKind(db.KindHint, 50)
	var sawMerge, sawStrategy bool
	for _, h := range hints {
		var hp map[string]any
		_ = json.Unmarshal(h.Payload, &hp)
		text, _ := hp["text"].(string)
		if strings.Contains(text, "重复/冲突意图合并提案") && strings.Contains(text, fmt.Sprintf("#%d", dup1)) && strings.Contains(text, fmt.Sprintf("#%d", dup2)) {
			sawMerge = true
		}
		if strings.Contains(text, "Reviewer 周期复核策略建议") && strings.Contains(text, "正交换轴") {
			sawStrategy = true
		}
	}
	if !sawMerge || !sawStrategy {
		t.Fatalf("reviewer hints missing merge/strategy: merge=%v strategy=%v hints=%d", sawMerge, sawStrategy, len(hints))
	}
	// Next full interval with no new mainline nodes skips (reviewer's own writes marked seen).
	now = now.Add(10 * time.Minute)
	res, err = state.MaybeRun(context.Background(), cfg)
	if err != nil || res == nil || !res.Skipped || res.SkipReason != "no_new_nodes" || calls != 1 {
		t.Fatalf("tick without new mainline nodes should skip with 0 LLM calls: res=%+v err=%v calls=%d", res, err, calls)
	}

	// Flag off: direct MaybeRun skips without LLM call.
	t.Setenv("GHOUL_ORG_REVIEWER_TICK", "false")
	now = now.Add(10 * time.Minute)
	res, err = state.MaybeRun(context.Background(), cfg)
	if err != nil || res == nil || !res.Skipped || res.SkipReason != "flag_off" || calls != 1 {
		t.Fatalf("flag-off tick should skip: res=%+v err=%v calls=%d", res, err, calls)
	}
}

func TestPeriodicReviewerOutputParser(t *testing.T) {
	neg, dups, strategies, err := parsePeriodicReviewerOutput(`prefix {"negative_reviews":[{"fact_id":12,"reason":"missing control"}],"duplicate_intents":[{"intent_ids":[3,4],"reason":"dup"}],"strategy_suggestions":["换轴","残值收割","换方法","extra"]} suffix`)
	if err != nil {
		t.Fatal(err)
	}
	if len(neg) != 1 || neg[0].FactID != 12 || len(dups) != 1 || len(dups[0].IntentIDs) != 2 || len(strategies) != 3 {
		t.Fatalf("parser result wrong: neg=%+v dups=%+v strategies=%v", neg, dups, strategies)
	}
	if _, _, _, err := parsePeriodicReviewerOutput("no json"); err == nil {
		t.Fatal("output without JSON should error")
	}
}
