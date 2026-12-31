package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/agent/chainskel"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/jackc/pgx/v5/pgconn"
)

// isFKViolation reports whether err is a Postgres foreign-key violation (SQLSTATE
// 23503) — e.g. an activity insert whose exploration_id has no parent row.
func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// dropReason classifies why an activity write was dropped, so the log can be
// grouped/analysed by cause rather than by raw error text.
func dropReason(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503":
			return "fk_violation(23503,父exploration不存在)"
		case "23505":
			return "unique_violation(23505)"
		default:
			return "pg_error(" + pgErr.Code + ")"
		}
	}
	return "write_error"
}

// bumpDrop increments and returns the running count of dropped (unpersistable)
// activity records for a task. Concurrent planner + worker emits race here, so the
// counter is an atomic behind sync.Map. The count in the log shows loss scale at a
// glance instead of forcing a grep-and-count.
func (e *Engine) bumpDrop(taskID string) int64 {
	v, _ := e.dropCnt.LoadOrStore(taskID, new(int64))
	return atomic.AddInt64(v.(*int64), 1)
}

// preview collapses newlines and trims s to a short rune-safe snippet for one-line
// log output (avoids dumping a multi-KB summary/detail into the log).
func preview(s string, n int) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

// model_error（provider/API 故障：LLM 层瞬时重试耗尽，或流已开始后中途断流）
// 收场的 work 不是「试过没做完」也不是真失败，而是外部抖动。默认把它当永久
// blocked 会白丢一条意图，所以这里对该终态额外重跑几次，每次之间退避一下，给
// provider 恢复的时间；重试期间若被暂停/终止/取消则立即让位给对应分支处理。
// completionRetryInterval 是收官失败后退避重试的轮询间隔（源侧同值 2s）。
const completionRetryInterval = 2 * time.Second

// planner 级失败后的同任务退避重试。网关短时 503/空账号池可能在同 provider
// 重试窗口之后仍未恢复；仅靠 plannerHeartbeatInterval（默认 10 分钟）会让任务
// 空等到 runner 超时。这里做有上限的指数退避，成功一轮即清零。
const (
	plannerErrorRetryBase = time.Second
	plannerErrorRetryMax  = 30 * time.Second
)

// 变量形式便于测试缩短等待，不影响默认生产退避。
var plannerErrorRetryBackoff = func(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	delay := plannerErrorRetryBase
	for i := 0; i < attempt && delay < plannerErrorRetryMax; i++ {
		delay *= 2
	}
	if delay > plannerErrorRetryMax {
		delay = plannerErrorRetryMax
	}
	return delay
}

// plannerErrorRetryable 区分可自动重试的临时模型/网关错误与确定性错误。
func plannerErrorRetryable(err error) bool {
	if err == nil {
		return false
	}
	if isQuotaExhaustedError(err) {
		return false
	}
	return isRetryableStreamError(err) || agent.IsProviderUnavailableMessage(err.Error())
}

const (
	modelErrorRetries      = 2               // model_error 收场后额外重试的次数
	modelErrorRetryBackoff = 3 * time.Second // 每次重试前的退避
	workControlWaitTimeout = 30 * time.Second
)

var errWorkControlConflict = errors.New("work control conflict")

// retryableWorkerModelError excludes errors already handled by the task router.
// In particular, a quota error after partial streaming advances the task cursor
// for the next LLM call but must not replay this whole intent on the backup.
func retryableWorkerModelError(reason harness.TerminalReason, err error) bool {
	return reason == harness.ReasonModelError && !isTaskLLMRuntimeError(err)
}

// Engine drives the event-driven exploration loop with real LLM agents
// (docs §4.3/§4.4): on asset/exploration-graph change (debounced) it wakes the
// planner, which reads the route, queries assets, judges goals and emits intents;
// N concurrent work agents claim intents and execute them. There is no
// simulation mode — an LLM provider is required. The planner/worker can be
// (re)installed at runtime (LLM configured from the UI); the loops always run
// but idle until an LLM is set.
type Engine struct {
	m        *Manager
	debounce time.Duration
	// Ported from IcebergN2026/artex-ld@f89a374 server/engine.go（B3）：
	// providerFn 是执行器 agent 的 LLM 装配回调（server 层 providerForProfile 注入）。
	providerFn func(profileID int64) (llm.Provider, agent.Config, bool)
	// roleProviderFn 是带角色模型覆盖的 provider 解析回调（G4.5）。
	roleProviderFn func(profileID int64, role string) (llm.Provider, bool)

	bc *Broadcaster // live activity pub/sub (SSE)

	started    sync.Map // taskID -> bool, so Run is idempotent per task
	lastAct    sync.Map // taskID -> int64 unix, last planner/worker activity (heartbeat)
	p0Reported sync.Map // taskID -> *sync.Map(intentID -> bool), P0 未领取只上报一次 (intent_watchdog.go)
	llmCalls   sync.Map // taskID -> *int64, actual planner/worker/main-agent LLM calls
	paused     sync.Map // taskID -> bool, user-paused (planner + workers idle but loops alive)
	deleting   sync.Map // taskID -> bool, delete barrier (no new task-owned writes)
	dropCnt    sync.Map // taskID -> *int64, running count of dropped (unpersistable) activity records
	// BaaRai B5 budget runtime state.
	budgets          sync.Map // taskID -> *agent.BudgetLedger
	priceCacheMu     sync.Mutex
	priceCacheGen    uint64
	priceCacheAt     time.Time
	priceCacheByName map[string]*db.LLMProfile
	priceListFn      func() ([]*db.LLMProfile, error)
	pendingCostMu    sync.Mutex
	pendingCost      map[string][]pendingCostUsage
	pendingCostCount atomic.Int64
	unpricedWarned   sync.Map

	// deleteMu makes installing the delete barrier atomic with registering a new
	// task operation. Once BeginDelete returns, every admitted writer is reflected
	// in inflight and every later writer is rejected.
	deleteMu sync.RWMutex

	// Every long-lived task goroutine (planner, workers and deadline coordinator)
	// runs under one task-scoped context. Successful deletion cancels that context,
	// waits for all goroutines, then releases every task-level Engine reference.
	runtimeMu sync.Mutex
	runtimes  map[string]*taskRuntime
	// workerSets: taskID -> *taskWorkerSet, live worker loops (P8 hot reconcile).
	workerSets sync.Map

	// per-task execution context: each planner.Plan / worker.Execute runs under it,
	// so pausing can CANCEL an in-flight run (not just skip the next one). Recreated
	// on resume since cancelling is one-shot. Every cancellation carries a named
	// cause so the activity trace can identify the initiating control path.
	execMu     sync.Mutex
	execCancel map[string]context.CancelCauseFunc
	execCtx    map[string]context.Context

	// Per-work control lets the planner kill a worker and lets the UI pause/cancel
	// one intent without pausing the whole task. The done channel closes only after
	// runWorkerStep has stopped writing and committed its final state.
	workMu sync.Mutex
	work   map[int64]*workExecution

	// steerBox queues planner course-corrections for a running work (keyed by intent
	// id). The worker's PreToolUse hook drains it before its next tool call and hands
	// the message to the model (blocking that call) so it re-plans — no kill needed.
	steerMu  sync.Mutex
	steerBox map[int64][]string

	plannerRound sync.Map // taskID -> int, planner round counter (for UI round separators)

	// 任务级超时(见 docs/任务级超时与收尾设计.md):
	settling sync.Map // taskID -> bool, 任务已进入收尾时序(停止派/领新意图)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：收官终验期
	// 的宿主结算控制器（可向在跑的 planner/worker 发"请收尾"信号）与完成运行台账。
	execSettlement   map[string]*harness.SettlementController
	execControllers  map[string][]*harness.SettlementController // 含已取消但回调仍在退出的批次
	completionMu     sync.Mutex
	completing       sync.Map // taskID -> *completionRun；同时充当执行准入门
	completionReplan sync.Map // taskID -> 被驳回的终验理由，交给下一轮常规规划
	deadline         sync.Map // taskID -> int64 unix, 绝对截止时刻(首次运行时盖章;0/缺省=不限)
	stamped          sync.Map // taskID -> bool, first_run_at 是否已盖章(本进程内只盖一次)
	inflight         sync.Map // taskID -> *int64, 在跑的 planner.Plan + worker.Execute 计数(用于 drain)
	coordStarted     sync.Map // taskID -> bool, deadline 协调器是否已启动(Run/reload 去重)

	// resolve returns a task's dedicated planner/worker (wired by the server as the
	// authoritative task-router). nil,nil means this task is deliberately unavailable
	// (for example an exhausted failover chain) — there is no global-pair fallback.
	resolve              func(t *Task) (*agent.Planner, *agent.Worker)
	resolveAuthoritative bool
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B6）：按稳定槽位
	// （work#N）解析专用 worker runtime；未设置时退回任务级单 worker（原行为）。
	resolveWorker func(t *Task, name string) *agent.Worker
	// readiness reports whether a global LLM provider is configured — the signal behind
	// Ready()/the llm_configured indicator. Wired once at startup; nil → not ready.
	readiness func() bool
	// G4.4 periodic reviewer state (per-task tick state inside the shared tracker).
	reviewerMu sync.Mutex
	reviewer   *agent.PeriodicReviewer
}

type taskRuntime struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

type workExecution struct {
	cancel context.CancelCauseFunc
	done   chan error
	action string // user action: pause | cancel
}

// nextPlannerRound returns the next planner round number for a task (1-based).
func (e *Engine) nextPlannerRound(taskID string) int {
	v, _ := e.plannerRound.LoadOrStore(taskID, 0)
	n := v.(int) + 1
	e.plannerRound.Store(taskID, n)
	return n
}

// Pause stops a task: marks it paused AND cancels any in-flight planner/worker run
// for it (a long worker.Execute would otherwise keep going until it finishes).
func (e *Engine) Pause(taskID string, cause error) {
	e.paused.Store(taskID, true)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：暂停时同时撤销
	// 正在进行的收官终验（completing 为空时是 no-op）。
	e.cancelCompletionRun(taskID)
	e.cancelExec(taskID, cause)
}

// cancelCompletionRun 撤销某任务正在进行的收官终验运行（无则 no-op）。
// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）。
func (e *Engine) cancelCompletionRun(taskID string) {
	e.completionMu.Lock()
	defer e.completionMu.Unlock()
	if value, ok := e.completing.Load(taskID); ok {
		if run, ok := value.(*completionRun); ok {
			run.cancel()
		}
	}
}

// BeginDelete installs an execution barrier before task data/files are removed.
// The temporary pause is not a user pause. The server serializes this transition
// with lifecycle admission and tells AbortDelete whether the persisted task is
// paused/queued if cleanup fails.
func (e *Engine) BeginDelete(taskID string) bool {
	e.deleteMu.Lock()
	if _, loaded := e.deleting.LoadOrStore(taskID, true); loaded {
		e.deleteMu.Unlock()
		return false
	}
	e.paused.Store(taskID, true)
	e.deleteMu.Unlock()
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：删除同样撤销在跑
	// 的收官终验（锁序 deleteMu → completionMu，与 completeTask 内一致）。
	e.cancelCompletionRun(taskID)
	e.cancelExec(taskID, agent.AbortTaskDeleted)
	return true
}

func (e *Engine) AbortDelete(taskID string, keepPaused bool) {
	e.deleteMu.Lock()
	if !e.IsDeleting(taskID) {
		e.deleteMu.Unlock()
		return
	}
	e.deleting.Delete(taskID)
	if !keepPaused {
		e.paused.Delete(taskID)
	}
	e.deleteMu.Unlock()
	if !keepPaused && e.m != nil {
		if t, ok := e.m.Task(taskID); ok {
			t.Notify()
		}
	}
}

func (e *Engine) IsDeleting(taskID string) bool {
	_, ok := e.deleting.Load(taskID)
	return ok
}

// registerTaskRoutines reserves count goroutines in the task runtime. Callers
// hold deleteMu for reading so StopTask cannot race WaitGroup.Add with Wait.
func (e *Engine) registerTaskRoutines(parent context.Context, taskID string, count int) *taskRuntime {
	e.runtimeMu.Lock()
	defer e.runtimeMu.Unlock()
	rt := e.runtimes[taskID]
	if rt == nil {
		ctx, cancel := context.WithCancel(parent)
		rt = &taskRuntime{ctx: ctx, cancel: cancel}
		e.runtimes[taskID] = rt
	}
	rt.wg.Add(count)
	return rt
}

func runTaskRoutine(rt *taskRuntime, fn func(context.Context)) {
	go func() {
		defer rt.wg.Done()
		fn(rt.ctx)
	}()
}

// StopTask permanently stops every long-lived goroutine and removes all Engine
// state for a successfully deleted task. The delete barrier remains installed
// until cleanup finishes, so no new task operation can race the teardown.
func (e *Engine) StopTask(taskID string) {
	e.deleteMu.Lock()
	e.deleting.Store(taskID, true)
	e.deleteMu.Unlock()

	e.cancelExec(taskID, agent.AbortTaskDeleted)
	e.runtimeMu.Lock()
	rt := e.runtimes[taskID]
	if rt != nil {
		rt.cancel()
	}
	e.runtimeMu.Unlock()
	if rt != nil {
		rt.wg.Wait()
	}

	e.execMu.Lock()
	if cancel := e.execCancel[taskID]; cancel != nil {
		cancel(agent.AbortTaskDeleted)
	}
	delete(e.execCancel, taskID)
	delete(e.execCtx, taskID)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：任务终态时清掉
	// 结算控制器与完成台账，避免跨任务生命周期串味。
	delete(e.execSettlement, taskID)
	delete(e.execControllers, taskID)
	e.execMu.Unlock()
	e.completionReplan.Delete(taskID)

	e.runtimeMu.Lock()
	if e.runtimes[taskID] == rt {
		delete(e.runtimes, taskID)
	}
	e.runtimeMu.Unlock()

	e.started.Delete(taskID)
	e.lastAct.Delete(taskID)
	e.llmCalls.Delete(taskID)
	e.paused.Delete(taskID)
	e.dropCnt.Delete(taskID)
	e.plannerRound.Delete(taskID)
	e.settling.Delete(taskID)
	e.deadline.Delete(taskID)
	e.stamped.Delete(taskID)
	e.inflight.Delete(taskID)
	e.coordStarted.Delete(taskID)
	e.deleteMu.Lock()
	e.deleting.Delete(taskID)
	e.deleteMu.Unlock()
}

// cancelExec cancels a task's current per-task exec context (any in-flight
// planner.Plan / worker.Execute), if present. Shared by Pause and the settle
// sequence's hard-drain backstop.
func (e *Engine) cancelExec(taskID string, cause error) {
	e.execMu.Lock()
	if cancel := e.execCancel[taskID]; cancel != nil {
		cancel(cause)
	}
	e.execMu.Unlock()
}

// Resume un-pauses a task and nudges a fresh planning round. The next exec under
// it gets a fresh (uncancelled) context.
func (e *Engine) Resume(t *Task) {
	// BeginDelete owns the pause barrier once deletion starts. A concurrent
	// resume must never clear it and let a planner/worker re-enter while cleanup
	// is waiting for task operations to drain.
	if t == nil {
		return
	}
	e.deleteMu.RLock()
	defer e.deleteMu.RUnlock()
	if e.IsDeleting(t.ID) {
		return
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：收官失败被隔离
	// （旧执行未退出）时禁止复活——已有结果可能仍在保存。completing 恒空时 no-op。
	if e.completionStalled(t.ID) {
		return
	}
	e.paused.Delete(t.ID)
	t.Notify()
}

// execContextFor returns a live per-task context derived from parent, recreating
// it if a prior pause cancelled it.
func (e *Engine) execContextFor(parent context.Context, taskID string) context.Context {
	e.execMu.Lock()
	defer e.execMu.Unlock()
	if e.IsPaused(taskID) {
		// never hand out a live context while paused (guards the claim→Execute race)
		c, cancel := context.WithCancelCause(parent)
		cancel(agent.AbortPausedRaceGuard)
		return c
	}
	if c := e.execCtx[taskID]; c != nil && c.Err() == nil {
		return c
	}
	bounded, done := parent, func() {}
	if e.m != nil {
		if task, ok := e.m.Task(taskID); ok {
			bounded, done = task.windowSnapshot().context(parent)
		}
	}
	c, cancel := context.WithCancelCause(bounded)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：每个执行批次登记
	// 宿主结算控制器；任务已进入收官终验时立刻请求收尾。开关关闭时不登记，行为与移植前一致。
	if completionReviewEnabled() {
		control := harness.NewSettlementController()
		if e.isCompleting(taskID) {
			control.Request()
		}
		if e.execSettlement == nil {
			e.execSettlement = map[string]*harness.SettlementController{}
		}
		if e.execControllers == nil {
			e.execControllers = map[string][]*harness.SettlementController{}
		}
		e.execControllers[taskID] = append(e.execControllers[taskID], control)
		e.execSettlement[taskID] = control
		c = harness.WithSettlementController(c, control)
	}
	e.execCtx[taskID] = c
	e.execCancel[taskID] = func(cause error) {
		cancel(cause)
		done()
	}
	return c
}

// IsPaused reports whether a task is user-paused.
func (e *Engine) IsPaused(taskID string) bool {
	v, ok := e.paused.Load(taskID)
	if ok && v.(bool) {
		return true
	}
	if e.m != nil {
		if task, exists := e.m.Task(taskID); exists {
			return !task.windowSnapshot().allowed(time.Now())
		}
	}
	return false
}

// Started reports whether the engine loops are running for a task.
func (e *Engine) Started(taskID string) bool {
	_, ok := e.started.Load(taskID)
	return ok
}

// LastActivity returns the unix time of the last planner/worker activity for a
// task (0 if none yet).
func (e *Engine) LastActivity(taskID string) int64 {
	if v, ok := e.lastAct.Load(taskID); ok {
		return v.(int64)
	}
	return 0
}

// BeginLLMCall/EndLLMCall track actual provider calls separately from the
// scheduler's task-operation counter. A task can have live loops while all of
// them are waiting for a trigger; that state must remain idle in the UI.
func (e *Engine) BeginLLMCall(taskID string) {
	v, _ := e.llmCalls.LoadOrStore(taskID, new(int64))
	atomic.AddInt64(v.(*int64), 1)
}

func (e *Engine) EndLLMCall(taskID string) {
	if v, ok := e.llmCalls.Load(taskID); ok {
		p := v.(*int64)
		if atomic.AddInt64(p, -1) <= 0 {
			atomic.StoreInt64(p, 0)
		}
	}
}

func (e *Engine) ActiveLLMCalls(taskID string) int64 {
	if v, ok := e.llmCalls.Load(taskID); ok {
		return atomic.LoadInt64(v.(*int64))
	}
	return 0
}

func (e *Engine) touch(taskID string) { e.lastAct.Store(taskID, time.Now().Unix()) }

func NewEngine(m *Manager) *Engine {
	return &Engine{m: m, debounce: 800 * time.Millisecond, bc: NewBroadcaster(),
		execCancel: map[string]context.CancelCauseFunc{}, execCtx: map[string]context.Context{},
		work: map[int64]*workExecution{}, steerBox: map[int64][]string{},
		runtimes: map[string]*taskRuntime{}}
}

// registerWork records the cancel for the work currently running intentID.
func (e *Engine) registerWork(intentID int64, cancel context.CancelCauseFunc) {
	e.workMu.Lock()
	e.work[intentID] = &workExecution{cancel: cancel, done: make(chan error, 1)}
	e.workMu.Unlock()
}

// detachWork removes the live control handle once Execute has returned. complete
// must be called after the final intent state write so a waiting cancel handler can
// safely delete the worker's blackboard output without racing a late write.
func (e *Engine) detachWork(intentID int64) (action string, complete func(error)) {
	e.workMu.Lock()
	run := e.work[intentID]
	if run != nil {
		delete(e.work, intentID)
		action = run.action
		run.cancel(agent.AbortWorkFinished) // release resources (no-op if already cancelled)
	}
	e.workMu.Unlock()
	e.steerMu.Lock()
	delete(e.steerBox, intentID) // drop any undelivered steering for a finished work
	e.steerMu.Unlock()
	if run == nil {
		return action, func(error) {}
	}
	return action, func(err error) { run.done <- err }
}

// ControlWork requests a user-visible pause or cancellation and waits until the
// worker has fully stopped writing. Cancellation cleanup is performed by the API
// handler after this returns; pause state is committed by runWorkerStep itself.
func (e *Engine) ControlWork(ctx context.Context, intentID int64, action string) error {
	if action != "pause" && action != "cancel" {
		return fmt.Errorf("unsupported work action %q", action)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.workMu.Lock()
	run := e.work[intentID]
	if run == nil {
		e.workMu.Unlock()
		return fmt.Errorf("%w: 意图 %d 当前没有运行中的 work（可能已结束或未被领取）", errWorkControlConflict, intentID)
	}
	if run.action != "" {
		e.workMu.Unlock()
		return fmt.Errorf("%w: 意图 %d 正在执行 %s 操作", errWorkControlConflict, intentID, run.action)
	}
	run.action = action
	done := run.done
	cause := error(agent.AbortWorkPausedByUser)
	if action == "cancel" {
		cause = agent.AbortWorkCancelledByUser
	}
	run.cancel(cause)
	e.workMu.Unlock()

	timer := time.NewTimer(workControlWaitTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		e.releaseWorkControl(intentID, run, action)
		return fmt.Errorf("等待意图 %d %s 收尾: %w", intentID, action, ctx.Err())
	case <-timer.C:
		e.releaseWorkControl(intentID, run, action)
		return fmt.Errorf("等待意图 %d %s 收尾: %w", intentID, action, context.DeadlineExceeded)
	}
}

// releaseWorkControl drops only this caller's reservation after its wait is
// cancelled. The work context stays cancelled; runWorkerStep recognizes the
// named cancellation cause and settles the intent into the recoverable paused
// state even if the HTTP caller has gone away.
func (e *Engine) releaseWorkControl(intentID int64, run *workExecution, action string) {
	e.workMu.Lock()
	if current := e.work[intentID]; current == run && current.action == action {
		current.action = ""
	}
	e.workMu.Unlock()
}

func transitionIntentState(store *db.ExplorationStore, intentID int64, expected, state string) error {
	changed, err := store.CompareAndSetIntentState(intentID, expected, state)
	if err != nil {
		return err
	}
	if !changed {
		return fmt.Errorf("%w: 意图 %d 不再是 %s 状态", db.ErrIntentStateConflict, intentID, expected)
	}
	return nil
}

// SteerWork queues a mid-run course-correction for the work running intentID (the
// planner's steer_work tool). The worker delivers it before its next tool call and
// re-plans — no kill. Errors if no work is currently running that intent.
func (e *Engine) SteerWork(intentID int64, msg string) error {
	if strings.TrimSpace(msg) == "" {
		return fmt.Errorf("纠偏消息不能为空")
	}
	e.workMu.Lock()
	running := e.work[intentID] != nil
	e.workMu.Unlock()
	if !running {
		return fmt.Errorf("意图 %d 当前没有运行中的 work（可能已结束或未被领取）", intentID)
	}
	e.steerMu.Lock()
	e.steerBox[intentID] = append(e.steerBox[intentID], msg)
	e.steerMu.Unlock()
	return nil
}

// drainSteer pops the oldest queued steering message for intentID (FIFO), if any.
func (e *Engine) drainSteer(intentID int64) (string, bool) {
	e.steerMu.Lock()
	defer e.steerMu.Unlock()
	q := e.steerBox[intentID]
	if len(q) == 0 {
		return "", false
	}
	msg := q[0]
	if len(q) == 1 {
		delete(e.steerBox, intentID)
	} else {
		e.steerBox[intentID] = q[1:]
	}
	return msg, true
}

// steerHooks wraps the guard's hook runner so the planner can steer a running work:
// before each tool call it drains a queued course-correction (if any) and blocks the
// call, handing the message back to the model — which re-plans its next step instead
// of running the tool. No queued message → the guard behaves exactly as before.
// 它同时负责「空转回合」的续跑，见 Stop。
type steerHooks struct {
	inner harness.HookRunner
	drain func() (string, bool)
	// nudges 是本条意图已注入的空转续跑次数，上限 limit。指针:harness 持有的是
	// steerHooks 的值拷贝，计数必须共享同一份。
	nudges *atomic.Int64
	// limit 是空转续跑的次数上限，由 Engine.emptyTurnNudgeLimit() 从「空响应重试
	// 次数」解析而来。<=0 = 不介入(用户显式关掉了这层)。
	limit int
	// label 形如 "worker-1 · #42"，只用于日志。
	label string
	// det 是同响应停滞检测器（chains L1）：PostToolUse 喂入每步 tool_result，
	// 判定「信息梯度为零」后经 PreToolUse drain 注入转向指令。指针、建在重跑循环
	// 外，一条意图的冷却/上限跨重跑共享。nil = 关闭。
	det *agent.StuckDetector
	// onStuck 在检测器触发时回调（写 system activity + hint 挂探索图）。
	onStuck func(ev *agent.StuckEvent)
	// repeats detects the exact same tool call repeated back-to-back. nil keeps
	// the historical behavior.
	repeats *repeatTracker
	// idle stops a work that repeatedly executes tools without writing anything.
	idle   *idleStopTracker
	cancel func(error)
}

// 空转回合(只有思考、既无正文也无工具调用)续跑次数的默认值，与 SDK 空响应重试的
// 内置默认(norma/llm/openai.go 的 emptyResponseRetries)保持一致——两层共用同一个
// 旋钮，不配置时的行为也该对齐。解析见 Engine.emptyTurnNudgeLimit。
//
// 注意这个数是「一条意图的总量」，不是「连续几次」:harness 自身的 stopHookActive
// 已经限死了连续空转只推一次——推完那一轮若还是空转，Stop 钩子不会再被调到，run 直接
// 收场;只有真正发生过一次工具回合，配额才刷新(norma/harness/query.go:534)。所以这个
// 闸挡的是「工具 → 空转 → 推 → 工具 → 空转」这种病态循环，别让它把意图预算耗光。
const defaultEmptyTurnNudges = 2

// emptyTurnNudge 是空转回合注入的续跑指令。
//
// 这种回合在 harness 眼里是一次自然结束(stop_reason=end_turn 且无 tool_use)，五层
// LLM 重试一层都不适用——它不是错误，是模型「想完了但没动手」。SDK 的空响应重试也
// 够不着:它以「有没有 yield 过事件」判空，而思考增量本身就是事件(norma/llm/openai.go
// 的 SEThinkingDelta)，所以 thinking-only 不算空。何况那层是原样重发整个 prompt，
// 对这种由上下文形状决定的空转，重发只会让模型再想一遍。这里换成追加一条指令，让它
// 带着已经产出的思考继续，输入变了才有理由给出不同的行为。
const emptyTurnNudge = "【空转提醒】你上一轮只输出了思考过程，既没有给出正文回复，也没有调用任何工具，" +
	"这一轮等于没有产出。请直接执行你刚才想好的下一步：要么调用工具，要么给出结论文字。不要重复思考。"

// isThinkingOnlyTurn reports whether the latest assistant turn produced neither
// text nor a tool call — i.e. the model spent the whole round thinking.
func isThinkingOnlyTurn(messages []llm.Message) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != llm.RoleAssistant {
			continue
		}
		return strings.TrimSpace(m.Text()) == "" && len(m.ToolUses()) == 0
	}
	return false
}

func (h steerHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	if msg, ok := h.drain(); ok {
		if steerMatchesCurrentAction(msg, name, input) {
			log.Printf("[work %s] 纠偏与当前动作一致，允许继续执行：%s", h.label, name)
		} else {
			return true, "【规划者实时纠偏】" + msg +
				"\n（这是规划者对本意图的即时指令；本次工具调用未执行，请据此调整下一步。若与你当前打算冲突，以此为准。）", nil
		}
	}
	if h.inner != nil {
		block, msg, updated := h.inner.PreToolUse(ctx, name, input)
		if block {
			return block, msg, updated
		}
		if updated != nil {
			input = updated
		}
	}
	if h.repeats != nil {
		if streak, block := h.repeats.observe(name, input); block {
			log.Printf("[work %s] 重复调用拦截：%s 连续第 %d 次完全相同入参", h.label, name, streak)
			return true, repeatBlockText(streak), nil
		}
	}
	return false, "", nil
}

// steerMatchesCurrentAction avoids throwing away the exact tool call the planner
// just asked for. This happened in practice: a steer requested a screenshot while
// the worker was already launching Playwright, and the steer hook blocked that
// launch.
func steerMatchesCurrentAction(msg, tool string, input []byte) bool {
	lowerMsg := strings.ToLower(msg)
	wantsScreenshot := strings.Contains(lowerMsg, "截图") || strings.Contains(lowerMsg, "screenshot")
	if !wantsScreenshot {
		return false
	}
	switch tool {
	case "capture_finding_screenshot", "save_finding_screenshot":
		return true
	case "Bash":
		var args struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(input, &args)
		cmd := strings.ToLower(args.Command)
		return strings.Contains(cmd, "playwright") ||
			strings.Contains(cmd, "chrome") ||
			strings.Contains(cmd, "screenshot")
	default:
		return false
	}
}

func (h steerHooks) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	// chains L1:每步 tool_result 先喂停滞检测器（纯函数，~0 成本）；触发时注入消息
	// 已由检测器排入 pending（下一次 PreToolUse drain），这里只负责留痕回调。
	if h.det != nil {
		if ev := h.det.Observe(name, string(result), isErr); ev != nil {
			log.Printf("[work %s] 停滞检测触发（%s，连续 %d 次，签名 %s，第 %d 次）", h.label, ev.Kind, ev.Count, ev.Signature, ev.N)
			if h.onStuck != nil {
				h.onStuck(ev)
			}
		}
	}
	if h.inner != nil {
		h.inner.PostToolUse(ctx, name, input, result, isErr)
	}
}

// Stop 在 guard 原有语义之上补一层「空转回合」续跑:模型只输出了思考、既没给正文
// 也没调工具时，harness 会把它当成自然结束并以空 summary 收场(query.go 的
// ReasonCompleted + asst.Text())，一条本来还没做完的意图就这样断在半路。此时注入
// 一条续跑指令，让模型带着已有思考接着走。
func (h steerHooks) Stop(ctx context.Context, messages []llm.Message) (bool, []string, string) {
	var (
		prevent  bool
		blocking []string
		msg      string
	)
	if h.inner != nil {
		prevent, blocking, msg = h.inner.Stop(ctx, messages)
	}
	// inner 已经决定硬停、或已经要注入自己的续跑消息 → 尊重它，不再叠加。
	// limit<=0 = 用户把「空响应重试次数」配成了 -1，即显式关掉这层。
	if prevent || len(blocking) > 0 {
		return prevent, blocking, msg
	}
	if idlePrevent, idleBlocking, idleReason, idleCancel := h.idle.checkStop(); idlePrevent || len(idleBlocking) > 0 {
		if idleCancel && h.cancel != nil {
			h.cancel(agent.AbortIdleStop)
		}
		if idlePrevent {
			log.Printf("[work %s] 无增量自动收场：%s", h.label, idleReason)
		}
		return idlePrevent, idleBlocking, idleReason
	}
	if h.nudges == nil || h.limit <= 0 || !isThinkingOnlyTurn(messages) {
		return prevent, blocking, msg
	}
	n := h.nudges.Add(1)
	if n > int64(h.limit) {
		log.Printf("[work %s] 空转回合(仅思考、无正文无工具)已达续跑上限 %d，放行收场", h.label, h.limit)
		return prevent, blocking, msg
	}
	log.Printf("[work %s] 空转回合(仅思考、无正文无工具)，注入续跑指令 (%d/%d)", h.label, n, h.limit)
	return false, []string{emptyTurnNudge}, ""
}

// KillWork cancels the in-flight work running intentID (planner's kill_work tool).
// The work's agent-core session honors ctx cancellation and aborts promptly.
func (e *Engine) KillWork(intentID int64) error {
	e.workMu.Lock()
	run := e.work[intentID]
	e.workMu.Unlock()
	if run == nil {
		return fmt.Errorf("意图 %d 当前没有运行中的 work（可能已结束或未被领取）", intentID)
	}
	run.cancel(agent.AbortKilledByPlanner)
	return nil
}

// KillWorkAs cancels in-flight work with a caller-supplied abort cause (mainagent
// kill_work vs planner kill_work), so the terminal reason distinguishes who acted.
func (e *Engine) KillWorkAs(intentID int64, cause *agent.AbortCause) error {
	e.workMu.Lock()
	run := e.work[intentID]
	e.workMu.Unlock()
	if run == nil {
		return fmt.Errorf("意图 %d 当前没有运行中的 work（可能已结束或未被领取）", intentID)
	}
	run.cancel(cause)
	return nil
}

// Broadcaster exposes the engine's live activity pub/sub (used by the SSE handler).
func (e *Engine) Broadcaster() *Broadcaster { return e.bc }

// emitActivity persists one captured step AND fans it out to live subscribers,
// from a single point so storage and the SSE stream never diverge.
func (e *Engine) emitActivity(t *Task, r db.Activity) db.Activity {
	id, err := e.appendActivity(t, r)
	if err != nil {
		// NO LONGER SILENT: dropping a record breaks command↔result pairing in the
		// trace — a tool_use whose tool_result was lost shows as "执行中" forever, and
		// a lost 'result'/'round' record leaves the session with no summary ("无总结").
		// Everything needed to分析根因 goes into ONE error-level line: reason class,
		// summary preview, running drop count for this task, and — on the FK case — a
		// live probe of WHY the parent exploration is unreachable.
		n := e.bumpDrop(t.ID)
		diag := ""
		// On the FK-parent failure (23503) probe the live DB so the log records WHY the
		// exploration is unreachable (row gone / wrong expID) instead of just that it is.
		if isFKViolation(err) {
			storeID := t.Store.ID()
			if exists, refs, maxID, dErr := e.m.pg.ExplorationDiag(storeID); dErr != nil {
				diag = fmt.Sprintf(" | FK诊断查询失败(store.expID=%d task.ExpID=%d): %v", storeID, t.ExpID, dErr)
			} else {
				diag = fmt.Sprintf(" | FK诊断: store.expID=%d task.ExpID=%d exploration存在=%v 引用它的task数=%d MAX(exploration.id)=%d",
					storeID, t.ExpID, exists, refs, maxID)
			}
		}
		log.Printf("[activity] task %s 丢弃活动记录(该任务累计第 %d 条) worker=%s kind=%s tool=%s tuid=%s reason=%s summary=%q: %v%s",
			t.ID, n, r.Worker, r.Kind, r.Tool, r.ToolUseID, dropReason(err), preview(r.Summary, 80), err, diag)
		e.touch(t.ID)
		return r
	}
	r.ID = id
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	e.bc.Publish(t.ID, r)
	e.touch(t.ID)
	return r
}

// appendActivity persists one activity row, retrying briefly on write failure.
// Concurrent planner + worker inserts into the same exploration's activity log
// occasionally fail; a couple of quick retries recover most. Crucially, every
// failure is now LOGGED (it used to be swallowed by an `if err == nil`), so the
// underlying DB error is finally visible for diagnosis.
func (e *Engine) appendActivity(t *Task, r db.Activity) (int64, error) {
	var id int64
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		if id, err = t.Store.AppendActivity(r); err == nil {
			if attempt > 1 {
				log.Printf("[activity] task %s 写入第 %d 次重试成功 (worker=%s kind=%s tool=%s)",
					t.ID, attempt, r.Worker, r.Kind, r.Tool)
			}
			return id, nil
		}
		log.Printf("[activity] task %s 写入失败 (第 %d/3 次, worker=%s kind=%s tool=%s expID=%d): %v",
			t.ID, attempt, r.Worker, r.Kind, r.Tool, t.Store.ID(), err)
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
	return 0, err
}

// SetReadiness wires the global "an LLM provider is configured" predicate (read by
// Ready() / the llm_configured indicator). Called once at startup.
func (e *Engine) SetReadiness(fn func() bool) { e.readiness = fn }

// SetAgentResolver installs a per-task planner/worker resolver (wired by the server).
// Called once at startup before any task loop runs, so no lock is needed on reads.
func (e *Engine) SetAgentResolver(fn func(t *Task) (*agent.Planner, *agent.Worker)) {
	e.resolve = fn
	e.resolveAuthoritative = false
}

// SetAuthoritativeAgentResolver installs a resolver whose nil result must not
// fall through to the global provider. Task-level failover chains use this so a
// fully exhausted chain cannot silently bypass its configured boundary.
func (e *Engine) SetAuthoritativeAgentResolver(fn func(t *Task) (*agent.Planner, *agent.Worker)) {
	e.resolve = fn
	e.resolveAuthoritative = true
}

// SetWorkerResolver selects a dedicated runtime for each stable work#N slot.
// Called once at startup before task loops start.
// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B6）。
func (e *Engine) SetWorkerResolver(fn func(t *Task, name string) *agent.Worker) {
	e.resolveWorker = fn
}

// workerSnapshotFor 优先用槽位解析器（多模型池）；未设置时退回任务级单 worker。
func (e *Engine) workerSnapshotFor(t *Task, name string) *agent.Worker {
	if e.resolveWorker != nil {
		return e.resolveWorker(t, name)
	}
	_, worker := e.snapshotFor(t)
	return worker
}

// snapshotFor returns the planner/worker a task should run on, from the task-router
// resolver. nil,nil means the task is deliberately unavailable (e.g. an exhausted
// failover chain); there is no global-pair fallback.
func (e *Engine) snapshotFor(t *Task) (*agent.Planner, *agent.Worker) {
	if e.resolve != nil {
		p, w := e.resolve(t)
		if (p != nil && w != nil) || e.resolveAuthoritative {
			return p, w
		}
	}
	return nil, nil
}

// Ready reports whether a global LLM provider is configured (via the readiness
// predicate wired at startup).
func (e *Engine) Ready() bool {
	return e.readiness != nil && e.readiness()
}

// ReadyFor reports whether a specific task can resolve a planner/worker pair.
// An explicit task profile chain can be runnable even when no global default
// provider is configured, so task status must not rely on Ready alone.
func (e *Engine) ReadyFor(t *Task) bool {
	p, w := e.snapshotFor(t)
	return p != nil && w != nil
}

// Run starts the planner loop + N worker loops for a task. The loops always run
// but no-op until an LLM is configured (so a task created while idle picks up
// automatically once LLM is set from the UI).
func (e *Engine) Run(ctx context.Context, t *Task) {
	e.deleteMu.RLock()
	if e.IsDeleting(t.ID) {
		e.deleteMu.RUnlock()
		return
	}
	if _, loaded := e.started.LoadOrStore(t.ID, true); loaded {
		e.deleteMu.RUnlock()
		t.Notify() // already running — just nudge a planning round
		return
	}
	rt := e.registerTaskRoutines(ctx, t.ID, 1)
	e.deleteMu.RUnlock()
	e.touch(t.ID)
	// P8：worker 数量取任务级 worker_count（0=跟随全局），每个槽位独立循环，
	// 之后可在不重启任务的情况下增/缩容。
	if t.PreAgent != "" {
		// Ported from IcebergN2026/artex-ld@f89a374 server/engine.go（B3）：
		// pre_agent 任务先由指定执行器独立完成 custom 阶段，此期间不启动默认 Worker 池；
		// custom 阶段结束后才在同一个 taskRuntime 中恢复普通 Worker 池处理后续 intent。
		rtExec := e.registerTaskRoutines(ctx, t.ID, 1)
		runTaskRoutine(rtExec, func(loopCtx context.Context) {
			claimed := false
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[executor] custom 阶段异常退出，恢复普通 Worker 调度: %v\n%s", r, debug.Stack())
					}
				}()
				claimed = e.customExecutorLoop(loopCtx, t)
			}()
			if !claimed {
				return
			}
			if loopCtx.Err() != nil || e.IsDeleting(t.ID) || e.isSettling(t.ID) || isTerminalStatus(e.m.TaskStatus(t.ID)) {
				return
			}
			e.startWorkers(loopCtx, t, rt)
		})
	} else {
		e.startWorkers(ctx, t, rt)
	}
	runTaskRoutine(rt, func(loopCtx context.Context) { e.plannerLoop(loopCtx, t) })
	e.startDeadlineCoordinator(ctx, t) // 任务级超时定时器(仅 timeout>0;去重)
	// 仅在「完全没有活动意图(open+running)」时才 kick 首轮规划。带种子意图的任务:种子已
	// 是 open,或已被上面刚起的 worker 抢先 claim 成 running——两种都算「有活干」,一律跳过
	// 首轮 planner,worker 直接领种子意图开跑,跑完由 NotifyDone/心跳唤醒 planner。
	// ⚠️ 不能用 Frontier(只数 open):worker 领取(open→running)与本检查存在竞态,会误 kick。
	// 重启自动恢复时也可能只剩 running 意图,同样应跳过。
	if has, _ := t.Store.HasActiveIntent(); !has {
		t.Notify() // kick the first planning round (acted on once LLM is ready)
	}
}

// plannerHeartbeatInterval 解析任务的 planner 心跳间隔。db.CreateTask 已归一
// (低于 600 一律抬到 600);这里再兜一次底,防内存态异常值。
func plannerHeartbeatInterval(t *Task) time.Duration {
	sec := t.PlanHeartbeatSeconds
	if sec < db.MinPlanHeartbeatSeconds { // 下限=默认=600(10min)
		sec = db.MinPlanHeartbeatSeconds
	}
	return time.Duration(sec) * time.Second
}

// resetPlannerTimer 安全重臂一个可能已触发的 Timer(标准 Stop→drain→Reset 模式)。
func resetPlannerTimer(timer *time.Timer, d time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(d)
}

func (e *Engine) plannerLoop(ctx context.Context, t *Task) {
	interval := plannerHeartbeatInterval(t)
	// 心跳定时器在 loop 入口臂 = 从任务 start 计时:即使是跳过首轮 planner 的 seed 任务
	// (Run 里 frontier 非空不 kick 首轮)、这里一直阻塞,心跳也会在「任务 start + interval」
	// 触发第一轮规划。之后每次唤醒(边沿/心跳)都重臂 = 距上次任意规划触发的时长。
	heartbeat := time.NewTimer(interval)
	defer heartbeat.Stop()
	p0tick := time.NewTicker(p0WatchInterval)
	defer p0tick.Stop()
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：收官失败后的
	// 持久化退避重试计时器。开关关闭时保持 nil channel（永不就绪）——关闭态不产生
	// 任何额外 DB 查询，与移植前逐字节等价。
	var retryTick <-chan time.Time
	if completionReviewEnabled() {
		retryTicker := time.NewTicker(completionRetryInterval)
		defer retryTicker.Stop()
		retryTick = retryTicker.C
	}
	// G4.4：ORG_REVIEWER_TICK 开启时每任务独立 reviewerTicker（默认 10 分钟）；
	// 关闭时保持 nil channel，不产生额外 DB 查询/LLM 调用。
	var reviewerTickC <-chan time.Time
	if agent.OrgReviewerTickEnabled() {
		reviewerTicker := time.NewTicker(agent.DefaultReviewerTickInterval)
		defer reviewerTicker.Stop()
		reviewerTickC = reviewerTicker.C
		e.periodicReviewer().PrimeTask(t.ID, agent.ExplorationMaxNodeID(t.Store))
	}
	var plannerRetryTimer *time.Timer
	var plannerRetryC <-chan time.Time
	plannerRetryAttempt := 0
	stopPlannerRetry := func() {
		if plannerRetryTimer != nil && !plannerRetryTimer.Stop() {
			select {
			case <-plannerRetryTimer.C:
			default:
			}
		}
		plannerRetryC = nil
	}
	resetPlannerRetry := func() {
		stopPlannerRetry()
		plannerRetryAttempt = 0
	}
	schedulePlannerRetry := func() {
		delay := plannerErrorRetryBackoff(plannerRetryAttempt)
		plannerRetryAttempt++
		if plannerRetryTimer == nil {
			plannerRetryTimer = time.NewTimer(delay)
		} else {
			resetPlannerTimer(plannerRetryTimer, delay)
		}
		plannerRetryC = plannerRetryTimer.C
		log.Printf("[planner] task %s 将在 %v 后重试规划（连续失败 %d 次）",
			t.ID, delay, plannerRetryAttempt)
	}
	defer func() {
		if plannerRetryTimer != nil {
			plannerRetryTimer.Stop()
		}
	}()

	// runRound 跑一轮规划(含 debounce 合并 + 各 guard)。src 仅用于日志区分触发来源。
	runRound := func(src string) {
		// debounce: coalesce a burst of changes into one planning round
		timer := time.NewTimer(e.debounce)
	drain:
		for {
			select {
			case <-t.notify:
			case <-timer.C:
				break drain
			}
		}
		planner, _ := e.snapshotFor(t)
		if planner == nil {
			return // idle until LLM configured
		}
		if e.IsPaused(t.ID) {
			return // user-paused: don't plan
		}
		if e.IsDeleting(t.ID) {
			return
		}
		// terminal task (goals all met → done, or failed): the run is over. A
		// resume/nudge — e.g. auto-resume of the active task on restart — must NOT
		// re-plan (it would burn an LLM round and re-confirm a settled result).
		if isTerminalStatus(t.lifecycleSnapshot().Status) {
			return
		}
		// 任务级超时收尾中:丢弃普通唤醒——worker 收尾写回、Resume 的 Notify 都不再
		// 触发常规规划轮;终局那一轮由协调器(settleTask)直接驱动,不走这里。
		// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：收官终验
		// （isCompleting）期间同样不跑常规规划轮,由 completeTask 驱动终局那一轮。
		if e.isSettling(t.ID) || e.isCompleting(t.ID) {
			return
		}
		// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）："没有在跑的
		// 工作"是收官候选、不是成功证明——交给数据库逐目标、逐未完成意图（不限量）
		// 校验；被驳回的终验理由会作为触发词进入下一轮常规规划。
		var replanDetail string
		if completionReviewEnabled() {
			rejectedReview, needsReplan := e.completionReplan.Load(t.ID)
			if active, err := t.Store.HasActiveIntent(); !needsReplan && err == nil && !active {
				if err := e.requestCompletion(ctx, t, "所有工作已退出，申请终验", nil, false); err == nil {
					t.drainTriggers()
					return
				} else {
					var limited *db.CompletionRetryError
					if errors.As(err, &limited) {
						return
					}
					// 完成前置校验被拒（例如存在无显式停决策的 stopped 意图）时，
					// 不能反复用 nil decisions 重试；把删拒理由交给本轮 Planner。
					if detail, queued := e.recordCompletionRejection(t, err); queued {
						e.completionReplan.CompareAndDelete(t.ID, detail)
						replanDetail = detail
					}
				}
			} else if goals, err := t.Store.ListByKind(db.KindGoal, 1); !needsReplan && err == nil && len(goals) == 0 {
				// 人工可以不经目标直投工作：先让它跑，再由 planner 评估已落库的结果。
				t.drainTriggers()
				return
			}
			if needsReplan {
				// 驳回理由进入下一轮规划（见下方 triggers 追加）。
				e.completionReplan.CompareAndDelete(t.ID, rejectedReview)
				replanDetail = fmt.Sprint(rejectedReview)
			}
		}
		// goalless（人工直投）分支：任务已无 open 目标时 planner 不跑——跑了会重判
		// met→cancelExec 杀掉用户经主 agent 直投的意图。是否结束改由 frontier 决定：
		// 还有 open/running 意图 → 保持 running、静默等待；意图已全部跑干 → 落 done。
		// 整段纯 Go、不触发任何 LLM 调用，也不打规划轮 marker。
		if open, err := t.Store.HasOpenGoal(); err == nil && !open && replanDetail == "" {
			// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：开启收官
			// 终验时，"意图全部跑干"只是收官候选——同样要过终验（否则无目标任务可以
			// 绕过终验直接落 done）。关闭开关时保留原直接落 done 的语义。
			if completionReviewEnabled() {
				if active, err := t.Store.HasActiveIntent(); err == nil && !active {
					if err := e.requestCompletion(ctx, t, "所有工作已退出，申请终验", nil, false); err != nil {
						var limited *db.CompletionRetryError
						if errors.As(err, &limited) {
							return
						}
						if detail, queued := e.recordCompletionRejection(t, err); queued {
							// 无 open 目标但存在未处置的残留意图：进入本轮 Planner，
							// 让模型通过 list_remaining_work / remaining_work 收敛。
							e.completionReplan.CompareAndDelete(t.ID, detail)
							replanDetail = detail
						} else {
							t.drainTriggers()
							e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
								Summary: "任务收尾未通过终验，仍需完成或说明剩余工作", Detail: err.Error()})
							return
						}
					} else {
						t.drainTriggers()
						return
					}
				} else {
					t.drainTriggers()
					return
				}
				// queued 的 rejection 不返回：继续走下方 Planner.Plan，携带
				// completion_rejected 触发词。
			} else {
				t.drainTriggers() // 丢弃累积的 done/finding 触发，避免 goalless 长会话里无界增长
				if active, err := t.Store.HasActiveIntent(); err == nil && !active {
					// frontier 抽干且无在跑意图 → 收尾。用 Guarded 版做 CAS，避免踩到并发的
					// pause/delete/超时收尾的状态转换。
					if won, err := e.m.SetTaskStatusGuarded(t.ID, "done"); err != nil {
						log.Printf("[goalless] task %s 收尾落 done 失败: %v", t.ID, err)
					} else if won {
						e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
							Summary: "目标已全部达成，直投意图已执行完毕，任务结束"})
					}
				}
				return // goalless 分支永不进入 planner.Plan
			}
		}
		// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：执行准入走
		// 单一分派器——开启收官终验时用严格准入（同时挡住收官 drain 期间的新执行）。
		// 注意两者都会 inflight+1，绝不能同时调用（会泄漏计数、drain 永不收敛）。
		if !e.beginTaskAdmission(t.ID) {
			return
		}
		defer e.decInflight(t.ID)
		if err := e.m.StartTaskRunSegment(t.ID); err != nil { // P10：累计实际运行时长
			log.Printf("[runtime] task %s start segment failed: %v", t.ID, err)
		}
		e.stampFirstRun(t) // 首次真正规划 → 盖 first_run_at + 算 deadline(仅带 timeout 的任务)
		e.touch(t.ID)
		emit := func(r db.Activity) { e.emitActivity(t, r) }
		ectx := e.clockCtx(e.execContextFor(ctx, t.ID), t, false) // cancellable by Pause; 带任务 deadline
		if ectx.Err() != nil || e.IsDeleting(t.ID) {
			return
		}
		log.Printf("[planner] task %s 规划中…(%s 触发)", t.ID, src)
		// round marker: each Plan() is one planner round; emit a boundary so the
		// UI can separate rounds in the transcript (kind='round').
		e.emitActivity(t, db.Activity{Worker: "planner", Kind: "round",
			Summary: fmt.Sprintf("第 %d 轮规划", e.nextPlannerRound(t.ID))})
		// what fired this round (worker done / finding; may be several — debounce
		// coalesces a burst; empty for time/heartbeat wakes).
		triggers := t.drainTriggers()
		// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：终验被驳回的
		// 理由作为触发词交给本轮 planner（它必须解释或继续必要的检查）。
		if replanDetail != "" {
			triggers = append(triggers, agent.TriggerEvent{Kind: "completion_rejected", Detail: replanDetail})
		}
		taskIDInt, _ := strconv.ParseInt(t.ID, 10, 64)
		e.BeginLLMCall(t.ID)
		// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：规划轮给出本轮
		// 未完成工作的分类（duplicate/irrelevant），停机前由引擎校验。
		ledger, stop := e.budgetStop(ctx, t)
		if stop {
			return
		}
		proposal := new(agent.CompletionProposal)
		plannerCtx := e.budgetRoundCtx(agent.WithCompletionProposal(ectx, proposal), t.ID, ledger, false)
		met, reason, err := planner.Plan(plannerCtx, taskIDInt, e.m.assets, t.Store, t.Goal, triggers, emit)
		e.EndLLMCall(t.ID)
		switch {
		case err != nil && ectx.Err() == nil:
			log.Printf("[planner] task %s 规划出错: %v", t.ID, err)
			if plannerErrorRetryable(err) {
				schedulePlannerRetry()
			} else {
				resetPlannerRetry()
			}
		case met:
			resetPlannerRetry()
			log.Printf("[planner] task %s 判定目标达成: %s", t.ID, reason)
			// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：目标达成
			// 不再直接落 done。先向在跑的执行批次发结算请求、等它们退出，再用只读终验
			// 独立核对证据，通过才提交完成，否则驳回并要求继续必要的检查。
			// 开关关闭（GHOUL_COMPLETION_REVIEW=off）时保持移植前的即时落库行为。
			if completionReviewEnabled() {
				if err := e.requestCompletion(ctx, t, reason, proposal.Decisions(), false); err != nil {
					log.Printf("[completion] task %s 未满足收官条件: %v", t.ID, err)
					e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
						Summary: "目标已达成，但必要工作仍需完成或明确停止理由", Detail: err.Error()})
					// G3.5/A2：结构化的完成拒绝必须进入下一轮 Planner，让模型
					// 用 list_remaining_work + remaining_work 补齐停决策；否则
					// 后续 heartbeat 会反复以 nil decisions 申请完成而永久卡住。
					if _, queued := e.recordCompletionRejection(t, err); queued {
						t.Notify()
					}
				}
				break
			}
			// 所有目标达成 → 持久化任务状态为 done（前端 DTO 会优先展示该终态）。
			if err := e.m.SetTaskStatus(t.ID, "done"); err != nil {
				log.Printf("[planner] task %s 标记完成落库失败: %v", t.ID, err)
			}
			// 任务已判完成 → 立刻取消在跑的 worker：它们手头的意图跑出来也没意义了。
			// 下一轮 worker 循环撞终态门就不再领新意图;被取消的这批走下方"任务已完成"分支
			// 归为 stopped(而非 blocked)。
			e.cancelExec(t.ID, agent.AbortGoalMet)
		default:
			resetPlannerRetry()
			log.Printf("[planner] task %s 规划完成", t.ID)
		}
		e.touch(t.ID)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.notify:
			runRound("edge") // worker 结束 / finding / kill / resume / seed 首轮
		case <-heartbeat.C:
			// 周期兜底:死锁兜底 + 唤醒去监督飞行中的 worker(steer/kill) + 周期复查。
			runRound("heartbeat")
		case <-p0tick.C:
			// P0 意图超时未领取上报(只写 hint,不触发 LLM),见 intent_watchdog.go。
			e.reportOverdueP0Intents(t)
		case <-retryTick:
			// 收官失败 → 到了持久化退避时间就重新申请终验（不做常规规划轮）。
			e.retryCompletion(ctx, t)
			continue
		case <-reviewerTickC:
			// G4.4：周期 Reviewer（仅活跃任务且有新节点时真正调用 LLM）。
			e.runPeriodicReviewer(ctx, t)
			continue
		case <-plannerRetryC:
			// planner 临时失败后的退避重试；到点后走一次普通规划轮。
			plannerRetryC = nil
			runRound("planner_retry")
		}
		// 每次唤醒(边沿或心跳)后重臂心跳:任意规划触发都重算这段静置计时。
		resetPlannerTimer(heartbeat, interval)
	}
}

func (e *Engine) workerLoop(ctx context.Context, t *Task, slot *workerLoopSlot) {
	name := slot.name
	defer e.finishWorkerSlot(t.ID, slot)
	if slot.done != nil {
		defer close(slot.done)
	}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		// 缩容：已退休槽位不再领新意图；正在跑的意图会先跑完再回到这里退出。
		if slot.retired.Load() {
			return
		}
		// 多模型池：每个 work#N 槽位用自己绑定的 runtime。
		worker := e.workerSnapshotFor(t, name)
		if worker == nil {
			if sleepCtx(ctx, 1500*time.Millisecond) {
				return
			}
			continue
		}
		if e.IsPaused(t.ID) {
			if sleepCtx(ctx, 1000*time.Millisecond) {
				return
			}
			continue // user-paused: don't claim/execute intents
		}
		if e.IsDeleting(t.ID) {
			return
		}
		if e.isSettling(t.ID) {
			if sleepCtx(ctx, 1000*time.Millisecond) {
				return
			}
			continue // 任务超时收尾中:不再领新意图(在跑的自行收尾,协调器等其 drain)
		}
		if e.budgetBlocksClaim(t.ID) {
			if sleepCtx(ctx, 1000*time.Millisecond) {
				return
			}
			continue
		}
		if isTerminalStatus(e.m.TaskStatus(t.ID)) {
			if sleepCtx(ctx, 1000*time.Millisecond) {
				return
			}
			continue // 任务已终态(done/failed/timeout):停止领取遗留意图,别在完成后空跑 frontier
		}
		// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：收官终验
		// （drain/只读终验）期间不领新意图；completing 恒空时等同原判定。
		if e.isCompleting(t.ID) {
			if sleepCtx(ctx, 1000*time.Millisecond) {
				return
			}
			continue
		}
		// 准入走单一分派器（开启时用严格准入；关闭时与移植前等价）。
		if !e.beginTaskAdmission(t.ID) {
			return
		}
		claimed := e.runWorkerStep(ctx, t, name, worker)
		e.decInflight(t.ID)
		if !claimed && sleepCtx(ctx, 800*time.Millisecond) {
			return
		}
	}
}

// runWorkerStep claims one intent from the frontier and fully settles it via
// runIntent. Returns false when nothing was claimable. The pool worker loop is its
// only caller.
func (e *Engine) runWorkerStep(ctx context.Context, t *Task, name string, worker *agent.Worker) bool {
	intent := e.claimNext(t, name)
	if intent == nil {
		return false
	}
	log.Printf("[worker %s] task %s 领取意图 #%d", name, t.ID, intent.ID)
	return e.runIntent(ctx, t, name, worker, intent, "", "")
}

// runIntent executes and fully settles one already-claimed (state=running) intent.
// Both the pool worker loop (via runWorkerStep) and the human-message handler (via
// runDetachedIntent, a dedicated goroutine outside the worker pool) call it, so the
// execute/retry/state-write logic lives in exactly one place. A non-empty message
// is injected as this turn's input through ExecuteWithMessage; requestID keys the
// transcript marker that dedups re-injection across model_error retries. The caller
// must already hold one task-operation admission for the whole sequence so a delete
// cannot observe quiescence between the LLM return and the final DB writes.
func (e *Engine) runIntent(ctx context.Context, t *Task, name string, worker *agent.Worker, intent *db.Node, requestID, message string) bool {
	hasChatMessage := message != ""
	ledger, budgetErr := e.budgetFor(t.ID)
	if budgetErr != nil {
		if settleErr := transitionIntentState(t.Store, intent.ID, "running", "paused"); settleErr != nil {
			log.Printf("[budget] task %s intent #%d: cannot persist pause: %v", t.ID, intent.ID, settleErr)
		}
		return true
	}
	if err := e.m.StartTaskRunSegment(t.ID); err != nil { // P10：累计实际运行时长
		log.Printf("[runtime] task %s start segment failed: %v", t.ID, err)
	}
	e.stampFirstRun(t) // 首次真正执行 → 盖 first_run_at + 算 deadline(仅带 timeout 的任务)
	e.touch(t.ID)
	emit := func(r db.Activity) { e.emitActivity(t, r) }
	ectx := e.clockCtx(e.execContextFor(ctx, t.ID), t, false) // cancellable by Pause; 带任务 deadline
	if ectx.Err() != nil || e.IsDeleting(t.ID) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "open"); err != nil {
			log.Printf("[worker %s] task %s 意图 #%d 领取后回退失败: %v", name, t.ID, intent.ID, err)
		}
		return true
	}
	// per-work child context so the planner's kill_work can stop just this work.
	workCtx, workCancel := context.WithCancelCause(ectx)
	workCtx, _ = e.budgetIntent(workCtx, t.ID, ledger)
	if head, pinned := t.nextRotatedProfile(); pinned {
		workCtx = withLLMProfilePin(workCtx, head)
	}
	e.registerWork(intent.ID, workCancel)
	// wrap the guard hooks so steer_work can inject a mid-run course-correction
	// for THIS intent (drained before the worker's next tool call).
	iid := intent.ID
	label := fmt.Sprintf("%s · #%d", name, iid)
	idle := newIdleStopTrackerForMode(workerIdleStopModeFromPG(e.m.pg))
	// G3.5 跨意图进展窗口绩效门：观察有效进展；超窗先 steer 警告，再升级为
	// 高优 Planner TriggerEvent（不绕过 Planner 直接 kill_work）。
	progress := agent.NewProgressWindowChecker(progressWindowConfig(), time.Now(), progressIntentBudget())
	progressStop := make(chan struct{})
	defer close(progressStop)
	taskEmit := func(a db.Activity) {
		if idle != nil && a.Kind == "tool_result" && !a.IsError && idleStopWriteTools[a.Tool] {
			idle.noteWrite()
		}
		if kind := agent.ProgressActivityKind(a.Tool, a.Kind, a.IsError); kind != "" {
			progress.ObserveProgress(time.Now(), kind, a.Summary)
		}
		nid := iid
		a.NodeID, a.Worker = &nid, name
		emit(a)
	}
	go func() {
		ticker := time.NewTicker(progressTickerInterval(progress.EffectiveWindow()))
		defer ticker.Stop()
		emitProgress := func(summary, detail string) {
			a := db.Activity{Kind: "system", Tool: "progress_window", Worker: name, Summary: summary, Detail: detail}
			nid := iid
			a.NodeID = &nid
			emit(a)
		}
		for {
			select {
			case <-progressStop:
				return
			case now := <-ticker.C:
				dec := progress.Check(now, agent.ProgressCheckState{})
				switch dec.Action {
				case "warn":
					if err := e.SteerWork(iid, dec.Message); err != nil {
						log.Printf("[work %s] 无进展绩效门 steer 失败：%v", label, err)
					}
					emitProgress("无进展绩效门：已发送 steer 警告", dec.Message)
				case "escalate":
					detail := dec.Reason + "；挂起回捡条件：" + dec.ResumeCondition
					emitProgress("无进展绩效门升级：已通知 Planner 评估 kill_work", detail)
					t.NotifyProgressStalled(iid, detail)
					return
				}
			}
		}
	}()
	workCtx = intercept.WithTaskContext(workCtx, t.ID, label, taskEmit)
	if budgetWatch := intentBudgetWatcher(intentBudgetFromPG(e.m.pg), func(msg string) error {
		return e.SteerWork(iid, msg)
	}, label); budgetWatch != nil {
		inner := emit
		emit = func(a db.Activity) {
			budgetWatch(a)
			inner(a)
		}
	}
	// nudges 有意建在 model_error 重跑循环之外:空转续跑的上限是「这条意图」的总量，
	// 重跑一轮不该把额度清零重来。
	hooks := steerHooks{
		inner:   t.Guard.Hooks(),
		drain:   func() (string, bool) { return e.drainSteer(iid) },
		nudges:  &atomic.Int64{},
		limit:   e.emptyTurnNudgeLimit(),
		label:   label,
		repeats: newRepeatTracker(),
		idle:    idle,
		cancel:  workCancel,
	}
	// chains L1 停滞检测器：建在 model_error 重跑循环外，冷却/上限按「这条意图」计。
	hooks.det = agent.NewStuckDetector(agent.DefaultStuckConfig())
	// chains L3 → L1：停滞触发时附类别化转向建议（按意图 chain_tags）。
	hooks.det.PivotHint = chainskel.PivotHintsForIntent(intent.Payload, 3)
	hooks.onStuck = func(ev *agent.StuckEvent) {
		taskEmit(db.Activity{Kind: "system", Tool: ev.Tool,
			Summary: fmt.Sprintf("停滞检测：连续 %d 次同质响应（%s，签名 %s）", ev.Count, ev.Kind, ev.Signature),
			Detail:  agent.StuckIntervention(*ev)})
		if t.Store != nil {
			if _, err := t.Store.AddNode(db.KindHint, map[string]any{"text": fmt.Sprintf(
				"【停滞检测】意图 #%d 的 worker 连续 %d 次同质/相似失败响应（签名 %s，工具 %s），信息梯度为零，平台已注入转向指令（第 %d 次）。规划时请避开同轴方向（换参数/信道/漏洞类/入口），或确认该方向已榨干再收尾。",
				iid, ev.Count, ev.Signature, ev.Tool, ev.N)}, 0, "active", "system", nil); err != nil {
				log.Printf("[work %s] 停滞检测 hint 写图失败： %v", label, err)
			}
		}
	}
	wTaskID, _ := strconv.ParseInt(t.ID, 10, 64)
	// ═══ Ported from IcebergN2026/artex-ld@f89a374 server/engine.go（B3）═══
	// payload.executor 指定的自定义执行器取代默认 worker；人发消息续跑（hasChatMessage）
	// 强制默认 worker（对话上下文只存在于 worker 会话，自定义执行器无会话态）。
	executorKey := executorKeyForIntent(intent)
	customRouted := false
	boundaryError := false
	var customCfg agent.CustomExecutorConfig
	if executorKey != "" && !hasChatMessage {
		if ea, resolveErr := e.resolveExecutor(executorKey); resolveErr != nil {
			if intent.State == "proposed" {
				// custom proposed 的 executor 不存在/禁用/内置时直接 blocked，不回退默认 Worker。
				e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
					Summary: fmt.Sprintf("意图 #%d 指定执行器 %q 不可用（%v），无法执行", intent.ID, executorKey, resolveErr)})
				log.Printf("[engine] task %s 意图 #%d custom proposed executor %q 解析失败（%v），标记 blocked", t.ID, intent.ID, executorKey, resolveErr)
				if stateErr := transitionIntentState(t.Store, intent.ID, intent.State, "blocked"); stateErr != nil {
					log.Printf("[worker %s] task %s 意图 #%d blocked 落库失败: %v", name, t.ID, intent.ID, stateErr)
				}
				return true
			}
			// 存量 open custom 保留默认 Worker 回退（与源 R6 一致）。
			e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
				Summary: fmt.Sprintf("意图 #%d 指定执行器 %q 不可用（%v），已回退默认 worker", intent.ID, executorKey, resolveErr)})
			log.Printf("[engine] WARN task %s 意图 #%d executor %q 解析失败（%v），回退默认 worker", t.ID, intent.ID, executorKey, resolveErr)
		} else {
			log.Printf("[engine] executor 路由命中：task %s 意图 #%d executor=%s", t.ID, intent.ID, executorKey)
			prov := e.customExecutorProvider(ea)
			customCfg = agent.CustomExecutorConfig{
				Agent: ea, Provider: prov, TaskID: wTaskID, Intent: intent,
				Assets: e.m.assets, Store: t.Store, Goal: t.Goal,
				Hooks: hooks, Emit: emit, Enrich: e.m.enrich,
				NotifyFinding: t.NotifyFinding,
				WorkDir:       e.m.dir, ProxyAddr: e.m.ProxyAddr(), ProxyCACert: e.m.ProxyCACert(),
			}
			customRouted = true
		}
	}
	if intent.State == "proposed" && executorKey == "" && !hasChatMessage {
		// exec:<unassigned> 对应的 proposed 空 executor：直接写错误并 blocked。
		e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
			Summary: fmt.Sprintf("意图 #%d 未配置 executor，无法执行", intent.ID)})
		log.Printf("[engine] task %s 意图 #%d proposed 空 executor，标记 blocked", t.ID, intent.ID)
		if stateErr := transitionIntentState(t.Store, intent.ID, intent.State, "blocked"); stateErr != nil {
			log.Printf("[worker %s] task %s 意图 #%d blocked 落库失败: %v", name, t.ID, intent.ID, stateErr)
		}
		return true
	}
	if !customRouted && worker == nil {
		// 默认 worker 尚未就绪，禁止 nil 解引用；覆盖 open custom 的回退和 hasChatMessage 分支。
		e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
			Summary: fmt.Sprintf("意图 #%d 默认 worker 尚未就绪，无法执行", intent.ID)})
		log.Printf("[engine] task %s 意图 #%d 默认 worker 尚未就绪，标记 blocked", t.ID, intent.ID)
		if stateErr := transitionIntentState(t.Store, intent.ID, intent.State, "blocked"); stateErr != nil {
			log.Printf("[worker %s] task %s 意图 #%d blocked 落库失败: %v", name, t.ID, intent.ID, stateErr)
		}
		return true
	}
	e.BeginLLMCall(t.ID)
	var reason harness.TerminalReason
	var wrote agent.WriteCounts
	var err error
	if customRouted {
		reason, wrote, err, boundaryError = runCustomExecutorSafely(workCtx, customCfg)
	} else if hasChatMessage {
		reason, wrote, err = worker.ExecuteWithMessage(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding, requestID, message)
	} else {
		reason, wrote, err = worker.Execute(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding)
	}
	if boundaryError {
		taskEmit(db.Activity{Kind: "result", IsError: true, Summary: err.Error()})
	}
	e.EndLLMCall(t.ID)
	// model_error 收场 → 额外重跑几次（退避后再试）。仅在意图仍属本 work、任务
	// 未暂停/未终止/未取消【且未进入收尾】时重试；否则让位给对应分支处理(收尾期不
	// 再重试,避免退避挤占其他 worker 的优雅收尾窗口)。
	maxRetries, retryBackoff := e.modelErrorRetryPolicy()
	for attempt := 1; attempt <= maxRetries &&
		retryableWorkerModelError(reason, err) &&
		workCtx.Err() == nil && ectx.Err() == nil && !e.IsPaused(t.ID) && !e.isSettling(t.ID) && !e.isCompleting(t.ID); attempt++ {
		log.Printf("[worker %s] task %s 意图 #%d model_error 收场，%v 后重试 (%d/%d)",
			name, t.ID, intent.ID, retryBackoff, attempt, maxRetries)
		if sleepCtx(workCtx, retryBackoff) {
			break // 退避期间被取消（终止/暂停）→ 交给下方分支处理
		}
		e.BeginLLMCall(t.ID)
		if customRouted {
			reason, wrote, err, boundaryError = runCustomExecutorSafely(workCtx, customCfg)
		} else if hasChatMessage {
			reason, wrote, err = worker.ExecuteWithMessage(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding, requestID, message)
		} else {
			reason, wrote, err = worker.Execute(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding)
		}
		if boundaryError {
			taskEmit(db.Activity{Kind: "result", IsError: true, Summary: err.Error()})
		}
		e.EndLLMCall(t.ID)
	}
	// Capture kill state before detachWork cancels workCtx. kill = this work's
	// ctx was cancelled (planner kill_work) while the TASK ctx kept running; a
	// pause cancels the task ctx (ectx) instead. Checking workCtx.Err() AFTER
	// unregister would always be true (unregister cancels it) → every completed
	// work would be wrongly marked stopped.
	workCause := context.Cause(workCtx)
	idleStopped := errors.Is(workCause, agent.AbortIdleStop) || (idle != nil && idle.stoppedByIdle())
	killed := workCtx.Err() != nil && ectx.Err() == nil && !idleStopped
	action, completeWork := e.detachWork(intent.ID)
	// A caller may stop waiting and release its in-memory reservation before the
	// agent honors cancellation. The named context cause remains authoritative and
	// still settles the stopped run into a recoverable state.
	if action == "" {
		switch {
		case errors.Is(workCause, agent.AbortWorkPausedByUser):
			action = "pause"
		case errors.Is(workCause, agent.AbortWorkCancelledByUser):
			action = "cancel"
		}
	}
	var controlErr error
	defer func() { completeWork(controlErr) }()
	if action == "pause" {
		controlErr = transitionIntentState(t.Store, intent.ID, "running", "paused")
		if controlErr != nil {
			log.Printf("[worker %s] task %s 意图 #%d 暂停状态落库失败: %v", name, t.ID, intent.ID, controlErr)
			return true
		}
		log.Printf("[worker %s] task %s 意图 #%d 已暂停", name, t.ID, intent.ID)
		e.touch(t.ID)
		return true
	}
	if action == "cancel" {
		// Park the stopped run in paused before handing cleanup to the API. If the
		// request disconnects after cancellation, the intent remains recoverable and
		// a later cancel can finish cleanup instead of leaving a phantom running row.
		controlErr = transitionIntentState(t.Store, intent.ID, "running", "paused")
		if controlErr != nil {
			log.Printf("[worker %s] task %s 意图 #%d 取消栅栏落库失败: %v", name, t.ID, intent.ID, controlErr)
			return true
		}
		log.Printf("[worker %s] task %s 意图 #%d 已停止，等待取消清理", name, t.ID, intent.ID)
		e.touch(t.ID)
		return true
	}
	// if a pause cancelled this run mid-flight, return the intent to the frontier
	// so it is re-claimed on resume — the worker will resume the prior LLM
	// conversation from its transcript instead of restarting from scratch.
	if ectx.Err() != nil && taskExecutionPaused(context.Cause(ectx)) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "open"); err != nil {
			log.Printf("[worker %s] task %s 意图 #%d 任务暂停回退失败: %v", name, t.ID, intent.ID, err)
		}
		return true
	}
	// 任务超时收尾的硬兜底 cancel(非 pause、非 kill)取消了本 run → 归为 exhausted(已收尾),
	// 不要误标 blocked。此时 worker 通常已在 settlement 阶段把结果写回。
	if ectx.Err() != nil && e.isSettling(t.ID) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "exhausted"); err != nil {
			log.Printf("[worker %s] task %s 意图 #%d 超时收尾状态落库失败: %v", name, t.ID, intent.ID, err)
		}
		log.Printf("[worker %s] task %s 意图 #%d 因任务超时收尾结束(exhausted)，写回 %s", name, t.ID, intent.ID, wrote)
		e.touch(t.ID)
		return true
	}
	// 任务已判完成(done via 常规路径)→ 上面 cancelExec 取消了本 run。意图结果已无意义,
	// 标 stopped(不是 blocked),别污染已完成任务的意图状态。
	if ectx.Err() != nil && isTerminalStatus(e.m.TaskStatus(t.ID)) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "stopped"); err != nil {
			log.Printf("[worker %s] task %s 意图 #%d 终态停止落库失败: %v", name, t.ID, intent.ID, err)
		}
		log.Printf("[worker %s] task %s 意图 #%d 因任务已完成而取消(stopped)", name, t.ID, intent.ID)
		e.touch(t.ID)
		return true
	}
	// killed by the planner: mark stopped (don't write back results, don't auto-reclaim).
	if killed {
		if err := transitionIntentState(t.Store, intent.ID, "running", "stopped"); err != nil {
			log.Printf("[worker %s] task %s 意图 #%d planner 停止落库失败: %v", name, t.ID, intent.ID, err)
		}
		log.Printf("[worker %s] task %s 意图 #%d 被终止(stopped)", name, t.ID, intent.ID)
		e.touch(t.ID)
		t.Notify()
		return true
	}
	if err != nil {
		log.Printf("[worker %s] intent %d: %v", name, intent.ID, err)
	}
	// terminal分流：撞步数上限 ≠ 完成。max_turns→exhausted（规划者据此知道这个方向
	// 试过但没真正做完、需换角度，而非当成已覆盖永久跳过）；出错→blocked；正常→done。
	state := "done"
	stopReason := ""
	switch {
	case idleStopped:
		state = "exhausted"
		stopReason = db.IntentStopIdleStop
		log.Printf("[worker %s] intent %d 无增量自动收场(exhausted/idle_stop)，本次写回 %s", name, intent.ID, wrote)
	case err != nil:
		state = "blocked"
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：被宿主请求收尾
	// 而停下的意图是"被中止"，不能记成 done（否则终验会把它当已覆盖）。
	case reason == harness.ReasonSettlementRequested || e.isCompleting(t.ID):
		state = "exhausted"
		log.Printf("[worker %s] intent %d 收官收尾中止(exhausted)，本次写回 %s", name, intent.ID, wrote)
	case reason == harness.ReasonMaxTurns:
		state = "exhausted"
		log.Printf("[worker %s] intent %d 撞步数上限(exhausted)，本次写回 %s", name, intent.ID, wrote)
	case reason == harness.ReasonTimeout:
		state = "exhausted"
		log.Printf("[worker %s] intent %d 运行超时(exhausted)，收尾后写回 %s", name, intent.ID, wrote)
	}
	if state == "blocked" && isTaskLLMChainExhausted(err) {
		_ = t.Store.SetIntentBlockedReason(intent.ID, db.IntentBlockedLLMQuota)
	} else {
		if stateErr := transitionIntentState(t.Store, intent.ID, "running", state); stateErr != nil {
			log.Printf("[worker %s] task %s 意图 #%d 终态 %s 落库失败: %v", name, t.ID, intent.ID, state, stateErr)
		} else if stopReason != "" {
			if err := t.Store.SetIntentStopReason(intent.ID, stopReason); err != nil {
				log.Printf("[worker %s] task %s 意图 #%d 停止原因落库失败: %v", name, t.ID, intent.ID, err)
			}
		}
	}
	// A3（B12 C13-10）：意图结束→消耗型蜜罐资源阈值检查（默认关闭；阈值触发写预算状态+系统事实）。
	e.applyHoneypotBudget(t, intent.ID)
	log.Printf("[worker %s] task %s 意图 #%d 结束: %s (写回 %s)", name, t.ID, intent.ID, state, wrote)
	e.touch(t.ID)
	t.NotifyDone(intent.ID) // results changed the graph -> wake the planner (with the just-finished intent id)
	return true
}

// runDetachedIntent runs one paused intent OUTSIDE the worker pool in its own
// goroutine — the human-message path. It transitions the intent paused->running
// itself (never through 'open'), so the pool, which only claims 'open', can never
// race it; the "at most one run per intent" invariant still holds because winning
// the CAS is the sole entry and work[intentID] was cleared when the pause settled.
// Because it does not compete for a frontier slot, a user message continues the
// worker immediately even when all pool slots are busy (mirroring how the
// main-agent chat handler starts its run directly). The spawned goroutine owns one
// task-operation admission for the whole run and roots its context at ctx (pass the
// server root, never the HTTP request, so a disconnect cannot strand the run while
// task pause/delete/shutdown still stops it). Returns an error if the run could not
// be started; the intent is left untouched in that case.
func (e *Engine) runDetachedIntent(ctx context.Context, t *Task, intentID int64, requestID, message, agentMessage string) error {
	if !e.beginTaskOperation(t.ID) {
		return fmt.Errorf("task is being deleted")
	}
	release := true
	defer func() {
		if release {
			e.decInflight(t.ID)
		}
	}()
	node, err := t.Store.GetNode(intentID)
	if err != nil {
		return err
	}
	if node == nil || node.Kind != db.KindIntent {
		return fmt.Errorf("intent not found")
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B6）：按意图归属槽位
	// 解析 runtime（chat 归 work#1）。
	worker := e.workerSnapshotFor(t, node.Owner)
	if worker == nil {
		return fmt.Errorf("worker 尚未就绪")
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/engine.go（B3）：收官/暂停/收尾
	// 期间不得把人工直投的意图拉起来（与 CAS 同一临界区，避免穿插）。
	e.completionMu.Lock()
	if e.isCompleting(t.ID) || e.IsPaused(t.ID) || e.isSettling(t.ID) {
		e.completionMu.Unlock()
		return fmt.Errorf("task is paused or completing")
	}
	changed, err := t.Store.CompareAndSetIntentState(intentID, "paused", "running")
	e.completionMu.Unlock()
	if err != nil {
		return err
	}
	if !changed {
		return fmt.Errorf("%w: 意图不再是 paused 状态", db.ErrIntentStateConflict)
	}
	node.State, node.Owner = "running", "chat"
	// Record the human turn as a visible activity BEFORE the run starts, so it is
	// ordered ahead of any worker step and never appears without the run happening.
	// Keep the UI copy concise; ExecuteWithMessage writes the server-resolved
	// reference snapshot into the intent transcript as the LLM input.
	uid := intentID
	e.emitActivity(t, db.Activity{NodeID: &uid, Worker: "user", Kind: "user", Summary: message, Detail: message})
	release = false // ownership of the admission passes to the goroutine
	go func() {
		defer e.decInflight(t.ID)
		e.runIntent(ctx, t, "chat", worker, node, requestID, agentMessage)
	}()
	return nil
}

func taskExecutionPaused(cause error) bool {
	var abort *agent.AbortCause
	if !errors.As(cause, &abort) {
		return false
	}
	switch abort.Code {
	case "paused_by_user", "paused_by_orchestrator", "paused_on_reload", "paused_race_guard",
		"queued_for_admission", "llm_unavailable_queued", "task_deleted", "budget_halted":
		return true
	default:
		return false
	}
}

func sleepCtx(ctx context.Context, d time.Duration) (done bool) {
	select {
	case <-ctx.Done():
		return true
	case <-time.After(d):
		return false
	}
}

func (e *Engine) claimNext(t *Task, name string) *db.Node {
	fr, _ := t.Store.Frontier(20)
	for _, in := range fr {
		if ok, _ := t.Store.ClaimIntent(in.ID, name); ok {
			return in
		}
	}
	return nil
}
