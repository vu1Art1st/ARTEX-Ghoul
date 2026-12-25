package db

import (
	"testing"

	"github.com/google/uuid"
)

func TestLLMUsageAttributionMigrationAndIdempotentImport(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := "usage-attr-migration-" + uuid.NewString()
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	// Rows written by pre-G0.3 code get the safe defaults: legacy status, no
	// logical id, attempt 1, no role/profile attribution.
	var legacyID int64
	if err := d.QueryRow(`INSERT INTO llm_usage(profile_name,input_tokens,output_tokens,worker) VALUES($1,1,2,'planner') RETURNING id`, profile).Scan(&legacyID); err != nil {
		t.Fatal(err)
	}
	var status, role string
	var logical *string
	var attempt int
	var profileID *int64
	if err := d.QueryRow(`SELECT usage_status, COALESCE(role,''), logical_call_id, attempt_no, profile_id FROM llm_usage WHERE id=$1`, legacyID).Scan(&status, &role, &logical, &attempt, &profileID); err != nil {
		t.Fatal(err)
	}
	if status != UsageStatusLegacyUnknown || role != "" || logical != nil || attempt != 1 || profileID != nil {
		t.Fatalf("legacy row status=%q role=%q logical=%v attempt=%d profile_id=%v", status, role, logical, attempt, profileID)
	}

	logicalID := "lc-" + uuid.NewString()
	row := &LLMUsage{
		TaskID: "9003", Worker: "pentest", Model: "synthetic", ProfileName: profile,
		InputTokens: 5, OutputTokens: 2, UsageStatus: UsageStatusReported,
		LogicalCallID: logicalID, AttemptNo: 1, ProfileID: 77,
	}
	if err := d.InsertLLMUsage(row); err != nil {
		t.Fatal(err)
	}
	// Re-importing the same (logical_call_id, attempt_no) result is a no-op.
	if err := d.InsertLLMUsage(row); err != nil {
		t.Fatal(err)
	}
	var count int
	var gotRole string
	var gotAttempt int
	var gotProfile int64
	if err := d.QueryRow(`SELECT count(*), max(role), max(attempt_no), max(profile_id) FROM llm_usage WHERE profile_name=$1`, profile).Scan(&count, &gotRole, &gotAttempt, &gotProfile); err != nil {
		t.Fatal(err)
	}
	if count != 2 || gotAttempt != 1 || gotRole != UsageRolePentest || gotProfile != 77 {
		t.Fatalf("after duplicate import count=%d attempt=%d role=%q profile=%d", count, gotAttempt, gotRole, gotProfile)
	}
	dup := *row
	dup.AttemptNo = 2
	if err := d.InsertLLMUsage(&dup); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM llm_usage WHERE profile_name=$1 AND logical_call_id=$2`, profile, logicalID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("attempts for logical call=%d want 2", count)
	}

	// Empty role derives from the existing worker lane; empty attempt defaults to 1.
	if err := d.InsertLLMUsage(&LLMUsage{ProfileName: profile, Worker: "goals", Model: "synthetic", InputTokens: 1}); err != nil {
		t.Fatal(err)
	}
	var goalsRole string
	if err := d.QueryRow(`SELECT role FROM llm_usage WHERE profile_name=$1 AND worker='goals'`, profile).Scan(&goalsRole); err != nil {
		t.Fatal(err)
	}
	if goalsRole != UsageRolePlanner {
		t.Fatalf("goals role=%q want planner", goalsRole)
	}

	// Re-running the expand migration is idempotent and preserves attribution.
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM llm_usage WHERE profile_name=$1 AND logical_call_id=$2`, profile, logicalID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("re-migration changed attempts=%d", count)
	}
}

func TestLLMUsageTokenByRoleTaskSummary(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	taskID := "role-summary-" + uuid.NewString()
	profile := "role-summary-" + uuid.NewString()
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id=$1 OR profile_name=$2`, taskID, profile) })

	insert := func(u *LLMUsage) {
		t.Helper()
		u.TaskID = taskID
		u.ProfileName = profile
		u.Model = "synthetic"
		if err := d.InsertLLMUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	lcPlanner := "lc-planner-" + uuid.NewString()
	insert(&LLMUsage{Worker: "planner", Role: UsageRolePlanner, LogicalCallID: lcPlanner, AttemptNo: 1, InputTokens: 10, OutputTokens: 2})
	insert(&LLMUsage{Worker: "planner", Role: UsageRolePlanner, LogicalCallID: lcPlanner, AttemptNo: 2, InputTokens: 20, OutputTokens: 3})
	insert(&LLMUsage{Worker: "worker", Role: UsageRoleWorker, LogicalCallID: "lc-worker-" + uuid.NewString(), InputTokens: 4, OutputTokens: 1})
	insert(&LLMUsage{Worker: "pentest", LogicalCallID: "lc-pentest-" + uuid.NewString(), InputTokens: 5, OutputTokens: 1})
	insert(&LLMUsage{Worker: "auto", LogicalCallID: "lc-auto-" + uuid.NewString(), InputTokens: 7, OutputTokens: 1})
	insert(&LLMUsage{Worker: "review", Role: "", LogicalCallID: "lc-review-" + uuid.NewString(), InputTokens: 3, OutputTokens: 1})
	insert(&LLMUsage{Worker: "custom-x", LogicalCallID: "lc-custom-" + uuid.NewString(), InputTokens: 1, OutputTokens: 1})
	// Historical row with no role column value still maps through its worker lane.
	if _, err := d.Exec(`INSERT INTO llm_usage(task_id,worker,profile_name,input_tokens,output_tokens) VALUES($1,'worker',$2,4,1)`, taskID, profile); err != nil {
		t.Fatal(err)
	}

	stats, err := d.TokenByRole(taskID)
	if err != nil {
		t.Fatal(err)
	}
	byRole := map[string]RoleUsage{}
	for _, s := range stats {
		byRole[s.Role] = s
	}
	want := map[string]struct{ calls, logical, in, out int }{
		UsageRolePlanner:  {2, 1, 30, 5},
		UsageRoleWorker:   {2, 1, 8, 2},
		UsageRolePentest:  {1, 1, 5, 1},
		UsageRoleAuto:     {1, 1, 7, 1},
		UsageRoleReviewer: {1, 1, 3, 1},
		UsageRoleCustom:   {1, 1, 1, 1},
	}
	for role, w := range want {
		got, ok := byRole[role]
		if !ok {
			t.Fatalf("missing role %q in %+v", role, stats)
		}
		if got.Calls != w.calls || got.LogicalCalls != w.logical || got.InputTokens != w.in || got.OutputTokens != w.out {
			t.Fatalf("role %q = %+v want %+v", role, got, w)
		}
	}
	if len(byRole) != len(want) {
		t.Fatalf("unexpected role groups: %+v", stats)
	}
}

func TestLegacyArchiveLLMUsageRestoreFillsAttemptDefault(t *testing.T) {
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
	defer tx.Rollback()
	// An archive captured before G0.3 lacks the new columns entirely.
	raw := []byte(`[{"id":9000000001,"ts":"2026-12-25T00:00:00Z","task_id":"legacy-archive-task","exploration_id":0,"worker":"worker","model":"m","profile_name":"p","latency_ms":0,"input_tokens":1,"output_tokens":2,"cache_read":0,"cache_write":0,"status":"ok"}]`)
	if err := insertArchiveRows(tx, "llm_usage", raw); err != nil {
		t.Fatal(err)
	}
	var attempt int
	var status string
	if err := tx.QueryRow(`SELECT attempt_no, usage_status FROM llm_usage WHERE id=9000000001`).Scan(&attempt, &status); err != nil {
		t.Fatal(err)
	}
	if attempt != 1 || status != UsageStatusLegacyUnknown {
		t.Fatalf("legacy archive row attempt=%d usage_status=%q", attempt, status)
	}
}
