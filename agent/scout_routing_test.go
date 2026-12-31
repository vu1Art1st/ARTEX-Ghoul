package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

func schemaProps(t *testing.T, tool actool.CoreTool) map[string]any {
	t.Helper()
	schema := tool.InputSchema()
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		t.Fatalf("tool %s schema missing properties: %#v", tool.Name(), schema)
	}
	return props
}

func TestReconAssessTemplateRegistryAndFlagGating(t *testing.T) {
	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "false")
	t.Setenv("ARTEX_ORG_SCOUT_ROUTING", "")

	spec, ok := BuiltinIntentTemplate(IntentTemplateReconAssess)
	if !ok {
		t.Fatal("recon_assess template not registered")
	}
	if spec.MaxToolCalls != 40 || spec.MaxDuration != 15*time.Minute || spec.ToolPolicy != ReconAssessToolPolicy {
		t.Fatalf("unexpected recon template spec: %+v", spec)
	}
	if templates := BuiltinIntentTemplates(); len(templates) != 1 || templates[0].Name != "recon_assess" {
		t.Fatalf("unexpected builtin templates: %+v", templates)
	}

	ts := NewToolSet(nil, "planner")
	offAdd := schemaProps(t, ts.addIntent())
	if _, exists := offAdd["template"]; exists {
		t.Fatalf("flag-off add_intent schema must not advertise template: %#v", offAdd["template"])
	}
	offReview := schemaProps(t, ts.addReviewIntent())
	if _, exists := offReview["template"]; exists {
		t.Fatalf("flag-off add_review_intent schema must not advertise template: %#v", offReview["template"])
	}
	offFact := schemaProps(t, ts.recordFact())
	if _, exists := offFact[ReconAssessmentField]; exists {
		t.Fatalf("flag-off record_fact schema must not advertise recon_assessment")
	}
	offOverview := schemaProps(t, ts.graphOverview())
	if _, exists := offOverview["asset_id"]; exists {
		t.Fatalf("flag-off graph_overview schema must not advertise asset_id")
	}
	if sys := plannerSystem("synthetic goal", "/data", "/work"); strings.Contains(sys, "recon_assess") {
		t.Fatal("flag-off planner system unexpectedly mentions recon_assess")
	}
	payload := map[string]any{}
	if err := applyIntentTemplateToPayload(payload, IntentTemplateReconAssess); err != nil {
		t.Fatalf("flag-off template application should be ignored: %v", err)
	}
	if len(payload) != 0 {
		t.Fatalf("flag-off template application mutated payload: %#v", payload)
	}

	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "true")
	onAdd := schemaProps(t, ts.addIntent())
	tplProp, _ := onAdd["template"].(map[string]any)
	enum, _ := tplProp["enum"].([]string)
	if len(enum) != 1 || enum[0] != IntentTemplateReconAssess {
		t.Fatalf("flag-on add_intent template enum wrong: %#v", tplProp)
	}
	onReview := schemaProps(t, ts.addReviewIntent())
	if _, exists := onReview["template"]; !exists {
		t.Fatalf("flag-on add_review_intent missing template: %#v", onReview)
	}
	onFact := schemaProps(t, ts.recordFact())
	reconSchema, _ := onFact[ReconAssessmentField].(map[string]any)
	if reconSchema == nil {
		t.Fatalf("flag-on record_fact missing recon_assessment: %#v", onFact)
	}
	reconProps, _ := reconSchema["properties"].(map[string]any)
	modeProp, _ := reconProps["recommended_mode"].(map[string]any)
	modeEnum, _ := modeProp["enum"].([]string)
	if len(modeEnum) != 2 || modeEnum[0] != ReconModeSoloDirect || modeEnum[1] != ReconModeStagedChain {
		t.Fatalf("recommended_mode schema enum wrong: %#v", modeProp)
	}
	onOverview := schemaProps(t, ts.graphOverview())
	if _, exists := onOverview["asset_id"]; !exists {
		t.Fatalf("flag-on graph_overview missing asset_id: %#v", onOverview)
	}
	if sys := plannerSystem("synthetic goal", "/data", "/work"); !strings.Contains(sys, "recon_assess") || !strings.Contains(sys, "侦察兵预评估") {
		t.Fatal("flag-on planner system missing scout routing guidance")
	}
	if sys := plannerSystem("synthetic goal", "/data", "/work"); !strings.Contains(sys, "solo_direct") || !strings.Contains(sys, "staged_chain") {
		t.Fatal("flag-on planner system missing solo_direct/staged_chain routing guidance")
	}
	payload = map[string]any{}
	if err := applyIntentTemplateToPayload(payload, IntentTemplateReconAssess); err != nil {
		t.Fatalf("flag-on template application failed: %v", err)
	}
	budget, _ := payload["budget"].(map[string]any)
	if payload["template"] != IntentTemplateReconAssess || payload["tool_policy"] != ReconAssessToolPolicy ||
		budget["max_tool_calls"] != 40 || budget["max_duration_seconds"] != 900 || budget["hard_cap"] != true {
		t.Fatalf("template payload wrong: %#v", payload)
	}
	if err := applyIntentTemplateToPayload(map[string]any{}, "unknown_template"); err == nil || !strings.Contains(err.Error(), "recon_assess") {
		t.Fatalf("unknown template should be rejected actionably: %v", err)
	}
}

func TestNormalizeReconAssessmentValidation(t *testing.T) {
	validSolo := map[string]any{
		"tech_stack":             "nginx 1.25 / PHP 8.2",
		"auth_required":          false,
		"estimated_chain_depth":  float64(1),
		"candidate_vuln_classes": []any{"sqli"},
		"recommended_mode":       "solo_direct",
		"suggested_stages":       []any{},
	}
	got, err := normalizeReconAssessment(validSolo)
	if err != nil {
		t.Fatalf("valid solo assessment rejected: %v", err)
	}
	if got["estimated_chain_depth"] != 1 || got["recommended_mode"] != ReconModeSoloDirect {
		t.Fatalf("normalized solo assessment wrong: %#v", got)
	}
	if stages, ok := got["suggested_stages"].([]string); !ok || len(stages) != 0 {
		t.Fatalf("empty stages should normalize to empty string slice: %#v", got["suggested_stages"])
	}

	validStaged := map[string]any{
		"tech_stack":             []any{"Go", "PostgreSQL"},
		"auth_required":          true,
		"estimated_chain_depth":  4,
		"candidate_vuln_classes": []string{"auth_bypass", "credential_chain"},
		"recommended_mode":       "staged_chain",
		"suggested_stages":       []string{"collect credential A", "exchange token", "reach admin"},
	}
	got, err = normalizeReconAssessment(validStaged)
	if err != nil {
		t.Fatalf("valid staged assessment rejected: %v", err)
	}
	if got["auth_required"] != true || got["estimated_chain_depth"] != 4 {
		t.Fatalf("normalized staged assessment wrong: %#v", got)
	}

	cases := []struct {
		name    string
		mutate  func(map[string]any)
		wantErr string
	}{
		{"invalid_mode", func(m map[string]any) { m["recommended_mode"] = "multi_stage" }, "recommended_mode"},
		{"missing_mode", func(m map[string]any) { delete(m, "recommended_mode") }, "recommended_mode"},
		{"depth_zero", func(m map[string]any) { m["estimated_chain_depth"] = 0 }, "estimated_chain_depth"},
		{"depth_six", func(m map[string]any) { m["estimated_chain_depth"] = 6 }, "estimated_chain_depth"},
		{"depth_fraction", func(m map[string]any) { m["estimated_chain_depth"] = 1.5 }, "estimated_chain_depth"},
		{"auth_missing", func(m map[string]any) { delete(m, "auth_required") }, "auth_required"},
		{"auth_string", func(m map[string]any) { m["auth_required"] = "false" }, "auth_required"},
		{"tech_empty", func(m map[string]any) { m["tech_stack"] = "  " }, "tech_stack"},
		{"classes_empty", func(m map[string]any) { m["candidate_vuln_classes"] = []any{} }, "candidate_vuln_classes"},
		{"stages_missing", func(m map[string]any) { delete(m, "suggested_stages") }, "suggested_stages"},
		{"staged_without_stages", func(m map[string]any) {
			m["recommended_mode"] = "staged_chain"
			m["suggested_stages"] = []any{}
		}, "suggested_stages"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]any{}
			for k, v := range validSolo {
				m[k] = v
			}
			tc.mutate(m)
			if _, err := normalizeReconAssessment(m); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestReconAssessWorkerBudgetToolPolicyAndContext(t *testing.T) {
	recon := &db.Node{ID: 7, Payload: json.RawMessage(`{"summary":"recon target","template":"recon_assess","budget":{"max_tool_calls":9999,"max_duration_seconds":999999}}`)}
	if maxTurns, dur := clampIntentBudget(recon, 100, time.Hour); maxTurns != 40 || dur != 15*time.Minute {
		t.Fatalf("recon budget not clamped to hard cap: turns=%d dur=%v", maxTurns, dur)
	}
	if maxTurns, dur := clampIntentBudget(recon, 0, 0); maxTurns != 40 || dur != 15*time.Minute {
		t.Fatalf("unlimited worker budget not clamped: turns=%d dur=%v", maxTurns, dur)
	}
	if maxTurns, dur := clampIntentBudget(recon, 12, 5*time.Minute); maxTurns != 12 || dur != 5*time.Minute {
		t.Fatalf("tighter existing budget must be preserved: turns=%d dur=%v", maxTurns, dur)
	}
	normal := &db.Node{ID: 8, Payload: json.RawMessage(`{"summary":"normal intent"}`)}
	if maxTurns, dur := clampIntentBudget(normal, 100, time.Hour); maxTurns != 100 || dur != time.Hour {
		t.Fatalf("normal intent budget changed: turns=%d dur=%v", maxTurns, dur)
	}

	ts := NewToolSet(nil, "worker")
	all := append(ts.WorkerTools(), guardedDefaultTools()...)
	filtered := filterToolsForIntent(recon, all)
	names := map[string]bool{}
	for _, tool := range filtered {
		names[tool.Name()] = true
	}
	for _, want := range []string{"record_fact", "Read", "LS", "Bash"} {
		if !names[want] {
			t.Fatalf("recon tool policy dropped required tool %s: %v", want, names)
		}
	}
	for _, forbidden := range []string{"scan_with_nuclei", "report_finding", "record_credential", "mark_credential_verified", "Write", "Edit", "Sleep"} {
		if names[forbidden] {
			t.Fatalf("recon tool policy kept forbidden tool %s: %v", forbidden, names)
		}
	}
	if got := filterToolsForIntent(normal, all); len(got) != len(all) {
		t.Fatalf("normal intent tool list changed: got=%d want=%d", len(got), len(all))
	}

	ctxRecon := renderWorkerIntentContext(recon, "")
	for _, want := range []string{"recon_assess 侦察预评估模板", "40 次工具调用", "15 分钟", "recon_assessment", "solo_direct", "staged_chain"} {
		if !strings.Contains(ctxRecon, want) {
			t.Fatalf("recon worker context missing %q: %s", want, ctxRecon)
		}
	}
	ctxNormal := renderWorkerIntentContext(normal, "")
	if strings.Contains(ctxNormal, "recon_assess 侦察预评估模板") {
		t.Fatalf("normal worker context unexpectedly got recon guidance: %s", ctxNormal)
	}

	// Deterministic tool-call hard cap: 40 probe calls succeed, the 41st is refused,
	// while graph writeback (record_fact) remains available for settlement.
	probeCalls := 0
	probe := writeTool("probe", "probe", obj(map[string]any{}), func(context.Context, json.RawMessage) (actool.Result, error) {
		probeCalls++
		return actool.Text("ok"), nil
	})
	writebackCalls := 0
	writeback := writeTool("record_fact", "record", obj(map[string]any{}), func(context.Context, json.RawMessage) (actool.Result, error) {
		writebackCalls++
		return actool.Text("recorded"), nil
	})
	wrapped := wrapReconToolBudget(recon, []actool.CoreTool{probe, writeback})
	if len(wrapped) != 2 {
		t.Fatalf("wrapped tool count=%d want 2", len(wrapped))
	}
	for i := 0; i < ReconAssessMaxToolCalls; i++ {
		text, isErr := callToolText(t, wrapped[0], `{}`)
		if isErr || text != "ok" {
			t.Fatalf("probe call %d unexpectedly failed: %s", i+1, text)
		}
	}
	if text, isErr := callToolText(t, wrapped[0], `{}`); !isErr || !strings.Contains(text, "预算已用尽") {
		t.Fatalf("probe call over cap was not refused: %s", text)
	}
	if probeCalls != ReconAssessMaxToolCalls {
		t.Fatalf("probe handler invoked %d times, want %d", probeCalls, ReconAssessMaxToolCalls)
	}
	if text, isErr := callToolText(t, wrapped[1], `{}`); isErr || text != "recorded" || writebackCalls != 1 {
		t.Fatalf("writeback tool blocked after budget exhaustion: %s calls=%d", text, writebackCalls)
	}
	if got := wrapReconToolBudget(normal, []actool.CoreTool{probe}); len(got) != 1 {
		t.Fatalf("normal intent tools changed by budget wrapper")
	}
}

func reconFactNode(id int64, summary string, assessment map[string]any, assetIDs []int64) *db.Node {
	payload := map[string]any{"summary": summary}
	if assessment != nil {
		payload[ReconAssessmentField] = assessment
	}
	if len(assetIDs) > 0 {
		payload["asset_ids"] = assetIDs
	}
	raw, _ := json.Marshal(payload)
	return &db.Node{ID: id, Kind: db.KindFact, Payload: raw}
}

func TestBuildReconAssessmentsOverviewByAssetAndRouting(t *testing.T) {
	shallow := reconFactNode(11, "shallow single-vuln recon", map[string]any{
		"tech_stack":             "nginx 1.25",
		"auth_required":          false,
		"estimated_chain_depth":  1,
		"candidate_vuln_classes": []any{"sqli"},
		"recommended_mode":       ReconModeSoloDirect,
		"suggested_stages":       []any{},
	}, []int64{101})
	multi := reconFactNode(12, "multi-credential chain recon", map[string]any{
		"tech_stack":             "Go / PostgreSQL",
		"auth_required":          true,
		"estimated_chain_depth":  4,
		"candidate_vuln_classes": []any{"auth_bypass", "credential_chain"},
		"recommended_mode":       ReconModeStagedChain,
		"suggested_stages":       []any{"collect credential A", "exchange token", "reach admin"},
	}, []int64{202})
	legacy := &db.Node{ID: 13, Kind: db.KindFact, Payload: json.RawMessage(`{"summary":"plain fact"}`)}
	broken := reconFactNode(14, "malformed assessment", map[string]any{"recommended_mode": "bogus"}, []int64{303})

	all := buildReconAssessmentsOverview([]*db.Node{shallow, multi, legacy, broken}, nil, 0)
	if len(all) != 3 {
		t.Fatalf("expected 3 assessment entries (malformed still surfaced for review), got %d: %#v", len(all), all)
	}
	if all[0]["fact_id"] != int64(11) || all[0]["recommended_mode"] != ReconModeSoloDirect {
		t.Fatalf("first entry wrong: %#v", all[0])
	}
	if hint, _ := all[0]["routing_hint"].(string); !strings.Contains(hint, "solo_direct") || !strings.Contains(hint, "避免拆成多阶段链") {
		t.Fatalf("solo routing hint wrong: %q", hint)
	}
	if all[1]["recommended_mode"] != ReconModeStagedChain {
		t.Fatalf("second entry wrong: %#v", all[1])
	}
	if hint, _ := all[1]["routing_hint"].(string); !strings.Contains(hint, "staged_chain") || !strings.Contains(hint, "拆") {
		t.Fatalf("staged routing hint wrong: %q", hint)
	}

	one := buildReconAssessmentsOverview([]*db.Node{shallow, multi}, nil, 101)
	if len(one) != 1 || one[0]["fact_id"] != int64(11) {
		t.Fatalf("asset filter 101 wrong: %#v", one)
	}
	two := buildReconAssessmentsOverview([]*db.Node{shallow, multi}, nil, 202)
	if len(two) != 1 || two[0]["fact_id"] != int64(12) || two[0]["recommended_mode"] != ReconModeStagedChain {
		t.Fatalf("asset filter 202 wrong: %#v", two)
	}
	if none := buildReconAssessmentsOverview([]*db.Node{shallow, multi}, nil, 999); len(none) != 0 {
		t.Fatalf("unknown asset filter should return empty: %#v", none)
	}
	// Anchor association is honored even when payload only carries summary.
	anchored := reconFactNode(15, "anchor-only recon", map[string]any{
		"tech_stack": "nginx", "auth_required": false, "estimated_chain_depth": 2,
		"candidate_vuln_classes": []any{"xss"}, "recommended_mode": ReconModeSoloDirect, "suggested_stages": []any{},
	}, nil)
	byAnchor := buildReconAssessmentsOverview([]*db.Node{anchored}, map[int64][]int64{15: {777}}, 777)
	if len(byAnchor) != 1 || byAnchor[0]["fact_id"] != int64(15) {
		t.Fatalf("anchor-based asset query failed: %#v", byAnchor)
	}

}

func callToolText(t *testing.T, tool actool.CoreTool, input string) (string, bool) {
	t.Helper()
	res, err := tool.Call(context.Background(), json.RawMessage(input), nil)
	if err != nil {
		t.Fatalf("%s call error: %v", tool.Name(), err)
	}
	return res.Flatten(), res.IsError
}

func TestScoutRoutingReconAssessmentOverviewAndIntentTemplate(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "true")
	t.Setenv("ARTEX_ORG_SCOUT_ROUTING", "")

	suffix := time.Now().UnixNano()
	domainA := fmt.Sprintf("scout-a-%d.example.test", suffix)
	domainB := fmt.Sprintf("scout-b-%d.example.test", suffix)
	assetA, err := d.Assets().UpsertRootDomain(db.UpsertRootDomainReq{Domain: domainA})
	if err != nil {
		t.Fatal(err)
	}
	assetB, err := d.Assets().UpsertRootDomain(db.UpsertRootDomainReq{Domain: domainB})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Assets().DeleteByIDs([]int64{assetA, assetB}) })

	task, err := d.CreateTask("scout routing", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	tools := NewToolSet(store, "planner")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(d.Assets(), d.Companies())

	// add_intent(template=recon_assess) stores the hard budget contract.
	input := fmt.Sprintf(`{"summary":"recon assess %s","asset_ids":[%d],"template":"recon_assess"}`, domainA, assetA)
	text, isErr := callToolText(t, tools.addIntent(), input)
	if isErr || !strings.Contains(text, "intent created:") {
		t.Fatalf("recon intent creation failed: %s", text)
	}
	intents, err := store.ListByKind(db.KindIntent, 10)
	if err != nil || len(intents) != 1 {
		t.Fatalf("intents=%d err=%v", len(intents), err)
	}
	intentID := intents[0].ID
	var intentPayload map[string]any
	if err := json.Unmarshal(intents[0].Payload, &intentPayload); err != nil {
		t.Fatal(err)
	}
	budget, _ := intentPayload["budget"].(map[string]any)
	if intentPayload["template"] != IntentTemplateReconAssess || intentPayload["tool_policy"] != ReconAssessToolPolicy ||
		budget["max_tool_calls"] != float64(40) || budget["max_duration_seconds"] != float64(900) || budget["hard_cap"] != true {
		t.Fatalf("stored recon intent payload missing budget contract: %#v", intentPayload)
	}
	if maxTurns, dur := clampIntentBudget(intents[0], 100, time.Hour); maxTurns != 40 || dur != 15*time.Minute {
		t.Fatalf("stored recon intent budget not enforced by worker clamp: turns=%d dur=%v", maxTurns, dur)
	}
	if overview := tools.graphOverviewData(); strings.Contains(fmt.Sprint(overview["open_intents"]), "recon_assess") == false {
		t.Fatalf("graphOverview open_intents lost recon template metadata: %#v", overview["open_intents"])
	}

	// Shallow single-vuln target -> solo_direct assessment.
	shallowInput := fmt.Sprintf(`{
		"summary":"recon assessment %s",
		"intent_id":%d,
		"asset_ids":[%d],
		"recon_assessment":{
			"tech_stack":"nginx 1.25",
			"auth_required":false,
			"estimated_chain_depth":1,
			"candidate_vuln_classes":["sqli"],
			"recommended_mode":"solo_direct",
			"suggested_stages":[]
		}
	}`, domainA, intentID, assetA)
	if text, isErr := callToolText(t, tools.recordFact(), shallowInput); isErr || !strings.Contains(text, "fact recorded:") {
		t.Fatalf("shallow recon assessment rejected: %s", text)
	}
	// Multi-credential chain -> staged_chain assessment on another asset.
	multiInput := fmt.Sprintf(`{
		"summary":"recon assessment %s",
		"intent_id":%d,
		"asset_ids":[%d],
		"recon_assessment":{
			"tech_stack":["Go","PostgreSQL"],
			"auth_required":true,
			"estimated_chain_depth":4,
			"candidate_vuln_classes":["auth_bypass","credential_chain"],
			"recommended_mode":"staged_chain",
			"suggested_stages":["collect credential A","exchange token","reach admin"]
		}
	}`, domainB, intentID, assetB)
	if text, isErr := callToolText(t, tools.recordFact(), multiInput); isErr || !strings.Contains(text, "fact recorded:") {
		t.Fatalf("staged recon assessment rejected: %s", text)
	}

	overview := tools.graphOverviewData()
	items, ok := overview["recon_assessments"].([]map[string]any)
	if !ok || len(items) != 2 {
		t.Fatalf("graphOverview missing highlighted recon_assessments: %#v", overview["recon_assessments"])
	}
	if _, ok := overview["recon_assessment_note"].(string); !ok {
		t.Fatalf("graphOverview missing recon_assessment_note: %#v", overview)
	}

	// Query by asset through the graph_overview tool (solo_direct).
	text, isErr = callToolText(t, tools.graphOverview(), fmt.Sprintf(`{"asset_id":%d}`, assetA))
	if isErr {
		t.Fatalf("graph_overview asset query failed: %s", text)
	}
	var queried map[string]any
	if err := json.Unmarshal([]byte(text), &queried); err != nil {
		t.Fatalf("graph_overview JSON: %v (%s)", err, text)
	}
	queriedItems, _ := queried["recon_assessments"].([]any)
	if len(queriedItems) != 1 {
		t.Fatalf("asset query returned %d assessments: %s", len(queriedItems), text)
	}
	entry, _ := queriedItems[0].(map[string]any)
	if entry["recommended_mode"] != ReconModeSoloDirect || entry["estimated_chain_depth"] != float64(1) {
		t.Fatalf("shallow asset assessment wrong: %#v", entry)
	}
	if hint, _ := entry["routing_hint"].(string); !strings.Contains(hint, "solo_direct") {
		t.Fatalf("shallow routing hint wrong: %q", hint)
	}

	text, isErr = callToolText(t, tools.graphOverview(), fmt.Sprintf(`{"asset_id":%d}`, assetB))
	if isErr {
		t.Fatalf("graph_overview asset query B failed: %s", text)
	}
	queried = map[string]any{}
	if err := json.Unmarshal([]byte(text), &queried); err != nil {
		t.Fatal(err)
	}
	queriedItems, _ = queried["recon_assessments"].([]any)
	if len(queriedItems) != 1 {
		t.Fatalf("asset B query returned %d assessments: %s", len(queriedItems), text)
	}
	entry, _ = queriedItems[0].(map[string]any)
	if entry["recommended_mode"] != ReconModeStagedChain || entry["estimated_chain_depth"] != float64(4) {
		t.Fatalf("multi-cred asset assessment wrong: %#v", entry)
	}
	if hint, _ := entry["routing_hint"].(string); !strings.Contains(hint, "staged_chain") || !strings.Contains(hint, "拆") {
		t.Fatalf("multi-cred routing hint wrong: %q", hint)
	}

	// Invalid recommended_mode is rejected by schema/handler and never persisted.
	factsBefore, _ := store.ListByKind(db.KindFact, 50)
	badInput := fmt.Sprintf(`{
		"summary":"invalid recon assessment",
		"intent_id":%d,
		"asset_ids":[%d],
		"recon_assessment":{
			"tech_stack":"nginx",
			"auth_required":false,
			"estimated_chain_depth":2,
			"candidate_vuln_classes":["sqli"],
			"recommended_mode":"multi_stage",
			"suggested_stages":["stage1","stage2"]
		}
	}`, intentID, assetA)
	if text, isErr := callToolText(t, tools.recordFact(), badInput); !isErr || !strings.Contains(text, "recommended_mode") || !strings.Contains(text, "solo_direct") {
		t.Fatalf("invalid recommended_mode was not rejected actionably: %s", text)
	}
	factsAfter, _ := store.ListByKind(db.KindFact, 50)
	if len(factsAfter) != len(factsBefore) {
		t.Fatalf("rejected assessment persisted: before=%d after=%d", len(factsBefore), len(factsAfter))
	}
	// Non-object recon_assessment must also be rejected rather than silently dropped.
	badTypeInput := fmt.Sprintf(`{"summary":"invalid recon type","intent_id":%d,"recon_assessment":"not-an-object"}`, intentID)
	if text, isErr := callToolText(t, tools.recordFact(), badTypeInput); !isErr || !strings.Contains(text, "recon_assessment") {
		t.Fatalf("non-object recon_assessment was not rejected: %s", text)
	}
	factsTyped, _ := store.ListByKind(db.KindFact, 50)
	if len(factsTyped) != len(factsBefore) {
		t.Fatalf("invalid-type assessment persisted: before=%d after=%d", len(factsBefore), len(factsTyped))
	}

	// Flag off: overview hides assessments and record_fact ignores the new field (legacy behavior).
	t.Setenv("GHOUL_ORG_SCOUT_ROUTING", "false")
	if offOverview := tools.graphOverviewData(); func() bool { _, exists := offOverview["recon_assessments"]; return exists }() {
		t.Fatalf("flag-off overview unexpectedly contains recon_assessments: %#v", offOverview["recon_assessments"])
	}
	legacyInput := fmt.Sprintf(`{"summary":"legacy fact with ignored recon field","intent_id":%d,"recon_assessment":{"recommended_mode":"not_valid"}}`, intentID)
	if text, isErr := callToolText(t, tools.recordFact(), legacyInput); isErr {
		t.Fatalf("flag-off legacy fact call should ignore recon field: %s", text)
	}
	factsAll, _ := store.ListByKind(db.KindFact, 50)
	var legacyPayload map[string]any
	if err := json.Unmarshal(factsAll[0].Payload, &legacyPayload); err != nil {
		t.Fatal(err)
	}
	if _, exists := legacyPayload[ReconAssessmentField]; exists {
		t.Fatalf("flag-off fact persisted recon_assessment: %#v", legacyPayload)
	}
}
