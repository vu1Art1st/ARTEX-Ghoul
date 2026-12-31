package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

// G3.4 质量多样性分桶与预算压力视图。
//
// portfolio_snapshot 完全是确定性 Go 计算（0 次额外 LLM 调用）：从探索图 intents
// 的 metadata、TokenUsage rollup、已产生 Fact/Finding 以及 ctx 注入的预算/槽位
// 计算，只作 Planner 参考，不会自动删除或改写任何意图。

const (
	portfolioRecentWindowSeconds = 15 * 60
	portfolioDefaultMaxRunes     = 4000
	portfolioMaxBuckets          = 64
	portfolioMaxTopBuckets       = 12

	plannerPortfolioDiscipline = "【预算与探索多样性纪律（代码固定尾，优先级高于 DB 正文）】当预算紧张（portfolio_snapshot.budget.budget_pressure 为 tight/critical/exhausted）或同一 (surface_class, vuln_class, actor_role) 桶已出现 ≥3 个同质失败意图（buckets[].crowded=true）时，不要继续在同一轴上追加同义意图；请明确选择：①正交换轴（换 actor/入口/参数类）②换方法（换 Skill/编码/工具）③换表征（重画业务状态机或信任关系），或执行“残值收割”（优先补已完成 2/3 阶段链的最后一跳）。以上计算均为确定性，不产生额外模型调用。"
)

type portfolioBucketKey struct {
	SurfaceClass string
	VulnClass    string
	ActorRole    string
}

func (k portfolioBucketKey) String() string {
	return k.SurfaceClass + "/" + k.VulnClass + "/" + k.ActorRole
}

type portfolioIntentInput struct {
	ID             int64
	State          string
	Bucket         portfolioBucketKey
	Yields         int
	Tokens         int64
	RecentFacts    int
	RecentFindings int
}

type portfolioSnapshotInput struct {
	Intents         []portfolioIntentInput
	KnownBuckets    []portfolioBucketKey
	Budget          *BudgetState
	NowUnix         int64
	DeadlineUnix    int64
	SlotsTotal      int
	MaxRunes        int
	RecentWindowSec int64
}

func normalizePortfolioTag(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(strings.ToLower(fmt.Sprint(v)))
	if s == "<nil>" {
		return ""
	}
	return s
}

func firstPortfolioTag(vals ...any) string {
	for _, v := range vals {
		if s := normalizePortfolioTag(v); s != "" {
			return s
		}
	}
	return ""
}

func portfolioStringList(v any) []string {
	switch v := v.(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, s := range v {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if item == nil {
				continue
			}
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" && s != "<nil>" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func portfolioBucketFromPayload(p map[string]any) portfolioBucketKey {
	surface := firstPortfolioTag(p["surface_class"], p["surface"])
	if surface == "" {
		if tags := portfolioStringList(p["chain_tags"]); len(tags) > 0 {
			surface = normalizePortfolioTag(tags[0])
		}
	}
	vuln := firstPortfolioTag(p["vuln_class"], p["vulnclass"])
	actor := firstPortfolioTag(p["actor_role"])
	if actor == "" {
		if m, ok := p["actor"].(map[string]any); ok {
			actor = firstPortfolioTag(m["role"])
		}
	}
	if surface == "" {
		surface = "unspecified"
	}
	if vuln == "" {
		vuln = "unspecified"
	}
	if actor == "" {
		actor = "unspecified"
	}
	return portfolioBucketKey{SurfaceClass: surface, VulnClass: vuln, ActorRole: actor}
}

func portfolioPercent(remaining, capacity int64) int {
	if capacity == Unlimited || capacity <= 0 {
		return -1
	}
	if remaining < 0 {
		remaining = 0
	}
	if remaining > capacity {
		remaining = capacity
	}
	return int(remaining * 100 / capacity)
}

func portfolioBudgetView(in portfolioSnapshotInput) map[string]any {
	out := map[string]any{}
	if in.Budget == nil {
		out["restricted"] = false
		out["budget_pressure"] = "unlimited"
		out["tokens_remaining"] = -1
		out["tokens_total"] = -1
		out["tokens_percent_remaining"] = -1
		out["turns_remaining"] = -1
		out["turns_total"] = -1
		out["turns_percent_remaining"] = -1
		out["cost_remaining_micros"] = int64(-1)
		out["cost_total_micros"] = int64(-1)
		out["cost_percent_remaining"] = -1
		out["remaining_budget_pct"] = -1
		out["dispatch_allowed"] = true
		out["plan_allowed"] = true
		out["at_margin"] = false
		out["halted"] = false
		out["hard_exhausted"] = false
	} else {
		b := *in.Budget
		tokenPct := portfolioPercent(b.Remaining.Tokens, b.Task.Tokens)
		turnPct := portfolioPercent(b.Remaining.Turns, b.Task.Turns)
		costPct := portfolioPercent(b.Remaining.CostMicros, b.Task.CostMicros)
		minPct := -1
		for _, p := range []int{tokenPct, turnPct, costPct} {
			if p >= 0 && (minPct < 0 || p < minPct) {
				minPct = p
			}
		}
		pressure := "unlimited"
		switch {
		case b.Halted || b.HardExhausted:
			pressure = "exhausted"
		case minPct >= 0 && minPct <= 15:
			pressure = "critical"
		case minPct >= 0 && minPct <= 30:
			pressure = "tight"
		case minPct >= 0 && minPct <= 60:
			pressure = "elevated"
		case minPct >= 0:
			pressure = "normal"
		}
		out["restricted"] = b.Restricted
		out["budget_pressure"] = pressure
		out["tokens_remaining"] = b.Remaining.Tokens
		out["tokens_total"] = b.Task.Tokens
		out["tokens_percent_remaining"] = tokenPct
		out["turns_remaining"] = b.Remaining.Turns
		out["turns_total"] = b.Task.Turns
		out["turns_percent_remaining"] = turnPct
		out["cost_remaining_micros"] = b.Remaining.CostMicros
		out["cost_total_micros"] = b.Task.CostMicros
		out["cost_percent_remaining"] = costPct
		out["remaining_budget_pct"] = minPct
		out["dispatch_allowed"] = b.Dispatch
		out["plan_allowed"] = b.Plan
		out["at_margin"] = b.AtMargin
		out["halted"] = b.Halted
		out["hard_exhausted"] = b.HardExhausted
	}
	if in.DeadlineUnix > 0 {
		rem := in.DeadlineUnix - in.NowUnix
		if rem < 0 {
			rem = 0
		}
		out["time_remaining_seconds"] = rem
		out["time_unlimited"] = false
	} else {
		out["time_remaining_seconds"] = int64(-1)
		out["time_unlimited"] = true
	}
	return out
}

func portfolioBucketLabel(b portfolioBucketKey) string {
	return b.String()
}

func buildPortfolioSnapshot(in portfolioSnapshotInput) map[string]any {
	if in.MaxRunes <= 0 {
		in.MaxRunes = portfolioDefaultMaxRunes
	}
	if in.RecentWindowSec <= 0 {
		in.RecentWindowSec = portfolioRecentWindowSeconds
	}
	type bucketAgg struct {
		key            portfolioBucketKey
		active         int
		completed      int
		failed         int
		total          int
		tokens         int64
		recentFacts    int
		recentFindings int
		zeroOutput     int
		openIntents    int
	}
	buckets := map[portfolioBucketKey]*bucketAgg{}
	getBucket := func(k portfolioBucketKey) *bucketAgg {
		if b, ok := buckets[k]; ok {
			return b
		}
		b := &bucketAgg{key: k}
		buckets[k] = b
		return b
	}
	for _, k := range in.KnownBuckets {
		getBucket(k)
	}
	activeTotal, completedTotal, zeroTotal, runningTotal := 0, 0, 0, 0
	for _, it := range in.Intents {
		agg := getBucket(it.Bucket)
		agg.total++
		agg.tokens += it.Tokens
		agg.recentFacts += it.RecentFacts
		agg.recentFindings += it.RecentFindings
		state := strings.ToLower(strings.TrimSpace(it.State))
		switch state {
		case "running":
			agg.active++
			activeTotal++
			runningTotal++
		case "open":
			agg.active++
			agg.openIntents++
			activeTotal++
		case "done":
			agg.completed++
			completedTotal++
		case "exhausted", "blocked", "stopped":
			agg.failed++
		}
		if state == "done" || state == "exhausted" || state == "blocked" || state == "stopped" {
			noOutput := it.Yields == 0 && it.RecentFacts == 0 && it.RecentFindings == 0
			if noOutput {
				agg.zeroOutput++
				zeroTotal++
			}
		}
	}
	keys := make([]portfolioBucketKey, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].String() < keys[j].String()
	})
	bucketList := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		agg := buckets[k]
		recentOutputs := agg.recentFacts + agg.recentFindings
		zeroLabel := agg.zeroOutput > 0
		crowded := agg.zeroOutput >= 3
		item := map[string]any{
			"bucket_key":          portfolioBucketLabel(agg.key),
			"surface_class":       agg.key.SurfaceClass,
			"vuln_class":          agg.key.VulnClass,
			"actor_role":          agg.key.ActorRole,
			"active_intents":      agg.active,
			"open_intents":        agg.openIntents,
			"completed_intents":   agg.completed,
			"failed_intents":      agg.failed,
			"total_intents":       agg.total,
			"tokens":              agg.tokens,
			"recent_facts":        agg.recentFacts,
			"recent_findings":     agg.recentFindings,
			"recent_outputs":      recentOutputs,
			"zero_output_intents": agg.zeroOutput,
			"zero_output":         zeroLabel,
			"crowded":             crowded,
		}
		if crowded {
			item["action_hint"] = "switch_axis_or_residual_harvest"
		}
		bucketList = append(bucketList, item)
	}

	// 目标：最多展示 portfolioMaxTopBuckets 个桶；若 JSON 超过 rune 上限则按桶截断。
	truncated := false
	omitted := 0
	if len(bucketList) > portfolioMaxTopBuckets {
		omitted += len(bucketList) - portfolioMaxTopBuckets
		bucketList = bucketList[:portfolioMaxTopBuckets]
		truncated = true
	}
	budgetView := portfolioBudgetView(in)
	slotsTotal := in.SlotsTotal
	if slotsTotal <= 0 {
		slotsTotal = max(runningTotal, 1)
	}
	slots := map[string]any{
		"active_slots": runningTotal,
		"idle_slots":   max(slotsTotal-runningTotal, 0),
		"total_slots":  slotsTotal,
	}
	score := 0.0
	for _, b := range buckets {
		score += float64(b.active)*1.0 + float64(b.recentFacts+b.recentFindings)*2.0
	}
	value := "low"
	if budgetView["budget_pressure"] == "critical" || budgetView["budget_pressure"] == "exhausted" || budgetView["budget_pressure"] == "tight" {
		value = "low"
	} else if score >= 2 {
		value = "high"
	} else if score > 0 {
		value = "medium"
	}
	snapshot := map[string]any{
		"note":                  "纯 Go 确定性 portfolio_snapshot（0 次额外 LLM 调用）；仅作预算与多样性参考",
		"bucket_dimensions":     []string{"surface_class", "vuln_class", "actor_role"},
		"buckets":               bucketList,
		"total_intents":         len(in.Intents),
		"active_intents":        activeTotal,
		"completed_intents":     completedTotal,
		"zero_output_intents":   zeroTotal,
		"recent_window_seconds": in.RecentWindowSec,
		"budget":                budgetView,
		"slots":                 slots,
		"next_milestone_value":  value,
		"truncated":             truncated,
		"omitted_buckets":       omitted,
	}
	if omitted > 0 {
		snapshot["omitted_buckets"] = omitted
	}
	// Enforce the rune cap by dropping buckets from the end deterministically.
	for {
		raw, err := json.Marshal(snapshot)
		if err != nil {
			break
		}
		if len([]rune(string(raw))) <= in.MaxRunes {
			break
		}
		list, _ := snapshot["buckets"].([]map[string]any)
		if len(list) == 0 {
			break
		}
		snapshot["buckets"] = list[:len(list)-1]
		snapshot["omitted_buckets"] = omitted + 1
		snapshot["truncated"] = true
		omitted++
	}
	return snapshot
}

// applyPortfolioRuntime 把本轮 ctx 里的预算/截止时间/并发槽注入 ToolSet。
func (t *ToolSet) applyPortfolioRuntime(ctx context.Context, slotsTotal int) {
	if t == nil {
		return
	}
	if r := budgetRoundFrom(ctx); r.Meter != nil && r.Meter.l != nil {
		st := r.Meter.l.State()
		t.portfolioBudget = &st
	}
	if tc := taskClockFrom(ctx); tc.DeadlineUnix > 0 {
		t.portfolioDeadlineUnix = tc.DeadlineUnix
	}
	if slotsTotal > 0 {
		t.portfolioSlotsTotal = slotsTotal
	}
}

// explorationPortfolioSnapshotCurrent 是 graphOverview/Plan 使用的只读入口。
func (t *ToolSet) explorationPortfolioSnapshotCurrent() map[string]any {
	return t.explorationPortfolioSnapshot(time.Now().Unix())
}

func (t *ToolSet) explorationPortfolioSnapshot(nowUnix int64) map[string]any {
	if t == nil || t.ts == nil {
		return nil
	}
	intents, err := t.ts.ListByKind(db.KindIntent, 1000)
	if err != nil {
		return nil
	}
	facts, _ := t.ts.ListByKind(db.KindFact, 1000)
	findings, _ := t.ts.ListByKind(db.KindFinding, 1000)
	edges, _ := t.ts.Edges(5000)
	tokensBySession, _ := t.ts.TokenStatsBySession()
	tokenByIntent := map[int64]int64{}
	for _, row := range tokensBySession {
		if !strings.HasPrefix(row.Session, "intent:") {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(row.Session, "intent:"), 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		tokenByIntent[id] = int64(row.InputTokens + row.OutputTokens + row.CacheReadTokens + row.CacheWriteTokens)
	}
	yieldsByIntent := map[int64][]int64{}
	for _, e := range edges {
		if e.Rel == db.RelYields {
			yieldsByIntent[e.From] = append(yieldsByIntent[e.From], e.To)
		}
	}
	factByID := map[int64]*db.Node{}
	for _, n := range facts {
		factByID[n.ID] = n
	}
	findingByID := map[int64]*db.Node{}
	for _, n := range findings {
		findingByID[n.ID] = n
	}
	windowStart := nowUnix - portfolioRecentWindowSeconds
	inputs := make([]portfolioIntentInput, 0, len(intents))
	for _, n := range intents {
		var p map[string]any
		_ = json.Unmarshal(n.Payload, &p)
		recentFacts, recentFindings := 0, 0
		yields := yieldsByIntent[n.ID]
		for _, targetID := range yields {
			if f, ok := factByID[targetID]; ok && f.CreatedAt.Unix() >= windowStart {
				recentFacts++
			}
			if f, ok := findingByID[targetID]; ok && f.CreatedAt.Unix() >= windowStart {
				recentFindings++
			}
		}
		inputs = append(inputs, portfolioIntentInput{
			ID:             n.ID,
			State:          n.State,
			Bucket:         portfolioBucketFromPayload(p),
			Yields:         len(yields),
			Tokens:         tokenByIntent[n.ID],
			RecentFacts:    recentFacts,
			RecentFindings: recentFindings,
		})
	}
	in := portfolioSnapshotInput{
		Intents:      inputs,
		Budget:       t.portfolioBudget,
		NowUnix:      nowUnix,
		DeadlineUnix: t.portfolioDeadlineUnix,
		SlotsTotal:   t.portfolioSlotsTotal,
		MaxRunes:     portfolioDefaultMaxRunes,
	}
	return buildPortfolioSnapshot(in)
}
