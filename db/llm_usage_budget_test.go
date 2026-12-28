package db

import (
	"testing"

	"github.com/google/uuid"
)

func TestTaskLLMUsageRestoreMissingAndUnpriced(t *testing.T) {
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
		PriceCurrency: "USD", PriceVersion: "2026-12-25-g05",
	})

	restoreTask := "restore-missing-" + uuid.NewString()
	unpricedTask := "restore-unpriced-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id = ANY(ARRAY[$1,$2])`, restoreTask, unpricedTask)
	})
	insertCostUsage(t, d, restoreTask, LLMUsage{Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name, InputTokens: 100, OutputTokens: 10})
	insertCostUsage(t, d, restoreTask, LLMUsage{Worker: UsageRolePlanner, Role: UsageRolePlanner, ProfileName: profile.Name, InputTokens: 5, OutputTokens: 1})
	insertCostUsage(t, d, restoreTask, LLMUsage{Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name, UsageStatus: UsageStatusMissing})
	insertCostUsage(t, d, restoreTask, LLMUsage{Worker: UsageRolePentest, Role: UsageRolePentest, ProfileName: profile.Name, UsageStatus: UsageStatusMissing})

	restored, err := d.TaskLLMUsageRestore(restoreTask, true)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Turns != 3 || restored.Tokens != 116 || restored.CostMicros != 254 {
		t.Fatalf("restore totals=%+v want tokens=116 turns=3 cost=254", restored)
	}
	if restored.MissingUsageCalls != 1 || restored.ReportedCalls != 2 || restored.UnpricedCalls != 0 {
		t.Fatalf("restore counts=%+v want missing=1 reported=2 unpriced=0", restored)
	}
	if restored.AverageTokensPerCall != 58 || restored.AverageCostMicrosPerCall != 127 {
		t.Fatalf("restore averages tokens=%d cost=%d want 58/127", restored.AverageTokensPerCall, restored.AverageCostMicrosPerCall)
	}

	insertCostUsage(t, d, unpricedTask, LLMUsage{Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: profile.Name, InputTokens: 5})
	insertCostUsage(t, d, unpricedTask, LLMUsage{Worker: UsageRoleWorker, Role: UsageRoleWorker, ProfileName: "missing-price-" + uuid.NewString(), InputTokens: 10})
	withCost, err := d.TaskLLMUsageRestore(unpricedTask, true)
	if err != nil {
		t.Fatal(err)
	}
	if withCost.Turns != 2 || withCost.Tokens != 15 || withCost.CostMicros != 10 || withCost.UnpricedCalls != 1 || withCost.ReportedCalls != 2 {
		t.Fatalf("withCost restore=%+v", withCost)
	}
	if withCost.AverageTokensPerCall != 7 || withCost.AverageCostMicrosPerCall != 10 {
		t.Fatalf("withCost averages=%d/%d want 7/10", withCost.AverageTokensPerCall, withCost.AverageCostMicrosPerCall)
	}
	withoutCost, err := d.TaskLLMUsageRestore(unpricedTask, false)
	if err != nil {
		t.Fatal(err)
	}
	if withoutCost.Turns != 2 || withoutCost.Tokens != 15 || withoutCost.CostMicros != 0 || withoutCost.UnpricedCalls != 0 {
		t.Fatalf("withoutCost restore=%+v", withoutCost)
	}
}

func TestTaskLLMUsageRestoreUnreadableLedgerErrors(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	d.Close()
	if _, err := d.TaskLLMUsageRestore("unreadable-task", true); err == nil {
		t.Fatal("closed ledger must return an error")
	}
}
