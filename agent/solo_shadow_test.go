package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

func toolNamesOf(tools []actool.CoreTool) map[string]bool {
	out := map[string]bool{}
	for _, tool := range tools {
		if tool != nil {
			out[tool.Name()] = true
		}
	}
	return out
}

func TestShadowSoloSchemaPromptAndToolGating(t *testing.T) {
	t.Setenv("GHOUL_ORG_SHADOW_SOLO", "false")
	t.Setenv("ARTEX_ORG_SHADOW_SOLO", "")
	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "false")
	t.Setenv("ARTEX_ORG_SCOUT_ROUTING", "")
	t.Setenv("GHOUL_ORG_BOUNDED_BRANCH", "false")
	t.Setenv("ARTEX_ORG_BOUNDED_BRANCH", "")

	ts := NewToolSet(nil, "planner")
	if toolNamesOf(ts.PlannerTools())["spawn_shadow_solo"] {
		t.Fatal("flag-off planner tools unexpectedly include spawn_shadow_solo")
	}
	if sys := plannerSystem("synthetic goal", "/data", "/work"); strings.Contains(sys, "Shadow Solo") || strings.Contains(sys, "spawn_shadow_solo") {
		t.Fatal("flag-off planner system unexpectedly mentions Shadow Solo")
	}
	text, isErr := callToolText(t, ts.spawnShadowSolo(), `{}`)
	if !isErr {
		t.Fatalf("flag-off spawn tool should be refused: %s", text)
	}
	for _, seed := range BuiltinToolSeeds() {
		if seed.Key == "spawn_shadow_solo" {
			t.Fatalf("flag-off tool catalog unexpectedly seeds spawn_shadow_solo: %+v", seed)
		}
	}

	t.Setenv("GHOUL_ORG_SHADOW_SOLO", "true")
	if !toolNamesOf(ts.PlannerTools())["spawn_shadow_solo"] {
		t.Fatal("flag-on planner tools missing spawn_shadow_solo")
	}
	props := schemaProps(t, ts.spawnShadowSolo())
	for _, key := range []string{"target_intent_id", "goal_id", "subset", "max_duration_s"} {
		if _, exists := props[key]; !exists {
			t.Fatalf("spawn_shadow_solo schema missing %s", key)
		}
	}
	sys := plannerSystem("synthetic goal", "/data", "/work")
	for _, want := range []string{"Shadow Solo 双保险纪律", "spawn_shadow_solo", "20%", "30%", "同一时刻最多 1 个"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("flag-on planner system missing %q", want)
		}
	}
	if !defaultUnbound["spawn_shadow_solo"] {
		t.Fatal("spawn_shadow_solo must be defaultUnbound")
	}
	foundSeed := false
	for _, seed := range BuiltinToolSeeds() {
		if seed.Key != "spawn_shadow_solo" {
			continue
		}
		foundSeed = true
		if len(seed.Agents) != 0 {
			t.Fatalf("defaultUnbound spawn_shadow_solo must seed empty agents: %+v", seed.Agents)
		}
	}
	if !foundSeed {
		t.Fatal("flag-on tool catalog missing spawn_shadow_solo seed")
	}
}

func TestShadowSoloBudgetClampAndIsolationHelpers(t *testing.T) {
	if got := shadowSoloBudgetCap(10000, 50000, true); got != 2000 {
		t.Fatalf("min(20%% consumed,30%% remaining)=%d want 2000", got)
	}
	if got := shadowSoloBudgetCap(10000, 4000, true); got != 1200 {
		t.Fatalf("remaining cap binding=%d want 1200", got)
	}
	if got := shadowSoloBudgetCap(0, 10000, true); got != 3000 {
		t.Fatalf("remaining-only cap=%d want 3000", got)
	}
	if got := shadowSoloBudgetCap(10000, 0, false); got != 2000 {
		t.Fatalf("consumed-only cap=%d want 2000", got)
	}
	if got := shadowSoloBudgetCap(0, 0, false); got != ShadowSoloFallbackCapTokens {
		t.Fatalf("fallback cap=%d want %d", got, ShadowSoloFallbackCapTokens)
	}

	shadow := &db.Node{ID: 11, Payload: json.RawMessage(`{"summary":"shadow_solo：subset","shadow_solo":true,"shadow_budget_cap_tokens":1234,"shadow_max_duration_s":300,"shadow_of_intent_id":5,"shadow_goal_id":6,"shadow_subset":"subset"}`)}
	meta, ok := parseShadowSoloMeta(shadow)
	if !ok || meta.BudgetCapTokens != 1234 || meta.MaxDurationS != 300 || meta.TargetIntentID != 5 || meta.GoalID != 6 || meta.Subset != "subset" {
		t.Fatalf("shadow meta parse wrong: ok=%v meta=%+v", ok, meta)
	}
	normal := &db.Node{ID: 12, Payload: json.RawMessage(`{"summary":"normal"}`)}
	if _, ok := parseShadowSoloMeta(normal); ok {
		t.Fatal("normal intent parsed as Shadow Solo")
	}
	if maxTurns, dur := clampShadowSoloRunBudget(shadow, 80, time.Hour); maxTurns != 80 || dur != 300*time.Second {
		t.Fatalf("shadow duration not clamped: turns=%d dur=%v", maxTurns, dur)
	}
	if maxTurns, dur := clampShadowSoloRunBudget(shadow, 80, 100*time.Second); maxTurns != 80 || dur != 100*time.Second {
		t.Fatalf("tighter existing timeout not preserved: turns=%d dur=%v", maxTurns, dur)
	}
	if maxTurns, dur := clampShadowSoloRunBudget(normal, 80, time.Hour); maxTurns != 80 || dur != time.Hour {
		t.Fatalf("normal intent timeout changed: turns=%d dur=%v", maxTurns, dur)
	}

	ctxShadow := renderWorkerIntentContext(shadow, "")
	for _, want := range []string{"Shadow Solo 双保险纪律", "独立 Shadow Solo", "1234", "300 秒", "只读检索入口", "去重合并"} {
		if !strings.Contains(ctxShadow, want) {
			t.Fatalf("shadow worker context missing %q: %s", want, ctxShadow)
		}
	}
	if ctxNormal := renderWorkerIntentContext(normal, ""); strings.Contains(ctxNormal, "Shadow Solo 双保险纪律") {
		t.Fatalf("normal worker context unexpectedly got shadow guidance: %s", ctxNormal)
	}

	// Shadow Solo budget stop must not affect another (main) worker's tools.
	probe := writeTool("probe", "probe", obj(map[string]any{}), func(context.Context, json.RawMessage) (actool.Result, error) {
		return actool.Text("ok"), nil
	})
	writeback := writeTool("record_fact", "record", obj(map[string]any{}), func(context.Context, json.RawMessage) (actool.Result, error) {
		return actool.Text("recorded"), nil
	})
	shadowBudget := newBranchTokenBudget(50, 0)
	mainBudget := newBranchTokenBudget(1000, 0)
	shadowTools := wrapTokenBudgetCap([]actool.CoreTool{probe, writeback}, shadowBudget, "shadow_solo")
	mainTools := wrapBranchTokenBudget([]actool.CoreTool{probe}, mainBudget)
	shadowBudget.addUsage(llm.Usage{InputTokens: 40, OutputTokens: 20})
	if text, isErr := callToolText(t, shadowTools[0], `{}`); !isErr || !strings.Contains(text, "shadow_solo token cap") {
		t.Fatalf("shadow probe over budget not blocked: %s", text)
	}
	if text, isErr := callToolText(t, shadowTools[1], `{}`); isErr || text != "recorded" {
		t.Fatalf("shadow writeback blocked after cap: %s", text)
	}
	if text, isErr := callToolText(t, mainTools[0], `{}`); isErr || text != "ok" {
		t.Fatalf("main worker tool affected by shadow budget stop: %s", text)
	}
}

func TestShadowSoloDispatchContextDedupAndTrigger(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_ORG_SHADOW_SOLO", "true")
	t.Setenv("ARTEX_ORG_SHADOW_SOLO", "")
	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "false")
	t.Setenv("ARTEX_ORG_SCOUT_ROUTING", "")
	t.Setenv("GHOUL_ORG_BOUNDED_BRANCH", "false")
	t.Setenv("ARTEX_ORG_BOUNDED_BRANCH", "")
	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "false")
	t.Setenv("ARTEX_EXPLORATION_HYPOTHESIS_V2", "")

	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("shadow-%d.example.test", suffix)
	assetID, err := d.Assets().UpsertRootDomain(db.UpsertRootDomainReq{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Assets().DeleteByIDs([]int64{assetID}) })

	task, err := d.CreateTask("shadow solo", "obtain admin access through authorized bug", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	if _, err := d.Assets().AddAgentScope(task.ID, "root_domain", domain, "synthetic shadow scope", "manual"); err != nil {
		t.Fatal(err)
	}
	store := d.Exploration(task.ExplorationID)
	goalID, err := store.AddNode(db.KindGoal, map[string]any{"text": "obtain admin access"}, 0, "open", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	mainIntent, err := store.AddIntent(map[string]any{"summary": "mainline exploit path"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	staleFact, err := store.AddNode(db.KindFact, map[string]any{
		"summary":    "STALE_NEGATIVE_MARKER: mainline says admin endpoint unreachable",
		"claim_type": "negative",
		"validity":   map[string]any{"status": "stale"},
	}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	negativeFact, err := store.AddNode(db.KindFact, map[string]any{
		"summary":    "NEGATIVE_OTHER_MARKER: mainline failed injection attempt",
		"claim_type": "negative",
	}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	positiveFact, err := store.AddNode(db.KindFact, map[string]any{
		"summary":    "POSITIVE_BASE_MARKER: login form uses JWT",
		"confidence": "observed",
	}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = staleFact
	_ = negativeFact
	_ = positiveFact

	plannerTools := NewToolSet(store, "planner")
	plannerTools.SetTaskID(task.ID)
	plannerTools.SetAssetStore(d.Assets(), d.Companies())
	plannerTools.portfolioBudget = &BudgetState{
		Task:       Budget{Tokens: 10000, Turns: Unlimited, CostMicros: Unlimited},
		Remaining:  Budget{Tokens: 8000, Turns: Unlimited, CostMicros: Unlimited},
		Restricted: true, Dispatch: true, Plan: true,
	}
	spawnInput, _ := json.Marshal(map[string]any{
		"target_intent_id": mainIntent,
		"goal_id":          goalID,
		"subset":           "独立的认证链复核",
	})
	text, isErr := callToolText(t, plannerTools.spawnShadowSolo(), string(spawnInput))
	if isErr {
		t.Fatalf("spawn_shadow_solo rejected: %s", text)
	}
	var spawned map[string]any
	if err := json.Unmarshal([]byte(text), &spawned); err != nil {
		t.Fatalf("spawn result JSON: %v (%s)", err, text)
	}
	shadowID := int64(spawned["intent_id"].(float64))
	if shadowID <= 0 || spawned["shadow_solo"] != true || spawned["budget_cap_tokens"] != float64(400) || spawned["max_duration_s"] != float64(ShadowSoloDefaultMaxDurationS) {
		t.Fatalf("spawn result wrong: %#v", spawned)
	}
	shadowNode, err := store.GetNode(shadowID)
	if err != nil || shadowNode == nil {
		t.Fatalf("shadow intent missing: %v", err)
	}
	meta, ok := parseShadowSoloMeta(shadowNode)
	if !ok || meta.BudgetCapTokens != 400 || meta.MaxDurationS != ShadowSoloDefaultMaxDurationS || meta.TargetIntentID != mainIntent || meta.GoalID != goalID || !strings.Contains(meta.Subset, "认证链") {
		t.Fatalf("stored shadow meta wrong: ok=%v meta=%+v", ok, meta)
	}
	// Second concurrent spawn must be refused (max 1 active Shadow Solo).
	if text, isErr := callToolText(t, plannerTools.spawnShadowSolo(), `{}`); !isErr || (!strings.Contains(text, "最多 1 个") && !strings.Contains(text, "已有活跃 Shadow Solo")) {
		t.Fatalf("duplicate Shadow Solo spawn was not refused: %s", text)
	}
	activeShadows := 0
	intents, _ := store.ListByKind(db.KindIntent, 50)
	for _, n := range intents {
		if _, ok := parseShadowSoloMeta(n); ok && branchIntentActive(n.State) {
			activeShadows++
		}
	}
	if activeShadows != 1 {
		t.Fatalf("active shadow solo count=%d want 1", activeShadows)
	}

	// Clean first-turn context: goal/scope/positive fact index + read-only history
	// entry, with NO stale or failed negative conclusions from the mainline.
	workerTools := NewToolSet(store, "worker")
	workerTools.SetTaskID(task.ID)
	workerTools.SetAssetStore(d.Assets(), d.Companies())
	overview := workerTools.shadowSoloOverviewData()
	rawOverview, _ := json.Marshal(overview)
	for _, forbidden := range []string{"STALE_NEGATIVE_MARKER", "NEGATIVE_OTHER_MARKER", "recent_facts", "open_intents", "hints", "findings", "recent_done_intents"} {
		if strings.Contains(string(rawOverview), forbidden) {
			t.Fatalf("shadow clean context leaked %q: %s", forbidden, rawOverview)
		}
	}
	for _, want := range []string{"POSITIVE_BASE_MARKER", "root_domain", "obtain admin access through authorized bug", "search_all_worker_traces", "get_worker_trace", "shadow_solo_clean_context"} {
		if !strings.Contains(string(rawOverview), want) {
			t.Fatalf("shadow clean context missing %q: %s", want, rawOverview)
		}
	}
	rendered := renderShadowSoloOverview(overview)
	if !strings.Contains(rendered, "Shadow Solo 独立上下文") || strings.Contains(rendered, "STALE_NEGATIVE_MARKER") || strings.Contains(rendered, "NEGATIVE_OTHER_MARKER") {
		t.Fatalf("rendered shadow overview wrong: %s", rendered)
	}
	ctxShadow := renderWorkerIntentContext(shadowNode, "")
	if !strings.Contains(ctxShadow, "Shadow Solo 双保险纪律") || !strings.Contains(ctxShadow, "shadow_solo") || strings.Contains(ctxShadow, "STALE_NEGATIVE_MARKER") {
		t.Fatalf("shadow intent context wrong: %s", ctxShadow)
	}

	// Same vulnerability found by mainline and Shadow Solo merges via fingerprint dedup.
	mainWorker := NewToolSet(store, "worker")
	mainWorker.SetTaskID(task.ID)
	mainWorker.SetAssetStore(d.Assets(), d.Companies())
	mainWorker.SetOwnerNode(mainIntent)
	shadowWorker := NewToolSet(store, "worker")
	shadowWorker.SetTaskID(task.ID)
	shadowWorker.SetAssetStore(d.Assets(), d.Companies())
	shadowWorker.SetOwnerNode(shadowID)
	mainFinding, _ := json.Marshal(map[string]any{
		"vulnclass": "sqli", "name": "login SQL injection", "severity": "low",
		"summary":   "mainline confirmed login sqli",
		"evidence":  "curl http://example.test/login HTTP/1.1 200 OK main proof",
		"intent_id": mainIntent, "asset_ids": []int64{assetID},
	})
	if text, isErr := callToolText(t, mainWorker.addFinding(), string(mainFinding)); isErr || !strings.Contains(text, "finding recorded:") {
		t.Fatalf("mainline finding rejected: %s", text)
	}
	shadowFinding, _ := json.Marshal(map[string]any{
		"vulnclass": "sqli", "name": "login SQL injection", "severity": "low",
		"summary":   "shadow solo also confirmed login sqli",
		"evidence":  "curl http://example.test/login HTTP/1.1 200 OK shadow proof",
		"intent_id": shadowID, "asset_ids": []int64{assetID},
	})
	text, isErr = callToolText(t, shadowWorker.addFinding(), string(shadowFinding))
	if isErr || !strings.Contains(text, "finding recorded:") || !strings.Contains(text, "merged_duplicate") {
		t.Fatalf("shadow duplicate finding not merged: %s", text)
	}
	findings, _ := store.ListByKind(db.KindFinding, 20)
	if len(findings) != 1 {
		t.Fatalf("duplicate finding inflated node count: %d", len(findings))
	}
	var findingTotal int
	if err := d.QueryRow(`SELECT count(*) FROM findings WHERE task_id=$1`, task.ID).Scan(&findingTotal); err != nil {
		t.Fatal(err)
	}
	if findingTotal != 1 {
		t.Fatalf("duplicate finding inflated findings table: %d", findingTotal)
	}

	// Deterministic trigger: 2 consecutive planner cycles with no goal progress and
	// high active duplicate intent rate; goal progress resets the tracker.
	triggerTask, err := d.CreateTask("shadow trigger", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(triggerTask.ID) })
	triggerStore := d.Exploration(triggerTask.ExplorationID)
	triggerGoal, err := triggerStore.AddNode(db.KindGoal, map[string]any{"text": "synthetic goal"}, 0, "open", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if _, err := triggerStore.AddIntent(map[string]any{"summary": "same duplicate probe"}, 5, nil, "planner"); err != nil {
			t.Fatal(err)
		}
	}
	tracker := NewShadowSoloTriggerTracker(DefaultShadowSoloTriggerConfig())
	if trig, _ := tracker.Observe(triggerStore.ID(), triggerStore); trig {
		t.Fatal("Shadow Solo trigger fired on first planner cycle")
	}
	trig, why := tracker.Observe(triggerStore.ID(), triggerStore)
	if !trig || !strings.Contains(why, "连续") || !strings.Contains(why, "重复率") {
		t.Fatalf("Shadow Solo trigger did not fire after K=2 no-progress cycles: trig=%v why=%q", trig, why)
	}
	if trig, _ := tracker.Observe(triggerStore.ID(), triggerStore); trig {
		t.Fatal("Shadow Solo trigger repeated within the same no-progress epoch")
	}
	if err := triggerStore.SetNodeState(triggerGoal, "met"); err != nil {
		t.Fatal(err)
	}
	if trig, _ := tracker.Observe(triggerStore.ID(), triggerStore); trig {
		t.Fatal("Shadow Solo trigger did not reset after goal progress")
	}
}
