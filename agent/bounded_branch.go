// G4.2 有界分支并行 Worker（1～3 个）与结论回收（开关 ORG_BOUNDED_BRANCH，默认关闭）。
//
// Planner 通过 add_intent / add_review_intent 的分支元数据（branch_of、
// divergence_axis、budget_cap_tokens、max_duration_s、noise_policy=digest_only）派生
// 互异假设轴的有界分支；工具层确定性限制同父活跃分支数 ≤3 且分支预算合计不超过父任务
// 剩余预算。Worker 侧收紧时长/Token 预算，并把 record_fact/report_finding 的写回裁剪为
// 结论摘要 + 关键条件/evidence_ref + trace 引用，大段原始输出留在 work trace 中。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	// BranchNoisePolicyDigestOnly 只把结论摘要/关键条件/trace 引用提升到图顶层。
	BranchNoisePolicyDigestOnly = "digest_only"
	// MaxActiveBranchesPerParent 是同一父目标/意图下允许的活跃分支上限。
	MaxActiveBranchesPerParent = 3
	// BranchDigestMaxRunes 是分支写回摘要/证据的最大字符数（rune）。
	BranchDigestMaxRunes = 500
)

// BranchMeta 是分支意图 payload 的结构化元数据。
type BranchMeta struct {
	BranchOf        int64
	DivergenceAxis  string
	BudgetCapTokens int64
	MaxDurationS    int64
	NoisePolicy     string
}

func anyToInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return i, true
	default:
		return 0, false
	}
}

func branchMetaFromMap(p map[string]any) (BranchMeta, bool) {
	if p == nil {
		return BranchMeta{}, false
	}
	var meta BranchMeta
	meta.BranchOf, _ = anyToInt64(p["branch_of"])
	meta.DivergenceAxis, _ = p["divergence_axis"].(string)
	meta.DivergenceAxis = strings.TrimSpace(meta.DivergenceAxis)
	meta.BudgetCapTokens, _ = anyToInt64(p["budget_cap_tokens"])
	meta.MaxDurationS, _ = anyToInt64(p["max_duration_s"])
	meta.NoisePolicy, _ = p["noise_policy"].(string)
	meta.NoisePolicy = strings.TrimSpace(meta.NoisePolicy)
	isBranch := meta.BranchOf > 0 || meta.DivergenceAxis != "" || meta.NoisePolicy == BranchNoisePolicyDigestOnly
	return meta, isBranch
}

// parseIntentBranchMeta 从意图节点 payload 读取分支元数据；普通意图返回 false。
func parseIntentBranchMeta(intent *db.Node) (BranchMeta, bool) {
	if intent == nil {
		return BranchMeta{}, false
	}
	var p map[string]any
	if json.Unmarshal(intent.Payload, &p) != nil {
		return BranchMeta{}, false
	}
	return branchMetaFromMap(p)
}

func (t *ToolSet) branchMetaForIntent(intentID int64) (BranchMeta, bool) {
	if t == nil || t.ts == nil || intentID <= 0 {
		return BranchMeta{}, false
	}
	n, err := t.ts.GetNode(intentID)
	if err != nil || n == nil || n.Kind != db.KindIntent {
		return BranchMeta{}, false
	}
	return parseIntentBranchMeta(n)
}

func branchIntentActive(state string) bool {
	switch state {
	case "open", "running", "assigned", "proposed":
		return true
	default:
		return false
	}
}

func boundedBranchRemainingTokens(bs *BudgetState) (int64, bool) {
	if bs == nil {
		return 0, false
	}
	if bs.Task.Tokens == Unlimited || bs.Remaining.Tokens == Unlimited {
		return 0, false
	}
	if bs.Task.Tokens == 0 && bs.Remaining.Tokens == 0 && !bs.Restricted {
		return 0, false
	}
	return bs.Remaining.Tokens, true
}

// boundedBranchSchemaProps 返回开关开启时 add_intent/add_review_intent 的分支字段。
func boundedBranchSchemaProps() map[string]any {
	return map[string]any{
		"branch_of":         idp("可选：父目标/父意图节点 id；填写即创建有界分支（同父活跃分支上限 3 个）。"),
		"divergence_axis":   str("分支与兄弟分支正交的假设轴（branch_of 分支必填，如 auth_bypass / file_upload / ssrf）；同 branch_of 下不可重复。"),
		"budget_cap_tokens": idp("可选：该分支 token 预算上限（正整数）；所有活跃分支合计不得超过父任务剩余预算。"),
		"max_duration_s":    idp("可选：该分支墙钟预算上限（秒）；Worker 执行时会被硬 clamp。"),
		"noise_policy": map[string]any{
			"type": "string", "enum": []string{BranchNoisePolicyDigestOnly},
			"description": "分支噪声策略：digest_only 只把已验证结论/关键条件/evidence_ref 提升到图顶层，大段原始输出留在 work trace。",
		},
	}
}

func (it intentItem) hasBranchFields() bool {
	return it.BranchOf != 0 || strings.TrimSpace(it.DivergenceAxis) != "" || it.BudgetCapTokens != 0 ||
		it.MaxDurationS != 0 || strings.TrimSpace(it.NoisePolicy) != ""
}

// applyBoundedBranchPayload 校验并写入分支意图元数据；开关关闭时保持旧行为忽略这些字段。
func (t *ToolSet) applyBoundedBranchPayload(payload map[string]any, it intentItem) error {
	if !OrgBoundedBranchEnabled() {
		return nil
	}
	if !it.hasBranchFields() {
		return nil
	}
	if it.BranchOf <= 0 {
		return fmt.Errorf("branch_of 必填（父目标/父意图节点 id）：divergence_axis/budget_cap_tokens/max_duration_s/noise_policy 只能随分支意图使用")
	}
	if t == nil || t.ts == nil {
		return fmt.Errorf("分支意图需要任务探索图上下文")
	}
	parent, err := t.ts.GetNodeWithSources(it.BranchOf)
	if err != nil || parent == nil {
		return fmt.Errorf("branch_of 父节点 #%d 不存在于本任务或直接关联任务", it.BranchOf)
	}
	if parent.Kind != db.KindGoal && parent.Kind != db.KindIntent {
		return fmt.Errorf("branch_of 必须是父目标(goal)或父意图(intent)节点，收到 kind=%q", parent.Kind)
	}
	axis := strings.TrimSpace(it.DivergenceAxis)
	if axis == "" {
		return fmt.Errorf("branch_of=%d 的分支必须提供 divergence_axis（与兄弟分支正交的假设轴）", it.BranchOf)
	}
	noise := strings.TrimSpace(it.NoisePolicy)
	if noise == "" {
		noise = BranchNoisePolicyDigestOnly
	}
	if noise != BranchNoisePolicyDigestOnly {
		return fmt.Errorf("noise_policy 非法值 %q：只允许 %s", noise, BranchNoisePolicyDigestOnly)
	}
	if it.BudgetCapTokens < 0 {
		return fmt.Errorf("budget_cap_tokens 不能为负数")
	}
	if it.MaxDurationS < 0 {
		return fmt.Errorf("max_duration_s 不能为负数")
	}

	intents, err := t.ts.ListByKind(db.KindIntent, 1000)
	if err != nil {
		return fmt.Errorf("读取分支队列失败：%w", err)
	}
	activeSiblings := 0
	committedTokens := int64(0)
	axisLower := strings.ToLower(axis)
	for _, n := range intents {
		if n == nil || !branchIntentActive(n.State) {
			continue
		}
		meta, isBranch := parseIntentBranchMeta(n)
		if !isBranch {
			continue
		}
		if meta.BudgetCapTokens > 0 {
			committedTokens += meta.BudgetCapTokens
		}
		if meta.BranchOf != it.BranchOf {
			continue
		}
		activeSiblings++
		if strings.ToLower(meta.DivergenceAxis) == axisLower {
			return fmt.Errorf("branch_of #%d 下已有同轴活跃分支 #%d（divergence_axis=%q）：请选择正交轴或复用现有分支，不要重复派生", it.BranchOf, n.ID, meta.DivergenceAxis)
		}
	}
	if activeSiblings >= MaxActiveBranchesPerParent {
		return fmt.Errorf("branch_of #%d 已有 %d 个活跃分支（上限 %d）：请先收敛/等待现有分支产出，或复用已有轴，不要继续裂变", it.BranchOf, activeSiblings, MaxActiveBranchesPerParent)
	}

	effectiveCap := it.BudgetCapTokens
	if remaining, finite := boundedBranchRemainingTokens(t.portfolioBudget); finite {
		if remaining <= 0 {
			return fmt.Errorf("父任务剩余预算为 0，不能派发新分支")
		}
		if effectiveCap > 0 {
			if committedTokens+effectiveCap > remaining {
				return fmt.Errorf("分支预算合计将超过父任务剩余预算：已占用 %d + 本次 %d > 剩余 %d tokens；请调低 budget_cap_tokens 或等待在跑分支结束", committedTokens, effectiveCap, remaining)
			}
		} else {
			available := remaining - committedTokens
			if available <= 0 {
				return fmt.Errorf("父任务剩余预算 %d tokens 已被活跃分支预算合计 %d 占满，不能派发新分支", remaining, committedTokens)
			}
			effectiveCap = available
		}
	}
	payload["branch_of"] = it.BranchOf
	payload["divergence_axis"] = axis
	payload["noise_policy"] = noise
	if effectiveCap > 0 {
		payload["budget_cap_tokens"] = effectiveCap
	}
	if it.MaxDurationS > 0 {
		payload["max_duration_s"] = it.MaxDurationS
	}
	return nil
}

// clampIntentBudget 在模板/分支约束下收紧 Worker 预算（只能收紧不能放宽）。
// 该函数由 G4.2 扩展现有 G4.1 预算函数：普通意图不变。
func clampBoundedBranchRunBudget(intent *db.Node, maxTurns int, runTimeout time.Duration) (int, time.Duration) {
	if meta, ok := parseIntentBranchMeta(intent); ok && meta.MaxDurationS > 0 {
		capDur := time.Duration(meta.MaxDurationS) * time.Second
		if runTimeout <= 0 || runTimeout > capDur {
			runTimeout = capDur
		}
	}
	return maxTurns, runTimeout
}

// branchTraceRef 是分支写回里指向 work trace 的确定性引用。
func branchTraceRef(intentID int64) map[string]any {
	return map[string]any{
		"tool":      "get_worker_trace",
		"intent_id": intentID,
		"hint":      "原始工具输出/大段扫描结果保留在该 work 的 trace 中，用 get_worker_trace 按 step_id 查看",
	}
}

func truncateRunesWithEllipsis(s string, max int) (string, bool) {
	if max <= 0 {
		return "", s != ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s, false
	}
	if max == 1 {
		return "…", true
	}
	return string(r[:max-1]) + "…", true
}

// applyBranchDigestToFactPayload 将分支 fact 裁成 digest：摘要/证据≤500 字，
// detail 原始大段输出不进入图顶层（用 trace 引用回查），结构化条件/evidence_ref 保留。
func applyBranchDigestToFactPayload(payload map[string]any, meta BranchMeta, intentID int64) {
	if payload == nil || meta.NoisePolicy != BranchNoisePolicyDigestOnly {
		return
	}
	payload["noise_policy"] = BranchNoisePolicyDigestOnly
	payload["digest_only"] = true
	payload["trace_ref"] = branchTraceRef(intentID)
	if s, ok := payload["summary"].(string); ok {
		if out, truncated := truncateRunesWithEllipsis(s, BranchDigestMaxRunes); truncated {
			payload["summary"] = out
			payload["summary_truncated"] = true
			payload["summary_original_sha256"] = sha256Hex(s)
		}
	}
	if os, ok := payload["original_summary"].(string); ok && os != "" {
		if out, truncated := truncateRunesWithEllipsis(os, BranchDigestMaxRunes); truncated {
			payload["original_summary"] = out
			payload["original_summary_truncated"] = true
		}
	}
	if d, ok := payload["detail"].(string); ok && d != "" {
		delete(payload, "detail")
		payload["detail_omitted"] = true
		payload["detail_omitted_bytes"] = len(d)
		payload["detail_sha256"] = sha256Hex(d)
	}
	if e, ok := payload["evidence"].(string); ok && e != "" {
		if out, truncated := truncateRunesWithEllipsis(e, BranchDigestMaxRunes); truncated {
			payload["evidence"] = out
			payload["evidence_truncated"] = true
			payload["evidence_original_sha256"] = sha256Hex(e)
		}
	}
}

// applyBranchDigestFindingFields 裁剪分支 finding 的可写入文本字段（保留 grade/流量证据）。
func applyBranchDigestFindingFields(summary, evidence, counterevidence, confidence string) (string, string, string, string) {
	summary, _ = truncateRunesWithEllipsis(summary, BranchDigestMaxRunes)
	evidence, _ = truncateRunesWithEllipsis(evidence, BranchDigestMaxRunes)
	counterevidence, _ = truncateRunesWithEllipsis(counterevidence, BranchDigestMaxRunes)
	confidence, _ = truncateRunesWithEllipsis(confidence, BranchDigestMaxRunes)
	return summary, evidence, counterevidence, confidence
}

// branchTokenBudget 是分支意图的 token 预算硬计数（usage sink 累加，工具层拦截）。
type branchTokenBudget struct {
	used atomic.Int64
	cap  int64
}

func newBranchTokenBudget(cap int64, initial int64) *branchTokenBudget {
	b := &branchTokenBudget{cap: cap}
	if initial > 0 {
		b.used.Store(initial)
	}
	return b
}

func (b *branchTokenBudget) addUsage(u llm.Usage) {
	if b == nil {
		return
	}
	tokens := int64(u.InputTokens + u.OutputTokens)
	if tokens > 0 {
		b.used.Add(tokens)
	}
}

func (b *branchTokenBudget) usedTokens() int64 {
	if b == nil {
		return 0
	}
	return b.used.Load()
}

func (b *branchTokenBudget) exceeded() bool {
	return b != nil && b.cap > 0 && b.used.Load() >= b.cap
}

// priorIntentTokens 读取该意图已落库的 token 用量（重跑/续跑时计入分支预算）。
func priorIntentTokens(ts *db.ExplorationStore, intentID int64) int64 {
	if ts == nil || intentID <= 0 {
		return 0
	}
	rows, err := ts.TokenStatsBySession()
	if err != nil {
		return 0
	}
	key := fmt.Sprintf("intent:%d", intentID)
	for _, row := range rows {
		if row.Session == key {
			return int64(row.InputTokens + row.OutputTokens)
		}
	}
	return 0
}

var branchBudgetExemptTools = map[string]bool{
	"record_fact": true, "insert_assets": true, "report_finding": true,
}

type branchBudgetedTool struct {
	actool.CoreTool
	budget *branchTokenBudget
	label  string
}

func (t *branchBudgetedTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if t.budget != nil && t.budget.exceeded() && !branchBudgetExemptTools[t.Name()] {
		label := t.label
		if label == "" {
			label = "branch"
		}
		return actool.Errorf(fmt.Sprintf("[Budget reached] %s token cap reached (%d/%d tokens): stop probing and write back verified conclusions with record_fact/report_finding; raw output stays in work trace.", label, t.budget.usedTokens(), t.budget.cap)), nil
	}
	return t.CoreTool.Call(ctx, in, tc)
}

func wrapBranchTokenBudget(tools []actool.CoreTool, budget *branchTokenBudget) []actool.CoreTool {
	return wrapTokenBudgetCap(tools, budget, "branch")
}

func wrapTokenBudgetCap(tools []actool.CoreTool, budget *branchTokenBudget, label string) []actool.CoreTool {
	if budget == nil {
		return tools
	}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, tool := range tools {
		if tool == nil {
			continue
		}
		out = append(out, &branchBudgetedTool{CoreTool: tool, budget: budget, label: label})
	}
	return out
}

func withBranchTokenUsageSink(ctx context.Context, budget *branchTokenBudget) context.Context {
	if budget == nil {
		return ctx
	}
	return llmrec.WithUsageSink(ctx, budget.addUsage)
}

func branchWorkerGuidance(meta BranchMeta) string {
	var b strings.Builder
	b.WriteString("\n\n【有界分支（bounded branch）纪律】：本意图是父节点 #")
	b.WriteString(fmt.Sprint(meta.BranchOf))
	b.WriteString(" 下的分支，divergence_axis=")
	b.WriteString(meta.DivergenceAxis)
	b.WriteString("；只沿该假设轴探索，不要重复兄弟分支。")
	if meta.BudgetCapTokens > 0 {
		b.WriteString(fmt.Sprintf(" 本分支 token 预算上限 %d（达到后只能写回），", meta.BudgetCapTokens))
	}
	if meta.MaxDurationS > 0 {
		b.WriteString(fmt.Sprintf("墙钟上限 %d 秒，", meta.MaxDurationS))
	}
	b.WriteString("noise_policy=digest_only：写回 record_fact/report_finding 时只保留已验证结论摘要（≤500 字）、关键参数/条件与 evidence_ref；大段原始扫描/fuzz 输出不要塞进 fact/finding，它们保留在本 work trace 中，Planner 会用 get_worker_trace 按 step_id 回查。")
	return b.String()
}

// plannerBoundedBranchDiscipline 是 ORG_BOUNDED_BRANCH 开启时追加到 Planner system 的固定尾纪律。
const plannerBoundedBranchDiscipline = "【有界分支并行纪律（代码固定尾，优先级高于 DB 正文）】需要并行探索互斥/高噪音假设时，用 add_intent（或 add_review_intent）的分支元数据派生有界分支：branch_of=父目标/父意图 id、divergence_axis=与兄弟分支正交的假设轴（如 auth_bypass / file_upload / ssrf，同父不可重复）、budget_cap_tokens、max_duration_s、noise_policy=\"digest_only\"。同一 branch_of 最多 3 个活跃分支，超过时应先收敛/等待产出而不是继续裂变；所有活跃分支的 budget_cap_tokens 合计不得超过父任务剩余预算。分支写回只提升已验证结论+关键条件+evidence_ref（摘要/证据≤500 字）并附 trace_ref，大段原始输出留在 work trace；需要原文时用 get_worker_trace(intent_id, step_ids=[...]) 回查。"
