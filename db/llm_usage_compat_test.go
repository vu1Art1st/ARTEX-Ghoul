package db

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// TestLLMUsageMigrationFromOldRowsAndRerun simulates a pre-G0.2 llm_usage
// table (no usage_status/attribution/cost columns), verifies the expand
// migration marks existing rows legacy_unknown without rewriting them, and
// checks that re-running the migration preserves both old and new rows.
func TestLLMUsageMigrationFromOldRowsAndRerun(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}

	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // test never commits
	if err := coordinateWithSchemaMigration(tx); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_llm_usage_task_role`,
		`DROP INDEX IF EXISTS idx_llm_usage_logical_attempt`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS usage_status`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS logical_call_id`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS attempt_no`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS role`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS profile_id`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS actual_cost_micros`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS price_snapshot`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			t.Fatalf("simulate old table (%s): %v", stmt, err)
		}
	}

	profile := "usage-compat-old-" + uuid.NewString()
	taskID := "usage-compat-task-" + uuid.NewString()
	var oldID int64
	if err := tx.QueryRow(`INSERT INTO llm_usage(task_id, worker, model, profile_name, latency_ms, input_tokens, output_tokens, cache_read, cache_write, status)
		VALUES($1,'worker','synthetic',$2,321,100,10,30,10,'ok') RETURNING id`, taskID, profile).Scan(&oldID); err != nil {
		t.Fatalf("insert old row: %v", err)
	}

	// First expand migration adds all columns. Existing row must stay
	// legacy_unknown and receive attempt_no=1 rather than pretending reported.
	if err := ensureLLMUsageTableTx(tx); err != nil {
		t.Fatalf("expand old table: %v", err)
	}
	var status, logicalCallID, role, snapshot string
	var attempt, inputTokens, outputTokens, cacheRead, cacheWrite int
	var actualCost int64
	if err := tx.QueryRow(`SELECT usage_status, attempt_no, COALESCE(logical_call_id,''), COALESCE(role,''),
		COALESCE(price_snapshot::text,''), COALESCE(actual_cost_micros,-1), input_tokens, output_tokens, cache_read, cache_write
		FROM llm_usage WHERE id=$1`, oldID).Scan(&status, &attempt, &logicalCallID, &role, &snapshot, &actualCost,
		&inputTokens, &outputTokens, &cacheRead, &cacheWrite); err != nil {
		t.Fatalf("read migrated old row: %v", err)
	}
	if status != UsageStatusLegacyUnknown || attempt != 1 || logicalCallID != "" || role != "" || snapshot != "" || actualCost != -1 {
		t.Fatalf("old row expanded fields status=%q attempt=%d logical_call_id=%q role=%q snapshot=%q actual=%d",
			status, attempt, logicalCallID, role, snapshot, actualCost)
	}
	if inputTokens != 100 || outputTokens != 10 || cacheRead != 30 || cacheWrite != 10 {
		t.Fatalf("old row tokens changed: in=%d out=%d cr=%d cw=%d", inputTokens, outputTokens, cacheRead, cacheWrite)
	}

	// A newly written row carries explicit attribution/pricing fields; a second
	// migration run must be idempotent and leave both rows untouched.
	newLogical := "usage-compat-new-" + uuid.NewString()
	var newID int64
	if err := tx.QueryRow(`INSERT INTO llm_usage(task_id, worker, model, profile_name, input_tokens, output_tokens, cache_read, cache_write, status, usage_status, logical_call_id, attempt_no, role, actual_cost_micros, price_snapshot)
		VALUES($1,'worker','synthetic',$2,5,2,0,0,'ok','reported',$3,2,'worker',42,'{"input_per_m":2,"output_per_m":4,"cache_read_per_m":1,"cache_write_per_m":3,"currency":"USD","version":"v1"}'::jsonb) RETURNING id`,
		taskID, profile, newLogical).Scan(&newID); err != nil {
		t.Fatalf("insert expanded row: %v", err)
	}
	if err := ensureLLMUsageTableTx(tx); err != nil {
		t.Fatalf("re-run expand migration: %v", err)
	}
	if err := tx.QueryRow(`SELECT usage_status, attempt_no, COALESCE(logical_call_id,'') FROM llm_usage WHERE id=$1`, oldID).Scan(&status, &attempt, &logicalCallID); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusLegacyUnknown || attempt != 1 || logicalCallID != "" {
		t.Fatalf("rerun rewrote old row: status=%q attempt=%d logical=%q", status, attempt, logicalCallID)
	}
	if err := tx.QueryRow(`SELECT usage_status, attempt_no, COALESCE(logical_call_id,''), COALESCE(role,''), COALESCE(actual_cost_micros,-1), COALESCE(price_snapshot::text,'') FROM llm_usage WHERE id=$1`, newID).
		Scan(&status, &attempt, &logicalCallID, &role, &actualCost, &snapshot); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusReported || attempt != 2 || logicalCallID != newLogical || role != UsageRoleWorker || actualCost != 42 || snapshot == "" {
		t.Fatalf("rerun changed new row: status=%q attempt=%d logical=%q role=%q actual=%d snapshot=%q",
			status, attempt, logicalCallID, role, actualCost, snapshot)
	}
	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM llm_usage WHERE profile_name=$1`, profile).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("migration rerun changed row count=%d want 2", count)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM llm_usage WHERE profile_name=$1`, profile).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("transactional migration test leaked %d rows", count)
	}
}

// TestLLMUsageLegacyRowCostCompatibility checks an old row (inserted without the
// G0.2-G0.4 columns) remains readable by the cost summary as legacy_unknown and
// is estimated from current profile prices with the snapshot-missing flag,
// never silently reported as exact/missing.
func TestLLMUsageLegacyRowCostCompatibility(t *testing.T) {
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
		PriceCurrency: "USD", PriceVersion: "compat-old-v1",
	})
	taskID := "usage-compat-old-cost-" + uuid.NewString()
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, taskID) })

	if _, err := d.Exec(`INSERT INTO llm_usage(task_id, worker, model, profile_name, input_tokens, output_tokens, cache_read, cache_write, status)
		VALUES($1,'worker','synthetic',$2,100,10,30,10,'ok')`, taskID, profile.Name); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	var status string
	if err := d.QueryRow(`SELECT usage_status FROM llm_usage WHERE task_id=$1`, taskID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusLegacyUnknown {
		t.Fatalf("legacy row status=%q want %q", status, UsageStatusLegacyUnknown)
	}

	summary, err := d.TaskLLMUsageCost(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Calls != 1 || summary.BudgetCalls != 1 || summary.EstimatedCalls != 1 || summary.BudgetEstimatedCalls != 1 {
		t.Fatalf("legacy cost counts=%+v", summary.LLMUsageCostBreakdown)
	}
	if summary.MissingUsageCalls != 0 || summary.UnpricedCalls != 0 || summary.TotalCostIncomplete || summary.BudgetCostIncomplete {
		t.Fatalf("legacy row must price as estimate, not missing/unpriced: %+v", summary.LLMUsageCostBreakdown)
	}
	if summary.TotalCostMicros != 220 || summary.BudgetCostMicros != 220 || summary.TotalCostPricedSubtotalMicros != 220 {
		t.Fatalf("legacy estimated cost total=%d budget=%d subtotal=%d want 220/220/220",
			summary.TotalCostMicros, summary.BudgetCostMicros, summary.TotalCostPricedSubtotalMicros)
	}
	if !summary.PriceSnapshotMissing || summary.EstimatedFromCurrentPricesCalls != 1 || summary.PricingBasis != UsagePricingBasisCurrentPrices {
		t.Fatalf("legacy pricing basis snapshot_missing=%v current=%d basis=%q",
			summary.PriceSnapshotMissing, summary.EstimatedFromCurrentPricesCalls, summary.PricingBasis)
	}
	if summary.PriceVersion != profile.PriceVersion || summary.Currency != "USD" {
		t.Fatalf("legacy price version=%q currency=%q", summary.PriceVersion, summary.Currency)
	}

	// Re-running the expand migration must not rewrite the legacy row status.
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT usage_status FROM llm_usage WHERE task_id=$1`, taskID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusLegacyUnknown {
		t.Fatalf("rerun changed legacy status to %q", status)
	}
}

// TestLLMUsageArchiveRestoreCompatibility restores a v3-style archive row that
// predates usage_status/attempt_no and a current-style row with attribution and
// pricing fields. Old rows default to legacy_unknown/attempt_no=1, new fields
// round-trip, and the cost summary prices both scopes without losing data.
func TestLLMUsageArchiveRestoreCompatibility(t *testing.T) {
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
		PriceCurrency: "USD", PriceVersion: "compat-archive-profile-v1",
	})
	oldTask := "usage-compat-archive-old-" + uuid.NewString()
	newTask := "usage-compat-archive-new-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id = ANY(ARRAY[$1,$2])`, oldTask, newTask)
	})

	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // committed explicitly below
	var oldID, newID int64
	if err := tx.QueryRow(`SELECT nextval('llm_usage_id_seq')`).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(`SELECT nextval('llm_usage_id_seq')`).Scan(&newID); err != nil {
		t.Fatal(err)
	}
	newLogical := "archive-logical-" + uuid.NewString()
	rows := []map[string]any{
		{
			"id": oldID, "ts": "2026-12-25T00:00:00Z", "task_id": oldTask, "worker": "worker", "model": "synthetic",
			"profile_name": profile.Name, "input_tokens": 100, "output_tokens": 10,
			"cache_read": 30, "cache_write": 10, "status": "ok",
		},
		{
			"id": newID, "ts": "2026-12-25T00:00:00Z", "task_id": newTask, "worker": "reviewer", "role": UsageRoleReviewer,
			"model": "synthetic", "profile_name": profile.Name, "input_tokens": 50,
			"output_tokens": 5, "cache_read": 10, "cache_write": 0, "status": "ok",
			"usage_status": UsageStatusReported, "logical_call_id": newLogical, "attempt_no": 2,
			"actual_cost_micros": 55,
			"price_snapshot": map[string]any{
				"input_per_m": 2, "output_per_m": 4, "cache_read_per_m": 1, "cache_write_per_m": 3,
				"currency": "USD", "version": "archive-snapshot-v1",
			},
		},
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertArchiveRows(tx, "llm_usage", raw); err != nil {
		t.Fatalf("restore llm_usage archive rows: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var status, logicalCallID, role, snapshot string
	var attempt int
	if err := d.QueryRow(`SELECT usage_status, attempt_no, COALESCE(logical_call_id,''), COALESCE(role,''), COALESCE(price_snapshot::text,'') FROM llm_usage WHERE id=$1`, oldID).
		Scan(&status, &attempt, &logicalCallID, &role, &snapshot); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusLegacyUnknown || attempt != 1 || logicalCallID != "" || role != "" || snapshot != "" {
		t.Fatalf("old archive row defaults status=%q attempt=%d logical=%q role=%q snapshot=%q",
			status, attempt, logicalCallID, role, snapshot)
	}
	var actualCost int64
	if err := d.QueryRow(`SELECT usage_status, attempt_no, COALESCE(logical_call_id,''), COALESCE(role,''), COALESCE(actual_cost_micros,-1), COALESCE(price_snapshot::text,'') FROM llm_usage WHERE id=$1`, newID).
		Scan(&status, &attempt, &logicalCallID, &role, &actualCost, &snapshot); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusReported || attempt != 2 || logicalCallID != newLogical || role != UsageRoleReviewer || actualCost != 55 || snapshot == "" {
		t.Fatalf("new archive row changed status=%q attempt=%d logical=%q role=%q actual=%d snapshot=%q",
			status, attempt, logicalCallID, role, actualCost, snapshot)
	}

	oldSummary, err := d.TaskLLMUsageCost(oldTask)
	if err != nil {
		t.Fatal(err)
	}
	if oldSummary.Calls != 1 || oldSummary.EstimatedCalls != 1 || oldSummary.MissingUsageCalls != 0 || oldSummary.TotalCostMicros != 220 || !oldSummary.PriceSnapshotMissing {
		t.Fatalf("old restored row summary=%+v", oldSummary.LLMUsageCostBreakdown)
	}
	newSummary, err := d.TaskLLMUsageCost(newTask)
	if err != nil {
		t.Fatal(err)
	}
	if newSummary.Calls != 1 || newSummary.BudgetCalls != 0 || newSummary.ActualCalls != 1 || newSummary.ActualCostMicros != 55 || newSummary.TotalCostMicros != 55 || newSummary.PricingBasis != UsagePricingBasisActual || newSummary.PriceVersion != "archive-snapshot-v1" {
		t.Fatalf("new restored row summary=%+v", newSummary.LLMUsageCostBreakdown)
	}

	// Re-running the expand migration after restore preserves both rows.
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT usage_status, attempt_no FROM llm_usage WHERE id=$1`, oldID).Scan(&status, &attempt); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusLegacyUnknown || attempt != 1 {
		t.Fatalf("rerun changed restored old row status=%q attempt=%d", status, attempt)
	}
	if err := d.QueryRow(`SELECT usage_status, attempt_no FROM llm_usage WHERE id=$1`, newID).Scan(&status, &attempt); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusReported || attempt != 2 {
		t.Fatalf("rerun changed restored new row status=%q attempt=%d", status, attempt)
	}
}
