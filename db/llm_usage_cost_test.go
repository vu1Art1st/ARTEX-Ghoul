package db

import (
	"math"
	"testing"

	"github.com/google/uuid"
)

func TestUsageCostPartsSampleAndRounding(t *testing.T) {
	p := &LLMProfile{PriceInputPerM: 2, PriceOutputPerM: 4, PriceCacheReadPerM: 1, PriceCacheWritePerM: 3}
	parts, priced := usageCostPartsFor(100, 10, 30, 10, p)
	if !priced {
		t.Fatal("sample should be priced")
	}
	if parts.total != 220 || parts.uncachedInput != 120 || parts.cacheRead != 30 || parts.cacheWrite != 30 || parts.output != 40 {
		t.Fatalf("sample parts=%+v want total=220 uncached=120 cacheRead=30 cacheWrite=30 output=40", parts)
	}
	if got := parts.uncachedInput + parts.cacheRead + parts.cacheWrite + parts.output; got != parts.total {
		t.Fatalf("components sum=%d total=%d", got, parts.total)
	}
	if micros, ok := UsageCostMicros(100, 10, 30, 10, p); !ok || micros != 220 {
		t.Fatalf("UsageCostMicros=%d,%v want 220,true", micros, ok)
	}
	// cache_read is not billed again at the full input price: fresh input is
	// 100 - 30 cache read - 10 cache write = 60.
	if parts.uncachedInput == 200 || parts.cacheRead == 60 {
		t.Fatalf("cache read double counted: %+v", parts)
	}

	// Per-call rounding: two 1-token calls at 0.5 micros each round to 1 micro
	// each (sum 2), which differs from rounding the aggregated 2 tokens once (1).
	frac := &LLMProfile{PriceInputPerM: 0.5}
	one, ok := usageCostPartsFor(1, 0, 0, 0, frac)
	if !ok || one.total != int64(math.Round(0.5)) || one.uncachedInput != one.total {
		t.Fatalf("fractional call parts=%+v priced=%v", one, ok)
	}
	if summary := summarizeUsageCost("rounding", []usageCostRow{
		{ProfileName: "frac", Role: UsageRoleWorker, InputTokens: 1, UsageStatus: UsageStatusReported},
		{ProfileName: "frac", Role: UsageRoleWorker, InputTokens: 1, UsageStatus: UsageStatusReported},
	}, []*LLMProfile{{Name: "frac", PriceInputPerM: 0.5}}); summary.TotalCostMicros != 2 || summary.BudgetCostMicros != 2 || summary.UncachedInputCostMicros != 2 {
		t.Fatalf("per-call rounding summary=%+v want total/budget/uncached 2", summary.LLMUsageCostBreakdown)
	}

	if _, ok := usageCostPartsFor(10, 10, 0, 0, &LLMProfile{}); ok {
		t.Fatal("profile with no prices must be unpriced")
	}
}

func saveCostTestProfile(t *testing.T, d *DB, p *LLMProfile) *LLMProfile {
	t.Helper()
	p.Name = "cost-test-" + uuid.NewString()
	p.Format = "openai"
	p.Model = "synthetic"
	id, err := d.SaveProfile(p)
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	p.ID = id
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_profiles WHERE id=$1`, id) })
	loaded, err := d.ProfileByID(id)
	if err != nil {
		t.Fatalf("ProfileByID: %v", err)
	}
	if loaded.PriceCurrency != p.PriceCurrency || loaded.PriceVersion != p.PriceVersion {
		t.Fatalf("profile price metadata round-trip currency=%q version=%q want %q/%q", loaded.PriceCurrency, loaded.PriceVersion, p.PriceCurrency, p.PriceVersion)
	}
	return loaded
}

func insertCostUsage(t *testing.T, d *DB, taskID string, u LLMUsage) {
	t.Helper()
	u.TaskID = taskID
	u.Model = "synthetic"
	if u.LogicalCallID == "" {
		u.LogicalCallID = "lc-" + uuid.NewString()
	}
	if u.AttemptNo == 0 {
		u.AttemptNo = 1
	}
	if u.UsageStatus == "" {
		u.UsageStatus = UsageStatusReported
	}
	if err := d.InsertLLMUsage(&u); err != nil {
		t.Fatalf("InsertLLMUsage(%+v): %v", u, err)
	}
}

func TestTaskLLMUsageCostDualScopeAndRoleSubset(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := saveCostTestProfile(t, d, &LLMProfile{
		PriceInputPerM: 2, PriceOutputPerM: 4, PriceCacheReadPerM: 1, PriceCacheWritePerM: 3,
		PriceCurrency: "USD", PriceVersion: "2026-12-25-g04",
	})
	taskID := "cost-dual-" + uuid.NewString()
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, taskID) })

	insertCostUsage(t, d, taskID, LLMUsage{
		Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name,
		InputTokens: 100, OutputTokens: 10, CacheRead: 30, CacheWrite: 10,
	})
	insertCostUsage(t, d, taskID, LLMUsage{
		Worker: UsageRolePentest, Role: UsageRolePentest, ProfileName: profile.Name,
		InputTokens: 5, OutputTokens: 0,
	})

	summary, err := d.TaskLLMUsageCost(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.TotalCostIncomplete || summary.TotalCostMicros != 230 || summary.TotalCostPricedSubtotalMicros != 230 {
		t.Fatalf("total=%d incomplete=%v subtotal=%d want 230 complete", summary.TotalCostMicros, summary.TotalCostIncomplete, summary.TotalCostPricedSubtotalMicros)
	}
	if summary.BudgetCostIncomplete || summary.BudgetCostMicros != 220 || summary.BudgetCostPricedSubtotalMicros != 220 {
		t.Fatalf("budget=%d incomplete=%v subtotal=%d want 220 complete", summary.BudgetCostMicros, summary.BudgetCostIncomplete, summary.BudgetCostPricedSubtotalMicros)
	}
	if summary.CacheReadCostMicros != 30 || summary.UncachedInputCostMicros != 130 || summary.CacheWriteCostMicros != 30 || summary.OutputCostMicros != 40 {
		t.Fatalf("components cache_read=%d uncached=%d cache_write=%d output=%d want 30/130/30/40",
			summary.CacheReadCostMicros, summary.UncachedInputCostMicros, summary.CacheWriteCostMicros, summary.OutputCostMicros)
	}
	if summary.BudgetCacheReadCostMicros != 30 || summary.BudgetUncachedInputCostMicros != 120 || summary.BudgetCacheWriteCostMicros != 30 || summary.BudgetOutputCostMicros != 40 {
		t.Fatalf("budget components cache_read=%d uncached=%d cache_write=%d output=%d want 30/120/30/40",
			summary.BudgetCacheReadCostMicros, summary.BudgetUncachedInputCostMicros, summary.BudgetCacheWriteCostMicros, summary.BudgetOutputCostMicros)
	}
	if summary.Calls != 2 || summary.BudgetCalls != 1 || summary.EstimatedCalls != 2 || summary.BudgetEstimatedCalls != 1 || summary.ActualCalls != 0 {
		t.Fatalf("calls=%d budget=%d estimated=%d budgetEstimated=%d actual=%d", summary.Calls, summary.BudgetCalls, summary.EstimatedCalls, summary.BudgetEstimatedCalls, summary.ActualCalls)
	}
	if summary.UnpricedCalls != 0 || summary.MissingUsageCalls != 0 {
		t.Fatalf("unpriced=%d missing_usage=%d want 0/0", summary.UnpricedCalls, summary.MissingUsageCalls)
	}
	if summary.Currency != "USD" || summary.MixedCurrency || summary.PriceVersion != "2026-12-25-g04" {
		t.Fatalf("currency=%q mixed=%v version=%q", summary.Currency, summary.MixedCurrency, summary.PriceVersion)
	}
	if !summary.PriceSnapshotMissing || summary.PricingBasis != UsagePricingBasisCurrentPrices || summary.EstimatedFromCurrentPricesCalls != 2 {
		t.Fatalf("snapshot_missing=%v basis=%q current_calls=%d", summary.PriceSnapshotMissing, summary.PricingBasis, summary.EstimatedFromCurrentPricesCalls)
	}
	if summary.CostUnit != UsageCostUnitMicros {
		t.Fatalf("cost unit=%q", summary.CostUnit)
	}

	// TaskLLMSpend/TaskLLMSpendCostMicros keep the planner/worker/judge/
	// compactor scope: the synthetic worker row is counted, pentest is not.
	tokens, turns, err := d.TaskLLMSpend(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if tokens != 110 || turns != 1 {
		t.Fatalf("TaskLLMSpend tokens=%d turns=%d want 110/1", tokens, turns)
	}
	budgetMicros, err := d.TaskLLMSpendCostMicros(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if budgetMicros != summary.BudgetCostMicros {
		t.Fatalf("TaskLLMSpendCostMicros=%d want budget_cost=%d", budgetMicros, summary.BudgetCostMicros)
	}

	// Legacy lane-only row with worker=goals maps to planner role and stays in
	// the budget scope; a reviewer role stays outside it.
	roleTask := "cost-role-" + uuid.NewString()
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, roleTask) })
	if _, err := d.Exec(`INSERT INTO llm_usage(task_id,worker,profile_name,input_tokens,output_tokens,usage_status) VALUES($1,'goals',$2,3,0,'reported')`, roleTask, profile.Name); err != nil {
		t.Fatal(err)
	}
	insertCostUsage(t, d, roleTask, LLMUsage{Worker: UsageRoleReviewer, Role: UsageRoleReviewer, ProfileName: profile.Name, InputTokens: 4})
	roleSummary, err := d.TaskLLMUsageCost(roleTask)
	if err != nil {
		t.Fatal(err)
	}
	if roleSummary.BudgetCostMicros != 6 || roleSummary.TotalCostMicros != 14 || roleSummary.BudgetCalls != 1 || roleSummary.Calls != 2 {
		t.Fatalf("role summary budget=%d total=%d budgetCalls=%d calls=%d want 6/14/1/2", roleSummary.BudgetCostMicros, roleSummary.TotalCostMicros, roleSummary.BudgetCalls, roleSummary.Calls)
	}
}

func TestTaskLLMUsageCostUnpricedSubsetIsIncomplete(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := saveCostTestProfile(t, d, &LLMProfile{
		PriceInputPerM: 2, PriceOutputPerM: 4, PriceCacheReadPerM: 1, PriceCacheWritePerM: 3,
		PriceCurrency: "USD", PriceVersion: "2026-12-25-g04",
	})
	taskID := "cost-unpriced-" + uuid.NewString()
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, taskID) })

	insertCostUsage(t, d, taskID, LLMUsage{
		Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name,
		InputTokens: 100, OutputTokens: 10, CacheRead: 30, CacheWrite: 10,
	})
	// Non-budget call whose profile has no price table: unpriced, so total is
	// incomplete while the budget subset still reports its exact 220.
	insertCostUsage(t, d, taskID, LLMUsage{
		Worker: UsageRolePentest, Role: UsageRolePentest, ProfileName: "missing-price-" + uuid.NewString(),
		InputTokens: 5,
	})

	summary, err := d.TaskLLMUsageCost(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if !summary.TotalCostIncomplete || summary.TotalCostMicros != 0 || summary.TotalCostPricedSubtotalMicros != 220 {
		t.Fatalf("total=%d incomplete=%v subtotal=%d want 0/true/220", summary.TotalCostMicros, summary.TotalCostIncomplete, summary.TotalCostPricedSubtotalMicros)
	}
	if summary.BudgetCostIncomplete || summary.BudgetCostMicros != 220 || summary.BudgetCostPricedSubtotalMicros != 220 {
		t.Fatalf("budget=%d incomplete=%v subtotal=%d want 220/false/220", summary.BudgetCostMicros, summary.BudgetCostIncomplete, summary.BudgetCostPricedSubtotalMicros)
	}
	if summary.UnpricedCalls != 1 || summary.BudgetUnpricedCalls != 0 || summary.EstimatedCalls != 1 || summary.MissingUsageCalls != 0 {
		t.Fatalf("unpriced=%d budgetUnpriced=%d estimated=%d missingUsage=%d", summary.UnpricedCalls, summary.BudgetUnpricedCalls, summary.EstimatedCalls, summary.MissingUsageCalls)
	}
	if summary.EstimatedCostMicros != 220 || summary.BudgetEstimatedCostMicros != 220 {
		t.Fatalf("estimated=%d budgetEstimated=%d want 220/220", summary.EstimatedCostMicros, summary.BudgetEstimatedCostMicros)
	}
}

func TestTaskLLMUsageCostSnapshotsCurrencySourcesAndMissingUsage(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := saveCostTestProfile(t, d, &LLMProfile{
		PriceInputPerM: 9, PriceOutputPerM: 9, PriceCacheReadPerM: 9, PriceCacheWritePerM: 9,
		PriceCurrency: "USD", PriceVersion: "current-profile-v9",
	})

	// Snapshot rows in two currencies must not be summed together.
	mixedTask := "cost-mixed-" + uuid.NewString()
	actualTask := "cost-actual-" + uuid.NewString()
	missingTask := "cost-missing-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id = ANY(ARRAY[$1,$2,$3])`, mixedTask, actualTask, missingTask)
	})
	insertCostUsage(t, d, mixedTask, LLMUsage{
		Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name,
		InputTokens: 100, OutputTokens: 10, CacheRead: 30, CacheWrite: 10,
		PriceSnapshot: &LLMPriceSnapshot{InputPerM: 2, OutputPerM: 4, CacheReadPerM: 1, CacheWritePerM: 3, Currency: "USD", Version: "snap-usd-1"},
	})
	insertCostUsage(t, d, mixedTask, LLMUsage{
		Worker: UsageRolePentest, Role: UsageRolePentest, ProfileName: profile.Name,
		InputTokens:   10,
		PriceSnapshot: &LLMPriceSnapshot{InputPerM: 1, OutputPerM: 2, CacheReadPerM: 0.5, CacheWritePerM: 1, Currency: "EUR", Version: "snap-eur-1"},
	})
	mixed, err := d.TaskLLMUsageCost(mixedTask)
	if err != nil {
		t.Fatal(err)
	}
	if !mixed.MixedCurrency || mixed.TotalCostMicros != 0 || !mixed.TotalCostIncomplete || len(mixed.Currencies) != 2 || mixed.Currencies[0] != "EUR" || mixed.Currencies[1] != "USD" {
		t.Fatalf("mixed currency=%q mixed=%v total=%d incomplete=%v currencies=%v", mixed.Currency, mixed.MixedCurrency, mixed.TotalCostMicros, mixed.TotalCostIncomplete, mixed.Currencies)
	}
	if mixed.Calls != 2 || mixed.BudgetCalls != 1 || mixed.TotalCostPricedSubtotalMicros != 0 || mixed.BudgetCostPricedSubtotalMicros != 0 {
		t.Fatalf("mixed counts/costs calls=%d budgetCalls=%d subtotal=%d budgetSubtotal=%d", mixed.Calls, mixed.BudgetCalls, mixed.TotalCostPricedSubtotalMicros, mixed.BudgetCostPricedSubtotalMicros)
	}
	byCur := map[string]LLMUsageCostBreakdown{}
	for _, entry := range mixed.ByCurrency {
		byCur[entry.Currency] = entry.LLMUsageCostBreakdown
	}
	usd, eur := byCur["USD"], byCur["EUR"]
	if usd.TotalCostMicros != 220 || usd.BudgetCostMicros != 220 || usd.PriceVersion != "snap-usd-1" || usd.PricingBasis != UsagePricingBasisSnapshot || usd.PriceSnapshotMissing {
		t.Fatalf("USD bucket=%+v", usd)
	}
	if usd.CacheReadCostMicros != 30 || usd.UncachedInputCostMicros != 120 {
		t.Fatalf("USD components=%+v", usd)
	}
	if eur.TotalCostMicros != 10 || eur.BudgetCostMicros != 0 || eur.BudgetCalls != 0 || eur.PriceVersion != "snap-eur-1" || eur.PricingBasis != UsagePricingBasisSnapshot {
		t.Fatalf("EUR bucket=%+v", eur)
	}

	// Explicit actual cost is recorded as source=actual.
	actual := int64(123)
	insertCostUsage(t, d, actualTask, LLMUsage{
		Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name,
		InputTokens: 100, OutputTokens: 10, ActualCostMicros: &actual,
	})
	actualSummary, err := d.TaskLLMUsageCost(actualTask)
	if err != nil {
		t.Fatal(err)
	}
	if actualSummary.TotalCostIncomplete || actualSummary.TotalCostMicros != 123 || actualSummary.ActualCalls != 1 || actualSummary.ActualCostMicros != 123 || actualSummary.EstimatedCalls != 0 || actualSummary.PricingBasis != UsagePricingBasisActual || actualSummary.PriceSnapshotMissing {
		t.Fatalf("actual summary=%+v", actualSummary.LLMUsageCostBreakdown)
	}

	// Missing upstream usage cannot be priced: it is counted separately and is
	// never presented as an exact zero cost.
	insertCostUsage(t, d, missingTask, LLMUsage{
		Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name,
		UsageStatus: UsageStatusMissing,
	})
	missingSummary, err := d.TaskLLMUsageCost(missingTask)
	if err != nil {
		t.Fatal(err)
	}
	if missingSummary.MissingUsageCalls != 1 || missingSummary.BudgetMissingUsageCalls != 1 || missingSummary.UnpricedCalls != 1 || !missingSummary.TotalCostIncomplete || !missingSummary.BudgetCostIncomplete {
		t.Fatalf("missing usage summary=%+v", missingSummary.LLMUsageCostBreakdown)
	}
	if missingSummary.TotalCostMicros != 0 || missingSummary.TotalCostPricedSubtotalMicros != 0 {
		t.Fatalf("missing usage total=%d subtotal=%d want 0/0", missingSummary.TotalCostMicros, missingSummary.TotalCostPricedSubtotalMicros)
	}
}
