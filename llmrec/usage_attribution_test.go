package llmrec

import (
	"context"
	"errors"
	"iter"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/google/uuid"
)

type flakyUsageProvider struct {
	calls atomic.Int32
}

func (p *flakyUsageProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		if p.calls.Add(1) == 1 {
			if !yield(llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 1, Present: llm.UsageFieldInput, Expected: llm.UsageFieldAll}}, nil) {
				return
			}
			yield(llm.StreamEvent{}, errors.New("synthetic upstream 503 before commit"))
			return
		}
		all := llm.UsageFieldAll
		if !yield(llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{Present: all, Expected: all}}, nil) {
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{InputTokens: 12, OutputTokens: 3, Present: all, Expected: all}}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func (p *flakyUsageProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	var out llm.Message
	var usage llm.Usage
	var callErr error
	for ev, err := range p.Stream(ctx, req) {
		if err != nil {
			callErr = err
			break
		}
		usage.Add(ev.Usage)
		if ev.Type == llm.SETextDelta {
			out.Content = append(out.Content, llm.TextBlock(ev.Text))
		}
	}
	return out, "stop", usage, callErr
}

func TestUsageAttributionSameLogicalCallRetriesTwoAttempts(t *testing.T) {
	pg := openUsageTestPG(t)
	profile := "usage-attr-retry-" + uuid.NewString()
	taskID := "task-attr-" + uuid.NewString()
	logicalID := "lc-" + uuid.NewString()
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	ctx := transcript.WithSessionID(context.Background(), "exp0-worker-i7")
	ctx = WithTaskID(ctx, taskID)
	ctx = WithRole(ctx, db.UsageRoleWorker)
	ctx = WithLogicalCallID(ctx, logicalID)
	recorder := WrapWithProfileID(&flakyUsageProvider{}, pg, 4242, "fixture", profile, "", "", func() bool { return false })
	for range recorder.Stream(ctx, llm.CompletionRequest{}) {
	}
	for range recorder.Stream(ctx, llm.CompletionRequest{}) {
	}

	rows, err := pg.Query(`SELECT attempt_no, logical_call_id, role, profile_id, task_id, status, usage_status
FROM llm_usage WHERE profile_name=$1 ORDER BY attempt_no`, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		attempt     int
		logical     string
		role        string
		profileID   int64
		taskID      string
		status      string
		usageStatus string
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.attempt, &r.logical, &r.role, &r.profileID, &r.taskID, &r.status, &r.usageStatus); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("rows=%d want 2 attempts for one logical call: %+v", len(got), got)
	}
	for i, r := range got {
		if r.attempt != i+1 || r.logical != logicalID || r.role != db.UsageRoleWorker || r.profileID != 4242 || r.taskID != taskID {
			t.Fatalf("attempt %d attribution mismatch: %+v", i+1, r)
		}
	}
	if got[0].status != "error" || got[1].status != "ok" {
		t.Fatalf("statuses=%q/%q want error/ok", got[0].status, got[1].status)
	}
	var logicalCount, attempts int
	if err := pg.QueryRow(`SELECT count(DISTINCT logical_call_id), count(*) FROM llm_usage WHERE profile_name=$1`, profile).Scan(&logicalCount, &attempts); err != nil {
		t.Fatal(err)
	}
	if logicalCount != 1 || attempts != 2 {
		t.Fatalf("logical_calls=%d attempts=%d want 1/2", logicalCount, attempts)
	}
}

func TestUsageAttributionDefaultLogicalCallPerDirectCall(t *testing.T) {
	pg := openUsageTestPG(t)
	profile := "usage-attr-direct-" + uuid.NewString()
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })
	ctx := transcript.WithSessionID(context.Background(), "exp0-pentest")
	recorder := WrapWithProfileID(&flakyUsageProvider{}, pg, 0, "fixture", profile, "", "", func() bool { return false })
	// Two independent direct calls are two distinct logical requests at attempt 1.
	for range recorder.Stream(ctx, llm.CompletionRequest{}) {
	}
	for range recorder.Stream(ctx, llm.CompletionRequest{}) {
	}
	rows, err := pg.Query(`SELECT logical_call_id, attempt_no, role FROM llm_usage WHERE profile_name=$1 ORDER BY id`, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id, role string
		var attempt int
		if err := rows.Scan(&id, &attempt, &role); err != nil {
			t.Fatal(err)
		}
		if attempt != 1 || role != db.UsageRolePentest || id == "" {
			t.Fatalf("direct call id=%q attempt=%d role=%q", id, attempt, role)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("direct call logical ids=%v want 2 distinct", ids)
	}
}
