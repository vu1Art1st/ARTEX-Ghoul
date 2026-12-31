package server

import (
	"context"
	"log"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

func (e *Engine) periodicReviewer() *agent.PeriodicReviewer {
	if e == nil {
		return agent.NewPeriodicReviewer(agent.DefaultReviewerTickInterval)
	}
	e.reviewerMu.Lock()
	defer e.reviewerMu.Unlock()
	if e.reviewer == nil {
		e.reviewer = agent.NewPeriodicReviewer(agent.DefaultReviewerTickInterval)
	}
	return e.reviewer
}

// periodicReviewProvider 依次尝试 reviewer/review agent 绑定、任务配置链与全局默认 profile。
func (e *Engine) periodicReviewProvider(t *Task) llm.Provider {
	if e == nil || e.m == nil || e.m.pg == nil || e.providerFn == nil || t == nil {
		return nil
	}
	var bound *db.Agent
	for _, key := range []string{"reviewer", "review"} {
		a, err := e.m.pg.GetAgentByKey(key)
		if err == nil && a != nil && a.Enabled {
			bound = a
			break
		}
	}
	if bound == nil {
		return nil
	}
	for _, pid := range t.LLMProfileIDs {
		if prov, ok := e.profileProviderForRole(pid, "reviewer"); ok {
			return prov
		}
	}
	var profileID int64
	if bound.LLMProfileID != nil {
		profileID = *bound.LLMProfileID
	} else if dp, err := e.m.pg.ActiveProfile(); err == nil && dp != nil {
		profileID = dp.ID
	}
	if prov, ok := e.profileProviderForRole(profileID, "reviewer"); ok {
		return prov
	}
	return nil
}

func (e *Engine) profileProviderForRole(profileID int64, role string) (llm.Provider, bool) {
	if e == nil || profileID <= 0 {
		return nil, false
	}
	if e.roleProviderFn != nil {
		if prov, ok := e.roleProviderFn(profileID, role); ok {
			return prov, true
		}
	}
	if e.providerFn != nil {
		if prov, _, ok := e.providerFn(profileID); ok {
			return prov, true
		}
	}
	return nil, false
}

func (e *Engine) periodicReviewSlots(t *Task) (active, total int) {
	if t != nil {
		total = t.WorkerCount
	}
	if total <= 0 && e != nil && e.m != nil {
		total = e.m.Workers()
	}
	if t != nil && t.Store != nil {
		if intents, err := t.Store.ListByKind(db.KindIntent, 500); err == nil {
			for _, n := range intents {
				if n != nil && (n.State == "running" || n.State == "assigned") {
					active++
				}
			}
		}
	}
	return active, total
}

// runPeriodicReviewer 是 plannerLoop 的 reviewerTicker 回调：仅在任务活跃（非暂停/
// 非删除/非终态）时尝试运行；无新增节点则由 agent.PeriodicReviewer 直接跳过（0 LLM）。
func (e *Engine) runPeriodicReviewer(ctx context.Context, t *Task) {
	if e == nil || t == nil || !agent.OrgReviewerTickEnabled() || ctx.Err() != nil {
		return
	}
	if e.IsPaused(t.ID) || e.IsDeleting(t.ID) {
		return
	}
	if e.isSettling(t.ID) || e.isCompleting(t.ID) {
		return
	}
	if isTerminalStatus(t.lifecycleSnapshot().Status) {
		return
	}
	prov := e.periodicReviewProvider(t)
	if prov == nil {
		log.Printf("[reviewer] task %s 周期复核跳过：reviewer/review agent 不可用或未绑定 LLM", t.ID)
		return
	}
	budgetLine := ""
	if l, err := e.budgetFor(t.ID); err == nil && l != nil {
		budgetLine = l.State().Line()
	}
	activeSlots, totalSlots := e.periodicReviewSlots(t)
	functioned := false
	e.BeginLLMCall(t.ID)
	defer e.EndLLMCall(t.ID)
	scenario := ""
	if e.m != nil && e.m.pg != nil {
		scenario = scenarioPromptSuffix(e.m.pg, t.CategoryName, "review")
	}
	cfg := agent.PeriodicReviewConfig{
		Store: t.Store, TaskID: t.ID, Goal: t.Goal, Provider: prov,
		Emit: func(a db.Activity) {
			if a.Worker == "" {
				a.Worker = "reviewer"
			}
			e.emitActivity(t, a)
		},
		Now: time.Now, BudgetLine: budgetLine,
		ActiveSlots: activeSlots, TotalSlots: totalSlots,
		ScenarioPrompt: scenario,
		NotifyHint:     func(texts []string) { t.NotifyHint(texts) },
	}
	res, err := e.periodicReviewer().MaybeRun(ctx, cfg)
	if err != nil {
		log.Printf("[reviewer] task %s 周期复核失败: %v", t.ID, err)
		return
	}
	if res != nil && res.ReviewerCalled {
		functioned = true
		log.Printf("[reviewer] task %s 周期复核完成：negative_reviews=%d duplicates=%d strategies=%d review_tasks=%d hints=%d",
			t.ID, len(res.NegativeReviews), len(res.DuplicateProposals), len(res.StrategySuggestions),
			len(res.CreatedReviewTasks), len(res.CreatedHints))
	}
	if functioned && res != nil && len(res.CreatedReviewTasks) > 0 {
		t.Notify()
	}
}
