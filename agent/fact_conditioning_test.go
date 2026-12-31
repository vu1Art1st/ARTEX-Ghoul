package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestComposeConditionedFactSummaryExamples(t *testing.T) {
	actor := map[string]any{"role": "anonymous", "auth_state": "no_cookie"}
	cond := map[string]any{"endpoint": "/api/export", "method": "GET"}
	got := composeConditionedFactSummary("返回 403", actor, cond, factClaimTypeNegative, factClaimScopeSingleProbe, false)
	want := "匿名未带 Cookie 请求 GET /api/export 返回 403（未验证登录身份）"
	if got != want {
		t.Fatalf("conditioned summary=%q want %q", got, want)
	}

	legacy := composeConditionedFactSummary("接口正常", map[string]any{"role": factActorUnspecified}, nil, "", "", false)
	if !strings.Contains(legacy, "接口正常") || !strings.Contains(legacy, "未指定 actor") || !strings.Contains(legacy, "actor=unspecified") {
		t.Fatalf("legacy missing-actor annotation lost: %q", legacy)
	}

	universal := composeConditionedFactSummary("该接口不存在 SQL 注入", map[string]any{"role": factActorUnspecified}, cond, "", "", true)
	if !strings.Contains(universal, "该接口不存在 SQL 注入") {
		t.Fatalf("original text must be preserved: %q", universal)
	}
	if !strings.Contains(universal, "actor=unspecified") || !strings.Contains(universal, "endpoint=/api/export") {
		t.Fatalf("universal negation must be wrapped with actor/conditions: %q", universal)
	}
}

func TestRecordFactSchemaIsFlagGated(t *testing.T) {
	schemaProps := func() map[string]any {
		ts := NewToolSet(nil, "worker")
		schema := ts.recordFact().InputSchema()
		props, _ := schema["properties"].(map[string]any)
		return props
	}

	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "false")
	t.Setenv("ARTEX_EXPLORATION_HYPOTHESIS_V2", "")
	off := schemaProps()
	for _, key := range []string{"claim_type", "actor", "conditions", "claim_scope", "evidence_refs", "validity"} {
		if _, exists := off[key]; exists {
			t.Fatalf("flag-off schema unexpectedly advertises %s", key)
		}
	}

	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "true")
	on := schemaProps()
	for _, key := range []string{"claim_type", "actor", "conditions", "claim_scope", "evidence_refs", "validity"} {
		if _, exists := on[key]; !exists {
			t.Fatalf("flag-on schema missing %s: %#v", key, on)
		}
	}
}

func TestApplyFactConditioningNegativeGate(t *testing.T) {
	base := func() map[string]any { return map[string]any{"summary": "该接口不存在 SQL 注入"} }

	// 无 claim_type，但全称否定 + vector_tested 且无 evidence_refs：必须拒绝。
	if err := applyFactConditioning(base(), factItem{ClaimScope: factClaimScopeVectorTested}, "该接口不存在 SQL 注入"); err == nil {
		t.Fatal("universal negative with vector_tested and no evidence_refs must be rejected")
	} else if !strings.Contains(err.Error(), "evidence_refs") || !strings.Contains(err.Error(), factClaimScopeSingleProbe) {
		t.Fatalf("gate error must ask for evidence_refs or single_probe: %v", err)
	}

	// 显式 negative + counterexample_confirmed 且无证据：拒绝。
	if err := applyFactConditioning(base(), factItem{
		ClaimType: factClaimTypeNegative, ClaimScope: factClaimScopeCounterexampleConfirm,
	}, "该接口不存在 SQL 注入"); err == nil {
		t.Fatal("negative counterexample_confirmed without evidence_refs must be rejected")
	}

	// 降为 single_probe 允许（仍会在展示层标注条件化）。
	payload := base()
	if err := applyFactConditioning(payload, factItem{
		Summary: "该接口不存在 SQL 注入", ClaimType: factClaimTypeNegative,
		Actor:      &factActor{Role: "anonymous", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/api/export"},
		ClaimScope: factClaimScopeSingleProbe,
	}, "该接口不存在 SQL 注入"); err != nil {
		t.Fatalf("single_probe negative must be accepted: %v", err)
	}
	if payload["summary"] == "该接口不存在 SQL 注入" {
		t.Fatalf("universal negation was not conditioned: %#v", payload["summary"])
	}
	if a, _ := payload["actor"].(map[string]any); a["role"] != "anonymous" {
		t.Fatalf("actor not persisted: %#v", payload["actor"])
	}

	// positive + vector_tested 无 evidence_refs 不触发否定门禁。
	if err := applyFactConditioning(base(), factItem{ClaimType: factClaimTypePositive, ClaimScope: factClaimScopeVectorTested}, "该接口存在响应差异"); err != nil {
		t.Fatalf("positive vector_tested must not be blocked by negative gate: %v", err)
	}

	// 带证据的 negative + vector_tested 允许，并写入 evidence_refs/validity。
	payload = base()
	err := applyFactConditioning(payload, factItem{
		ClaimType:  factClaimTypeNegative,
		ClaimScope: factClaimScopeVectorTested,
		Actor:      &factActor{Role: "anonymous", AuthState: "no_cookie"},
		Conditions: &factConditions{Endpoint: "/api/export", Method: "post", Prerequisites: factStringList{"logged_in"}},
		EvidenceRefs: []factEvidenceRef{
			{TrafficID: "traffic-1"},
			{TranscriptUUID: "uuid-1", NodeID: 42},
			{ArtifactID: "  "}, // 空项被忽略
		},
		Validity: &factValidity{TargetVersionHash: "sha256:abc"},
	}, "返回 403")
	if err != nil {
		t.Fatalf("negative vector_tested with evidence must be accepted: %v", err)
	}
	refs, ok := payload["evidence_refs"].([]map[string]any)
	if !ok || len(refs) != 2 || refs[0]["traffic_id"] != "traffic-1" || refs[1]["transcript_uuid"] != "uuid-1" {
		t.Fatalf("normalized evidence_refs=%#v", payload["evidence_refs"])
	}
	if cond, _ := payload["conditions"].(map[string]any); cond["method"] != "POST" {
		t.Fatalf("conditions not normalized: %#v", payload["conditions"])
	}
	if v, _ := payload["validity"].(map[string]any); v["target_version_hash"] != "sha256:abc" {
		t.Fatalf("validity not persisted: %#v", payload["validity"])
	}

	// 非法枚举值被拒绝。
	if err := applyFactConditioning(base(), factItem{ClaimScope: "global_truth"}, "x"); err == nil {
		t.Fatal("unknown claim_scope must be rejected")
	}
	if err := applyFactConditioning(base(), factItem{ClaimType: "maybe"}, "x"); err == nil {
		t.Fatal("unknown claim_type must be rejected")
	}
}

func TestRecordFactConditionedPayloadAndOverview(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "true")
	t.Setenv("ARTEX_EXPLORATION_HYPOTHESIS_V2", "")
	t.Setenv("GHOUL_EXPLORATION_FRONTIER_GOAL", "false")
	t.Setenv("ARTEX_EXPLORATION_FRONTIER_GOAL", "")

	task, err := d.CreateTask("conditioned fact", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	intent, err := store.AddIntent(map[string]any{"summary": "probe /api/export anonymously"}, 1, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	tools := NewToolSet(store, "worker")
	tools.SetTaskID(task.ID)

	call := func(input string) (string, bool) {
		res, err := tools.recordFact().Call(context.Background(), json.RawMessage(input), nil)
		if err != nil {
			t.Fatalf("record_fact call: %v", err)
		}
		return res.Flatten(), res.IsError
	}

	// 正例：匿名未带 Cookie 对 /api/export 的负向观察。
	input := `{
		"summary":"返回 403",
		"intent_id":` + jsonInt(intent) + `,
		"claim_type":"negative",
		"actor":{"role":"anonymous","credential_ref":"none","auth_state":"no_cookie"},
		"conditions":{"endpoint":"/api/export","method":"GET","prerequisites":["no_login"],"filter_state":"waf"},
		"claim_scope":"vector_tested",
		"evidence_refs":[{"traffic_id":"traffic-1"}],
		"validity":{"target_version_hash":"sha256:v1"}
	}`
	if text, isErr := call(input); isErr || !strings.Contains(text, "fact recorded:") {
		t.Fatalf("structured negative fact rejected: %s", text)
	}
	facts, err := store.ListByKind(db.KindFact, 10)
	if err != nil || len(facts) < 1 {
		t.Fatalf("facts=%d err=%v", len(facts), err)
	}
	var payload map[string]any
	if err := json.Unmarshal(facts[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["claim_type"] != "negative" || payload["claim_scope"] != "vector_tested" {
		t.Fatalf("claim fields missing from payload: %#v", payload)
	}
	if payload["original_summary"] != "返回 403" {
		t.Fatalf("original summary not preserved: %#v", payload)
	}
	actor, _ := payload["actor"].(map[string]any)
	if actor["role"] != "anonymous" || actor["auth_state"] != "no_cookie" {
		t.Fatalf("actor missing: %#v", payload["actor"])
	}
	if payload["evidence_refs"] == nil || payload["validity"] == nil || payload["conditions"] == nil {
		t.Fatalf("structured fields missing: %#v", payload)
	}
	graph, _ := payload["summary"].(string)
	if !strings.Contains(graph, "匿名未带 Cookie 请求 GET /api/export") || !strings.Contains(graph, "未验证登录身份") {
		t.Fatalf("display summary not conditioned: %q", graph)
	}

	overview := tools.graphOverviewData()
	recent, ok := overview["recent_facts"].([]map[string]any)
	if !ok || len(recent) < 1 {
		t.Fatalf("recent_facts=%#v", overview["recent_facts"])
	}
	var conditioned map[string]any
	for _, item := range recent {
		if item["claim_scope"] == "vector_tested" {
			conditioned = item
			break
		}
	}
	if conditioned == nil || conditioned["actor"] == nil {
		t.Fatalf("overview lost structured fields: %#v", recent)
	}
	if s, _ := conditioned["summary"].(string); !strings.Contains(s, "匿名未带 Cookie 请求 GET /api/export") {
		t.Fatalf("planner overview summary not conditioned: %#v", conditioned["summary"])
	}

	// 旧调用（不传新字段）：兼容为 actor=unspecified 并标注。
	beforeLegacy := len(facts)
	if text, isErr := call(`{"summary":"旧调用兼容检查","intent_id":` + jsonInt(intent) + `}`); isErr {
		t.Fatalf("legacy call rejected: %s", text)
	}
	facts, _ = store.ListByKind(db.KindFact, 10)
	if len(facts) != beforeLegacy+1 {
		t.Fatalf("legacy fact not written: before=%d after=%d", beforeLegacy, len(facts))
	}
	// ListByKind 最新在前。
	var legacyPayload map[string]any
	_ = json.Unmarshal(facts[0].Payload, &legacyPayload)
	legacyActor, _ := legacyPayload["actor"].(map[string]any)
	if legacyActor["role"] != factActorUnspecified {
		t.Fatalf("legacy actor=%#v", legacyPayload["actor"])
	}
	if s, _ := legacyPayload["summary"].(string); !strings.Contains(s, "未指定 actor") {
		t.Fatalf("legacy summary not annotated: %q", s)
	}

	// 负例：无证据却声明 vector_tested 的否定结论被门禁拒绝，且不落库。
	before := len(facts)
	if text, isErr := call(`{"summary":"该接口不存在 SQL 注入","intent_id":` + jsonInt(intent) + `,"claim_scope":"vector_tested"}`); !isErr {
		t.Fatalf("unreferenced negative vector_tested was accepted: %s", text)
	} else if !strings.Contains(text, "evidence_refs") || !strings.Contains(text, factClaimScopeSingleProbe) {
		t.Fatalf("gate error not actionable: %s", text)
	}
	facts, _ = store.ListByKind(db.KindFact, 10)
	if len(facts) != before {
		t.Fatalf("rejected fact persisted: before=%d after=%d", before, len(facts))
	}

	// 开关关闭：同样的结构化调用退化为旧 payload（忽略新字段，摘要原样保留）。
	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "false")
	before = len(facts)
	if text, isErr := call(`{
		"summary":"该接口不存在 SQL 注入",
		"intent_id":` + jsonInt(intent) + `,
		"claim_type":"negative","claim_scope":"vector_tested",
		"actor":{"role":"anonymous"},
		"conditions":{"endpoint":"/api/export"},
		"evidence_refs":[]
	}`); isErr {
		t.Fatalf("flag-off legacy call rejected: %s", text)
	}
	facts, _ = store.ListByKind(db.KindFact, 10)
	if len(facts) != before+1 {
		t.Fatalf("flag-off fact not written: before=%d after=%d", before, len(facts))
	}
	var offPayload map[string]any
	_ = json.Unmarshal(facts[0].Payload, &offPayload)
	if offPayload["summary"] != "该接口不存在 SQL 注入" {
		t.Fatalf("flag-off summary changed: %#v", offPayload["summary"])
	}
	for _, key := range []string{"actor", "claim_type", "claim_scope", "conditions", "evidence_refs", "original_summary", "state_key"} {
		if _, exists := offPayload[key]; exists {
			t.Fatalf("flag-off payload unexpectedly contains %s: %#v", key, offPayload)
		}
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestEvidenceRefSoftValidation(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_EXPLORATION_HYPOTHESIS_V2", "true")
	t.Setenv("ARTEX_EXPLORATION_HYPOTHESIS_V2", "")
	t.Setenv("GHOUL_EXPLORATION_FRONTIER_GOAL", "false")
	t.Setenv("ARTEX_EXPLORATION_FRONTIER_GOAL", "")

	task, err := d.CreateTask("evidence refs", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	tools := NewToolSet(store, "worker")
	tools.SetTaskID(task.ID)

	id, err := tools.recordOneFact(factItem{
		Summary:   "probe",
		ClaimType: factClaimTypePositive, ClaimScope: factClaimScopeSingleProbe,
		Actor:      &factActor{Role: "anonymous"},
		Conditions: &factConditions{Endpoint: "/x"},
		EvidenceRefs: []factEvidenceRef{
			{NodeID: 987654321},
		},
	}, 0)
	if err != nil {
		t.Fatalf("recordOneFact: %v", err)
	}
	node, err := store.GetNode(id)
	if err != nil || node == nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(node.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	unresolved, _ := payload["evidence_refs_unresolved"].([]any)
	if len(unresolved) != 1 || !strings.Contains(fmt.Sprint(unresolved[0]), "node_id=987654321") {
		t.Fatalf("missing node_id evidence ref not annotated: %#v", payload["evidence_refs_unresolved"])
	}
	// 软校验不阻断写入，原 evidence_refs 仍保留。
	if payload["evidence_refs"] == nil {
		t.Fatal("evidence_refs must remain persisted")
	}
}
