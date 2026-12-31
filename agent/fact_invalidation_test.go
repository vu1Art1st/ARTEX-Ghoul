package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func findFactPayload(t *testing.T, ts *db.ExplorationStore, id int64) map[string]any {
	t.Helper()
	n, err := ts.GetNode(id)
	if err != nil || n == nil {
		t.Fatalf("GetNode(%d): %v", id, err)
	}
	var p map[string]any
	if err := json.Unmarshal(n.Payload, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMemoryInvalidationActorScopedAndStaleDisplay(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "true")
	t.Setenv("ARTEX_EXPLORATION_HYPOTHESIS_V2", "")
	t.Setenv("GHOUL_EXPLORATION_FRONTIER_GOAL", "false")
	t.Setenv("ARTEX_EXPLORATION_FRONTIER_GOAL", "")

	task, err := d.CreateTask("invalidation", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	tools := NewToolSet(store, "worker")
	tools.SetTaskID(task.ID)

	write := func(it factItem) int64 {
		id, err := tools.recordOneFact(it, 0)
		if err != nil {
			t.Fatalf("recordOneFact: %v", err)
		}
		return id
	}
	guestNegative := write(factItem{
		Summary:   "admin 接口不可达",
		ClaimType: factClaimTypeNegative, ClaimScope: factClaimScopeActorLimited,
		Actor:      &factActor{Role: "guest", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/admin", Method: "GET", ParameterClass: "query"},
	})
	guestPayload := findFactPayload(t, store, guestNegative)
	if guestPayload["state_key"] == "" {
		t.Fatal("guest negative missing state_key")
	}

	// 另一 actor（admin）的 positive 反例：state_key 不同，不能误失效 guest 结论。
	write(factItem{
		Summary:   "admin 使用 session B 返回 200",
		ClaimType: factClaimTypePositive, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "admin", AuthState: "session_b"},
		Conditions: &factConditions{Endpoint: "/admin", Method: "GET", ParameterClass: "query"},
	})
	if st := factValidityStatus(findFactPayload(t, store, guestNegative)); st == "stale" {
		t.Fatalf("different actor positive wrongly invalidated guest negative: %s", st)
	}
	overview := tools.graphOverviewData()
	recent, _ := overview["recent_facts"].([]map[string]any)
	guestVisible, adminVisible := false, false
	for _, item := range recent {
		if item["id"] == guestNegative {
			guestVisible = true
		}
		if s, _ := item["summary"].(string); strings.Contains(s, "session B") {
			adminVisible = true
		}
	}
	if !guestVisible || !adminVisible {
		t.Fatalf("different-actor conclusions should be presented side by side: %#v", recent)
	}

	// 同一 actor 同一条件出现 positive 反例：旧 negative 转 stale、写审计、从
	// recent_facts 折叠到 facts_pending_review，但仍可通过 list_facts 检索。
	counter := write(factItem{
		Summary:   "guest 同一条件下返回 200",
		ClaimType: factClaimTypePositive, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "guest", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/admin", Method: "GET", ParameterClass: "query"},
	})
	guestPayload = findFactPayload(t, store, guestNegative)
	if factValidityStatus(guestPayload) != "stale" {
		t.Fatalf("same actor counterexample did not mark negative stale: %#v", guestPayload["validity"])
	}
	validity, _ := guestPayload["validity"].(map[string]any)
	if validity["stale_reason"] == "" || validity["stale_by_fact_id"] != float64(counter) {
		t.Fatalf("stale provenance missing: %#v", validity)
	}
	overview = tools.graphOverviewData()
	recent, _ = overview["recent_facts"].([]map[string]any)
	for _, item := range recent {
		if item["id"] == guestNegative {
			t.Fatalf("stale fact still in recent_facts: %#v", recent)
		}
	}
	pending, _ := overview["facts_pending_review"].([]map[string]any)
	foundPending := false
	for _, item := range pending {
		if item["id"] == guestNegative {
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatalf("stale fact not folded into facts_pending_review: %#v", overview["facts_pending_review"])
	}
	if note, _ := overview["facts_pending_review_note"].(string); !strings.Contains(note, "待复核") {
		t.Fatalf("pending review note missing: %q", note)
	}
	// 仍可检索（list_facts q）。
	search := callReadJSON(t, tools.listFacts(), `{"q":"admin 接口不可达"}`).(map[string]any)
	facts, _ := search["facts"].([]any)
	foundSearchable := false
	for _, raw := range facts {
		if item, _ := raw.(map[string]any); item["id"] == float64(guestNegative) {
			foundSearchable = true
		}
	}
	if !foundSearchable {
		t.Fatalf("stale fact not searchable via list_facts: %#v", search)
	}
	// 审计活动。
	acts, _, err := store.ActivityList(nil, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	auditFound := false
	for _, a := range acts {
		if a.Tool == "memory_invalidation" && a.NodeID != nil && *a.NodeID == guestNegative {
			auditFound = true
		}
	}
	if !auditFound {
		t.Fatal("memory invalidation audit activity missing")
	}

	// 触发条件②：目标 version_hash 变化使旧 negative 失效。
	verNegative := write(factItem{
		Summary:   "v1 下不可访问",
		ClaimType: factClaimTypeNegative, ClaimScope: factClaimScopeActorLimited,
		Actor:      &factActor{Role: "anonymous", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/versioned", Method: "GET"},
		Validity:   &factValidity{TargetVersionHash: "sha256:v1"},
	})
	write(factItem{
		Summary:   "v2 下返回 200",
		ClaimType: factClaimTypePositive, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "admin", AuthState: "authenticated"},
		Conditions: &factConditions{Endpoint: "/other", Method: "GET"},
		Validity:   &factValidity{TargetVersionHash: "sha256:v2"},
	})
	if st := factValidityStatus(findFactPayload(t, store, verNegative)); st != "stale" {
		t.Fatalf("version hash change did not stale old negative: %s", st)
	}

	// 触发条件③：Planner 卡住要求复核旧结论。
	remaining := write(factItem{
		Summary:   "另一条否定结论",
		ClaimType: factClaimTypeNegative, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "guest", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/review-me", Method: "GET"},
	})
	marked, err := MarkNegativeFactsForPlannerReview(store, "planner_stuck_test")
	if err != nil || marked < 1 {
		t.Fatalf("MarkNegativeFactsForPlannerReview: marked=%d err=%v", marked, err)
	}
	if st := factValidityStatus(findFactPayload(t, store, remaining)); st != "stale" {
		t.Fatalf("planner review did not stale negative: %s", st)
	}

	// Planner trigger 渲染包含高优绩效门与 kill_work 建议。
	text := renderTriggers(store, []TriggerEvent{{
		Kind: "progress_stalled", IntentID: 99, Priority: "high",
		Detail: fmt.Sprintf("no progress; resume condition: keep facts at %s", time.Now().Format(time.RFC3339)),
	}})
	if !strings.Contains(text, "高优绩效门") || !strings.Contains(text, "kill_work") {
		t.Fatalf("progress_stalled trigger render missing kill_work guidance: %s", text)
	}
}
