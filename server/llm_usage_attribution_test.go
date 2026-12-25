package server

import (
	"context"
	"errors"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/google/uuid"
)

func TestTaskLLMStreamRetryRecordsTwoAttemptsOneLogicalCall(t *testing.T) {
	dsn, err := testdb.ConfiguredDSN()
	if errors.Is(err, testdb.ErrNotConfigured) {
		t.Skip("GHOUL_TEST_PG_DSN is required for llm_usage attribution test")
	}
	if err != nil {
		t.Fatal(err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if err := pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := "task-llm-attr-" + uuid.NewString()
	taskID := "task-llm-attr-" + uuid.NewString()
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	all := llm.UsageFieldAll
	inner := &flakyThenOKProvider{
		failCount: 1,
		failErr:   errors.New("status 503: synthetic upstream failure"),
		okEvents: []llm.StreamEvent{
			{Type: llm.SEMessageStart, Usage: llm.Usage{Present: all, Expected: all}},
			{Type: llm.SEMessageDelta, Usage: llm.Usage{InputTokens: 12, OutputTokens: 3, Present: all, Expected: all}},
			{Type: llm.SEMessageStop},
		},
	}
	recorder := llmrec.WrapWithProfileID(inner, pg, 7331, "fixture", profile, "", "", func() bool { return false })
	hooks := taskLLMStreamHooks{
		current: func(context.Context) (taskLLMSelection, error) {
			return taskLLMSelection{provider: recorder}, nil
		},
	}
	restore := withZeroRetryBackoff()
	defer restore()
	ctx := transcript.WithSessionID(context.Background(), "exp0-worker-i9")
	ctx = llmrec.WithTaskID(ctx, taskID)
	if _, err := collectTaskLLMStream(streamTaskLLM(ctx, taskID, llm.CompletionRequest{}, hooks)); err != nil {
		t.Fatalf("streamTaskLLM retry failed: %v", err)
	}

	rows, err := pg.Query(`SELECT attempt_no, logical_call_id, role, profile_id, task_id, status
FROM llm_usage WHERE profile_name=$1 ORDER BY attempt_no`, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var attempts []int
	var logicalID, role, task string
	var profileID int64
	for rows.Next() {
		var attempt int
		var lid, st, stStatus string
		var pid int64
		if err := rows.Scan(&attempt, &lid, &st, &pid, &task, &stStatus); err != nil {
			t.Fatal(err)
		}
		attempts = append(attempts, attempt)
		if logicalID == "" {
			logicalID = lid
		}
		if lid != logicalID || st != db.UsageRoleWorker || pid != 7331 || task != taskID {
			t.Fatalf("attribution mismatch attempt=%d logical=%q role=%q profile=%d task=%q status=%q", attempt, lid, st, pid, task, stStatus)
		}
		role = st
		profileID = pid
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
		t.Fatalf("attempts=%v want [1 2]", attempts)
	}
	if logicalID == "" || role != db.UsageRoleWorker || profileID != 7331 {
		t.Fatalf("logical=%q role=%q profile=%d", logicalID, role, profileID)
	}
	stats, err := pg.TokenByRole(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 || stats[0].Role != db.UsageRoleWorker || stats[0].Calls != 2 || stats[0].LogicalCalls != 1 {
		t.Fatalf("TokenByRole=%+v want worker calls=2 logical=1", stats)
	}
}
