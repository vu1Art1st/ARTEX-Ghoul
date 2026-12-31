package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

func branchTestBudget(remaining int64) *BudgetState {
	return &BudgetState{
		Task:       Budget{Tokens: 2000, Turns: Unlimited, CostMicros: Unlimited},
		Remaining:  Budget{Tokens: remaining, Turns: Unlimited, CostMicros: Unlimited},
		Restricted: true, Dispatch: true, Plan: true,
	}
}

func TestBoundedBranchSchemaAndPromptFlagGating(t *testing.T) {
	t.Setenv("GHOUL_ORG_BOUNDED_BRANCH", "false")
	t.Setenv("ARTEX_ORG_BOUNDED_BRANCH", "")
	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "false")
	t.Setenv("ARTEX_ORG_SCOUT_ROUTING", "")

	ts := NewToolSet(nil, "planner")
	branchKeys := []string{"branch_of", "divergence_axis", "budget_cap_tokens", "max_duration_s", "noise_policy"}
	offAdd := schemaProps(t, ts.addIntent())
	offReview := schemaProps(t, ts.addReviewIntent())
	for _, key := range branchKeys {
		if _, exists := offAdd[key]; exists {
			t.Fatalf("flag-off add_intent schema unexpectedly advertises %s", key)
		}
		if _, exists := offReview[key]; exists {
			t.Fatalf("flag-off add_review_intent schema unexpectedly advertises %s", key)
		}
	}
	if sys := plannerSystem("synthetic goal", "/data", "/work"); strings.Contains(sys, "有界分支并行纪律") || strings.Contains(sys, "branch_of") {
		t.Fatal("flag-off planner system unexpectedly mentions bounded branch")
	}
	payload := map[string]any{}
	if err := ts.applyBoundedBranchPayload(payload, intentItem{Summary: "branch", BranchOf: 1, DivergenceAxis: "auth_bypass", BudgetCapTokens: 100}); err != nil {
		t.Fatalf("flag-off branch payload should be ignored: %v", err)
	}
	if len(payload) != 0 {
		t.Fatalf("flag-off branch payload mutated: %#v", payload)
	}

	t.Setenv("GHOUL_ORG_BOUNDED_BRANCH", "true")
	onAdd := schemaProps(t, ts.addIntent())
	onReview := schemaProps(t, ts.addReviewIntent())
	for _, key := range branchKeys {
		if _, exists := onAdd[key]; !exists {
			t.Fatalf("flag-on add_intent schema missing %s", key)
		}
		if _, exists := onReview[key]; !exists {
			t.Fatalf("flag-on add_review_intent schema missing %s", key)
		}
	}
	noiseProp, _ := onAdd["noise_policy"].(map[string]any)
	if enum, _ := noiseProp["enum"].([]string); len(enum) != 1 || enum[0] != BranchNoisePolicyDigestOnly {
		t.Fatalf("noise_policy enum wrong: %#v", noiseProp)
	}
	sys := plannerSystem("synthetic goal", "/data", "/work")
	for _, want := range []string{"有界分支并行纪律", "branch_of", "divergence_axis", "budget_cap_tokens", "max_duration_s", "digest_only", "get_worker_trace"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("flag-on planner system missing %q", want)
		}
	}
	if err := ts.applyBoundedBranchPayload(map[string]any{}, intentItem{DivergenceAxis: "auth_bypass", BudgetCapTokens: 100}); err == nil || !strings.Contains(err.Error(), "branch_of") {
		t.Fatalf("branch field without branch_of should be rejected: %v", err)
	}
}

func TestBoundedBranchParseBudgetClampAndGuidance(t *testing.T) {
	branch := &db.Node{ID: 9, Payload: json.RawMessage(`{"summary":"branch","branch_of":42,"divergence_axis":" auth_bypass ","budget_cap_tokens":500,"max_duration_s":60,"noise_policy":"digest_only"}`)}
	meta, ok := parseIntentBranchMeta(branch)
	if !ok || meta.BranchOf != 42 || meta.DivergenceAxis != "auth_bypass" || meta.BudgetCapTokens != 500 || meta.MaxDurationS != 60 || meta.NoisePolicy != BranchNoisePolicyDigestOnly {
		t.Fatalf("branch meta parse wrong: ok=%v meta=%+v", ok, meta)
	}
	normal := &db.Node{ID: 10, Payload: json.RawMessage(`{"summary":"normal"}`)}
	if _, ok := parseIntentBranchMeta(normal); ok {
		t.Fatal("normal intent parsed as branch")
	}
	if maxTurns, dur := clampBoundedBranchRunBudget(branch, 80, time.Hour); maxTurns != 80 || dur != 60*time.Second {
		t.Fatalf("branch duration not clamped: turns=%d dur=%v", maxTurns, dur)
	}
	if maxTurns, dur := clampBoundedBranchRunBudget(branch, 80, 30*time.Second); maxTurns != 80 || dur != 30*time.Second {
		t.Fatalf("tighter worker timeout should be preserved: turns=%d dur=%v", maxTurns, dur)
	}
	if maxTurns, dur := clampBoundedBranchRunBudget(branch, 80, 0); maxTurns != 80 || dur != 60*time.Second {
		t.Fatalf("unlimited worker timeout not clamped: turns=%d dur=%v", maxTurns, dur)
	}
	if maxTurns, dur := clampBoundedBranchRunBudget(normal, 80, time.Hour); maxTurns != 80 || dur != time.Hour {
		t.Fatalf("normal intent timeout changed: turns=%d dur=%v", maxTurns, dur)
	}

	ctxBranch := renderWorkerIntentContext(branch, "")
	for _, want := range []string{"有界分支", "auth_bypass", "token 预算上限 500", "60 秒", "digest_only", "get_worker_trace", "≤500"} {
		if !strings.Contains(ctxBranch, want) {
			t.Fatalf("branch worker context missing %q: %s", want, ctxBranch)
		}
	}
	if ctxNormal := renderWorkerIntentContext(normal, ""); strings.Contains(ctxNormal, "有界分支（bounded branch）纪律") {
		t.Fatalf("normal worker context unexpectedly got branch guidance: %s", ctxNormal)
	}
}

func TestBoundedBranchDigestFactAndFindingHelpers(t *testing.T) {
	rawDetail := "RAWFUZZOUTPUT" + strings.Repeat("X", 200_000)
	rawEvidence := "curl http://example.test/ HTTP/1.1 200 OK " + strings.Repeat("E", 2_000)
	longSummary := "conclusion " + strings.Repeat("S", 1_000)
	payload := map[string]any{
		"summary":          longSummary,
		"original_summary": longSummary,
		"detail":           rawDetail,
		"evidence":         rawEvidence,
		"conditions":       map[string]any{"endpoint": "/api", "method": "GET", "prerequisite": "session"},
		"evidence_refs":    []map[string]any{{"traffic_id": "t-1"}},
	}
	meta := BranchMeta{BranchOf: 42, DivergenceAxis: "auth_bypass", NoisePolicy: BranchNoisePolicyDigestOnly}
	applyBranchDigestToFactPayload(payload, meta, 77)

	summary, _ := payload["summary"].(string)
	if utf8.RuneCountInString(summary) > BranchDigestMaxRunes || !strings.HasSuffix(summary, "…") {
		t.Fatalf("branch summary not truncated to <=%d runes: len=%d", BranchDigestMaxRunes, utf8.RuneCountInString(summary))
	}
	if _, exists := payload["detail"]; exists {
		t.Fatalf("branch fact must not promote raw detail: %#v", payload["detail"])
	}
	if payload["detail_omitted"] != true || payload["detail_omitted_bytes"] != len(rawDetail) || payload["detail_sha256"] == "" {
		t.Fatalf("branch detail omission metadata wrong: %#v", payload)
	}
	evidence, _ := payload["evidence"].(string)
	if utf8.RuneCountInString(evidence) > BranchDigestMaxRunes || payload["evidence_truncated"] != true || payload["evidence_original_sha256"] == "" {
		t.Fatalf("branch evidence not truncated: len=%d payload=%#v", utf8.RuneCountInString(evidence), payload)
	}
	if payload["noise_policy"] != BranchNoisePolicyDigestOnly || payload["digest_only"] != true {
		t.Fatalf("branch digest markers missing: %#v", payload)
	}
	traceRef, _ := payload["trace_ref"].(map[string]any)
	if traceRef["tool"] != "get_worker_trace" || traceRef["intent_id"] != int64(77) {
		t.Fatalf("branch trace_ref wrong: %#v", payload["trace_ref"])
	}
	if payload["conditions"] == nil || payload["evidence_refs"] == nil {
		t.Fatalf("branch structured conditions/evidence_ref must be preserved: %#v", payload)
	}
	if os, _ := payload["original_summary"].(string); utf8.RuneCountInString(os) > BranchDigestMaxRunes {
		t.Fatalf("branch original_summary not truncated: len=%d", utf8.RuneCountInString(os))
	}

	s, e, c, cf := applyBranchDigestFindingFields(longSummary, rawEvidence, longSummary, longSummary)
	for name, val := range map[string]string{"summary": s, "evidence": e, "counterevidence": c, "confidence": cf} {
		if utf8.RuneCountInString(val) > BranchDigestMaxRunes {
			t.Fatalf("branch finding %s not truncated: len=%d", name, utf8.RuneCountInString(val))
		}
	}
}

func TestBoundedBranchTokenBudgetWrapper(t *testing.T) {
	budget := newBranchTokenBudget(100, 0)
	probe := writeTool("probe", "probe", obj(map[string]any{}), func(context.Context, json.RawMessage) (actool.Result, error) {
		return actool.Text("ok"), nil
	})
	writeback := writeTool("record_fact", "record", obj(map[string]any{}), func(context.Context, json.RawMessage) (actool.Result, error) {
		return actool.Text("recorded"), nil
	})
	wrapped := wrapBranchTokenBudget([]actool.CoreTool{probe, writeback}, budget)
	budget.addUsage(llm.Usage{InputTokens: 60, OutputTokens: 10})
	if text, isErr := callToolText(t, wrapped[0], `{}`); isErr || text != "ok" {
		t.Fatalf("probe under token cap failed: %s", text)
	}
	budget.addUsage(llm.Usage{InputTokens: 20, OutputTokens: 20}) // total=110 >= cap=100
	if !budget.exceeded() {
		t.Fatal("branch budget should be exceeded")
	}
	if text, isErr := callToolText(t, wrapped[0], `{}`); !isErr || !strings.Contains(text, "branch token cap") {
		t.Fatalf("probe over token cap not blocked: %s", text)
	}
	if text, isErr := callToolText(t, wrapped[1], `{}`); isErr || text != "recorded" {
		t.Fatalf("writeback blocked after branch token cap: %s", text)
	}
	if got := wrapBranchTokenBudget([]actool.CoreTool{probe}, nil); len(got) != 1 {
		t.Fatal("nil branch budget should not wrap tools")
	}
}

func TestBoundedBranchIntentLimitsAndDigestOverview(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_ORG_BOUNDED_BRANCH", "true")
	t.Setenv("ARTEX_ORG_BOUNDED_BRANCH", "")
	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "false")
	t.Setenv("ARTEX_ORG_SCOUT_ROUTING", "")
	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "false")
	t.Setenv("ARTEX_EXPLORATION_HYPOTHESIS_V2", "")

	task, err := d.CreateTask("bounded branch", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	parentGoal, err := store.AddNode(db.KindGoal, map[string]any{"text": "synthetic goal"}, 0, "open", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	parentIntent, err := store.AddIntent(map[string]any{"summary": "parent intent"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	tools := NewToolSet(store, "planner")
	tools.SetTaskID(task.ID)
	tools.portfolioBudget = branchTestBudget(1200)

	addBranch := func(branchOf int64, axis string, capTokens, maxDuration int64) (string, bool) {
		in := map[string]any{"summary": "branch " + axis, "branch_of": branchOf, "divergence_axis": axis, "max_duration_s": maxDuration}
		if capTokens > 0 {
			in["budget_cap_tokens"] = capTokens
		}
		if axis != "no_cap" {
			in["noise_policy"] = BranchNoisePolicyDigestOnly
		}
		raw, _ := json.Marshal(in)
		return callToolText(t, tools.addIntent(), string(raw))
	}

	// Three distinct-axis branches under the same parent are accepted.
	for i, axis := range []string{"auth_bypass", "file_upload", "ssrf"} {
		if text, isErr := addBranch(parentGoal, axis, 300, 120); isErr || !strings.Contains(text, "intent created:") {
			t.Fatalf("branch %d rejected: %s", i+1, text)
		}
	}
	intents, _ := store.ListByKind(db.KindIntent, 50)
	if len(intents) != 4 { // parent intent + 3 branches
		t.Fatalf("intents=%d want 4", len(intents))
	}
	var firstBranchID int64
	for _, n := range intents {
		if n.ID == parentIntent {
			continue
		}
		if n.State == "open" && firstBranchID == 0 {
			firstBranchID = n.ID
		}
		var p map[string]any
		_ = json.Unmarshal(n.Payload, &p)
		axis, _ := p["divergence_axis"].(string)
		if axis == "" {
			continue
		}
		if p["branch_of"] != float64(parentGoal) || p["noise_policy"] != BranchNoisePolicyDigestOnly || p["budget_cap_tokens"] != float64(300) || p["max_duration_s"] != float64(120) {
			t.Fatalf("branch payload wrong: %#v", p)
		}
	}
	if overview := tools.graphOverviewData(); !strings.Contains(fmt.Sprint(overview["open_intents"]), "divergence_axis") || !strings.Contains(fmt.Sprint(overview["open_intents"]), "branch_of") {
		t.Fatalf("graphOverview open_intents lost branch metadata: %#v", overview["open_intents"])
	}

	// Fourth active branch under the same parent is refused even with a new axis.
	if text, isErr := addBranch(parentGoal, "xss", 100, 60); !isErr || !strings.Contains(text, "上限 3") {
		t.Fatalf("fourth sibling branch was not refused: %s", text)
	}
	// Duplicate axis under the same parent is refused actionably.
	if text, isErr := addBranch(parentGoal, "auth_bypass", 100, 60); !isErr || (!strings.Contains(text, "同轴") && !strings.Contains(text, "正交")) {
		t.Fatalf("duplicate axis branch was not refused: %s", text)
	}

	// Branch budget reservation: 3*300=900 committed against remaining 1200.
	if text, isErr := addBranch(parentIntent, "credential_chain", 200, 90); isErr || !strings.Contains(text, "intent created:") {
		t.Fatalf("branch within remaining budget rejected: %s", text)
	}
	// Over-budget branch rejected (900+200+200 > 1200).
	if text, isErr := addBranch(parentIntent, "over_budget", 200, 90); !isErr || !strings.Contains(text, "剩余预算") {
		t.Fatalf("over-budget branch was not refused: %s", text)
	}
	// Omitted cap defaults to the remaining reservation (1200-1100=100).
	if text, isErr := addBranch(parentIntent, "no_cap", 0, 30); isErr || !strings.Contains(text, "intent created:") {
		t.Fatalf("default-capped branch rejected: %s", text)
	}
	var totalCaps int64
	var noCapIntent *db.Node
	intents, _ = store.ListByKind(db.KindIntent, 50)
	for _, n := range intents {
		if n.ID == parentIntent {
			continue
		}
		meta, ok := parseIntentBranchMeta(n)
		if !ok {
			continue
		}
		totalCaps += meta.BudgetCapTokens
		if meta.DivergenceAxis == "no_cap" {
			noCapIntent = n
		}
	}
	if totalCaps != 1200 || noCapIntent == nil {
		t.Fatalf("active branch caps total=%d want 1200 (noCap=%v)", totalCaps, noCapIntent != nil)
	}
	if meta, _ := parseIntentBranchMeta(noCapIntent); meta.BudgetCapTokens != 100 || meta.NoisePolicy != BranchNoisePolicyDigestOnly {
		t.Fatalf("default branch cap/policy wrong: %+v", meta)
	}
	// Reservation full: another branch with any positive cap must be refused.
	if text, isErr := addBranch(parentIntent, "full_reserved", 1, 30); !isErr || !strings.Contains(text, "预算") {
		t.Fatalf("branch on fully reserved budget was not refused: %s", text)
	}

	// Branch writeback digest_only: raw 200KB output stays out of graph overview.
	workerTools := NewToolSet(store, "worker")
	workerTools.SetTaskID(task.ID)
	workerTools.SetOwnerNode(firstBranchID)
	rawDetail := "RAWFUZZOUTPUT" + strings.Repeat("X", 200_000)
	rawEvidence := "curl http://example.test/ HTTP/1.1 200 OK " + strings.Repeat("E", 1_500)
	longSummary := "branch conclusion " + strings.Repeat("S", 800)
	factInput, _ := json.Marshal(map[string]any{
		"summary":   longSummary,
		"intent_id": firstBranchID,
		"detail":    rawDetail,
		"evidence":  rawEvidence,
	})
	if text, isErr := callToolText(t, workerTools.recordFact(), string(factInput)); isErr || !strings.Contains(text, "fact recorded:") {
		t.Fatalf("branch record_fact rejected: %s", text)
	}
	facts, _ := store.ListByKind(db.KindFact, 20)
	if len(facts) == 0 {
		t.Fatal("branch fact missing")
	}
	var fp map[string]any
	_ = json.Unmarshal(facts[0].Payload, &fp)
	if sum, _ := fp["summary"].(string); utf8.RuneCountInString(sum) > BranchDigestMaxRunes {
		t.Fatalf("stored branch fact summary too long: %d", utf8.RuneCountInString(sum))
	}
	if _, exists := fp["detail"]; exists || fp["detail_omitted"] != true || fp["detail_omitted_bytes"] != float64(len(rawDetail)) {
		t.Fatalf("stored branch fact kept raw detail: %#v", fp)
	}
	if ev, _ := fp["evidence"].(string); utf8.RuneCountInString(ev) > BranchDigestMaxRunes {
		t.Fatalf("stored branch fact evidence too long: %d", utf8.RuneCountInString(ev))
	}
	if fp["noise_policy"] != BranchNoisePolicyDigestOnly || fp["digest_only"] != true || fp["trace_ref"] == nil {
		t.Fatalf("stored branch fact digest metadata missing: %#v", fp)
	}
	overview := workerTools.graphOverviewData()
	overviewRaw, _ := json.Marshal(overview)
	if strings.Contains(string(overviewRaw), "RAWFUZZOUTPUT") {
		t.Fatal("planner overview leaked raw branch output")
	}
	if len(overviewRaw) > 60_000 {
		t.Fatalf("planner overview unexpectedly large after 200KB branch output: %d bytes", len(overviewRaw))
	}
	recent, _ := overview["recent_facts"].([]map[string]any)
	foundDigest := false
	for _, item := range recent {
		if item["digest_only"] == true && item["trace_ref"] != nil {
			if s, _ := item["summary"].(string); utf8.RuneCountInString(s) <= BranchDigestMaxRunes {
				foundDigest = true
			}
		}
	}
	if !foundDigest {
		t.Fatalf("planner recent_facts missing <=500 rune conclusion + trace_ref: %#v", recent)
	}

	// Branch report_finding is also digest-capped and tagged with trace_ref.
	findingInput, _ := json.Marshal(map[string]any{
		"vulnclass": "sqli",
		"severity":  "low",
		"summary":   longSummary,
		"evidence":  rawEvidence,
		"intent_id": firstBranchID,
	})
	if text, isErr := callToolText(t, workerTools.addFinding(), string(findingInput)); isErr || !strings.Contains(text, "finding recorded:") {
		t.Fatalf("branch report_finding rejected: %s", text)
	}
	findings, _ := store.ListByKind(db.KindFinding, 20)
	if len(findings) != 1 {
		t.Fatalf("branch finding count=%d want 1", len(findings))
	}
	var findPayload map[string]any
	_ = json.Unmarshal(findings[0].Payload, &findPayload)
	if s, _ := findPayload["summary"].(string); utf8.RuneCountInString(s) > BranchDigestMaxRunes {
		t.Fatalf("branch finding summary too long: %d", utf8.RuneCountInString(s))
	}
	evMap, _ := findPayload["evidence"].(map[string]any)
	if poc, _ := evMap["poc"].(string); utf8.RuneCountInString(poc) > BranchDigestMaxRunes {
		t.Fatalf("branch finding evidence too long: %d", utf8.RuneCountInString(poc))
	}
	if findPayload["noise_policy"] != BranchNoisePolicyDigestOnly || findPayload["trace_ref"] == nil {
		t.Fatalf("branch finding digest metadata missing: %#v", findPayload)
	}
	overview = workerTools.graphOverviewData()
	overviewRaw, _ = json.Marshal(overview)
	if strings.Contains(string(overviewRaw), "RAWFUZZOUTPUT") || len(overviewRaw) > 60_000 {
		t.Fatalf("planner overview leaked raw finding/branch output: %d bytes", len(overviewRaw))
	}
}
