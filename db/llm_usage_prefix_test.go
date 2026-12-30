package db

import (
	"database/sql"
	"testing"
)

// TestLLMUsagePrefixInstrumentationColumnsExpand verifies the G1.3 expand
// migration: pre-existing rows keep the new prefix/cache instrumentation
// columns NULL (unknown, never fabricated zero), new rows round-trip all
// fields, and re-running the migration is idempotent.
func TestLLMUsagePrefixInstrumentationColumnsExpand(t *testing.T) {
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
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS system_hash`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS tools_hash`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS prefix_stable_tokens_estimate`,
		`ALTER TABLE llm_usage DROP COLUMN IF EXISTS uncached_input_tokens`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			t.Fatalf("simulate pre-G1.3 table (%s): %v", stmt, err)
		}
	}
	var oldID int64
	if err := tx.QueryRow(`INSERT INTO llm_usage(worker, model, profile_name, input_tokens, output_tokens, cache_read, cache_write, status)
		VALUES('worker','synthetic','g13-expand-old',100,10,30,10,'ok') RETURNING id`).Scan(&oldID); err != nil {
		t.Fatalf("insert pre-migration row: %v", err)
	}
	if err := ensureLLMUsageTableTx(tx); err != nil {
		t.Fatalf("expand G1.3 columns: %v", err)
	}
	var sys, tools sql.NullString
	var stable, uncached sql.NullInt64
	if err := tx.QueryRow(`SELECT system_hash, tools_hash, prefix_stable_tokens_estimate, uncached_input_tokens FROM llm_usage WHERE id=$1`, oldID).
		Scan(&sys, &tools, &stable, &uncached); err != nil {
		t.Fatalf("read old row after expand: %v", err)
	}
	if sys.Valid || tools.Valid || stable.Valid || uncached.Valid {
		t.Fatalf("old row must keep new columns NULL, got sys=%v tools=%v stable=%v uncached=%v", sys, tools, stable, uncached)
	}

	var newID int64
	if err := tx.QueryRow(`INSERT INTO llm_usage(worker, model, profile_name, input_tokens, output_tokens, cache_read, cache_write, status, system_hash, tools_hash, prefix_stable_tokens_estimate, uncached_input_tokens)
		VALUES('worker','synthetic','g13-expand-new',100,10,30,10,'ok','syshash','toolshash',77,60) RETURNING id`).Scan(&newID); err != nil {
		t.Fatalf("insert expanded row: %v", err)
	}
	if err := ensureLLMUsageTableTx(tx); err != nil {
		t.Fatalf("re-run expand: %v", err)
	}
	var sys2, tools2 string
	var stable2, uncached2 int
	if err := tx.QueryRow(`SELECT system_hash, tools_hash, prefix_stable_tokens_estimate, uncached_input_tokens FROM llm_usage WHERE id=$1`, newID).
		Scan(&sys2, &tools2, &stable2, &uncached2); err != nil {
		t.Fatal(err)
	}
	if sys2 != "syshash" || tools2 != "toolshash" || stable2 != 77 || uncached2 != 60 {
		t.Fatalf("rerun changed new row: sys=%q tools=%q stable=%d uncached=%d", sys2, tools2, stable2, uncached2)
	}
	if err := tx.QueryRow(`SELECT system_hash FROM llm_usage WHERE id=$1`, oldID).Scan(&sys); err != nil {
		t.Fatal(err)
	}
	if sys.Valid {
		t.Fatal("rerun backfilled old row system_hash")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
}
