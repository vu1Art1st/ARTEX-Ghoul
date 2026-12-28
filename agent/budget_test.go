package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
)

func clearBudgetEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"GHOUL_TASK_BUDGET_TOKENS", "ARTEX_TASK_BUDGET_TOKENS",
		"GHOUL_TASK_BUDGET_TURNS", "ARTEX_TASK_BUDGET_TURNS",
		"GHOUL_TASK_BUDGET_COST", "ARTEX_TASK_BUDGET_COST",
		"GHOUL_TASK_BUDGET_USD", "ARTEX_TASK_BUDGET_USD",
		"GHOUL_INTENT_BUDGET_TOKENS", "ARTEX_INTENT_BUDGET_TOKENS",
		"GHOUL_INTENT_BUDGET_TURNS", "ARTEX_INTENT_BUDGET_TURNS",
		"GHOUL_INTENT_BUDGET_COST", "ARTEX_INTENT_BUDGET_COST",
		"GHOUL_INTENT_BUDGET_USD", "ARTEX_INTENT_BUDGET_USD",
		"GHOUL_TASK_BUDGET_MISSING_LIMIT", "GHOUL_BUDGET_MISSING_LIMIT",
		"ARTEX_TASK_BUDGET_MISSING_LIMIT", "ARTEX_BUDGET_MISSING_LIMIT",
		"GHOUL_TASK_BUDGET_MISSING_POLICY", "GHOUL_BUDGET_MISSING_POLICY",
		"ARTEX_TASK_BUDGET_MISSING_POLICY", "ARTEX_BUDGET_MISSING_POLICY",
	} {
		t.Setenv(k, "")
	}
}

func TestBudgetRemainingRestartAndReserveNotDoubleDeducted(t *testing.T) {
	cases := []struct {
		name   string
		task   Budget
		spend  Spend
		leftFn func(Budget) int64
	}{
		{"tokens", NewBudgetWithCost(500, 0, 0), Spend{Tokens: 220}, func(b Budget) int64 { return b.Tokens }},
		{"cost", NewBudgetWithCost(0, 0, 500), Spend{CostMicros: 220}, func(b Budget) int64 { return b.CostMicros }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			margin := WrapupMargin(tc.task)
			first := NewBudgetLedger(tc.task, NewBudget(0, 0))
			first.RestoreSpend(tc.spend)
			st1 := first.State()
			if got := tc.leftFn(st1.Remaining); got != 280 {
				t.Fatalf("remaining=%d want 280", got)
			}
			if tc.leftFn(st1.Margin) != tc.leftFn(margin) || tc.leftFn(st1.Margin) == 0 {
				t.Fatalf("margin=%+v want %+v", st1.Margin, margin)
			}
			if tc.leftFn(st1.Remaining) == 280-tc.leftFn(st1.Margin) {
				t.Fatalf("reserve was deducted from Remaining a second time: remaining=%d margin=%d", tc.leftFn(st1.Remaining), tc.leftFn(st1.Margin))
			}

			// Simulated restart: a fresh ledger restores the same ledger spend and
			// must produce the exact same remaining/margin, not deduct the reserve again.
			second := NewBudgetLedger(tc.task, NewBudget(0, 0))
			second.RestoreSpend(tc.spend)
			st2 := second.State()
			spent := st2.Spent.CostMicros
			if tc.name == "tokens" {
				spent = st2.Spent.Tokens
			}
			if tc.leftFn(st2.Remaining) != 280 || spent != 220 || tc.leftFn(st2.Margin) != tc.leftFn(margin) {
				t.Fatalf("after restart spent=%d remaining=%d margin=%d", spent, tc.leftFn(st2.Remaining), tc.leftFn(st2.Margin))
			}
		})
	}
}

func TestBudgetZeroNegativeUnlimitedVsExhaustedZero(t *testing.T) {
	unlimited := NewBudgetWithCost(0, -5, 0)
	if unlimited.Tokens != Unlimited || unlimited.Turns != Unlimited || unlimited.CostMicros != Unlimited {
		t.Fatalf("zero/negative caps must stay Unlimited: %+v", unlimited)
	}
	if NewBudgetLedger(unlimited, unlimited) != nil {
		t.Fatal("unlimited budget must not create a ledger")
	}

	ledger := NewBudgetLedger(NewBudgetWithCost(500, 0, 0), NewBudget(0, 0))
	ledger.RestoreSpend(Spend{Tokens: 500})
	st := ledger.State()
	if st.Task.Tokens != 500 || st.Spent.Tokens != 500 || st.Remaining.Tokens != 0 {
		t.Fatalf("exhausted finite budget task=%d spent=%d remaining=%d", st.Task.Tokens, st.Spent.Tokens, st.Remaining.Tokens)
	}
	if st.Remaining.Tokens == Unlimited {
		t.Fatal("exhausted remaining 0 must not be confused with Unlimited")
	}
	if st.Dispatch || st.Plan {
		t.Fatalf("exhausted budget must block dispatch/plan: %+v", st)
	}
}

func TestLoadBudgetConfigFailClosedAndPolicies(t *testing.T) {
	t.Run("unset is passthrough", func(t *testing.T) {
		clearBudgetEnv(t)
		cfg := LoadBudgetConfigFromEnv()
		if cfg.ConfigErr != nil || cfg.Configured || cfg.Restricted {
			t.Fatalf("unset config=%+v", cfg)
		}
		l, err := NewBudgetLedgerFromConfig(cfg)
		if err != nil || l != nil {
			t.Fatalf("unset ledger=%v err=%v", l, err)
		}
	})
	t.Run("zero and negative stay unlimited", func(t *testing.T) {
		clearBudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "0")
		t.Setenv("GHOUL_INTENT_BUDGET_TURNS", "-3")
		t.Setenv("GHOUL_INTENT_BUDGET_COST", "-1.5")
		cfg := LoadBudgetConfigFromEnv()
		if cfg.ConfigErr != nil || cfg.Restricted {
			t.Fatalf("zero/negative config=%+v", cfg)
		}
		l, err := NewBudgetLedgerFromConfig(cfg)
		if err != nil || l != nil {
			t.Fatalf("zero/negative ledger=%v err=%v", l, err)
		}
	})
	t.Run("invalid value fails closed", func(t *testing.T) {
		clearBudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "500")
		t.Setenv("GHOUL_TASK_BUDGET_COST", "not-a-price")
		cfg := LoadBudgetConfigFromEnv()
		if cfg.ConfigErr == nil || !cfg.Restricted {
			t.Fatalf("invalid config must be restricted with error: %+v", cfg)
		}
		l, err := NewBudgetLedgerFromConfig(cfg)
		if !errors.Is(err, ErrBudgetConfigInvalid) || l == nil {
			t.Fatalf("ledger=%v err=%v", l, err)
		}
		st := l.State()
		if !st.Halted || !strings.Contains(st.HaltReason, "invalid_budget_config") || st.Dispatch || st.Plan {
			t.Fatalf("invalid config ledger state=%+v", st)
		}
	})
	t.Run("malformed cost precision fails closed", func(t *testing.T) {
		clearBudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_COST", "0.0000001")
		if cfg := LoadBudgetConfigFromEnv(); cfg.ConfigErr == nil {
			t.Fatalf("sub-micro cost must be invalid: %+v", cfg)
		}
	})
	t.Run("missing policy configurable", func(t *testing.T) {
		clearBudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "500")
		t.Setenv("GHOUL_TASK_BUDGET_MISSING_LIMIT", "3")
		t.Setenv("GHOUL_TASK_BUDGET_MISSING_POLICY", "estimate")
		cfg := LoadBudgetConfigFromEnv()
		if cfg.ConfigErr != nil || cfg.MissingUsageLimit != 3 || cfg.MissingUsagePolicy != MissingUsagePolicyEstimate {
			t.Fatalf("policy config=%+v", cfg)
		}
		t.Setenv("GHOUL_TASK_BUDGET_MISSING_POLICY", "bogus")
		if cfg := LoadBudgetConfigFromEnv(); cfg.ConfigErr == nil {
			t.Fatalf("invalid policy must fail closed: %+v", cfg)
		}
	})
}

func TestBudgetMissingUsageConservativePolicies(t *testing.T) {
	t.Run("pause at threshold keeps spend and marks unknown", func(t *testing.T) {
		l := NewBudgetLedger(NewBudgetWithCost(1000, 0, 0), NewBudget(0, 0))
		l.RestoreUsage(UsageRestore{Spend: Spend{Tokens: 220, Turns: 1}, MissingUsageCalls: 1, AverageTokensPerCall: 100, AverageCostMicrosPerCall: 10})
		st := l.State()
		if !st.Halted || st.HaltReason != "missing_usage_threshold" {
			t.Fatalf("expected pause halt, got %+v", st)
		}
		if st.Spent.Tokens != 220 || st.Remaining.Tokens != 780 || st.MissingUsageCalls != 1 || st.UnknownCostCalls != 1 {
			t.Fatalf("missing pause must preserve spend and count unknown: %+v", st)
		}
		if st.Dispatch || st.Plan {
			t.Fatalf("halted ledger must block dispatch/plan: %+v", st)
		}
	})
	t.Run("threshold two does not halt after one", func(t *testing.T) {
		clearBudgetEnv(t)
		cfg := BudgetConfig{Task: NewBudgetWithCost(1000, 0, 0), Intent: NewBudget(0, 0), Configured: true, Restricted: true, MissingUsageLimit: 2, MissingUsagePolicy: MissingUsagePolicyPause}
		l, err := NewBudgetLedgerFromConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		l.RestoreUsage(UsageRestore{Spend: Spend{Tokens: 100, Turns: 1}, MissingUsageCalls: 1})
		if l.State().Halted {
			t.Fatal("must not halt below threshold")
		}
		l.RestoreUsage(UsageRestore{Spend: Spend{Tokens: 100, Turns: 1}, MissingUsageCalls: 1})
		if !l.State().Halted || l.State().MissingUsageCalls != 2 {
			t.Fatalf("threshold 2 state=%+v", l.State())
		}
	})
	t.Run("estimate policy charges known average", func(t *testing.T) {
		cfg := BudgetConfig{Task: NewBudgetWithCost(0, 0, 1000), Intent: NewBudget(0, 0), Configured: true, Restricted: true, MissingUsageLimit: 2, MissingUsagePolicy: MissingUsagePolicyEstimate}
		l, err := NewBudgetLedgerFromConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		l.RestoreUsage(UsageRestore{Spend: Spend{Tokens: 200, Turns: 2, CostMicros: 20}})
		l.RestoreUsage(UsageRestore{Spend: Spend{Turns: 2}, MissingUsageCalls: 2, AverageTokensPerCall: 100, AverageCostMicrosPerCall: 10})
		st := l.State()
		if st.Halted {
			t.Fatalf("estimate policy must not halt: %+v", st)
		}
		if st.Spent.Tokens != 400 || st.Spent.CostMicros != 40 || st.EstimatedMissingCalls != 2 || st.MissingUsageCalls != 2 || st.UnknownCostCalls != 0 {
			t.Fatalf("estimated state=%+v", st)
		}
	})
	t.Run("unpriced cost fails closed and preserves known spend", func(t *testing.T) {
		l := NewBudgetLedger(NewBudgetWithCost(0, 0, 1000), NewBudget(0, 0))
		l.RestoreUsage(UsageRestore{Spend: Spend{CostMicros: 30, Turns: 1}, UnpricedCalls: 1})
		st := l.State()
		if !st.Halted || st.HaltReason != "cost_unpriced" || st.UnpricedCalls != 1 || st.UnknownCostCalls != 1 || st.Spent.CostMicros != 30 {
			t.Fatalf("unpriced state=%+v", st)
		}
	})
}

func TestBudgetOverrunAndUnknownCostAreNotMasked(t *testing.T) {
	l := NewBudgetLedger(NewBudgetWithCost(0, 0, 1000), NewBudget(0, 0))
	l.RecordWithCost(llm.Usage{InputTokens: 150}, 1500)
	st := l.State()
	if st.Spent.CostMicros != 1500 || st.Remaining.CostMicros != 0 || st.Overrun.CostMicros != 500 || !st.OverBudget || !st.HardExhausted {
		t.Fatalf("overrun state must keep overage: %+v", st)
	}
	m := l.StartPlannerRound(false)
	m.RecordCall(llm.Usage{}, 0, true, "missing")
	st = l.State()
	if !st.Halted || st.MissingUsageCalls != 1 || st.UnknownCostCalls != 1 || st.Spent.CostMicros != 1500 || st.Overrun.CostMicros != 500 {
		t.Fatalf("missing in-flight cost must not zero spend/overrun: %+v", st)
	}

	costLedger := NewBudgetLedger(NewBudgetWithCost(0, 0, 1000), NewBudget(0, 0))
	cm := costLedger.StartIntent()
	cm.RecordCall(llm.Usage{InputTokens: 10}, 0, false, "reported")
	st = costLedger.State()
	if !st.Halted || st.HaltReason != "cost_unpriced" || st.UnpricedCalls != 1 || st.UnknownCostCalls != 1 || st.Spent.Tokens != 10 {
		t.Fatalf("unpriced in-flight state=%+v", st)
	}
	if !cm.Exhausted() {
		t.Fatal("halted intent meter must report exhausted")
	}
}

func TestClampMaxDurationFakeClockBoundaries(t *testing.T) {
	now := time.Unix(1000, 0)
	deadline := int64(1060)
	cases := []struct {
		name        string
		at          time.Time
		own         time.Duration
		wantEff     time.Duration
		wantClamped bool
	}{
		{"before deadline with own budget", time.Unix(1000, 0), 30 * time.Second, 30 * time.Second, false},
		{"before deadline no own budget", time.Unix(1000, 0), 0, 60 * time.Second, true},
		{"at deadline floors to 1s", time.Unix(1060, 0), 0, time.Second, true},
		{"after deadline floors to 1s", time.Unix(1100, 0), 30 * time.Second, time.Second, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eff, clamped := clampMaxDurationAt(deadline, tc.own, tc.at)
			if eff != tc.wantEff || clamped != tc.wantClamped {
				t.Fatalf("eff=%v clamped=%v want %v/%v", eff, clamped, tc.wantEff, tc.wantClamped)
			}
		})
	}
	if eff, clamped := clampMaxDurationAt(0, 7*time.Second, now); eff != 7*time.Second || clamped {
		t.Fatalf("no task deadline should preserve own budget, got %v/%v", eff, clamped)
	}
}
