// G4.3 Shadow Solo 双保险（开关 ORG_SHADOW_SOLO，默认关闭）。
//
// 触发：连续 K=2 个 Planner 周期无 Goal 进展且活跃意图重复率超阈值，或 Planner
// 主动调用 spawn_shadow_solo（工具默认 defaultUnbound，由 flag 放行）。派生 1 个独立
// Worker（干净首轮上下文：原始 Goal、Scope、精简基础事实目录索引、只读历史检索入口，
// 不预塞主线 stale/失败结论），预算独立封顶（≤主任务已耗 Token 20% 或剩余预算 30%），
// 同一时刻最多 1 个，超时/超预算自动停止且不影响主线 Worker；结果走正常证据门/去重入库。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	// ShadowSoloField 是意图 payload 的 Shadow Solo 标记字段。
	ShadowSoloField = "shadow_solo"
	// ShadowSoloDefaultMaxDurationS 是 Shadow Solo 默认墙钟上限（秒）。
	ShadowSoloDefaultMaxDurationS = 10 * 60
	// ShadowSoloConsumedPercent / ShadowSoloRemainingPercent 是预算上限比例。
	ShadowSoloConsumedPercent  = 20
	ShadowSoloRemainingPercent = 30
	// ShadowSoloFallbackCapTokens 在完全没有预算/用量信息时使用的保守兜底上限。
	ShadowSoloFallbackCapTokens = DefaultWorkerEstimateTokens
	// 默认自动触发参数。
	DefaultShadowSoloNoProgressRounds = 2
	DefaultShadowSoloDuplicateRate    = 0.5
)

// ShadowSoloMeta 是 Shadow Solo 意图的结构化元数据。
type ShadowSoloMeta struct {
	BudgetCapTokens int64
	MaxDurationS    int64
	TargetIntentID  int64
	GoalID          int64
	Subset          string
}

func parseShadowSoloMeta(intent *db.Node) (ShadowSoloMeta, bool) {
	if intent == nil {
		return ShadowSoloMeta{}, false
	}
	var p map[string]any
	if json.Unmarshal(intent.Payload, &p) != nil {
		return ShadowSoloMeta{}, false
	}
	active, _ := p[ShadowSoloField].(bool)
	if !active {
		return ShadowSoloMeta{}, false
	}
	meta := ShadowSoloMeta{}
	meta.BudgetCapTokens, _ = anyToInt64(p["shadow_budget_cap_tokens"])
	meta.MaxDurationS, _ = anyToInt64(p["shadow_max_duration_s"])
	meta.TargetIntentID, _ = anyToInt64(p["shadow_of_intent_id"])
	meta.GoalID, _ = anyToInt64(p["shadow_goal_id"])
	meta.Subset, _ = p["shadow_subset"].(string)
	meta.Subset = strings.TrimSpace(meta.Subset)
	return meta, true
}

func activeShadowSoloIntent(ts *db.ExplorationStore) (*db.Node, bool) {
	if ts == nil {
		return nil, false
	}
	intents, err := ts.ListByKind(db.KindIntent, 1000)
	if err != nil {
		return nil, false
	}
	for _, n := range intents {
		if n == nil || !branchIntentActive(n.State) {
			continue
		}
		if _, ok := parseShadowSoloMeta(n); ok {
			return n, true
		}
	}
	return nil, false
}

func shadowSoloBudgetCap(consumedTokens, remainingTokens int64, remainingFinite bool) int64 {
	caps := make([]int64, 0, 2)
	if consumedTokens > 0 {
		caps = append(caps, consumedTokens*ShadowSoloConsumedPercent/100)
	}
	if remainingFinite && remainingTokens > 0 {
		caps = append(caps, remainingTokens*ShadowSoloRemainingPercent/100)
	}
	if len(caps) == 0 {
		return ShadowSoloFallbackCapTokens
	}
	capTokens := caps[0]
	for _, c := range caps[1:] {
		if c < capTokens {
			capTokens = c
		}
	}
	if capTokens < 1 {
		capTokens = 1
	}
	return capTokens
}

func consumedTokensFromStats(ts *db.ExplorationStore) int64 {
	if ts == nil {
		return 0
	}
	rows, err := ts.TokenStatsBySession()
	if err != nil {
		return 0
	}
	var total int64
	for _, row := range rows {
		total += int64(row.InputTokens + row.OutputTokens)
	}
	return total
}

func shadowSoloBudgetInputs(ctx context.Context, t *ToolSet) (consumedTokens, remainingTokens int64, remainingFinite bool) {
	var bs *BudgetState
	if r := budgetRoundFrom(ctx); r.Meter != nil && r.Meter.l != nil {
		st := r.Meter.l.State()
		bs = &st
	} else if t != nil && t.portfolioBudget != nil {
		bs = t.portfolioBudget
	}
	if bs != nil {
		if bs.Task.Tokens != Unlimited && bs.Task.Tokens > 0 && bs.Remaining.Tokens != Unlimited {
			consumedTokens = bs.Task.Tokens - bs.Remaining.Tokens
			if consumedTokens < 0 {
				consumedTokens = 0
			}
			remainingTokens = bs.Remaining.Tokens
			return consumedTokens, remainingTokens, true
		}
		if bs.Remaining.Tokens != Unlimited && (bs.Restricted || bs.Task.Tokens > 0) {
			if bs.Remaining.Tokens < 0 {
				return 0, 0, true
			}
			remainingTokens = bs.Remaining.Tokens
			remainingFinite = true
		}
	}
	if t != nil && t.ts != nil {
		consumedTokens = consumedTokensFromStats(t.ts)
	}
	return consumedTokens, remainingTokens, remainingFinite
}

type shadowSoloRequest struct {
	TargetIntentID int64
	GoalID         int64
	Subset         string
	MaxDurationS   int64
}

// spawnShadowSoloIntent 确定性创建唯一活跃的 Shadow Solo 意图并返回元数据。
func (t *ToolSet) spawnShadowSoloIntent(ctx context.Context, req shadowSoloRequest) (int64, ShadowSoloMeta, error) {
	if !OrgShadowSoloEnabled() {
		return 0, ShadowSoloMeta{}, fmt.Errorf("ORG_SHADOW_SOLO 未开启，不能派生 Shadow Solo")
	}
	if t == nil || t.ts == nil {
		return 0, ShadowSoloMeta{}, fmt.Errorf("spawn_shadow_solo 需要任务探索图上下文")
	}
	if active, ok := activeShadowSoloIntent(t.ts); ok {
		return 0, ShadowSoloMeta{}, fmt.Errorf("已有活跃 Shadow Solo 意图 #%d（state=%s）：同一时刻最多 1 个，禁止重复派生", active.ID, active.State)
	}
	var anchors []int64
	if req.TargetIntentID > 0 {
		n, err := t.ts.GetNodeWithSources(req.TargetIntentID)
		if err != nil || n == nil || n.Kind != db.KindIntent {
			return 0, ShadowSoloMeta{}, fmt.Errorf("target_intent_id #%d 不是本任务或其直接关联任务的意图", req.TargetIntentID)
		}
		if m, err := t.ts.NodeAssets([]int64{n.ID}); err == nil {
			anchors = append(anchors, m[n.ID]...)
		}
	}
	if req.GoalID > 0 {
		n, err := t.ts.GetNodeWithSources(req.GoalID)
		if err != nil || n == nil || n.Kind != db.KindGoal {
			return 0, ShadowSoloMeta{}, fmt.Errorf("goal_id #%d 不是本任务或其直接关联任务的目标", req.GoalID)
		}
	}
	consumed, remaining, remainingFinite := shadowSoloBudgetInputs(ctx, t)
	if remainingFinite && remaining <= 0 {
		return 0, ShadowSoloMeta{}, fmt.Errorf("父任务剩余预算为 0，不能派生 Shadow Solo")
	}
	capTokens := shadowSoloBudgetCap(consumed, remaining, remainingFinite)
	maxDuration := req.MaxDurationS
	if maxDuration <= 0 {
		maxDuration = ShadowSoloDefaultMaxDurationS
	}
	subset := strings.TrimSpace(req.Subset)
	summary := "shadow_solo：独立探索同一目标子集"
	if subset != "" {
		summary = "shadow_solo：" + subset
	}
	summary, _ = truncateRunesWithEllipsis(summary, 200)
	payload := map[string]any{
		"summary":                  summary,
		ShadowSoloField:            true,
		"shadow_budget_cap_tokens": capTokens,
		"shadow_max_duration_s":    maxDuration,
		"shadow_created_by":        t.worker,
	}
	if subset != "" {
		payload["shadow_subset"] = subset
	}
	if req.TargetIntentID > 0 {
		payload["shadow_of_intent_id"] = req.TargetIntentID
	}
	if req.GoalID > 0 {
		payload["shadow_goal_id"] = req.GoalID
	}
	id, err := t.ts.AddIntent(payload, 7, anchors, t.worker)
	if err != nil {
		return 0, ShadowSoloMeta{}, err
	}
	if origin, _ := t.ts.OriginFactID(); origin > 0 {
		_ = t.ts.Link(origin, db.RelDerivedFrom, id)
	}
	meta := ShadowSoloMeta{
		BudgetCapTokens: capTokens, MaxDurationS: maxDuration,
		TargetIntentID: req.TargetIntentID, GoalID: req.GoalID, Subset: subset,
	}
	return id, meta, nil
}

func (t *ToolSet) spawnShadowSolo() actool.CoreTool {
	return t.writeExpTool("spawn_shadow_solo",
		"派生 1 个独立 Shadow Solo Worker，对同一目标子集做独立探索（干净上下文，不预置主线失败结论）。同一时刻最多 1 个；默认预算不超过主任务已耗 Token 的 20% 或剩余预算的 30%；超时/超预算自动停止，不影响主线 Worker；结果走正常证据门与 Finding 去重合并。",
		obj(map[string]any{
			"target_intent_id": idp("可选：要独立复核/补打的主线意图 id"),
			"goal_id":          idp("可选：目标 id（同一目标子集）"),
			"subset":           str("可选：目标子集/探索范围一句话描述"),
			"max_duration_s":   intp("可选：Shadow Solo 墙钟上限秒数（默认 600）"),
		}),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				TargetIntentID json.RawMessage `json:"target_intent_id"`
				GoalID         json.RawMessage `json:"goal_id"`
				Subset         string          `json:"subset"`
				MaxDurationS   int64           `json:"max_duration_s"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			id, meta, err := t.spawnShadowSoloIntent(ctx, shadowSoloRequest{
				TargetIntentID: pid(a.TargetIntentID), GoalID: pid(a.GoalID),
				Subset: a.Subset, MaxDurationS: a.MaxDurationS,
			})
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{
				"intent_id": id, ShadowSoloField: true,
				"budget_cap_tokens": meta.BudgetCapTokens,
				"max_duration_s":    meta.MaxDurationS,
				"target_intent_id":  meta.TargetIntentID,
				"goal_id":           meta.GoalID,
			})
		})
}

func clampShadowSoloRunBudget(intent *db.Node, maxTurns int, runTimeout time.Duration) (int, time.Duration) {
	if meta, ok := parseShadowSoloMeta(intent); ok && meta.MaxDurationS > 0 {
		capDur := time.Duration(meta.MaxDurationS) * time.Second
		if runTimeout <= 0 || runTimeout > capDur {
			runTimeout = capDur
		}
	}
	return maxTurns, runTimeout
}

// shadowSoloOverviewData 构造 Shadow Solo 干净首轮上下文：只含原始 Goal、Scope、
// 精简基础事实目录索引与只读历史检索入口；明确排除 stale/失败(negative) 结论。
func (t *ToolSet) shadowSoloOverviewData() map[string]any {
	out := map[string]any{"shadow_solo_clean_context": true}
	if t == nil {
		return out
	}
	if t.ts != nil {
		if desc, goal, err := t.ts.Root(); err == nil {
			out["task"] = map[string]any{"description": desc, "goal": goal}
		}
		facts, _ := t.ts.ListByKind(db.KindFact, 1000)
		index := make([]map[string]any, 0, 30)
		for _, n := range facts {
			if n == nil || n.Kind != db.KindFact {
				continue
			}
			var p map[string]any
			if json.Unmarshal(n.Payload, &p) != nil {
				continue
			}
			if factValidityStatus(p) == "stale" {
				continue // 不预塞主线已失效/待复核的否定结论
			}
			if ct, _ := p["claim_type"].(string); strings.EqualFold(strings.TrimSpace(ct), "negative") {
				continue // 不预塞主线失败/否定结论
			}
			summary, _ := p["summary"].(string)
			if strings.TrimSpace(summary) == "" {
				continue
			}
			summary, _ = truncateRunesWithEllipsis(summary, 200)
			item := map[string]any{"id": n.ID, "summary": summary}
			if c, _ := p["confidence"].(string); c != "" {
				item["confidence"] = c
			}
			index = append(index, item)
			if len(index) >= 50 {
				break
			}
		}
		out["fact_index"] = index
	}
	if t.as != nil && t.taskID > 0 {
		if rows, err := t.as.ListTaskScope(t.taskID); err == nil && len(rows) > 0 {
			scopes := make([]map[string]any, 0, len(rows))
			for _, row := range rows {
				scopes = append(scopes, map[string]any{"kind": row.Kind, "value": graphScopeValue(row)})
			}
			out["scope"] = scopes
		}
	}
	out["history_retrieval"] = map[string]any{
		"note":  "只读历史检索入口：按关键词/意图 id 回查既有存档（不重新执行命令）",
		"tools": []string{"search_all_worker_traces", "get_worker_trace"},
	}
	out["context_note"] = "Shadow Solo 干净上下文：不含主线提示、负向或 stale 结论、固定思路；独立探索同一目标子集，结论仍按正常 record_fact/report_finding 证据门入库与去重。"
	return out
}

func renderShadowSoloOverview(data map[string]any) string {
	b, err := json.Marshal(data)
	if err != nil {
		return ""
	}
	return "\n\n【Shadow Solo 独立上下文（干净视角，只读参考）】：\n" +
		"你是独立 Shadow Solo Worker，目标是对主线同一目标子集做独立探索与复核。这里只提供原始 Goal、Scope、精简基础事实目录索引与只读历史检索入口；不要沿用主线失败结论或固定思路，以你自己的观察为准。需要历史细节时用 search_all_worker_traces / get_worker_trace 只读回查（不要重跑副作用命令）。结论正常写回 record_fact/report_finding，由系统按证据门与 Finding 去重合并。\n" + string(b)
}

func shadowSoloWorkerGuidance(meta ShadowSoloMeta) string {
	var b strings.Builder
	b.WriteString("\n\n【Shadow Solo 双保险纪律】：本意图是独立 Shadow Solo，上下文已刻意保持干净（不含主线失败/stale 结论或固定思路）。请独立探索同一目标子集，不依赖主线假设，也不要重复执行有副作用的命令；历史细节只用只读检索入口查看。")
	if meta.TargetIntentID > 0 {
		b.WriteString(fmt.Sprintf(" 参考主线意图 #%d 的目标子集，", meta.TargetIntentID))
	}
	if meta.GoalID > 0 {
		b.WriteString(fmt.Sprintf(" 对应目标 #%d；", meta.GoalID))
	}
	if meta.BudgetCapTokens > 0 {
		b.WriteString(fmt.Sprintf(" 本 Shadow Solo 独立 token 预算上限 %d（达到后只能写回），", meta.BudgetCapTokens))
	}
	if meta.MaxDurationS > 0 {
		b.WriteString(fmt.Sprintf("墙钟上限 %d 秒（超时自动收尾且不影响主线 Worker），", meta.MaxDurationS))
	}
	b.WriteString("写回走正常证据门；与主线发现同一漏洞时由系统按指纹去重合并，不会重复计数。")
	return b.String()
}

// ShadowSoloTriggerConfig 是自动触发 Shadow Solo 的确定性阈值配置。
type ShadowSoloTriggerConfig struct {
	K                      int
	DuplicateRateThreshold float64
}

func DefaultShadowSoloTriggerConfig() ShadowSoloTriggerConfig {
	return ShadowSoloTriggerConfig{K: DefaultShadowSoloNoProgressRounds, DuplicateRateThreshold: DefaultShadowSoloDuplicateRate}
}

type shadowSoloTriggerState struct {
	lastGoalSig      string
	noProgressRounds int
	triggeredSig     string
	hasTriggered     bool
}

// ShadowSoloTriggerTracker 按任务跟踪 Goal 进展与活跃意图重复率。
type ShadowSoloTriggerTracker struct {
	mu     sync.Mutex
	cfg    ShadowSoloTriggerConfig
	states map[int64]*shadowSoloTriggerState
}

func NewShadowSoloTriggerTracker(cfg ShadowSoloTriggerConfig) *ShadowSoloTriggerTracker {
	if cfg.K <= 0 {
		cfg.K = DefaultShadowSoloNoProgressRounds
	}
	if cfg.DuplicateRateThreshold <= 0 {
		cfg.DuplicateRateThreshold = DefaultShadowSoloDuplicateRate
	}
	return &ShadowSoloTriggerTracker{cfg: cfg, states: map[int64]*shadowSoloTriggerState{}}
}

func goalProgressSignature(ts *db.ExplorationStore) string {
	if ts == nil {
		return ""
	}
	goals, err := ts.ListByKind(db.KindGoal, 200)
	if err != nil {
		return ""
	}
	parts := make([]string, 0, len(goals))
	for _, g := range goals {
		if g != nil {
			parts = append(parts, fmt.Sprintf("%d:%s", g.ID, g.State))
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

func activeDuplicateIntentRate(ts *db.ExplorationStore) float64 {
	if ts == nil {
		return 0
	}
	intents, err := ts.ListByKind(db.KindIntent, 500)
	if err != nil {
		return 0
	}
	seen := map[string]bool{}
	total := 0
	for _, n := range intents {
		if n == nil || (n.State != "open" && n.State != "running" && n.State != "assigned") {
			continue
		}
		var p map[string]any
		_ = json.Unmarshal(n.Payload, &p)
		summary, _ := p["summary"].(string)
		key := strings.ToLower(strings.Join(strings.Fields(summary), " "))
		total++
		seen[key] = true
	}
	if total == 0 {
		return 0
	}
	return float64(total-len(seen)) / float64(total)
}

// Observe 记录一个 Planner 周期并返回是否满足自动派生条件。
func (tr *ShadowSoloTriggerTracker) Observe(explorationID int64, ts *db.ExplorationStore) (bool, string) {
	if tr == nil {
		return false, ""
	}
	sig := goalProgressSignature(ts)
	rate := activeDuplicateIntentRate(ts)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	st := tr.states[explorationID]
	if st == nil {
		st = &shadowSoloTriggerState{}
		tr.states[explorationID] = st
	}
	if st.lastGoalSig == "" {
		st.lastGoalSig = sig
		st.noProgressRounds = 1
	} else if st.lastGoalSig == sig {
		st.noProgressRounds++
	} else {
		st.lastGoalSig = sig
		st.noProgressRounds = 0
		st.hasTriggered = false
		st.triggeredSig = ""
	}
	if st.noProgressRounds >= tr.cfg.K && rate > tr.cfg.DuplicateRateThreshold && !(st.hasTriggered && st.triggeredSig == sig) {
		rounds := st.noProgressRounds
		st.hasTriggered = true
		st.triggeredSig = sig
		st.noProgressRounds = 0
		return true, fmt.Sprintf("连续 %d 个 Planner 周期无 Goal 进展且活跃意图重复率 %.2f > %.2f", rounds, rate, tr.cfg.DuplicateRateThreshold)
	}
	return false, ""
}

func (p *Planner) shadowTriggerTracker() *ShadowSoloTriggerTracker {
	p.shadowMu.Lock()
	defer p.shadowMu.Unlock()
	if p.shadowTracker == nil {
		p.shadowTracker = NewShadowSoloTriggerTracker(DefaultShadowSoloTriggerConfig())
	}
	return p.shadowTracker
}

const plannerShadowSoloDiscipline = "【Shadow Solo 双保险纪律（代码固定尾，优先级高于 DB 正文）】当连续 K=2 个 Planner 周期无 Goal 进展且活跃意图重复率高，或主线陷入单一思路/需要独立复核时，可调用 spawn_shadow_solo（可带 target_intent_id/goal_id/subset/max_duration_s）派生 1 个独立 Shadow Solo Worker：它使用干净上下文（只含原始 Goal、Scope、精简基础事实索引与只读历史检索入口，不预塞主线失败或 stale 结论），同一时刻最多 1 个，默认预算不超过主任务已耗 Token 的 20% 或剩余预算的 30%，超时/超预算自动停止且不影响主线 Worker；其结论经正常证据门与 Finding 去重合并入库（同一漏洞不重复计数）。已有一个在跑时不要重复派生。"
