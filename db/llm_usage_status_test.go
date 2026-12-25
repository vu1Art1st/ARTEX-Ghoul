package db

import (
	"testing"

	"github.com/google/uuid"
)

func TestLLMUsageStatusMigrationAndInsert(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := "usage-status-migration-" + uuid.NewString()
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	// A row written without the column (old code / old schema shape) gets the
	// column default legacy_unknown rather than being mistaken for reported.
	var legacyID int64
	if err := d.QueryRow(`INSERT INTO llm_usage(profile_name,input_tokens,output_tokens) VALUES($1,1,2) RETURNING id`, profile).Scan(&legacyID); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := d.QueryRow(`SELECT usage_status FROM llm_usage WHERE id=$1`, legacyID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusLegacyUnknown {
		t.Fatalf("old row usage_status=%q want %q", status, UsageStatusLegacyUnknown)
	}

	// New writes carry an explicit status.
	if err := d.InsertLLMUsage(&LLMUsage{ProfileName: profile, Model: "synthetic", InputTokens: 3, OutputTokens: 0, UsageStatus: UsageStatusMissing}); err != nil {
		t.Fatal(err)
	}
	// Empty status falls back to legacy_unknown, never reported.
	if err := d.InsertLLMUsage(&LLMUsage{ProfileName: profile, Model: "synthetic", InputTokens: 0}); err != nil {
		t.Fatal(err)
	}

	// Re-running the expand migration is idempotent and must not rewrite old
	// rows to reported.
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	rows, err := d.Query(`SELECT usage_status, count(*) FROM llm_usage WHERE profile_name=$1 GROUP BY usage_status ORDER BY usage_status`, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			t.Fatal(err)
		}
		counts[s] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if counts[UsageStatusLegacyUnknown] != 2 || counts[UsageStatusMissing] != 1 || counts[UsageStatusReported] != 0 {
		t.Fatalf("usage_status counts=%v", counts)
	}
}
