// Ported from BaaRai/ARTEX@95c5cea server/engine_budget.go
package server

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
)

// Hierarchical run budgets (agent/budget.go), off unless an ARTEX_*_BUDGET_* env
// var is set. Every helper here is a no-op when budgetFor returns nil.

const profilePricingCacheTTL = 30 * time.Second

type budgetStopGateKey struct{}

// withBudgetStopGate attaches a pre-call hard-stop check for budget-restricted
// task model calls. The task_llm layer checks it before every provider attempt.
func withBudgetStopGate(ctx context.Context, gate func() error) context.Context {
	return context.WithValue(ctx, budgetStopGateKey{}, gate)
}

func budgetStopGateError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	gate, _ := ctx.Value(budgetStopGateKey{}).(func() error)
	if gate == nil {
		return nil
	}
	return gate()
}

// pauseTaskForBudget cancels in-flight task runs and persists the fail-closed
// pause so no further model call can be initiated for this task. Idempotent.
func (e *Engine) pauseTaskForBudget(taskID, reason string) {
	if e == nil || taskID == "" {
		return
	}
	if e.IsPaused(taskID) && e.m != nil {
		if t, ok := e.m.Task(taskID); ok && t.lifecycleSnapshot().Paused {
			return
		}
	}
	log.Printf("[budget] task %s fail-closed pause: %s", taskID, reason)
	e.Pause(taskID, agent.Causef("budget_halted", "预算安全门暂停了任务", "任务 %s 因预算安全门暂停：%s", taskID, reason))
	if e.m != nil && e.m.pg != nil {
		if err := e.m.ApplyTaskPause(taskID); err != nil {
			log.Printf("[budget] task %s failed to persist budget pause: %v", taskID, err)
		}
	}
}

// budgetFor returns the task's budget ledger, created on first use from the env;
// nil when no budget is configured (passthrough).
func (e *Engine) budgetFor(taskID string) (*agent.BudgetLedger, error) {
	if v, ok := e.budgets.Load(taskID); ok {
		l := v.(*agent.BudgetLedger)
		if l == nil {
			return nil, nil
		}
		if st := l.State(); st.Halted {
			e.pauseTaskForBudget(taskID, st.HaltReason)
			return l, fmt.Errorf("task %s budget halted: %s", taskID, st.HaltReason)
		}
		if err := e.reconcilePendingCost(taskID, l); err != nil {
			log.Printf("[budget] task %s: failed to reconcile pending cost spend: %v", taskID, err)
			e.pauseTaskForBudget(taskID, "cost_pricing_unavailable: "+err.Error())
			return l, err
		}
		if st := l.State(); st.Halted {
			e.pauseTaskForBudget(taskID, st.HaltReason)
			return l, fmt.Errorf("task %s budget halted: %s", taskID, st.HaltReason)
		}
		return l, nil
	}
	cfg := agent.LoadBudgetConfigFromEnv()
	created, cfgErr := agent.NewBudgetLedgerFromConfig(cfg)
	if cfgErr != nil {
		e.budgets.Store(taskID, created)
		reason := created.State().HaltReason
		e.pauseTaskForBudget(taskID, reason)
		log.Printf("[budget] task %s: %v", taskID, cfgErr)
		return created, cfgErr
	}
	if err := e.seedBudget(taskID, created); err != nil {
		// Leave the cache empty so a later successful read can restore the total.
		log.Printf("[budget] task %s: %v", taskID, err)
		e.pauseTaskForBudget(taskID, "ledger_unreadable: "+err.Error())
		return nil, err
	}
	if created != nil {
		if st := created.State(); st.Halted {
			e.pauseTaskForBudget(taskID, st.HaltReason)
		}
	}
	v, loaded := e.budgets.LoadOrStore(taskID, created)
	l := v.(*agent.BudgetLedger)
	if loaded {
		if l == nil {
			return nil, nil
		}
		if st := l.State(); st.Halted {
			e.pauseTaskForBudget(taskID, st.HaltReason)
			return l, fmt.Errorf("task %s budget halted: %s", taskID, st.HaltReason)
		}
		if err := e.reconcilePendingCost(taskID, l); err != nil {
			log.Printf("[budget] task %s: failed to reconcile pending cost spend: %v", taskID, err)
			e.pauseTaskForBudget(taskID, "cost_pricing_unavailable: "+err.Error())
			return l, err
		}
	}
	return l, nil
}

// seedBudget rebuilds spent tokens, turns, and (when a cost cap is active) cost
// from llm_usage for every new ledger in a single query. budgetFor calls it on
// first use, and again after resetSettledRun or StopTask deletes the ledger in
// this same process. The in-memory sink runs before the row is inserted, so a
// call that happens after this seed is counted once. A nil ledger means no
// budget is configured and nothing is read. The restore does not rebuild
// per-worker averages, so the next worker estimate starts from the defaults
// until a worker finishes against this ledger.
func (e *Engine) seedBudget(taskID string, ledger *agent.BudgetLedger) error {
	if ledger == nil || e == nil || e.m == nil || e.m.pg == nil || taskID == "" {
		return nil
	}
	restore, err := e.m.pg.TaskLLMUsageRestore(taskID, ledger.HasCostBudget())
	if err != nil {
		return fmt.Errorf("cannot restore spend from llm_usage: %w", err)
	}
	if restore.Tokens == 0 && restore.Turns == 0 && restore.CostMicros == 0 &&
		restore.MissingUsageCalls == 0 && restore.UnpricedCalls == 0 {
		return nil
	}
	ledger.RestoreUsage(agent.UsageRestore{
		Spend:                    agent.Spend{Tokens: restore.Tokens, Turns: restore.Turns, CostMicros: restore.CostMicros},
		MissingUsageCalls:        restore.MissingUsageCalls,
		UnpricedCalls:            restore.UnpricedCalls,
		AverageTokensPerCall:     restore.AverageTokensPerCall,
		AverageCostMicrosPerCall: restore.AverageCostMicrosPerCall,
	})
	if ledger.HasCostBudget() {
		st := ledger.State()
		log.Printf("[budget] task %s restored %d tokens / %d turns / cost %s from llm_usage (missing_usage=%d unpriced=%d estimated_missing=%d halted=%v %s)",
			taskID, restore.Tokens, restore.Turns, agent.FormatCostMicros(restore.CostMicros),
			restore.MissingUsageCalls, restore.UnpricedCalls, st.EstimatedMissingCalls, st.Halted, st.HaltReason)
	} else {
		st := ledger.State()
		log.Printf("[budget] task %s restored %d tokens / %d turns from llm_usage (missing_usage=%d halted=%v %s)",
			taskID, restore.Tokens, restore.Turns, restore.MissingUsageCalls, st.Halted, st.HaltReason)
	}
	return nil
}

type pendingCostUsage struct {
	ledger      *agent.BudgetLedger
	profileName string
	usage       llm.Usage
	applyCost   func(int64)
}

func (e *Engine) queuePendingCost(taskID string, item pendingCostUsage) {
	if e == nil || taskID == "" || item.ledger == nil || item.applyCost == nil {
		return
	}
	e.pendingCostMu.Lock()
	if e.pendingCost == nil {
		e.pendingCost = map[string][]pendingCostUsage{}
	}
	e.pendingCost[taskID] = append(e.pendingCost[taskID], item)
	e.pendingCostCount.Add(1)
	e.pendingCostMu.Unlock()
}

// clearPendingCost drops queued unresolved cost records once a task resets or stops.
func (e *Engine) clearPendingCost(taskID string) {
	if e == nil || taskID == "" || e.pendingCostCount.Load() == 0 {
		return
	}
	e.pendingCostMu.Lock()
	if n := len(e.pendingCost[taskID]); n > 0 {
		delete(e.pendingCost, taskID)
		e.pendingCostCount.Add(-int64(n))
	}
	e.pendingCostMu.Unlock()
}

func (e *Engine) reconcilePendingCost(taskID string, l *agent.BudgetLedger) error {
	if e == nil || taskID == "" || l == nil || !l.HasCostBudget() || e.pendingCostCount.Load() == 0 {
		return nil
	}
	e.pendingCostMu.Lock()
	items := e.pendingCost[taskID]
	if len(items) == 0 {
		e.pendingCostMu.Unlock()
		return nil
	}
	probeProfile := items[0].profileName
	e.pendingCostMu.Unlock()

	// Warm/verify pricing lookup before popping so concurrent callers still see
	// unresolved spend if profile loading continues to fail.
	if _, err := e.profileForPricing(probeProfile); err != nil {
		return err
	}

	e.pendingCostMu.Lock()
	items = e.pendingCost[taskID]
	if len(items) == 0 {
		e.pendingCostMu.Unlock()
		return nil
	}
	delete(e.pendingCost, taskID)
	e.pendingCostCount.Add(-int64(len(items)))
	e.pendingCostMu.Unlock()

	var stillPending []pendingCostUsage
	var firstErr error
	for _, item := range items {
		if item.ledger != l {
			continue
		}
		p, err := e.profileForPricing(item.profileName)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			stillPending = append(stillPending, item)
			continue
		}
		micros, priced := db.UsageCostMicros(
			int64(item.usage.InputTokens),
			int64(item.usage.OutputTokens),
			int64(item.usage.CacheReadTokens),
			int64(item.usage.CacheWriteTokens),
			p,
		)
		if !priced {
			e.warnUnpricedOnce(taskID, item.profileName)
			item.ledger.Halt("cost_unpriced")
			e.pauseTaskForBudget(taskID, "cost_unpriced")
			continue
		}
		if micros > 0 {
			item.applyCost(micros)
		}
	}
	if len(stillPending) > 0 {
		e.pendingCostMu.Lock()
		if e.pendingCost == nil {
			e.pendingCost = map[string][]pendingCostUsage{}
		}
		e.pendingCost[taskID] = append(stillPending, e.pendingCost[taskID]...)
		e.pendingCostCount.Add(int64(len(stillPending)))
		e.pendingCostMu.Unlock()
		return firstErr
	}
	return nil
}

// invalidateProfilePricing clears the cached profile price table and advances
// its generation so an in-flight read started before invalidation cannot publish
// stale prices.
func (e *Engine) invalidateProfilePricing() {
	if e == nil {
		return
	}
	e.priceCacheMu.Lock()
	e.priceCacheGen++
	e.priceCacheAt = time.Time{}
	e.priceCacheByName = nil
	e.priceCacheMu.Unlock()
}

// clearUnpricedWarnings drops per-task unpriced-profile warning markers once
// a task resets or stops.
func (e *Engine) clearUnpricedWarnings(taskID string) {
	if e == nil || taskID == "" {
		return
	}
	prefix := taskID + "\x00"
	e.unpricedWarned.Range(func(k, _ any) bool {
		if s, ok := k.(string); ok && strings.HasPrefix(s, prefix) {
			e.unpricedWarned.Delete(k)
		}
		return true
	})
}

func (e *Engine) listProfilesForPricing() ([]*db.LLMProfile, error) {
	if e == nil {
		return nil, nil
	}
	if e.priceListFn != nil {
		return e.priceListFn()
	}
	if e.m == nil || e.m.pg == nil {
		return nil, nil
	}
	return e.m.pg.ListProfiles()
}

func (e *Engine) profileForPricing(profileName string) (*db.LLMProfile, error) {
	if e == nil || profileName == "" {
		return nil, nil
	}
	const maxAttempts = 2
	for attempt := 0; attempt < maxAttempts; attempt++ {
		e.priceCacheMu.Lock()
		if e.priceCacheByName != nil && time.Since(e.priceCacheAt) < profilePricingCacheTTL {
			p := e.priceCacheByName[profileName]
			e.priceCacheMu.Unlock()
			return p, nil
		}
		gen := e.priceCacheGen
		e.priceCacheMu.Unlock()

		if e.priceListFn == nil && (e.m == nil || e.m.pg == nil) {
			return nil, nil
		}
		profiles, err := e.listProfilesForPricing()
		if err != nil {
			return nil, err
		}
		byName := make(map[string]*db.LLMProfile, len(profiles))
		for _, p := range profiles {
			if p == nil {
				continue
			}
			// First matching profile by id wins, matching ListProfiles and TaskLLMSpendCostMicros.
			if _, exists := byName[p.Name]; !exists {
				byName[p.Name] = p
			}
		}
		e.priceCacheMu.Lock()
		if e.priceCacheGen != gen {
			if attempt == maxAttempts-1 {
				if e.priceCacheByName != nil && time.Since(e.priceCacheAt) < profilePricingCacheTTL {
					p := e.priceCacheByName[profileName]
					e.priceCacheMu.Unlock()
					return p, nil
				}
				e.priceCacheMu.Unlock()
				return byName[profileName], nil
			}
			e.priceCacheMu.Unlock()
			continue
		}
		e.priceCacheByName = byName
		e.priceCacheAt = time.Now()
		p := byName[profileName]
		e.priceCacheMu.Unlock()
		return p, nil
	}
	return nil, nil
}

func (e *Engine) warnUnpricedOnce(taskID, profileName string) {
	if e == nil {
		return
	}
	label := profileName
	if label == "" {
		label = "(none)"
	}
	key := taskID + "\x00" + label
	if _, loaded := e.unpricedWarned.LoadOrStore(key, struct{}{}); !loaded {
		log.Printf("[budget] task %s: cost budget active but LLM profile %q has no prices configured; fail-closed halt instead of counting 0 cost", taskID, label)
	}
}

func (e *Engine) meterCostMicros(taskID string, l *agent.BudgetLedger, profileName string, u llm.Usage, applyCost func(int64)) int64 {
	micros, _ := e.meterCallCost(taskID, l, profileName, u, applyCost)
	return micros
}

func (e *Engine) meterCallCost(taskID string, l *agent.BudgetLedger, profileName string, u llm.Usage, applyCost func(int64)) (int64, bool) {
	if l == nil || !l.HasCostBudget() {
		return 0, true
	}
	p, err := e.profileForPricing(profileName)
	if err != nil {
		log.Printf("[budget] task %s: failed to load LLM profiles for cost metering: %v", taskID, err)
		l.Halt("cost_pricing_unavailable")
		e.queuePendingCost(taskID, pendingCostUsage{
			ledger:      l,
			profileName: profileName,
			usage:       u,
			applyCost:   applyCost,
		})
		return 0, false
	}
	if recErr := e.reconcilePendingCost(taskID, l); recErr != nil {
		log.Printf("[budget] task %s: failed to reconcile pending cost spend: %v", taskID, recErr)
		l.Halt("cost_pricing_unavailable")
		return 0, false
	}
	micros, priced := db.UsageCostMicros(
		int64(u.InputTokens),
		int64(u.OutputTokens),
		int64(u.CacheReadTokens),
		int64(u.CacheWriteTokens),
		p,
	)
	if !priced {
		e.warnUnpricedOnce(taskID, profileName)
		l.Halt("cost_unpriced")
		return 0, false
	}
	return micros, true
}

// budgetStop is the enforcement point of a planner round: it logs the remaining
// budget and, once no planner+worker cycle can be afforded any more, starts the
// forced wrap-up (exactly once: the settle sequence with the budget words) and
// returns the ledger used for the decision and whether the round must stop.
func (e *Engine) budgetStop(ctx context.Context, t *Task) (*agent.BudgetLedger, bool) {
	l, err := e.budgetFor(t.ID)
	if err != nil {
		return nil, true // unknown spend blocks this round without settling the task
	}
	if l == nil {
		return nil, false
	}
	st := l.State()
	log.Printf("[budget] task %s planner round: %s", t.ID, st.Line())
	if st.Halted {
		e.pauseTaskForBudget(t.ID, st.HaltReason)
		return l, true
	}
	if st.HardExhausted {
		e.pauseTaskForBudget(t.ID, "budget_hard_exhausted")
		return l, true
	}
	if st.Plan {
		return l, false
	}
	if l.BeginWrapup() {
		if st.Task.CostMicros != agent.Unlimited {
			log.Printf("[budget] task %s cannot afford another planner+worker cycle (cost %s/%s, planner estimate %d tokens / %d turns / cost %s, worker estimate %d tokens / %d turns / cost %s), forced wrap-up",
				t.ID,
				agent.FormatCostMicros(st.Spent.CostMicros), agent.FormatCostMicros(st.Task.CostMicros),
				st.PlannerEstimate.Tokens, st.PlannerEstimate.Turns, agent.FormatCostMicros(st.PlannerEstimate.CostMicros),
				st.Estimate.Tokens, st.Estimate.Turns, agent.FormatCostMicros(st.Estimate.CostMicros))
		} else {
			log.Printf("[budget] task %s cannot afford another planner+worker cycle (planner estimate %d tokens / %d turns, worker estimate %d tokens / %d turns), forced wrap-up",
				t.ID, st.PlannerEstimate.Tokens, st.PlannerEstimate.Turns, st.Estimate.Tokens, st.Estimate.Turns)
		}
		e.settleTask(ctx, t, "budget")
	}
	return l, true
}

// budgetRoundCtx attaches a planner round's budget (the one-line remaining
// budget, the wrap-up flag, and its per-round meter) and meters the round's
// own calls into both the round meter and the task ledger.
func (e *Engine) budgetRoundCtx(ctx context.Context, taskID string, l *agent.BudgetLedger, wrapup bool) context.Context {
	if l == nil {
		return ctx
	}
	m := l.StartPlannerRound(wrapup)
	ctx = agent.WithBudgetRound(ctx, agent.BudgetRound{Line: l.State().Line(), WrapUp: wrapup, Meter: m})
	ctx = withBudgetStopGate(ctx, func() error {
		st := l.State()
		if st.Halted {
			return fmt.Errorf("task budget halted: %s", st.HaltReason)
		}
		if st.HardExhausted {
			return agent.ErrTaskBudgetExhausted
		}
		return nil
	})
	return llmrec.WithProfileUsageSink(ctx, func(profileName string, u llm.Usage) {
		micros, priced := e.meterCallCost(taskID, l, profileName, u, m.AddCostMicros)
		m.RecordCall(u, micros, priced, llmrec.UsageExistenceStatus(u))
		if st := l.State(); st.Halted {
			e.pauseTaskForBudget(taskID, st.HaltReason)
		}
	})
}

func budgetRoundCtx(ctx context.Context, l *agent.BudgetLedger, wrapup bool) context.Context {
	return (*Engine)(nil).budgetRoundCtx(ctx, "", l, wrapup)
}

// budgetBlocksClaim reports whether a worker must not claim a new intent: the
// remaining task budget is below one worker's cost estimate, or the wrap-up started.
func (e *Engine) budgetBlocksClaim(taskID string) bool {
	l, err := e.budgetFor(taskID)
	if err != nil {
		return true
	}
	if l == nil {
		return false
	}
	st := l.State()
	return st.Halted || st.HardExhausted || !st.Dispatch
}

// checkPlanBudget distinguishes an exhausted budget from a failed restore.
func (e *Engine) checkPlanBudget(taskID string) error {
	l, err := e.budgetFor(taskID)
	if err != nil {
		return err
	}
	if l != nil && !l.State().Plan {
		return fmt.Errorf("task %s run budget is exhausted", taskID)
	}
	return nil
}

// budgetIntent opens the meter of one worker run: ctx meters its calls and
// clamps its turns; the returned meter feeds the tool hook. nil = no budget.
func (e *Engine) budgetIntent(ctx context.Context, taskID string, l *agent.BudgetLedger) (context.Context, *agent.IntentMeter) {
	if l == nil {
		return ctx, nil
	}
	m := l.StartIntent()
	ctx = agent.WithIntentMeter(ctx, m)
	ctx = withBudgetStopGate(ctx, func() error {
		st := l.State()
		if st.Halted {
			return fmt.Errorf("task budget halted: %s", st.HaltReason)
		}
		if st.HardExhausted {
			return agent.ErrTaskBudgetExhausted
		}
		return nil
	})
	ctx = llmrec.WithProfileUsageSink(ctx, func(profileName string, u llm.Usage) {
		micros, priced := e.meterCallCost(taskID, l, profileName, u, m.AddCostMicros)
		m.RecordCall(u, micros, priced, llmrec.UsageExistenceStatus(u))
		if st := l.State(); st.Halted {
			e.pauseTaskForBudget(taskID, st.HaltReason)
		}
	})
	return ctx, m
}

func budgetIntent(ctx context.Context, l *agent.BudgetLedger) (context.Context, *agent.IntentMeter) {
	return (*Engine)(nil).budgetIntent(ctx, "", l)
}
