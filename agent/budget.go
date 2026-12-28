// Ported from BaaRai/ARTEX@95c5cea agent/budget.go
package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
)

// Hierarchical run budgets (off by default). Levels: task -> intent (one worker
// run) -> planner round (counted inside the task). A child's effective budget is
// min(its own budget, the parent's remaining above the wrap-up reserve). When the
// task can no longer afford a worker, dispatch stops and the run settles through
// one forced wrap-up planner round (same pattern as the task-timeout endgame).
// Wall-clock stays in taskclock/endgame. Counting matches the llm_usage ledger:
// one turn per metered call (one row), tokens = input + output; norma's Usage
// already folds the cache buckets into InputTokens, so they are not added again.

// Unlimited is the cap of a dimension with no budget (env value 0 or unset).
const Unlimited int64 = math.MaxInt64

const (
	CostMicrosUnit                   int64 = 1_000_000 // 1,000,000 micros = 1.00 currency unit
	BudgetMarginPercent                    = 5         // wrap-up reserve = max(5% of the task budget, floor)
	BudgetMarginMinTokens                  = 20_000    // token floor of the reserve
	BudgetMarginMinTurns                   = 2         // turn floor of the reserve
	BudgetMarginMinCostMicros        int64 = 20_000    // cost floor of the reserve (0.02; capped for tiny caps)
	DefaultWorkerEstimateTokens            = 50_000    // one worker run, until a worker of this task finished
	DefaultWorkerEstimateTurns             = 10
	DefaultWorkerEstimateCostMicros  int64 = 0      // starts at 0 so small caps still dispatch; adapts to observed average
	DefaultPlannerEstimateTokens           = 10_000 // one planner round, until a normal planner round finishes
	DefaultPlannerEstimateTurns            = 2
	DefaultPlannerEstimateCostMicros int64 = 0 // starts at 0; adapts to observed planner average
	BudgetWrapupMaxTurns                   = 4 // upper bound on turns in a forced budget wrap-up planner round
)

// ErrTaskBudgetExhausted is returned by a planner provider when the task's
// lifetime spend has exceeded its configured budget plus wrap-up reserve.
var ErrTaskBudgetExhausted = errors.New("task run budget exhausted")

// MissingUsagePolicy decides what a budget-restricted task does when upstream
// usage is missing: pause at the configured threshold, or charge the average of
// known calls as an estimate.
type MissingUsagePolicy string

const (
	MissingUsagePolicyPause    MissingUsagePolicy = "pause"
	MissingUsagePolicyEstimate MissingUsagePolicy = "estimate"
	DefaultMissingUsageLimit                      = int64(1)
)

// ErrBudgetConfigInvalid marks a budget-restricted task whose env config cannot
// be parsed. Callers must fail closed (pause/deny), never treat it as unlimited.
var ErrBudgetConfigInvalid = errors.New("invalid budget configuration")

// BudgetConfig is the parsed run-budget configuration plus its fail-closed
// policy. LoadBudgetConfigFromEnv reports invalid explicit values through
// ConfigErr while preserving the legacy semantics that unset, 0, or negative
// caps mean Unlimited.
type BudgetConfig struct {
	Task               Budget
	Intent             Budget
	Configured         bool
	Restricted         bool
	ConfigErr          error
	MissingUsageLimit  int64
	MissingUsagePolicy MissingUsagePolicy
}

// UsageRestore is the ledger spend restored from llm_usage, including missing
// usage calls separately so a conservative policy can pause or estimate them.
type UsageRestore struct {
	Spend                    Spend
	MissingUsageCalls        int64
	UnpricedCalls            int64
	AverageTokensPerCall     int64
	AverageCostMicrosPerCall int64
}

// Budget caps tokens, turns, and cost (in micro-units where 1,000,000 = 1.00);
// a dimension equal to Unlimited has no cap.
type Budget struct {
	Tokens     int64
	Turns      int64
	CostMicros int64
}

// Spend is what a level has consumed.
type Spend struct {
	Tokens     int64
	Turns      int64
	CostMicros int64
}

// NewBudget builds a token/turn budget from configured values: <=0 means Unlimited.
// CostMicros is set to Unlimited.
func NewBudget(tokens, turns int64) Budget { return NewBudgetWithCost(tokens, turns, 0) }

// NewBudgetWithCost builds a budget from configured values: <=0 means Unlimited.
func NewBudgetWithCost(tokens, turns, costMicros int64) Budget {
	return Budget{
		Tokens:     budgetCap(tokens),
		Turns:      budgetCap(turns),
		CostMicros: budgetCap(costMicros),
	}
}

func budgetCap(n int64) int64 {
	if n <= 0 {
		return Unlimited
	}
	return n
}

// EffectiveBudget is the hierarchical calculator: per dimension, a child never
// gets more than its parent has left.
func EffectiveBudget(own, parentRemaining Budget) Budget {
	return Budget{
		Tokens:     min(own.Tokens, parentRemaining.Tokens),
		Turns:      min(own.Turns, parentRemaining.Turns),
		CostMicros: min(own.CostMicros, parentRemaining.CostMicros),
	}
}

// Remaining is the budget left after s (never negative; Unlimited stays Unlimited).
func (b Budget) Remaining(s Spend) Budget {
	return Budget{
		Tokens:     left(b.Tokens, s.Tokens),
		Turns:      left(b.Turns, s.Turns),
		CostMicros: left(b.CostMicros, s.CostMicros),
	}
}

func left(capacity, spent int64) int64 {
	if capacity == Unlimited {
		return Unlimited
	}
	return max(capacity-spent, 0)
}

// WrapupMargin is the reserve kept for the forced wrap-up (0 when unlimited).
// For CostMicros, the reserve floor is clamped to at most half of a tiny task
// budget (and never above the budget itself) so small caps still leave room to run.
func WrapupMargin(task Budget) Budget {
	m := func(capacity, floor int64) int64 {
		if capacity == Unlimited {
			return 0
		}
		return max(capacity*BudgetMarginPercent/100, floor)
	}
	costMargin := func(capacity, floor int64) int64 {
		if capacity == Unlimited {
			return 0
		}
		pct := (capacity/100)*BudgetMarginPercent + (capacity%100)*BudgetMarginPercent/100
		margin := max(pct, floor)
		if half := capacity / 2; half > 0 && margin > half {
			margin = half
		} else if margin > capacity {
			margin = capacity
		}
		return margin
	}
	return Budget{
		Tokens:     m(task.Tokens, BudgetMarginMinTokens),
		Turns:      m(task.Turns, BudgetMarginMinTurns),
		CostMicros: costMargin(task.CostMicros, BudgetMarginMinCostMicros),
	}
}

func addUsage(s Spend, u llm.Usage, costMicros int64) Spend {
	if costMicros < 0 {
		costMicros = 0
	}
	return Spend{
		Tokens:     s.Tokens + int64(u.InputTokens+u.OutputTokens),
		Turns:      s.Turns + 1,
		CostMicros: s.CostMicros + costMicros,
	}
}

// parseCostMicros parses a positive decimal string (e.g. "5", "2.50", "0.05",
// "10.123456") into exact micro-units (1,000,000 = 1.00) using integer math.
// Empty, zero, negative, non-numeric, sub-micro (>6 non-zero fractional digits),
// or overflowing inputs return 0 (which maps to Unlimited).
func parseCostMicros(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	wholeStr, fracStr, hasDot := strings.Cut(s, ".")
	if hasDot && strings.Contains(fracStr, ".") {
		return 0
	}
	if wholeStr == "" && fracStr == "" {
		return 0
	}
	for i := 0; i < len(wholeStr); i++ {
		if wholeStr[i] < '0' || wholeStr[i] > '9' {
			return 0
		}
	}
	for i := 0; i < len(fracStr); i++ {
		if fracStr[i] < '0' || fracStr[i] > '9' {
			return 0
		}
	}
	fracStr = strings.TrimRight(fracStr, "0")
	if len(fracStr) > 6 {
		return 0
	}
	var whole int64
	if wholeStr != "" {
		if trimmed := strings.TrimLeft(wholeStr, "0"); trimmed != "" {
			v, err := strconv.ParseInt(trimmed, 10, 64)
			if err != nil {
				return 0
			}
			whole = v
		}
	}
	var frac int64
	if fracStr != "" {
		for len(fracStr) < 6 {
			fracStr += "0"
		}
		v, err := strconv.ParseInt(fracStr, 10, 64)
		if err != nil {
			return 0
		}
		frac = v
	}
	const maxWhole = (Unlimited - 1) / CostMicrosUnit
	if whole > maxWhole {
		return 0
	}
	scaled := whole * CostMicrosUnit
	if frac > (Unlimited-1)-scaled {
		return 0
	}
	total := scaled + frac
	if total <= 0 {
		return 0
	}
	return total
}

// FormatCostMicros formats micro-units (1,000,000 = 1.00) with at least two
// fractional digits and exact sub-cent digits when non-zero.
func FormatCostMicros(micros int64) string {
	sign := ""
	if micros < 0 {
		sign = "-"
		if micros == math.MinInt64 {
			return "-9223372036854.775808"
		}
		micros = -micros
	}
	whole := micros / CostMicrosUnit
	frac := micros % CostMicrosUnit
	fracStr := strings.TrimRight(fmt.Sprintf("%06d", frac), "0")
	if len(fracStr) < 2 {
		fracStr += strings.Repeat("0", 2-len(fracStr))
	}
	return fmt.Sprintf("%s%d.%s", sign, whole, fracStr)
}

// LoadBudgetConfigFromEnv reads GHOUL_TASK_BUDGET_{TOKENS,TURNS,COST} and
// GHOUL_INTENT_BUDGET_{TOKENS,TURNS,COST} with the legacy ARTEX_* names (and
// *_USD aliases) as fallbacks. Unset, 0, or negative caps keep the old
// Unlimited semantics; an explicitly set invalid value is reported as
// ConfigErr so a restricted budget fails closed instead of becoming unlimited.
func LoadBudgetConfigFromEnv() BudgetConfig {
	cfg := BudgetConfig{
		MissingUsageLimit:  DefaultMissingUsageLimit,
		MissingUsagePolicy: MissingUsagePolicyPause,
	}
	setErr := func(err error) {
		if err != nil && cfg.ConfigErr == nil {
			cfg.ConfigErr = err
		}
	}
	envInt := func(names ...string) int64 {
		raw, ok := firstEnv(names...)
		if !ok {
			return 0
		}
		cfg.Configured = true
		v, err := parseBudgetInt(raw)
		if err != nil {
			setErr(fmt.Errorf("%s: %w", names[0], err))
			return 0
		}
		return v
	}
	envCost := func(names ...string) int64 {
		raw, ok := firstEnv(names...)
		if !ok {
			return 0
		}
		cfg.Configured = true
		v, err := parseBudgetCost(raw)
		if err != nil {
			setErr(fmt.Errorf("%s: %w", names[0], err))
			return 0
		}
		return v
	}
	taskTokens := envInt("GHOUL_TASK_BUDGET_TOKENS", "ARTEX_TASK_BUDGET_TOKENS")
	taskTurns := envInt("GHOUL_TASK_BUDGET_TURNS", "ARTEX_TASK_BUDGET_TURNS")
	taskCost := envCost("GHOUL_TASK_BUDGET_COST", "ARTEX_TASK_BUDGET_COST", "GHOUL_TASK_BUDGET_USD", "ARTEX_TASK_BUDGET_USD")
	intentTokens := envInt("GHOUL_INTENT_BUDGET_TOKENS", "ARTEX_INTENT_BUDGET_TOKENS")
	intentTurns := envInt("GHOUL_INTENT_BUDGET_TURNS", "ARTEX_INTENT_BUDGET_TURNS")
	intentCost := envCost("GHOUL_INTENT_BUDGET_COST", "ARTEX_INTENT_BUDGET_COST", "GHOUL_INTENT_BUDGET_USD", "ARTEX_INTENT_BUDGET_USD")
	cfg.Task = NewBudgetWithCost(taskTokens, taskTurns, taskCost)
	cfg.Intent = NewBudgetWithCost(intentTokens, intentTurns, intentCost)

	limitKeys := []string{"GHOUL_TASK_BUDGET_MISSING_LIMIT", "GHOUL_BUDGET_MISSING_LIMIT", "ARTEX_TASK_BUDGET_MISSING_LIMIT", "ARTEX_BUDGET_MISSING_LIMIT"}
	if raw, ok := firstEnv(limitKeys...); ok {
		v, err := parseMissingUsageLimit(raw)
		if err != nil {
			setErr(fmt.Errorf("%s: %w", limitKeys[0], err))
		} else {
			cfg.MissingUsageLimit = v
		}
	}
	policyKeys := []string{"GHOUL_TASK_BUDGET_MISSING_POLICY", "GHOUL_BUDGET_MISSING_POLICY", "ARTEX_TASK_BUDGET_MISSING_POLICY", "ARTEX_BUDGET_MISSING_POLICY"}
	if raw, ok := firstEnv(policyKeys...); ok {
		v, err := parseMissingUsagePolicy(raw)
		if err != nil {
			setErr(fmt.Errorf("%s: %w", policyKeys[0], err))
		} else {
			cfg.MissingUsagePolicy = v
		}
	}
	cfg.Restricted = cfg.ConfigErr != nil || budgetHasFinite(cfg.Task) || budgetHasFinite(cfg.Intent)
	return cfg
}

func firstEnv(names ...string) (string, bool) {
	for _, name := range names {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v, true
		}
	}
	return "", false
}

func parseBudgetInt(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid integer %q", raw)
	}
	if n <= 0 {
		return 0, nil // legacy semantics: zero/negative = Unlimited
	}
	return n, nil
}

func parseBudgetCost(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	if strings.HasPrefix(raw, "-") {
		rest := strings.TrimSpace(raw[1:])
		if rest == "" {
			return 0, fmt.Errorf("invalid cost %q", raw)
		}
		if _, err := validateCostLiteral(rest); err != nil {
			return 0, err
		}
		return 0, nil // legacy semantics: negative = Unlimited
	}
	v, err := validateCostLiteral(raw)
	if err != nil {
		return 0, err
	}
	return v, nil
}

func validateCostLiteral(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("empty cost")
	}
	whole, frac, hasDot := strings.Cut(raw, ".")
	if hasDot && strings.Contains(frac, ".") {
		return 0, fmt.Errorf("invalid cost %q", raw)
	}
	if whole == "" && frac == "" {
		return 0, fmt.Errorf("invalid cost %q", raw)
	}
	for i := 0; i < len(whole); i++ {
		if whole[i] < '0' || whole[i] > '9' {
			return 0, fmt.Errorf("invalid cost %q", raw)
		}
	}
	for i := 0; i < len(frac); i++ {
		if frac[i] < '0' || frac[i] > '9' {
			return 0, fmt.Errorf("invalid cost %q", raw)
		}
	}
	if len(strings.TrimRight(frac, "0")) > 6 {
		return 0, fmt.Errorf("cost %q exceeds micro precision", raw)
	}
	v := parseCostMicros(raw)
	nonZero := strings.Trim(strings.ReplaceAll(whole+frac, "0", ""), "")
	if nonZero != "" && v == 0 {
		return 0, fmt.Errorf("cost %q is out of range", raw)
	}
	return v, nil
}

func parseMissingUsageLimit(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultMissingUsageLimit, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid missing usage limit %q", raw)
	}
	return n, nil
}

func parseMissingUsagePolicy(raw string) (MissingUsagePolicy, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(MissingUsagePolicyPause):
		return MissingUsagePolicyPause, nil
	case string(MissingUsagePolicyEstimate):
		return MissingUsagePolicyEstimate, nil
	default:
		return MissingUsagePolicyPause, fmt.Errorf("invalid missing usage policy %q (want pause|estimate)", raw)
	}
}

// BudgetsFromEnv preserves the legacy helper signature; new runtime code uses
// LoadBudgetConfigFromEnv so invalid explicit config fails closed.
func BudgetsFromEnv() (task, intent Budget) {
	cfg := LoadBudgetConfigFromEnv()
	return cfg.Task, cfg.Intent
}

// BudgetLedger meters one task. The total is restored from llm_usage when the
// ledger is created, including after a restart. Per-worker averages are not.
type BudgetLedger struct {
	task, intent Budget
	mu           sync.Mutex
	spent        Spend // planner rounds + worker runs
	workerRuns   int64
	workerSpent  Spend
	plannerRuns  int64
	plannerSpent Spend
	wrapup       bool // the forced wrap-up has started

	// Fail-closed budget safety state (G0.5).
	restricted             bool
	missingUsageLimit      int64
	missingUsagePolicy     MissingUsagePolicy
	missingUsageCalls      int64
	estimatedMissingCalls  int64
	estimatedMissingTokens int64
	estimatedMissingCost   int64
	unpricedCalls          int64
	knownCalls             int64
	knownTokens            int64
	knownCostMicros        int64
	halted                 bool
	haltReason             string
}

// NewBudgetLedger returns nil when no budget is set: callers then change nothing.
func NewBudgetLedger(task, intent Budget) *BudgetLedger {
	if !budgetHasFinite(task) && !budgetHasFinite(intent) {
		return nil
	}
	return &BudgetLedger{
		task: task, intent: intent, restricted: true,
		missingUsageLimit: DefaultMissingUsageLimit, missingUsagePolicy: MissingUsagePolicyPause,
	}
}

func budgetHasFinite(b Budget) bool {
	return b.Tokens != Unlimited || b.Turns != Unlimited || b.CostMicros != Unlimited
}

// NewBudgetLedgerFromConfig builds a ledger from the parsed env config. Invalid
// explicit configuration returns a halted ledger plus an error so a caller can
// persist the pause and still never treat the budget as unlimited.
func NewBudgetLedgerFromConfig(cfg BudgetConfig) (*BudgetLedger, error) {
	policy := cfg.MissingUsagePolicy
	if policy == "" {
		policy = MissingUsagePolicyPause
	}
	if cfg.ConfigErr != nil {
		l := &BudgetLedger{
			task: cfg.Task, intent: cfg.Intent, restricted: true,
			missingUsageLimit: cfg.MissingUsageLimit, missingUsagePolicy: policy,
			halted: true, haltReason: "invalid_budget_config: " + cfg.ConfigErr.Error(),
		}
		return l, fmt.Errorf("%w: %v", ErrBudgetConfigInvalid, cfg.ConfigErr)
	}
	if !budgetHasFinite(cfg.Task) && !budgetHasFinite(cfg.Intent) {
		return nil, nil
	}
	return &BudgetLedger{
		task: cfg.Task, intent: cfg.Intent, restricted: true,
		missingUsageLimit: cfg.MissingUsageLimit, missingUsagePolicy: policy,
	}, nil
}

// HasCostBudget reports whether either the task or intent level enforces a cost cap.
func (l *BudgetLedger) HasCostBudget() bool {
	if l == nil {
		return false
	}
	return l.task.CostMicros != Unlimited || l.intent.CostMicros != Unlimited
}

// RestoreSpend adds usage that was already recorded before this ledger existed.
// It only adds to the task total. Per-worker averages stay at the defaults
// until a worker finishes against this ledger, because llm_usage rows do not
// mark where one worker run ends and the next begins. A nil ledger (no budget
// configured) is a no-op.
func (l *BudgetLedger) RestoreSpend(spent Spend) {
	if l == nil || (spent.Tokens == 0 && spent.Turns == 0 && spent.CostMicros == 0) {
		return
	}
	l.mu.Lock()
	l.spent.Tokens += spent.Tokens
	l.spent.Turns += spent.Turns
	if spent.CostMicros > 0 {
		l.spent.CostMicros += spent.CostMicros
	}
	l.mu.Unlock()
}

// RestoreUsage adds restored spend plus the missing-usage/unpriced counters and
// applies the configured conservative policy. Missing calls are never silently
// charged as zero: pause halts the ledger, estimate charges the known average.
func (l *BudgetLedger) RestoreUsage(r UsageRestore) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	spent := r.Spend
	if spent.Tokens < 0 {
		spent.Tokens = 0
	}
	if spent.Turns < 0 {
		spent.Turns = 0
	}
	if spent.CostMicros < 0 {
		spent.CostMicros = 0
	}
	l.spent.Tokens += spent.Tokens
	l.spent.Turns += spent.Turns
	l.spent.CostMicros += spent.CostMicros
	missing := max(r.MissingUsageCalls, 0)
	l.missingUsageCalls += missing
	l.knownCalls += max(spent.Turns-missing, 0)
	l.knownTokens += spent.Tokens
	l.knownCostMicros += spent.CostMicros
	if l.HasCostBudget() && r.UnpricedCalls > 0 {
		l.unpricedCalls += r.UnpricedCalls
		l.haltLocked("cost_unpriced")
	}
	l.applyMissingPolicyLocked(nil, r.AverageTokensPerCall, r.AverageCostMicrosPerCall)
}

// Halt marks the ledger hard-stopped for a fail-closed reason (missing usage
// threshold, unpriced call, invalid config, unreadable ledger, ...).
func (l *BudgetLedger) Halt(reason string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.haltLocked(reason)
}

func (l *BudgetLedger) haltLocked(reason string) {
	if l.halted {
		if l.haltReason == "" && reason != "" {
			l.haltReason = reason
		}
		return
	}
	if strings.TrimSpace(reason) == "" {
		reason = "budget_halted"
	}
	l.halted = true
	l.haltReason = reason
}

func (l *BudgetLedger) applyMissingPolicyLocked(extra *Spend, avgTokens, avgCost int64) {
	if l.missingUsageLimit <= 0 || l.missingUsageCalls < l.missingUsageLimit {
		return
	}
	switch l.missingUsagePolicy {
	case MissingUsagePolicyEstimate:
		pending := l.missingUsageCalls - l.estimatedMissingCalls
		if pending <= 0 {
			return
		}
		if avgTokens <= 0 && l.knownCalls > 0 {
			avgTokens = l.knownTokens / l.knownCalls
		}
		if avgCost <= 0 && l.knownCalls > 0 {
			avgCost = l.knownCostMicros / l.knownCalls
		}
		addTokens := max(avgTokens, 0) * pending
		addCost := max(avgCost, 0) * pending
		l.spent.Tokens += addTokens
		l.spent.CostMicros += addCost
		if extra != nil {
			extra.Tokens += addTokens
			extra.CostMicros += addCost
		}
		l.estimatedMissingCalls += pending
		l.estimatedMissingTokens += addTokens
		l.estimatedMissingCost += addCost
	default:
		l.haltLocked("missing_usage_threshold")
	}
}

func (l *BudgetLedger) recordCallLocked(extra *Spend, u llm.Usage, costMicros int64, priced bool, usageStatus string) {
	if costMicros < 0 {
		costMicros = 0
	}
	tokens := int64(u.InputTokens + u.OutputTokens)
	if tokens < 0 {
		tokens = 0
	}
	missing := strings.EqualFold(strings.TrimSpace(usageStatus), "missing")
	addCost := costMicros
	if missing {
		addCost = 0
	} else if l.HasCostBudget() && !priced {
		addCost = 0
		l.unpricedCalls++
		l.haltLocked("cost_unpriced")
	} else {
		l.knownCalls++
		l.knownTokens += tokens
		l.knownCostMicros += addCost
	}
	l.spent.Tokens += tokens
	l.spent.Turns++
	l.spent.CostMicros += addCost
	if extra != nil {
		extra.Tokens += tokens
		extra.Turns++
		extra.CostMicros += addCost
	}
	if missing {
		l.missingUsageCalls++
		l.applyMissingPolicyLocked(extra, 0, 0)
	}
}

// Record meters one task-level call (the planner's own rounds).
func (l *BudgetLedger) Record(u llm.Usage) {
	l.RecordWithCost(u, 0)
}

// RecordWithCost meters one task-level call along with its computed cost in micro-units.
func (l *BudgetLedger) RecordWithCost(u llm.Usage, costMicros int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recordCallLocked(nil, u, costMicros, true, "")
}

// BudgetState is one decision snapshot of the task level.
type BudgetState struct {
	Task, Remaining, Margin Budget
	Spent, Estimate         Spend
	PlannerEstimate         Spend // estimated cost of one normal planner round
	AtMargin                bool  // remaining is at or under the wrap-up reserve
	Dispatch                bool  // a new worker may start
	Plan                    bool  // a new normal planner round may start
	HardExhausted           bool  // lifetime spend exceeded task budget + wrap-up reserve
	Restricted              bool  // a finite budget is configured
	Halted                  bool  // fail-closed hard stop (missing/pricing/config/ledger)
	HaltReason              string
	MissingUsageCalls       int64
	EstimatedMissingCalls   int64
	UnpricedCalls           int64
	UnknownCostCalls        int64 // missing calls not estimated, plus unpriced calls
	Overrun                 Spend // spend above each finite cap (never clamped away)
	OverBudget              bool
}

// State reports the remaining budget and whether a worker or planner round may
// start: not once the wrap-up started or the reserve is reached, and not when
// the remaining budget is below the estimated cost (the average of this task's
// finished worker/planner runs, else the defaults; worker estimate never above
// the intent cap). HardExhausted is the lifetime circuit breaker once total
// spend has consumed both the task budget and the wrap-up reserve.
func (l *BudgetLedger) State() BudgetState {
	l.mu.Lock()
	defer l.mu.Unlock()
	rem, m := l.task.Remaining(l.spent), WrapupMargin(l.task)
	est := Spend{
		Tokens:     DefaultWorkerEstimateTokens,
		Turns:      DefaultWorkerEstimateTurns,
		CostMicros: DefaultWorkerEstimateCostMicros,
	}
	if l.workerRuns > 0 {
		est = Spend{
			Tokens:     l.workerSpent.Tokens / l.workerRuns,
			Turns:      l.workerSpent.Turns / l.workerRuns,
			CostMicros: l.workerSpent.CostMicros / l.workerRuns,
		}
	}
	est = Spend{
		Tokens:     min(est.Tokens, l.intent.Tokens),
		Turns:      min(est.Turns, l.intent.Turns),
		CostMicros: min(est.CostMicros, l.intent.CostMicros),
	}
	pEst := Spend{
		Tokens:     DefaultPlannerEstimateTokens,
		Turns:      DefaultPlannerEstimateTurns,
		CostMicros: DefaultPlannerEstimateCostMicros,
	}
	if l.plannerRuns > 0 {
		pEst = Spend{
			Tokens:     l.plannerSpent.Tokens / l.plannerRuns,
			Turns:      l.plannerSpent.Turns / l.plannerRuns,
			CostMicros: l.plannerSpent.CostMicros / l.plannerRuns,
		}
	}
	at := (rem.Tokens != Unlimited && rem.Tokens <= m.Tokens) ||
		(rem.Turns != Unlimited && rem.Turns <= m.Turns) ||
		(rem.CostMicros != Unlimited && rem.CostMicros <= m.CostMicros)
	dispatch := !l.wrapup && !at &&
		rem.Tokens >= est.Tokens &&
		rem.Turns >= est.Turns &&
		rem.CostMicros >= est.CostMicros
	avail := Budget{
		Tokens:     left(rem.Tokens, m.Tokens),
		Turns:      left(rem.Turns, m.Turns),
		CostMicros: left(rem.CostMicros, m.CostMicros),
	}
	canPlan := dispatch &&
		avail.Tokens >= pEst.Tokens &&
		avail.Turns >= pEst.Turns &&
		avail.CostMicros >= pEst.CostMicros
	if canPlan && (l.plannerRuns > 0 || l.spent.Tokens > 0 || l.spent.Turns > 0 || l.spent.CostMicros > 0) {
		canPlan = (rem.Tokens == Unlimited || (rem.Tokens >= est.Tokens && rem.Tokens-est.Tokens >= pEst.Tokens)) &&
			(rem.Turns == Unlimited || (rem.Turns >= est.Turns && rem.Turns-est.Turns >= pEst.Turns)) &&
			(rem.CostMicros == Unlimited || (rem.CostMicros >= est.CostMicros && rem.CostMicros-est.CostMicros >= pEst.CostMicros))
	}
	hardExhausted := l.hardExhaustedLocked()
	if l.halted {
		dispatch = false
		canPlan = false
	}
	overrun := Spend{
		Tokens:     overrunAmount(l.task.Tokens, l.spent.Tokens),
		Turns:      overrunAmount(l.task.Turns, l.spent.Turns),
		CostMicros: overrunAmount(l.task.CostMicros, l.spent.CostMicros),
	}
	overBudget := overrun.Tokens > 0 || overrun.Turns > 0 || overrun.CostMicros > 0
	unknownCostCalls := l.unpricedCalls + max(l.missingUsageCalls-l.estimatedMissingCalls, 0)
	return BudgetState{
		Task:                  l.task,
		Remaining:             rem,
		Margin:                m,
		Spent:                 l.spent,
		Estimate:              est,
		PlannerEstimate:       pEst,
		AtMargin:              at,
		Dispatch:              dispatch,
		Plan:                  canPlan,
		HardExhausted:         hardExhausted,
		Restricted:            l.restricted,
		Halted:                l.halted,
		HaltReason:            l.haltReason,
		MissingUsageCalls:     l.missingUsageCalls,
		EstimatedMissingCalls: l.estimatedMissingCalls,
		UnpricedCalls:         l.unpricedCalls,
		UnknownCostCalls:      unknownCostCalls,
		Overrun:               overrun,
		OverBudget:            overBudget,
	}
}

func overrunAmount(capacity, spent int64) int64 {
	if capacity == Unlimited || spent <= capacity {
		return 0
	}
	return spent - capacity
}

func (l *BudgetLedger) hardExhaustedLocked() bool {
	m := WrapupMargin(l.task)
	return (l.task.Tokens != Unlimited && l.spent.Tokens >= l.task.Tokens && l.spent.Tokens-l.task.Tokens >= m.Tokens) ||
		(l.task.Turns != Unlimited && l.spent.Turns >= l.task.Turns && l.spent.Turns-l.task.Turns >= m.Turns) ||
		(l.task.CostMicros != Unlimited && l.spent.CostMicros >= l.task.CostMicros && l.spent.CostMicros-l.task.CostMicros >= m.CostMicros)
}

// BeginWrapup marks the forced wrap-up; true only for the first caller, so the
// wrap-up runs exactly once. Running workers see an exhausted budget from here on.
func (l *BudgetLedger) BeginWrapup() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	first := !l.wrapup
	l.wrapup = true
	return first
}

// Line is the one-line remaining budget shown to the planner and logged.
func (s BudgetState) Line() string {
	of := func(rem, capacity int64) string {
		if capacity == Unlimited {
			return "unlimited"
		}
		return fmt.Sprintf("%d of %d", rem, capacity)
	}
	if s.Task.CostMicros == Unlimited {
		return fmt.Sprintf("[Task budget] remaining: tokens %s, turns %s (wrap-up reserve: %d tokens, %d turns)",
			of(s.Remaining.Tokens, s.Task.Tokens), of(s.Remaining.Turns, s.Task.Turns), s.Margin.Tokens, s.Margin.Turns)
	}
	return fmt.Sprintf("[Task budget] remaining: tokens %s, turns %s, cost %s/%s (remaining %s; wrap-up reserve: %d tokens, %d turns, cost %s)",
		of(s.Remaining.Tokens, s.Task.Tokens),
		of(s.Remaining.Turns, s.Task.Turns),
		FormatCostMicros(s.Spent.CostMicros),
		FormatCostMicros(s.Task.CostMicros),
		FormatCostMicros(s.Remaining.CostMicros),
		s.Margin.Tokens, s.Margin.Turns,
		FormatCostMicros(s.Margin.CostMicros))
}

// IntentMeter meters one worker run against min(intent budget, task remaining
// above the reserve).
type IntentMeter struct {
	l        *BudgetLedger
	spent    Spend // guarded by l.mu
	finished bool  // guarded by l.mu
}

// StartIntent opens the meter of one worker run.
func (l *BudgetLedger) StartIntent() *IntentMeter { return &IntentMeter{l: l} }

// Record meters one worker call into the intent and the task.
func (m *IntentMeter) Record(u llm.Usage) {
	m.RecordWithCost(u, 0)
}

// RecordWithCost meters one worker call with its computed cost in micro-units.
func (m *IntentMeter) RecordWithCost(u llm.Usage, costMicros int64) {
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	m.l.recordCallLocked(&m.spent, u, costMicros, true, "")
}

// RecordCall meters one worker call with pricing/usage-status metadata so the
// ledger can detect missing usage and unpriced cost under a restricted budget.
func (m *IntentMeter) RecordCall(u llm.Usage, costMicros int64, priced bool, usageStatus string) {
	if m == nil || m.l == nil {
		return
	}
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	m.l.recordCallLocked(&m.spent, u, costMicros, priced, usageStatus)
}

// AddCostMicros reconciles previously unresolved cost into this intent and the
// task ledger without adding extra tokens or turns.
func (m *IntentMeter) AddCostMicros(costMicros int64) {
	if m == nil || m.l == nil || costMicros <= 0 {
		return
	}
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	m.spent.CostMicros += costMicros
	m.l.spent.CostMicros += costMicros
	if m.finished && m.spent.Turns > 0 {
		m.l.workerSpent.CostMicros += costMicros
	}
}

// Remaining is zero once the run finishes or task wrap-up starts.
func (m *IntentMeter) Remaining() Budget {
	l := m.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if m.finished || l.wrapup || l.halted || l.hardExhaustedLocked() {
		return Budget{}
	}
	rem, res := l.task.Remaining(l.spent), WrapupMargin(l.task)
	parent := Budget{
		Tokens:     left(rem.Tokens, res.Tokens),
		Turns:      left(rem.Turns, res.Turns),
		CostMicros: left(rem.CostMicros, res.CostMicros),
	}
	return EffectiveBudget(l.intent.Remaining(m.spent), parent)
}

// Exhausted reports whether the run has no budget left in some dimension.
func (m *IntentMeter) Exhausted() bool {
	r := m.Remaining()
	return r.Tokens == 0 || r.Turns == 0 || r.CostMicros == 0
}

// Finish closes the meter and samples a metered run exactly once. A run
// cancelled before the first call must not dilute the worker cost estimate.
func (m *IntentMeter) Finish() {
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	if m.finished {
		return
	}
	m.finished = true
	if m.spent.Turns == 0 {
		return
	}
	m.l.workerRuns++
	m.l.workerSpent = Spend{
		Tokens:     m.l.workerSpent.Tokens + m.spent.Tokens,
		Turns:      m.l.workerSpent.Turns + m.spent.Turns,
		CostMicros: m.l.workerSpent.CostMicros + m.spent.CostMicros,
	}
}

// PlannerMeter meters one planner round against the task's remaining budget.
// Normal rounds spend only above the wrap-up reserve; forced wrap-up rounds
// spend only within the wrap-up reserve.
type PlannerMeter struct {
	l        *BudgetLedger
	wrapup   bool
	spent    Spend // guarded by l.mu
	finished bool  // guarded by l.mu
}

// StartPlannerRound opens the meter for one planner round.
func (l *BudgetLedger) StartPlannerRound(wrapup bool) *PlannerMeter {
	return &PlannerMeter{l: l, wrapup: wrapup}
}

// Record meters one planner LLM call into this round and the task ledger.
func (m *PlannerMeter) Record(u llm.Usage) {
	m.RecordWithCost(u, 0)
}

// RecordWithCost meters one planner LLM call with its computed cost in micro-units.
func (m *PlannerMeter) RecordWithCost(u llm.Usage, costMicros int64) {
	if m == nil || m.l == nil {
		return
	}
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	m.l.recordCallLocked(&m.spent, u, costMicros, true, "")
}

// RecordCall meters one planner call with pricing/usage-status metadata.
func (m *PlannerMeter) RecordCall(u llm.Usage, costMicros int64, priced bool, usageStatus string) {
	if m == nil || m.l == nil {
		return
	}
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	m.l.recordCallLocked(&m.spent, u, costMicros, priced, usageStatus)
}

// AddCostMicros reconciles previously unresolved cost into this planner round
// and the task ledger without adding extra tokens or turns.
func (m *PlannerMeter) AddCostMicros(costMicros int64) {
	if m == nil || m.l == nil || costMicros <= 0 {
		return
	}
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	m.spent.CostMicros += costMicros
	m.l.spent.CostMicros += costMicros
	if m.finished && !m.wrapup && m.spent.Turns > 0 {
		m.l.plannerSpent.CostMicros += costMicros
	}
}

// Remaining is this planner round's effective remaining budget. Normal rounds
// drop to zero once the wrap-up reserve is reached or forced wrap-up begins.
func (m *PlannerMeter) Remaining() Budget {
	if m == nil || m.l == nil {
		return NewBudget(0, 0)
	}
	l := m.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if m.finished || l.halted {
		return Budget{}
	}
	rem, res := l.task.Remaining(l.spent), WrapupMargin(l.task)
	if m.wrapup {
		// An early wrap-up can start with more than the reserve left.
		// Charge the round itself against the reserve as well as the task.
		// A zero margin means that dimension is unlimited.
		own := NewBudgetWithCost(res.Tokens, res.Turns, res.CostMicros)
		return EffectiveBudget(own.Remaining(m.spent), rem)
	}
	if l.wrapup {
		return Budget{}
	}
	return Budget{
		Tokens:     left(rem.Tokens, res.Tokens),
		Turns:      left(rem.Turns, res.Turns),
		CostMicros: left(rem.CostMicros, res.CostMicros),
	}
}

// Exhausted reports whether this planner round has no budget left in some dimension.
func (m *PlannerMeter) Exhausted() bool {
	if m == nil || m.l == nil {
		return false
	}
	r := m.Remaining()
	return r.Tokens == 0 || r.Turns == 0 || r.CostMicros == 0
}

// HardExhausted reports whether lifetime task spend has exceeded the configured
// task budget plus its wrap-up reserve (circuit breaker).
func (m *PlannerMeter) HardExhausted() bool {
	if m == nil || m.l == nil {
		return false
	}
	return m.l.State().HardExhausted
}

// Finish folds a normal planner round into the task's per-round average.
// Idempotent; wrap-up rounds are excluded so they do not skew normal estimates.
func (m *PlannerMeter) Finish() {
	if m == nil || m.l == nil {
		return
	}
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	if m.finished || m.wrapup || (m.spent.Tokens == 0 && m.spent.Turns == 0 && m.spent.CostMicros == 0) {
		m.finished = true
		return
	}
	m.finished = true
	m.l.plannerRuns++
	m.l.plannerSpent = Spend{
		Tokens:     m.l.plannerSpent.Tokens + m.spent.Tokens,
		Turns:      m.l.plannerSpent.Turns + m.spent.Turns,
		CostMicros: m.l.plannerSpent.CostMicros + m.spent.CostMicros,
	}
}

// BudgetWrapupBlocks reports whether a worker tool is refused once its budget is
// exhausted: all but the write-back tools, so the run records facts and stops.
func BudgetWrapupBlocks(tool string) bool {
	return tool != "record_fact" && tool != "insert_assets" && tool != "report_finding" && tool != "update_finding_report" && tool != "record_coverage"
}

// PlannerWrapupBlocks reports whether a tool is forbidden during a forced budget
// wrap-up planner round: no new intents, no goal/constraint mutations (which
// could revive the task), no scope changes, and no active probing or editing.
func PlannerWrapupBlocks(tool string) bool {
	switch tool {
	case "add_intent", "set_goals", "set_constraints",
		"add_task_scope", "add_company_scope",
		"Bash", "WebFetch", "web_search",
		"Write", "Edit", "MultiEdit",
		"shell_open", "shell_exec", "shell_write", "shell_read", "shell_close":
		return true
	default:
		return false
	}
}

// PlannerBudgetExhaustedBlocks reports whether a planner tool is refused once
// the round's budget is exhausted: only final goal judgment and finding
// write-back remain allowed.
func PlannerBudgetExhaustedBlocks(tool string) bool {
	return tool != "prove_goal" && tool != "goal_met" && tool != "report_finding" && tool != "update_finding_report"
}

// WorkerBudgetWrapup is returned in place of a refused tool call.
const WorkerBudgetWrapup = "[Budget reached] This intent's token/turn budget is used up; the tool call was not executed. Do not run any more commands or probes. Write back what you identified but have not persisted yet (insert_assets, record_fact, report_finding), then, in a single standalone sentence of plain text, summarize what you did and your key conclusions."

// PlannerBudgetWrapup is returned in place of a refused planner tool call when
// the task budget is exhausted or the forced wrap-up round forbids the tool.
const PlannerBudgetWrapup = "[Budget reached] This task's token/turn budget is used up; the tool call was not executed. Do not dispatch new intents, add goals, or run probes. Only call prove_goal or report_finding/update_finding_report if already proven by existing evidence, then finish with a single standalone sentence summarizing where the task stands."

const plannerBudgetWrapup = "**The task's token/turn budget is exhausted and the task is about to end** (a normal end, not an error). Based on the current facts and findings, make the final goal judgment: call prove_goal for goals proven met by evidence. **Do not generate any new intents** (they will not be executed). Then, in a single standalone sentence of plain text, summarize where the task stands."

// BudgetRound carries one planner round's budget on ctx (zero = no budget).
type BudgetRound struct {
	Line   string        // one-line remaining budget for the planner context
	WrapUp bool          // the forced wrap-up round
	Meter  *PlannerMeter // live per-round meter (nil when no budget is configured)
}

type budgetRoundKey struct{}
type intentMeterKey struct{}

// WithBudgetRound attaches a planner round's budget to ctx.
func WithBudgetRound(ctx context.Context, r BudgetRound) context.Context {
	return context.WithValue(ctx, budgetRoundKey{}, r)
}

func budgetRoundFrom(ctx context.Context) BudgetRound {
	r, _ := ctx.Value(budgetRoundKey{}).(BudgetRound)
	return r
}

// WithIntentMeter attaches a worker run's meter to ctx (turn clamp).
func WithIntentMeter(ctx context.Context, m *IntentMeter) context.Context {
	return context.WithValue(ctx, intentMeterKey{}, m)
}

// plannerBudgetBlock is the code-owned budget text appended to the planner's
// situational block (same pattern as the endgame words); empty without a budget.
func plannerBudgetBlock(ctx context.Context) string {
	r := budgetRoundFrom(ctx)
	s := ""
	if r.Line != "" {
		s += "\n\n" + r.Line
	}
	if r.WrapUp {
		s += "\n\n[Task budget wrap-up (special instruction for this round, overriding the normal planning flow above)]: " + plannerBudgetWrapup
	}
	return s
}

// plannerBudgetHooks enforces planner round budget rules in PreToolUse.
type plannerBudgetHooks struct {
	inner  harness.HookRunner
	meter  *PlannerMeter
	wrapup bool
}

func wrapPlannerBudgetHooks(hooks harness.HookRunner, r BudgetRound) harness.HookRunner {
	if r.Meter == nil && !r.WrapUp {
		return hooks
	}
	return plannerBudgetHooks{inner: hooks, meter: r.Meter, wrapup: r.WrapUp}
}

func (h plannerBudgetHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	if h.wrapup && PlannerWrapupBlocks(name) {
		return true, PlannerBudgetWrapup, nil
	}
	if h.meter != nil && PlannerBudgetExhaustedBlocks(name) && h.meter.Exhausted() {
		return true, PlannerBudgetWrapup, nil
	}
	if h.inner != nil {
		return h.inner.PreToolUse(ctx, name, input)
	}
	return false, "", nil
}

func (h plannerBudgetHooks) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	if h.inner != nil {
		h.inner.PostToolUse(ctx, name, input, result, isErr)
	}
}

func (h plannerBudgetHooks) Stop(ctx context.Context, messages []llm.Message) (bool, []string, string) {
	if h.inner != nil {
		return h.inner.Stop(ctx, messages)
	}
	return false, nil, ""
}

// turnCap is the planner's MaxTurns for this round: its own, clamped by the
// round's remaining turn budget (and tightly bounded on forced budget wrap-up).
func (p *Planner) turnCap(ctx context.Context) int {
	r := budgetRoundFrom(ctx)
	if r.Meter == nil {
		if r.WrapUp && (p.maxTurns <= 0 || BudgetWrapupMaxTurns < p.maxTurns) {
			return BudgetWrapupMaxTurns
		}
		return p.maxTurns
	}
	rem := r.Meter.Remaining()
	capTurns := rem.Turns
	if r.WrapUp {
		if capTurns == Unlimited {
			capTurns = BudgetWrapupMaxTurns
		} else {
			capTurns = min(capTurns, BudgetWrapupMaxTurns)
		}
		if rem.Tokens == 0 || rem.CostMicros == 0 {
			capTurns = min(capTurns, BudgetMarginMinTurns)
		}
	}
	if capTurns == Unlimited {
		return p.maxTurns
	}
	if c := int(max(capTurns, 1)); p.maxTurns <= 0 || c < p.maxTurns {
		return c
	}
	return p.maxTurns
}

// turnCap is the worker's MaxTurns for this run: its own, clamped by the
// intent's effective remaining turns (never 0, which harness reads as unlimited).
func (w *Worker) turnCap(ctx context.Context) int {
	m, _ := ctx.Value(intentMeterKey{}).(*IntentMeter)
	if m == nil {
		return w.maxTurns
	}
	rem := m.Remaining().Turns
	if rem == Unlimited {
		return w.maxTurns
	}
	if c := int(max(rem, 1)); w.maxTurns <= 0 || c < w.maxTurns {
		return c
	}
	return w.maxTurns
}

func envCompat(suffix, legacy string) int64 {
	v := strings.TrimSpace(os.Getenv("GHOUL_" + suffix))
	if v == "" {
		v = strings.TrimSpace(os.Getenv(legacy))
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func envCostCompat(suffix, legacy, ghUsd, artUsd string) int64 {
	v := strings.TrimSpace(os.Getenv("GHOUL_" + suffix))
	if v == "" {
		v = strings.TrimSpace(os.Getenv(legacy))
	}
	if v == "" {
		v = strings.TrimSpace(os.Getenv("GHOUL_" + suffix))
	}
	if v == "" {
		v = strings.TrimSpace(os.Getenv(legacy))
	}
	if v == "" {
		v = strings.TrimSpace(os.Getenv(ghUsd))
	}
	if v == "" {
		v = strings.TrimSpace(os.Getenv(artUsd))
	}
	return parseCostMicros(v)
}
