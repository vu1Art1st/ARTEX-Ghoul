package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// G3.1 条件化 Fact（EXPLORATION_HYPOTHESIS_V2 开关控制）。
//
// 在开关开启时，record_fact 额外接受以下可选结构字段并写入探索节点 payload：
//
//	claim_type      positive | negative
//	actor           {role, credential_ref, auth_state}
//	conditions      {endpoint, method, prerequisites, filter_state}
//	claim_scope     single_probe | actor_limited | vector_tested | counterexample_confirmed
//	evidence_refs   [{transcript_uuid, traffic_id, artifact_id, node_id}]
//	validity        {target_version_hash}
//
// 约束：
//   - 缺 actor 的旧调用兼容为 actor.role="unspecified"，并在摘要/展示中明确标注；
//   - negative 且 claim_scope ∈ {vector_tested, counterexample_confirmed} 时必须提供
//     非空 evidence_refs；
//   - “无法访问/不存在漏洞”等全称词被兜底包装为带 actor/conditions 的条件句。
//
// 开关关闭时 recordOneFact 不调用本文件逻辑，保持旧 payload 与旧摘要逐字节一致。

const (
	factClaimTypePositive = "positive"
	factClaimTypeNegative = "negative"

	factClaimScopeSingleProbe           = "single_probe"
	factClaimScopeActorLimited          = "actor_limited"
	factClaimScopeVectorTested          = "vector_tested"
	factClaimScopeCounterexampleConfirm = "counterexample_confirmed"

	factActorUnspecified = "unspecified"
)

// factActor 描述作出结论时的身份。
type factActor struct {
	Role          string `json:"role,omitempty"`
	CredentialRef string `json:"credential_ref,omitempty"`
	AuthState     string `json:"auth_state,omitempty"`
}

// factConditions 描述作出结论时的请求/状态前置条件。
type factConditions struct {
	Endpoint       string         `json:"endpoint,omitempty"`
	Method         string         `json:"method,omitempty"`
	Prerequisites  factStringList `json:"prerequisites,omitempty"`
	FilterState    string         `json:"filter_state,omitempty"`
	ParameterClass string         `json:"parameter_class,omitempty"`
}

// factStringList 接受字符串或字符串数组，兼容不同 Worker 的写法。
type factStringList []string

func (l *factStringList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*l = nil
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []string
		if err := json.Unmarshal(data, &arr); err != nil {
			return err
		}
		*l = factStringList(arr)
		return nil
	}
	var one string
	if err := json.Unmarshal(data, &one); err != nil {
		return err
	}
	if strings.TrimSpace(one) == "" {
		*l = nil
		return nil
	}
	*l = factStringList{one}
	return nil
}

// factEvidenceRef 一条证据引用；四个标识至少填一个。字段用 any 以同时兼容
// 数字 id 与字符串 uuid。
type factEvidenceRef struct {
	TranscriptUUID any `json:"transcript_uuid,omitempty"`
	TrafficID      any `json:"traffic_id,omitempty"`
	ArtifactID     any `json:"artifact_id,omitempty"`
	NodeID         any `json:"node_id,omitempty"`
}

// factValidity 记录结论所依赖的目标版本。
type factValidity struct {
	TargetVersionHash string `json:"target_version_hash,omitempty"`
}

func normalizeFactClaimType(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", factClaimTypePositive, factClaimTypeNegative:
		return v, nil
	default:
		return "", fmt.Errorf("claim_type 非法：%q（可选 positive | negative）", v)
	}
}

func normalizeFactClaimScope(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", factClaimScopeSingleProbe, factClaimScopeActorLimited,
		factClaimScopeVectorTested, factClaimScopeCounterexampleConfirm:
		return v, nil
	default:
		return "", fmt.Errorf("claim_scope 非法：%q（可选 single_probe | actor_limited | vector_tested | counterexample_confirmed）", v)
	}
}

func normalizeFactActor(a *factActor) map[string]any {
	out := map[string]any{}
	role := factActorUnspecified
	if a != nil {
		if r := strings.TrimSpace(a.Role); r != "" {
			role = r
		}
	}
	out["role"] = role
	if a != nil {
		if v := strings.TrimSpace(a.CredentialRef); v != "" {
			out["credential_ref"] = v
		}
		if v := strings.TrimSpace(a.AuthState); v != "" {
			out["auth_state"] = v
		}
	}
	return out
}

func normalizeFactConditions(c *factConditions) map[string]any {
	if c == nil {
		return nil
	}
	out := map[string]any{}
	if v := strings.TrimSpace(c.Endpoint); v != "" {
		out["endpoint"] = v
	}
	if v := strings.TrimSpace(c.Method); v != "" {
		out["method"] = strings.ToUpper(v)
	}
	var prereq []string
	for _, p := range c.Prerequisites {
		if v := strings.TrimSpace(p); v != "" {
			prereq = append(prereq, v)
		}
	}
	if len(prereq) > 0 {
		out["prerequisites"] = prereq
	}
	if v := strings.TrimSpace(c.FilterState); v != "" {
		out["filter_state"] = v
	}
	if v := strings.TrimSpace(c.ParameterClass); v != "" {
		out["parameter_class"] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func factRefValue(v any) (any, bool) {
	switch v := v.(type) {
	case nil:
		return nil, false
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, false
		}
		return s, true
	case float64:
		if v == 0 {
			return nil, false
		}
		return v, true
	case json.Number:
		s := strings.TrimSpace(v.String())
		if s == "" || s == "0" {
			return nil, false
		}
		return s, true
	default:
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "" || s == "<nil>" {
			return nil, false
		}
		return s, true
	}
}

func normalizeFactEvidenceRefs(refs []factEvidenceRef) []map[string]any {
	if len(refs) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(refs))
	for _, r := range refs {
		item := map[string]any{}
		if v, ok := factRefValue(r.TranscriptUUID); ok {
			item["transcript_uuid"] = v
		}
		if v, ok := factRefValue(r.TrafficID); ok {
			item["traffic_id"] = v
		}
		if v, ok := factRefValue(r.ArtifactID); ok {
			item["artifact_id"] = v
		}
		if v, ok := factRefValue(r.NodeID); ok {
			item["node_id"] = v
		}
		if len(item) > 0 {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeFactValidity(v *factValidity) map[string]any {
	if v == nil {
		return nil
	}
	hash := strings.TrimSpace(v.TargetVersionHash)
	if hash == "" {
		return nil
	}
	return map[string]any{"target_version_hash": hash}
}

// factSummaryHasUniversalNegation 检测“无法访问/不存在漏洞”等全称否定措辞。
func factSummaryHasUniversalNegation(summary string) bool {
	s := strings.TrimSpace(summary)
	if s == "" {
		return false
	}
	phrases := []string{
		"无法访问", "无法到达", "无法利用", "无法注入", "无法绕过",
		"不可访问", "不可达", "不可利用", "不可注入", "不可绕过",
		"不存在漏洞", "不存在注入", "不存在该接口", "接口不存在", "不存在",
		"没有漏洞", "无漏洞", "未发现漏洞", "无此接口", "访问不了",
	}
	for _, p := range phrases {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func factActorDisplay(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "", factActorUnspecified:
		return "未指定身份"
	case "anonymous":
		return "匿名"
	case "guest":
		return "访客"
	case "admin", "administrator":
		return "管理员"
	case "user", "authenticated_user":
		return "普通用户"
	default:
		return role
	}
}

func factAuthStateDisplay(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "no_cookie", "no_cookies":
		return "未带 Cookie"
	case "no_credential", "no_credentials":
		return "未带凭据"
	case "unauthenticated", "not_logged_in", "not_logged_in_session", "unauthenticated_session":
		return "未认证"
	case "authenticated", "logged_in", "logged_in_session":
		return "已认证"
	case "invalid_session", "invalid_cookie":
		return "会话无效"
	case "expired", "credential_expired":
		return "凭据已过期"
	default:
		return state
	}
}

func factConditionsText(cond map[string]any) string {
	if cond == nil {
		return ""
	}
	parts := make([]string, 0, 4)
	if v := strings.TrimSpace(fmt.Sprint(cond["method"])); v != "" && v != "<nil>" {
		parts = append(parts, "method="+v)
	}
	if v := strings.TrimSpace(fmt.Sprint(cond["endpoint"])); v != "" && v != "<nil>" {
		parts = append(parts, "endpoint="+v)
	}
	if v, ok := cond["prerequisites"]; ok && v != nil {
		parts = append(parts, fmt.Sprintf("prerequisites=%v", v))
	}
	if v := strings.TrimSpace(fmt.Sprint(cond["filter_state"])); v != "" && v != "<nil>" {
		parts = append(parts, "filter_state="+v)
	}
	return strings.Join(parts, ", ")
}

func factMapString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "<nil>" {
		return ""
	}
	return s
}

// composeConditionedFactSummary 把原始结论拼成显式带 actor/条件的展示摘要。
// 返回的新摘要由 record_fact 写入 payload.summary；原始文本保留在
// payload.original_summary。
func composeConditionedFactSummary(raw string, actor, cond map[string]any, claimType, scope string, universalNegation bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	role := factMapString(actor, "role")
	auth := factMapString(actor, "auth_state")
	missingActor := role == "" || strings.EqualFold(role, factActorUnspecified)
	negative := strings.EqualFold(claimType, factClaimTypeNegative) || universalNegation
	scopedStrict := scope == factClaimScopeVectorTested || scope == factClaimScopeCounterexampleConfirm

	endpoint := ""
	method := ""
	condText := ""
	if cond != nil {
		endpoint = factMapString(cond, "endpoint")
		method = factMapString(cond, "method")
		condText = factConditionsText(cond)
	}

	var caveats []string
	if missingActor {
		caveats = append(caveats, "未指定 actor，按 actor=unspecified 兼容处理")
	} else {
		if strings.EqualFold(role, "anonymous") &&
			(auth == "" || strings.EqualFold(auth, "no_cookie") || strings.EqualFold(auth, "no_cookies")) {
			caveats = append(caveats, "未验证登录身份")
		} else if strings.EqualFold(auth, "no_cookie") || strings.EqualFold(auth, "unauthenticated") {
			caveats = append(caveats, "未验证登录身份")
		}
	}
	if negative && (scopedStrict || universalNegation) {
		caveats = append(caveats, "仅限该 actor/条件下的观察，不代表全局结论")
	}
	if scopedStrict {
		caveats = append(caveats, "claim_scope="+scope)
	}
	suffix := ""
	if len(caveats) > 0 {
		suffix = "（" + strings.Join(caveats, "；") + "）"
	}

	if missingActor {
		if negative || condText != "" {
			prefix := "未指定 actor（actor=unspecified）"
			if condText != "" {
				prefix += " 在 " + condText + " 条件下"
			}
			body := prefix + "观察到：" + raw
			if suffix != "" {
				body += suffix
			}
			return body
		}
		return raw + suffix
	}

	actorPhrase := factActorDisplay(role)
	if auth != "" {
		authText := factAuthStateDisplay(auth)
		if authText != "" && !strings.Contains(actorPhrase, authText) {
			actorPhrase += authText
		}
	}
	prefix := actorPhrase
	if endpoint != "" {
		req := "请求 " + endpoint
		if method != "" {
			req = "请求 " + method + " " + endpoint
		}
		prefix += " " + req
	} else if method != "" {
		prefix += " 请求 " + method
	} else if condText != "" {
		prefix += " 在 " + condText + " 条件下"
	}
	body := raw
	if !strings.HasPrefix(body, prefix) {
		body = prefix + " " + body
	}
	return body + suffix
}

// applyFactConditioning 在开关开启时为 record_fact 补全结构化字段、执行否定
// 结论门禁并生成条件化摘要。payload 已包含旧的 summary/detail/evidence/... 字段。
func applyFactConditioning(payload map[string]any, it factItem, rawSummary string) error {
	claimType, err := normalizeFactClaimType(it.ClaimType)
	if err != nil {
		return err
	}
	scope, err := normalizeFactClaimScope(it.ClaimScope)
	if err != nil {
		return err
	}
	actor := normalizeFactActor(it.Actor)
	cond := normalizeFactConditions(it.Conditions)
	refs := normalizeFactEvidenceRefs(it.EvidenceRefs)
	validity := normalizeFactValidity(it.Validity)

	universal := factSummaryHasUniversalNegation(rawSummary)
	negative := claimType == factClaimTypeNegative || universal
	strictScope := scope == factClaimScopeVectorTested || scope == factClaimScopeCounterexampleConfirm

	if negative && strictScope && len(refs) == 0 {
		return fmt.Errorf(
			"claim_scope=%s 的否定结论必须提供非空 evidence_refs（至少一项 transcript_uuid/traffic_id/artifact_id/node_id）；请补充证据引用，或将 claim_scope 降为 %s",
			scope, factClaimScopeSingleProbe,
		)
	}

	payload["actor"] = actor
	if claimType != "" {
		payload["claim_type"] = claimType
	}
	if scope != "" {
		payload["claim_scope"] = scope
	}
	if cond != nil {
		payload["conditions"] = cond
	}
	if len(refs) > 0 {
		payload["evidence_refs"] = refs
	}
	if validity != nil {
		payload["validity"] = validity
	}

	summary := composeConditionedFactSummary(rawSummary, actor, cond, claimType, scope, universal)
	if summary != rawSummary {
		payload["original_summary"] = rawSummary
		payload["summary"] = summary
	}
	return nil
}

// factStructuredPayloadFields 把 fact payload 里的条件化结构字段透出到紧凑视图。
func factStructuredPayloadFields(m map[string]any, p map[string]any) {
	if v, ok := p["claim_type"]; ok && v != nil && v != "" {
		m["claim_type"] = v
	}
	if v, ok := p["claim_scope"]; ok && v != nil && v != "" {
		m["claim_scope"] = v
	}
	if v, ok := p["actor"]; ok && v != nil {
		m["actor"] = v
	}
	if v, ok := p["conditions"]; ok && v != nil {
		m["conditions"] = v
	}
	if v, ok := p["evidence_refs"]; ok && v != nil {
		m["evidence_refs"] = v
	}
	if v, ok := p["validity"]; ok && v != nil {
		m["validity"] = v
	}
	if v, ok := p["state_key"]; ok && v != nil && v != "" {
		m["state_key"] = v
	}
	if v, ok := p["original_summary"]; ok && v != nil && v != "" {
		m["original_summary"] = v
	}
	if OrgScoutRoutingEnabled() {
		if v, ok := p[ReconAssessmentField]; ok && v != nil {
			m[ReconAssessmentField] = v
		}
	}
	if OrgBoundedBranchEnabled() {
		for _, key := range []string{"noise_policy", "digest_only", "trace_ref"} {
			if v, ok := p[key]; ok && v != nil {
				m[key] = v
			}
		}
	}
}

func factEvidenceRefInt(v any) (int64, bool) {
	switch v := v.(type) {
	case int64:
		return v, v > 0
	case int:
		return int64(v), v > 0
	case float64:
		return int64(v), v > 0
	case string:
		id, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return id, err == nil && id > 0
	default:
		return 0, false
	}
}

// annotateEvidenceRefValidation 在 host 能提供核验入口时，对 evidence_refs 做
// 尽力而为的存在性/归属检查，并把无法解析的引用写入 payload.evidence_refs_unresolved。
// 不阻断写入（G3.1 门禁只要求非空结构），但让 Planner 明确知道哪些引用尚未核实。
func (t *ToolSet) annotateEvidenceRefValidation(payload map[string]any) {
	if t == nil {
		return
	}
	refs, ok := payload["evidence_refs"].([]map[string]any)
	if !ok || len(refs) == 0 {
		return
	}
	var unresolved []string
	for i, ref := range refs {
		if v, exists := ref["node_id"]; exists {
			if id, ok := factEvidenceRefInt(v); ok {
				if t.ts != nil {
					n, err := t.ts.GetNodeWithSources(id)
					if err != nil || n == nil {
						unresolved = append(unresolved, fmt.Sprintf("evidence_refs[%d].node_id=%v", i, v))
					}
				}
			}
		}
		if v, exists := ref["traffic_id"]; exists && t.taskTrafficChecker != nil && t.taskID > 0 {
			ok, err := t.taskTrafficChecker(context.Background(), t.taskID, fmt.Sprint(v))
			if err != nil || !ok {
				unresolved = append(unresolved, fmt.Sprintf("evidence_refs[%d].traffic_id=%v", i, v))
			}
		}
	}
	if len(unresolved) > 0 {
		payload["evidence_refs_unresolved"] = unresolved
	}
}
