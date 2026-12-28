package server

import (
	"context"
	"errors"
	"iter"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
	"github.com/google/uuid"
)

func clearG05BudgetEnv(t *testing.T) {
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

func newG05Task(t *testing.T) (*Manager, *Task) {
	t.Helper()
	if _, err := testdb.ConfiguredDSN(); errors.Is(err, testdb.ErrNotConfigured) {
		t.Skip("GHOUL_TEST_PG_DSN is required for server budget integration tests")
	} else if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	task, err := m.CreateTask("g05 budget task", "synthetic", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() {
		_, _ = m.pg.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, task.ID)
		_, _ = m.pg.Exec(`DELETE FROM task_archives WHERE task_id=$1`, tid)
		_ = m.pg.DeleteTask(tid)
	})
	if err := m.pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	return m, task
}

func insertG05Usage(t *testing.T, m *Manager, taskID string, u db.LLMUsage) {
	t.Helper()
	u.TaskID = taskID
	u.Model = "synthetic"
	u.LogicalCallID = "lc-" + uuid.NewString()
	u.AttemptNo = 1
	if u.Worker == "" {
		u.Worker, u.Role = db.UsageRoleWorker, db.UsageRoleWorker
	}
	if u.UsageStatus == "" {
		u.UsageStatus = db.UsageStatusReported
	}
	if err := m.pg.InsertLLMUsage(&u); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetRestoreRemainingAcrossRestart(t *testing.T) {
	m, task := newG05Task(t)
	clearG05BudgetEnv(t)
	t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "500")
	insertG05Usage(t, m, task.ID, db.LLMUsage{InputTokens: 220})

	e := &Engine{m: m}
	l, err := e.budgetFor(task.ID)
	if err != nil || l == nil {
		t.Fatalf("budgetFor=%v err=%v", l, err)
	}
	if st := l.State(); st.Spent.Tokens != 220 || st.Remaining.Tokens != 280 {
		t.Fatalf("restored spent=%d remaining=%d want 220/280", st.Spent.Tokens, st.Remaining.Tokens)
	}
	// Same engine reuses the cached ledger without restoring twice.
	if l2, err := e.budgetFor(task.ID); err != nil || l2.State().Spent.Tokens != 220 || l2.State().Remaining.Tokens != 280 {
		t.Fatalf("cached restore l2=%v err=%v state=%+v", l2, err, l2.State())
	}
	// Restart: a fresh engine restores the same 220 from llm_usage, remaining stays 280.
	e2 := &Engine{m: m}
	l2, err := e2.budgetFor(task.ID)
	if err != nil || l2 == nil {
		t.Fatalf("restart budgetFor=%v err=%v", l2, err)
	}
	if st := l2.State(); st.Spent.Tokens != 220 || st.Remaining.Tokens != 280 {
		t.Fatalf("after restart spent=%d remaining=%d want 220/280", st.Spent.Tokens, st.Remaining.Tokens)
	}
}

func TestBudgetRestoreMissingUsagePolicyPauseOrEstimate(t *testing.T) {
	t.Run("pause threshold persists pause and blocks provider calls", func(t *testing.T) {
		m, task := newG05Task(t)
		clearG05BudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "500")
		t.Setenv("GHOUL_TASK_BUDGET_MISSING_LIMIT", "1")
		t.Setenv("GHOUL_TASK_BUDGET_MISSING_POLICY", "pause")
		insertG05Usage(t, m, task.ID, db.LLMUsage{InputTokens: 220})
		insertG05Usage(t, m, task.ID, db.LLMUsage{UsageStatus: db.UsageStatusMissing})

		e := &Engine{m: m}
		l, err := e.budgetFor(task.ID)
		if err != nil || l == nil {
			t.Fatalf("budgetFor=%v err=%v", l, err)
		}
		st := l.State()
		if !st.Halted || st.HaltReason != "missing_usage_threshold" || st.MissingUsageCalls != 1 || st.UnknownCostCalls != 1 {
			t.Fatalf("missing threshold state=%+v", st)
		}
		if !e.IsPaused(task.ID) {
			t.Fatal("engine task was not paused on missing-usage threshold")
		}
		live, ok := m.Task(task.ID)
		if !ok || !live.lifecycleSnapshot().Paused {
			t.Fatalf("persisted task pause not reflected in memory: ok=%v", ok)
		}
		tid, _ := strconv.ParseInt(task.ID, 10, 64)
		persisted, err := m.pg.GetTask(tid)
		if err != nil || persisted == nil || !persisted.Paused {
			t.Fatalf("persisted task paused=%v err=%v", persisted, err)
		}

		gateCtx, meter := e.budgetIntent(context.Background(), task.ID, l)
		if meter == nil {
			t.Fatal("budgetIntent returned nil meter")
		}
		provider := &g05CountingProvider{}
		_, _, _, callErr := completeTaskLLM(gateCtx, task.ID, llm.CompletionRequest{}, gateTestHooks(provider))
		if callErr == nil || provider.completeCalls.Load() != 0 {
			t.Fatalf("hung gate must block provider call: err=%v calls=%d", callErr, provider.completeCalls.Load())
		}
	})

	t.Run("estimate policy charges average and keeps running", func(t *testing.T) {
		m, task := newG05Task(t)
		clearG05BudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "500")
		t.Setenv("GHOUL_TASK_BUDGET_MISSING_LIMIT", "1")
		t.Setenv("GHOUL_TASK_BUDGET_MISSING_POLICY", "estimate")
		insertG05Usage(t, m, task.ID, db.LLMUsage{InputTokens: 100})
		insertG05Usage(t, m, task.ID, db.LLMUsage{UsageStatus: db.UsageStatusMissing})

		e := &Engine{m: m}
		l, err := e.budgetFor(task.ID)
		if err != nil || l == nil {
			t.Fatalf("budgetFor=%v err=%v", l, err)
		}
		st := l.State()
		if st.Halted || st.MissingUsageCalls != 1 || st.EstimatedMissingCalls != 1 {
			t.Fatalf("estimate state=%+v", st)
		}
		if st.Spent.Tokens != 200 || st.Remaining.Tokens != 300 {
			t.Fatalf("estimated spend=%d remaining=%d want 200/300", st.Spent.Tokens, st.Remaining.Tokens)
		}
		if e.IsPaused(task.ID) {
			t.Fatal("estimate policy must not pause the task")
		}
	})

	t.Run("unreadable ledger fails closed and pauses", func(t *testing.T) {
		dsn, err := testdb.ConfiguredDSN()
		if err != nil {
			t.Fatal(err)
		}
		closed, err := db.Open(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := closed.Close(); err != nil {
			t.Fatal(err)
		}
		clearG05BudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "500")
		e := NewEngine(&Manager{pg: closed})
		if _, err := e.budgetFor("g05-unreadable-task"); err == nil {
			t.Fatal("unreadable ledger must return an error")
		}
		if !e.IsPaused("g05-unreadable-task") {
			t.Fatal("unreadable ledger must pause the task in memory")
		}
	})

	t.Run("unpriced cost and invalid config fail closed", func(t *testing.T) {
		m1, task1 := newG05Task(t)
		clearG05BudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_COST", "1")
		insertG05Usage(t, m1, task1.ID, db.LLMUsage{ProfileName: "missing-price-" + uuid.NewString(), InputTokens: 10})
		e1 := &Engine{m: m1}
		l1, err := e1.budgetFor(task1.ID)
		if err != nil || l1 == nil {
			t.Fatalf("unpriced budgetFor=%v err=%v", l1, err)
		}
		if st := l1.State(); !st.Halted || st.HaltReason != "cost_unpriced" || st.UnpricedCalls != 1 {
			t.Fatalf("unpriced state=%+v", st)
		}
		if !e1.IsPaused(task1.ID) {
			t.Fatal("unpriced restricted cost budget must pause task")
		}

		m2, task2 := newG05Task(t)
		clearG05BudgetEnv(t)
		t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "500")
		t.Setenv("GHOUL_TASK_BUDGET_COST", "bad-price")
		e2 := &Engine{m: m2}
		l2, err := e2.budgetFor(task2.ID)
		if !errors.Is(err, agent.ErrBudgetConfigInvalid) || l2 == nil {
			t.Fatalf("invalid config ledger=%v err=%v", l2, err)
		}
		if st := l2.State(); !st.Halted {
			t.Fatalf("invalid config state=%+v", st)
		}
		if !e2.IsPaused(task2.ID) {
			t.Fatal("invalid restricted config must pause task")
		}
	})
}

type g05CountingProvider struct {
	completeCalls atomic.Int64
	streamCalls   atomic.Int64
	started       chan struct{}
	block         bool
}

func (p *g05CountingProvider) Complete(ctx context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.completeCalls.Add(1)
	if p.started != nil {
		select {
		case p.started <- struct{}{}:
		default:
		}
	}
	if p.block {
		<-ctx.Done()
		return llm.Message{}, "", llm.Usage{}, ctx.Err()
	}
	all := llm.UsageFieldAll
	return llm.Message{}, "stop", llm.Usage{InputTokens: 1, OutputTokens: 1, Present: all, Expected: all}, nil
}

func (p *g05CountingProvider) Stream(_ context.Context, _ llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.streamCalls.Add(1)
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func gateTestHooks(provider llm.Provider) taskLLMStreamHooks {
	return taskLLMStreamHooks{current: func(context.Context) (taskLLMSelection, error) {
		return taskLLMSelection{provider: provider}, nil
	}}
}

func TestTaskLLMCallGateDeadlineAndCancel(t *testing.T) {
	base := agent.WithTaskClock(context.Background(), agent.TaskClock{DeadlineUnix: 1000})
	if err := taskLLMCallAllowed(base, time.Unix(999, 0)); err != nil {
		t.Fatalf("before deadline should be allowed: %v", err)
	}
	for _, at := range []time.Time{time.Unix(1000, 0), time.Unix(1001, 0)} {
		if err := taskLLMCallAllowed(base, at); !errors.Is(err, errTaskDeadlineReached) {
			t.Fatalf("at/after deadline %v err=%v want deadline reached", at, err)
		}
	}
	final := agent.WithTaskClock(context.Background(), agent.TaskClock{DeadlineUnix: 1000, Final: true})
	if err := taskLLMCallAllowed(final, time.Unix(1001, 0)); err != nil {
		t.Fatalf("terminal final planner round must remain allowed: %v", err)
	}
	cancelled, cancel := context.WithCancelCause(base)
	cancel(agent.AbortPausedByUser)
	if err := taskLLMCallAllowed(cancelled, time.Unix(999, 0)); !errors.Is(err, context.Canceled) {
		t.Fatalf("user cancel err=%v want context.Canceled", err)
	}
	gateErr := errors.New("task budget halted: test")
	gated := withBudgetStopGate(base, func() error { return gateErr })
	if err := taskLLMCallAllowed(gated, time.Unix(999, 0)); !errors.Is(err, gateErr) {
		t.Fatalf("budget gate err=%v want %v", err, gateErr)
	}
}

func TestTaskLLMHardStopBlocksNewCallsAndInFlightEndsTerminal(t *testing.T) {
	gateErr := errors.New("task budget halted: test")
	gated := withBudgetStopGate(context.Background(), func() error { return gateErr })

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"budget halted", gated},
		{"cancelled", func() context.Context {
			c, cancel := context.WithCancelCause(context.Background())
			cancel(agent.AbortPausedByUser)
			return c
		}()},
	} {
		t.Run(tc.name+" complete", func(t *testing.T) {
			p := &g05CountingProvider{}
			_, _, _, err := completeTaskLLM(tc.ctx, "42", llm.CompletionRequest{}, gateTestHooks(p))
			if err == nil || p.completeCalls.Load() != 0 {
				t.Fatalf("new provider call was not blocked: err=%v calls=%d", err, p.completeCalls.Load())
			}
		})
		t.Run(tc.name+" stream", func(t *testing.T) {
			p := &g05CountingProvider{}
			var gotErr error
			for _, err := range streamTaskLLM(tc.ctx, "42", llm.CompletionRequest{}, gateTestHooks(p)) {
				if err != nil {
					gotErr = err
				}
			}
			if gotErr == nil || p.streamCalls.Load() != 0 {
				t.Fatalf("new stream call was not blocked: err=%v calls=%d", gotErr, p.streamCalls.Load())
			}
		})
	}

	// In-flight call started before user cancel ends with a terminal cancellation
	// error, and a subsequent call after hard stop creates zero new provider calls.
	p := &g05CountingProvider{started: make(chan struct{}, 1), block: true}
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, _, err := completeTaskLLM(ctx, "42", llm.CompletionRequest{}, gateTestHooks(p))
		done <- err
	}()
	select {
	case <-p.started:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight provider call did not start")
	}
	cancel(agent.AbortPausedByUser)
	select {
	case err := <-done:
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("in-flight terminal error=%v want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight call did not terminate after cancel")
	}
	if p.completeCalls.Load() != 1 {
		t.Fatalf("in-flight call count=%d want 1", p.completeCalls.Load())
	}
	if _, _, _, err := completeTaskLLM(ctx, "42", llm.CompletionRequest{}, gateTestHooks(p)); err == nil || p.completeCalls.Load() != 1 {
		t.Fatalf("post-stop call must not reach provider: err=%v calls=%d", err, p.completeCalls.Load())
	}
}

func TestInFlightCancelRecordsTerminalUsageAndUnknownBudgetCost(t *testing.T) {
	m, task := newG05Task(t)
	clearG05BudgetEnv(t)
	t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "100")
	t.Setenv("GHOUL_TASK_BUDGET_MISSING_LIMIT", "1")
	t.Setenv("GHOUL_TASK_BUDGET_MISSING_POLICY", "pause")

	e := NewEngine(m)
	l, err := e.budgetFor(task.ID)
	if err != nil || l == nil {
		t.Fatalf("budgetFor=%v err=%v", l, err)
	}
	ctx, meter := e.budgetIntent(e.execContextFor(context.Background(), task.ID), task.ID, l)
	ctx = llmrec.WithTaskID(ctx, task.ID)
	if meter == nil {
		t.Fatal("nil intent meter")
	}
	inner := &g05CountingProvider{started: make(chan struct{}, 1), block: true}
	profile := "g05-cancel-" + uuid.NewString()
	provider := llmrec.Wrap(inner, m.pg, "synthetic", profile, "", "", func() bool { return false })
	done := make(chan error, 1)
	go func() {
		_, _, _, err := completeTaskLLM(ctx, task.ID, llm.CompletionRequest{}, gateTestHooks(provider))
		done <- err
	}()
	select {
	case <-inner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight provider call did not start")
	}
	// User cancel races the in-flight provider call; the ledger must still get a
	// terminal error row with missing usage, and the budget must not hide the
	// unknown cost as a priced zero.
	e.Pause(task.ID, agent.AbortPausedByUser)
	select {
	case err := <-done:
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("in-flight call err=%v want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight call did not terminate")
	}
	var status, usageStatus string
	if err := m.pg.QueryRow(`SELECT COALESCE(status,''), COALESCE(usage_status,'') FROM llm_usage WHERE task_id=$1 AND profile_name=$2`, task.ID, profile).Scan(&status, &usageStatus); err != nil {
		t.Fatal(err)
	}
	if status != "error" || usageStatus != db.UsageStatusMissing {
		t.Fatalf("terminal ledger status=%q usage_status=%q want error/missing", status, usageStatus)
	}
	st := l.State()
	if !st.Halted || st.MissingUsageCalls != 1 || st.UnknownCostCalls != 1 || st.Spent.Turns != 1 {
		t.Fatalf("canceled in-flight budget state=%+v", st)
	}
}
