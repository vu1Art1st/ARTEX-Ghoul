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

func TestFactStateKeyDeterministicAndActorScoped(t *testing.T) {
	mk := func(role, auth, endpoint, param string) string {
		return factStateKey(endpoint, "GET", role, auth, []string{"logged_in", "no_waf"}, "waf-off", param)
	}
	anon := mk("anonymous", "no_cookie", "/api/export", "id")
	anonAgain := mk("anonymous", "no_cookie", "/api/export", "id")
	admin := mk("admin", "authenticated", "/api/export", "id")
	if anon != anonAgain {
		t.Fatalf("state_key not deterministic: %s vs %s", anon, anonAgain)
	}
	if anon == admin {
		t.Fatal("different actor/auth must not share a state_key")
	}
	if anon == mk("anonymous", "no_cookie", "/api/export", "filename") {
		t.Fatal("different parameter_class must not share a state_key")
	}
	if anon == mk("anonymous", "no_cookie", "/api/other", "id") {
		t.Fatal("different endpoint must not share a state_key")
	}
	if anon == factStateKey("/api/export", "GET", "anonymous", "no_cookie", []string{"logged_in"}, "waf-off", "id") {
		t.Fatal("different preconditions must not share a state_key")
	}
}

func TestBuildUntestedFrontierSummaryKeepsCountsAndActorDimension(t *testing.T) {
	assets := []db.CoverageAsset{
		{ID: 1, Type: "service", Label: "https://a.example.com"},
		{ID: 2, Type: "endpoint", Label: "https://a.example.com/api/export"},
	}
	intents := []db.CoverageIntentRecord{
		{ID: 11, State: "done", Payload: mustPayload(map[string]any{"dimension": "authz", "summary": "authz test"}), AssetIDs: []int64{1}, Yields: 1},
	}
	m := BuildCoverageMatrix(assets, intents, nil)
	beforeCells := append([]CoverageCell(nil), m.Cells...)

	summary := buildUntestedFrontierSummary(m, []string{"admin", "anonymous"}, 10)
	if summary == nil {
		t.Fatal("summary is nil")
	}
	if summary["note"] != untestedFrontierNote {
		t.Fatalf("note=%v", summary["note"])
	}
	if !strings.Contains(untestedFrontierNote, "目标达成仅表示找到一条通路") {
		t.Fatalf("note text changed: %q", untestedFrontierNote)
	}
	counts, ok := summary["untested_dimension_counts"].(map[string]int)
	if !ok || len(counts) == 0 {
		t.Fatalf("dimension counts missing: %#v", summary["untested_dimension_counts"])
	}
	top, ok := summary["top_cells"].([]map[string]any)
	if !ok || len(top) > 10 || len(top) == 0 {
		t.Fatalf("top_cells invalid: %#v", summary["top_cells"])
	}
	seenActor := map[string]bool{}
	for _, c := range top {
		actor, _ := c["actor"].(string)
		if actor == "" {
			t.Fatalf("top cell missing actor dimension: %#v", c)
		}
		seenActor[actor] = true
	}
	if !seenActor["admin"] || !seenActor["anonymous"] {
		t.Fatalf("actor dimension not represented: %#v", seenActor)
	}
	// 只读：矩阵计数不能被摘要构建虚增或改写。
	if len(m.Cells) != len(beforeCells) {
		t.Fatalf("cells mutated: %d -> %d", len(beforeCells), len(m.Cells))
	}
	for i := range m.Cells {
		if m.Cells[i] != beforeCells[i] {
			t.Fatalf("cell mutated at %d: %+v -> %+v", i, beforeCells[i], m.Cells[i])
		}
	}
}

func TestGoalModeUntestedFrontierSummaryAndStateKey(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "true")
	t.Setenv("GHOUL_EXPLORATION_FRONTIER_GOAL", "true")
	t.Setenv("ARTEX_EXPLORATION_HYPOTHESIS_V2", "")
	t.Setenv("ARTEX_EXPLORATION_FRONTIER_GOAL", "")

	task, err := d.CreateTask("goal frontier", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	assets := d.Assets()
	host := fmt.Sprintf("g32-%d.invalid", time.Now().UnixNano())
	assetID, err := assets.UpsertRootDomain(db.UpsertRootDomainReq{Domain: host, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = assets.DeleteByIDs([]int64{assetID}) })

	store := d.Exploration(task.ExplorationID)
	intent, err := store.AddIntent(map[string]any{"summary": "probe export endpoint"}, 1, []int64{assetID}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	intentRaw, _ := json.Marshal(intent)
	tools := NewToolSet(store, "worker")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(assets, d.Companies())

	writeFact := func(it factItem) map[string]any {
		it.IntentID = intentRaw
		id, err := tools.recordOneFact(it, intent)
		if err != nil {
			t.Fatalf("recordOneFact: %v", err)
		}
		node, err := store.GetNode(id)
		if err != nil || node == nil {
			t.Fatalf("GetNode(%d): %v", id, err)
		}
		var payload map[string]any
		if err := json.Unmarshal(node.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}

	anonPayload := writeFact(factItem{
		Summary:   "返回 403",
		ClaimType: factClaimTypeNegative, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "anonymous", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/api/export", Method: "GET", ParameterClass: "query"},
	})
	adminPayload := writeFact(factItem{
		Summary:   "返回 200",
		ClaimType: factClaimTypePositive, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "admin", AuthState: "authenticated"},
		Conditions: &factConditions{Endpoint: "/api/export", Method: "GET", ParameterClass: "query"},
	})
	anonKey, _ := anonPayload["state_key"].(string)
	adminKey, _ := adminPayload["state_key"].(string)
	if anonKey == "" || adminKey == "" {
		t.Fatalf("state_key missing: anon=%#v admin=%#v", anonPayload["state_key"], adminPayload["state_key"])
	}
	if anonKey == adminKey {
		t.Fatalf("admin 200 and anonymous 403 share state_key %s; B must not cover A", anonKey)
	}
	// 相同 actor/条件再写一次应得到同一 state_key。
	anonAgain := writeFact(factItem{
		Summary:   "再次匿名返回 403",
		ClaimType: factClaimTypeNegative, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "anonymous", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/api/export", Method: "GET", ParameterClass: "query"},
	})
	if anonAgain["state_key"] != anonKey {
		t.Fatalf("same state recomputed different key: %v vs %s", anonAgain["state_key"], anonKey)
	}

	matrixBefore := tools.coverageMatrix()
	if matrixBefore == nil || matrixBefore.Assets == 0 {
		t.Fatalf("coverage matrix unavailable: %#v", matrixBefore)
	}
	beforeCells := append([]CoverageCell(nil), matrixBefore.Cells...)

	overview := tools.graphOverviewData()
	raw, _ := json.Marshal(overview)
	if !strings.Contains(string(raw), "untested_frontier_summary") {
		t.Fatalf("goal-mode overview missing untested_frontier_summary: %s", raw)
	}
	summary, ok := overview["untested_frontier_summary"].(map[string]any)
	if !ok {
		t.Fatalf("summary type: %#v", overview["untested_frontier_summary"])
	}
	if summary["note"] != untestedFrontierNote {
		t.Fatalf("summary note=%v", summary["note"])
	}
	actors, _ := summary["actors"].([]string)
	foundAnon, foundAdmin := false, false
	for _, a := range actors {
		foundAnon = foundAnon || a == "anonymous"
		foundAdmin = foundAdmin || a == "admin"
	}
	if !foundAnon || !foundAdmin {
		t.Fatalf("actor dimension missing from summary: %#v", summary["actors"])
	}
	if top, _ := summary["top_cells"].([]map[string]any); len(top) > 10 {
		t.Fatalf("top_cells exceeds 10: %d", len(top))
	}

	// goal_met 完成后：目标达成不等于覆盖完成，非目标分支仍保留为未测，矩阵计数不变。
	if res, err := tools.goalMet().Call(context.Background(), json.RawMessage(`{"reason":"synthetic goal proof"}`), nil); err != nil || res.IsError {
		t.Fatalf("goal_met failed: %v %s", err, res.Flatten())
	}
	overviewAfter := tools.graphOverviewData()
	summaryAfter, ok := overviewAfter["untested_frontier_summary"].(map[string]any)
	if !ok {
		t.Fatalf("summary disappeared after goal_met: %#v", overviewAfter["untested_frontier_summary"])
	}
	if summaryAfter["note"] != untestedFrontierNote {
		t.Fatalf("note changed after goal_met: %v", summaryAfter["note"])
	}
	if topAfter, _ := summaryAfter["top_cells"].([]map[string]any); len(topAfter) == 0 {
		t.Fatalf("non-goal branches vanished after goal_met: %#v", summaryAfter["top_cells"])
	}
	matrixAfter := tools.coverageMatrix()
	if matrixAfter == nil || len(matrixAfter.Cells) != len(beforeCells) {
		t.Fatalf("CoverageMatrix inflated after goal_met: before=%d after=%#v", len(beforeCells), matrixAfter)
	}
	for i := range matrixAfter.Cells {
		if matrixAfter.Cells[i] != beforeCells[i] {
			t.Fatalf("CoverageMatrix cell changed after goal_met at %d: %+v -> %+v", i, beforeCells[i], matrixAfter.Cells[i])
		}
	}
	if matrixAfter.UntestedAssets != matrixBefore.UntestedAssets || matrixAfter.Tested != matrixBefore.Tested {
		t.Fatalf("CoverageMatrix counts changed: before untested=%d tested=%d after untested=%d tested=%d",
			matrixBefore.UntestedAssets, matrixBefore.Tested, matrixAfter.UntestedAssets, matrixAfter.Tested)
	}

	// 开关关闭：不再注入 untested_frontier_summary。
	t.Setenv("GHOUL_EXPLORATION_FRONTIER_GOAL", "false")
	offOverview := tools.graphOverviewData()
	if _, exists := offOverview["untested_frontier_summary"]; exists {
		t.Fatalf("flag-off overview unexpectedly has untested_frontier_summary: %#v", offOverview["untested_frontier_summary"])
	}
}
