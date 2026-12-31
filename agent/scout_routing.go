// G4.1 侦察兵预评估与分流模板（开关 ORG_SCOUT_ROUTING，默认关闭）。
//
// 本文件注册内置意图模板 recon_assess：Planner 通过 add_intent(template="recon_assess")
// 派发短预算只读侦察意图；Worker 完成时通过 record_fact.recon_assessment 写入结构化评估，
// 由 graph_overview / Planner 态势按资产突出展示。所有新行为仅在开关开启时生效，
// 关闭态不改变既有 Planner/Worker 提示、schema 与执行策略。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	// IntentTemplateReconAssess 是内置短预算侦察意图模板名。
	IntentTemplateReconAssess = "recon_assess"
	// ReconAssessmentField 是 Fact payload 中结构化评估的字段名。
	ReconAssessmentField = "recon_assessment"
	// ReconAssessMaxToolCalls 是侦察意图的工具调用/步数硬上限。
	ReconAssessMaxToolCalls = 40
	// ReconAssessMaxDurationSeconds 是侦察意图的墙钟硬上限（15 分钟）。
	ReconAssessMaxDurationSeconds = 15 * 60
	// ReconAssessToolPolicy 标记该意图只允许只读探测与文档读取。
	ReconAssessToolPolicy = "read_only_probe_and_documents"

	ReconModeSoloDirect  = "solo_direct"
	ReconModeStagedChain = "staged_chain"
)

// IntentTemplateSpec 描述一个内置意图模板的静态契约。
type IntentTemplateSpec struct {
	Name         string
	Description  string
	MaxToolCalls int
	MaxDuration  time.Duration
	ToolPolicy   string
}

var builtinIntentTemplateOrder = []string{IntentTemplateReconAssess}

var builtinIntentTemplates = map[string]IntentTemplateSpec{
	IntentTemplateReconAssess: {
		Name:         IntentTemplateReconAssess,
		Description:  "短预算只读侦察预评估：40 次工具调用/15 分钟硬上限，仅只读探测与文档读取，完成时写回结构化 recon_assessment Fact 供 Planner 分流。",
		MaxToolCalls: ReconAssessMaxToolCalls,
		MaxDuration:  time.Duration(ReconAssessMaxDurationSeconds) * time.Second,
		ToolPolicy:   ReconAssessToolPolicy,
	},
}

// BuiltinIntentTemplates 返回内置意图模板（声明顺序的拷贝）。
func BuiltinIntentTemplates() []IntentTemplateSpec {
	out := make([]IntentTemplateSpec, 0, len(builtinIntentTemplateOrder))
	for _, name := range builtinIntentTemplateOrder {
		out = append(out, builtinIntentTemplates[name])
	}
	return out
}

// BuiltinIntentTemplate 按名称查找内置意图模板。
func BuiltinIntentTemplate(name string) (IntentTemplateSpec, bool) {
	spec, ok := builtinIntentTemplates[strings.TrimSpace(name)]
	return spec, ok
}

// IntentTemplateNames 返回可用内置意图模板名，供错误提示使用。
func IntentTemplateNames() []string {
	return append([]string(nil), builtinIntentTemplateOrder...)
}

// ReconAssessmentSchema 返回 record_fact.recon_assessment 的 JSON Schema。
func ReconAssessmentSchema() map[string]any {
	return obj(map[string]any{
		"tech_stack":            str("识别到的技术栈摘要（如 nginx 1.25 / PHP 8.2 / Vue3）。"),
		"auth_required":         map[string]any{"type": "boolean", "description": "目标入口是否需要认证/登录态。"},
		"estimated_chain_depth": map[string]any{"type": "integer", "minimum": 1, "maximum": 5, "description": "预估利用链深度（1..5；越深越需要分阶段推进）。"},
		"candidate_vuln_classes": map[string]any{
			"type": "array", "items": map[string]any{"type": "string"},
			"description": "候选漏洞类别列表（如 sqli / auth_bypass / ssrf / credential_chain）。",
		},
		"recommended_mode": map[string]any{
			"type": "string", "enum": []string{ReconModeSoloDirect, ReconModeStagedChain},
			"description": "分流建议：solo_direct=浅层单洞由单个 Worker 直取；staged_chain=多阶段/多凭据链按 suggested_stages 拆分阶段意图链。",
		},
		"suggested_stages": map[string]any{
			"type": "array", "items": map[string]any{"type": "string"},
			"description": "建议的阶段列表（staged_chain 时按顺序列阶段目标；solo_direct 可为空数组）。",
		},
	}, "tech_stack", "auth_required", "estimated_chain_depth", "candidate_vuln_classes", "recommended_mode", "suggested_stages")
}

// applyIntentTemplateToPayload 在开关开启且调用方指定 template 时写入模板契约。
// 开关关闭时保持旧行为：忽略 template，不新增任何 payload 字段。
func applyIntentTemplateToPayload(payload map[string]any, template string) error {
	if !OrgScoutRoutingEnabled() {
		return nil
	}
	name := strings.TrimSpace(template)
	if name == "" {
		return nil
	}
	spec, ok := BuiltinIntentTemplate(name)
	if !ok {
		return fmt.Errorf("未知意图模板 %q；可用模板：%s", name, strings.Join(IntentTemplateNames(), ", "))
	}
	if spec.Name == IntentTemplateReconAssess {
		payload["template"] = spec.Name
		payload["budget"] = map[string]any{
			"max_tool_calls":       spec.MaxToolCalls,
			"max_duration_seconds": int(spec.MaxDuration / time.Second),
			"hard_cap":             true,
		}
		payload["tool_policy"] = spec.ToolPolicy
	}
	return nil
}

// intentTemplateName 读取意图 payload 中的模板名（旧意图返回空串）。
func intentTemplateName(intent *db.Node) string {
	if intent == nil {
		return ""
	}
	var p struct {
		Template string `json:"template"`
	}
	if json.Unmarshal(intent.Payload, &p) != nil {
		return ""
	}
	return strings.TrimSpace(p.Template)
}

func isReconAssessIntent(intent *db.Node) bool {
	return intentTemplateName(intent) == IntentTemplateReconAssess
}

// clampIntentBudget 把意图模板的硬上限叠加到 Worker 既有预算上：只能收紧、不能放宽。
func clampIntentBudget(intent *db.Node, maxTurns int, runTimeout time.Duration) (int, time.Duration) {
	if !isReconAssessIntent(intent) {
		return maxTurns, runTimeout
	}
	spec, ok := BuiltinIntentTemplate(IntentTemplateReconAssess)
	if !ok {
		return maxTurns, runTimeout
	}
	if maxTurns <= 0 || maxTurns > spec.MaxToolCalls {
		maxTurns = spec.MaxToolCalls
	}
	if runTimeout <= 0 || runTimeout > spec.MaxDuration {
		runTimeout = spec.MaxDuration
	}
	return maxTurns, runTimeout
}

// reconAssessAllowedTools 是 recon_assess 意图允许的工具集合：只读探测、文档读取与
// 探索图写回（record_fact 等）保留；重型扫描、漏洞上报、凭据写入与文件写入一律移除。
var reconAssessAllowedTools = map[string]bool{
	// SDK read-only probing / document reading
	"Read": true, "LS": true, "Bash": true, "Grep": true, "WebFetch": true,
	// exploration graph read + writeback
	"record_fact": true, "insert_assets": true, "list_assets": true, "list_findings": true,
	"search_vulns": true, "get_vuln": true, "get_poc": true,
	"get_worker_trace": true, "search_all_worker_traces": true, "node_detail": true,
	// optional read-only side tools
	"list_artifacts": true, "view_image": true, "list_untested_assets": true,
}

// filterToolsForIntent 按意图模板限制 Worker 工具集；普通意图原样返回。
func filterToolsForIntent(intent *db.Node, tools []actool.CoreTool) []actool.CoreTool {
	if !isReconAssessIntent(intent) {
		return tools
	}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, tool := range tools {
		if tool == nil {
			continue
		}
		if reconAssessAllowedTools[tool.Name()] {
			out = append(out, tool)
		}
	}
	return out
}

// reconToolBudgetExempt 是预算耗尽后仍允许调用的探索图写回工具，保证收尾阶段
// 能把 recon_assessment Fact 落库，不被探测预算误伤。
var reconToolBudgetExempt = map[string]bool{"record_fact": true, "insert_assets": true}

type reconBudgetedTool struct {
	actool.CoreTool
	used  *atomic.Int64
	limit int64
}

func (t *reconBudgetedTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if !reconToolBudgetExempt[t.Name()] {
		if n := t.used.Add(1); n > t.limit {
			return actool.Errorf(fmt.Sprintf("recon_assess 工具调用预算已用尽（硬上限 %d 次）：停止探测并调用 record_fact 写回 recon_assessment", t.limit)), nil
		}
	}
	return t.CoreTool.Call(ctx, in, tc)
}

// wrapReconToolBudget 为 recon_assess 意图的工具调用加确定性硬计数（40 次），
// 与 Worker MaxTurns/MaxDuration 收紧共同构成预算硬上限。普通意图原样返回。
func wrapReconToolBudget(intent *db.Node, tools []actool.CoreTool) []actool.CoreTool {
	if !isReconAssessIntent(intent) {
		return tools
	}
	used := &atomic.Int64{}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, tool := range tools {
		if tool == nil {
			continue
		}
		out = append(out, &reconBudgetedTool{CoreTool: tool, used: used, limit: int64(ReconAssessMaxToolCalls)})
	}
	return out
}

// reconAssessWorkerGuidance 注入 Worker 首条 user 上下文（不进 system 固定前缀）。
func reconAssessWorkerGuidance() string {
	return "\n\n【recon_assess 侦察预评估模板（硬约束）】：本次意图是短预算只读侦察，只允许只读探测与文档读取（禁止爆破、重型扫描、利用、写入目标或修改本地文件）；引擎已移除 scan_with_nuclei/report_finding/凭据写入/Write/Edit 等工具。\n" +
		"硬上限：最多 40 次工具调用、15 分钟（由引擎强制 clamp，不能提高）；完成或预算耗尽前必须写回结论。\n" +
		"写回方式：调用 record_fact，intent_id 填本意图 id，asset_ids 填目标资产 id，并在顶层附带 recon_assessment 对象：\n" +
		`{"tech_stack":"...","auth_required":false,"estimated_chain_depth":1,"candidate_vuln_classes":["..."],"recommended_mode":"solo_direct|staged_chain","suggested_stages":["..."]}` + "\n" +
		"- estimated_chain_depth 必须在 1..5；recommended_mode 只能是 solo_direct（浅层单洞，单 Worker 直取，不要拆多阶段链）或 staged_chain（多阶段/多凭据汇合，按 suggested_stages 拆阶段）。\n" +
		"- 只写实际观察到的证据；优先识别技术栈、入口/认证面、候选漏洞类与预计链深，不做利用验证。"
}

// plannerScoutRoutingDiscipline 是 ORG_SCOUT_ROUTING 开启时追加到 Planner system 的固定尾纪律。
const plannerScoutRoutingDiscipline = "【侦察兵预评估与分流纪律（代码固定尾，优先级高于 DB 正文）】当发现新的高价值目标或入口且尚未评估时，可用 add_intent 的 template=\"recon_assess\" 派发短预算侦察意图（硬上限 40 次工具调用/15 分钟，仅只读探测与文档读取，禁重型爆破）。Worker 完成时写回结构化 recon_assessment Fact，并在 graph_overview 的 recon_assessments 高亮显示（可用 graph_overview 的 asset_id 参数按资产查询）。据此分流：estimated_chain_depth 小、recommended_mode=solo_direct 的浅层单洞目标优先直接派单个 Worker 直取，不要拆成多阶段链；recommended_mode=staged_chain（多阶段/多凭据汇合类目标）则按 suggested_stages 拆分为多阶段子 Goal/Intent 链并逐阶段验收。"

func reconAssessmentRoutingHint(mode string, depth int) string {
	switch mode {
	case ReconModeSoloDirect:
		return "solo_direct：浅层单洞，优先派单个 Worker 直取，避免拆成多阶段链"
	case ReconModeStagedChain:
		return "staged_chain：多阶段/多凭据链，按 suggested_stages 拆分为多阶段子 Goal/Intent 链并逐阶段验收"
	default:
		if depth > 0 {
			return "未识别的 recommended_mode：请人工/Planner 按链深与候选漏洞类决定分流"
		}
		return "未识别的 recommended_mode：请人工/Planner 决定分流"
	}
}

// normalizeReconAssessment 校验并规范化 record_fact.recon_assessment 输入。
func normalizeReconAssessment(raw map[string]any) (map[string]any, error) {
	if raw == nil {
		return nil, fmt.Errorf("recon_assessment 必须是非空对象")
	}
	tech, err := normalizeReconTechStack(raw["tech_stack"])
	if err != nil {
		return nil, err
	}
	authRaw, ok := raw["auth_required"]
	if !ok {
		return nil, fmt.Errorf("recon_assessment.auth_required 必填（boolean）")
	}
	authRequired, ok := authRaw.(bool)
	if !ok {
		return nil, fmt.Errorf("recon_assessment.auth_required 必须是 boolean")
	}
	depthRaw, ok := raw["estimated_chain_depth"]
	if !ok {
		return nil, fmt.Errorf("recon_assessment.estimated_chain_depth 必填（1..5 整数）")
	}
	depth, ok := anyToInt(depthRaw)
	if !ok || depth < 1 || depth > 5 {
		return nil, fmt.Errorf("recon_assessment.estimated_chain_depth 必须是 1..5 的整数，收到 %v", depthRaw)
	}
	classes, err := normalizeReconStringList(raw["candidate_vuln_classes"], "candidate_vuln_classes", true)
	if err != nil {
		return nil, err
	}
	modeRaw, ok := raw["recommended_mode"]
	if !ok {
		return nil, fmt.Errorf("recon_assessment.recommended_mode 必填（%s | %s）", ReconModeSoloDirect, ReconModeStagedChain)
	}
	mode, ok := modeRaw.(string)
	if !ok {
		return nil, fmt.Errorf("recon_assessment.recommended_mode 必须是字符串（%s | %s）", ReconModeSoloDirect, ReconModeStagedChain)
	}
	mode = strings.TrimSpace(mode)
	if mode != ReconModeSoloDirect && mode != ReconModeStagedChain {
		return nil, fmt.Errorf("recon_assessment.recommended_mode 非法值 %q：只允许 %s 或 %s", modeRaw, ReconModeSoloDirect, ReconModeStagedChain)
	}
	stagesRaw, ok := raw["suggested_stages"]
	if !ok {
		return nil, fmt.Errorf("recon_assessment.suggested_stages 必填（数组，solo_direct 可为空）")
	}
	stages, err := normalizeReconStringList(stagesRaw, "suggested_stages", mode == ReconModeStagedChain)
	if err != nil {
		return nil, err
	}
	if mode == ReconModeStagedChain && len(stages) == 0 {
		return nil, fmt.Errorf("recon_assessment.suggested_stages 在 recommended_mode=staged_chain 时不能为空")
	}
	return map[string]any{
		"tech_stack":             tech,
		"auth_required":          authRequired,
		"estimated_chain_depth":  depth,
		"candidate_vuln_classes": classes,
		"recommended_mode":       mode,
		"suggested_stages":       stages,
	}, nil
}

func normalizeReconTechStack(v any) (any, error) {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil, fmt.Errorf("recon_assessment.tech_stack 不能为空")
		}
		return s, nil
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("recon_assessment.tech_stack 数组元素必须是字符串")
			}
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("recon_assessment.tech_stack 不能为空")
		}
		return out, nil
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("recon_assessment.tech_stack 不能为空")
		}
		return out, nil
	case nil:
		return nil, fmt.Errorf("recon_assessment.tech_stack 必填")
	default:
		return nil, fmt.Errorf("recon_assessment.tech_stack 必须是字符串或字符串数组")
	}
}

func normalizeReconStringList(v any, field string, required bool) ([]string, error) {
	if v == nil {
		if required {
			return nil, fmt.Errorf("recon_assessment.%s 不能为空", field)
		}
		return []string{}, nil
	}
	var raw []string
	switch t := v.(type) {
	case []any:
		for _, item := range t {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("recon_assessment.%s 数组元素必须是字符串", field)
			}
			raw = append(raw, s)
		}
	case []string:
		raw = append(raw, t...)
	default:
		return nil, fmt.Errorf("recon_assessment.%s 必须是字符串数组", field)
	}
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	if required && len(out) == 0 {
		return nil, fmt.Errorf("recon_assessment.%s 不能为空", field)
	}
	return out, nil
}

func anyToInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

// buildReconAssessmentsOverview 从 Fact 节点提取结构化 recon_assessment，按资产过滤并按
// 最新在前输出给 Planner 态势。anchors 为节点→资产锚点（由 db NodeAssets 提供，可为空）。
func buildReconAssessmentsOverview(factNodes []*db.Node, anchors map[int64][]int64, assetFilter int64) []map[string]any {
	out := make([]map[string]any, 0)
	for _, n := range factNodes {
		if n == nil || n.Kind != db.KindFact {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil {
			continue
		}
		raw, ok := p[ReconAssessmentField].(map[string]any)
		if !ok || len(raw) == 0 {
			continue
		}
		assetIDs := factAssetIDsFromPayloadAndAnchors(p, anchors[n.ID])
		if assetFilter > 0 && !containsInt64(assetIDs, assetFilter) {
			continue
		}
		entry := map[string]any{
			"fact_id":   n.ID,
			"summary":   p["summary"],
			"asset_ids": assetIDs,
		}
		for _, key := range []string{"tech_stack", "auth_required", "estimated_chain_depth", "candidate_vuln_classes", "recommended_mode", "suggested_stages"} {
			if v, exists := raw[key]; exists {
				entry[key] = v
			}
		}
		mode, _ := raw["recommended_mode"].(string)
		depth, _ := anyToInt(raw["estimated_chain_depth"])
		entry["routing_hint"] = reconAssessmentRoutingHint(mode, depth)
		out = append(out, entry)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func factAssetIDsFromPayloadAndAnchors(p map[string]any, anchors []int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	add := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if raw, ok := p["asset_ids"]; ok {
		switch list := raw.(type) {
		case []any:
			for _, item := range list {
				if id, ok := anyToInt(item); ok {
					add(int64(id))
				}
			}
		case []int64:
			for _, id := range list {
				add(id)
			}
		case []int:
			for _, id := range list {
				add(int64(id))
			}
		}
	}
	for _, id := range anchors {
		add(id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	if out == nil {
		out = []int64{}
	}
	return out
}

func containsInt64(list []int64, target int64) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

// reconAssessmentsOverviewFor 收集本任务带 recon_assessment 的 Fact，读取锚点后输出
// graph_overview 的高亮块。
func (t *ToolSet) reconAssessmentsOverviewFor(factNodes []*db.Node, assetFilter int64) []map[string]any {
	var ids []int64
	for _, n := range factNodes {
		if n == nil || n.Kind != db.KindFact {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil {
			continue
		}
		if raw, ok := p[ReconAssessmentField].(map[string]any); ok && len(raw) > 0 {
			ids = append(ids, n.ID)
		}
	}
	anchors := map[int64][]int64{}
	if t.ts != nil && len(ids) > 0 {
		if m, err := t.ts.NodeAssets(ids); err == nil && m != nil {
			anchors = m
		}
	}
	return buildReconAssessmentsOverview(factNodes, anchors, assetFilter)
}

const reconAssessmentOverviewNote = "recon_assess 侦察预评估（按资产关联并突出展示）：Planner 依据 recommended_mode 分流——solo_direct=单个 Worker 直取浅层单洞，staged_chain=按 suggested_stages 拆多阶段子 Goal/Intent 链并逐阶段验收。"
