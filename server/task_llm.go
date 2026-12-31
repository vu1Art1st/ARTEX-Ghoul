package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

type taskAgentBundle struct {
	runtime        *taskLLMRuntime // goal decomposition runtime
	plannerRuntime *taskLLMRuntime
	workerRuntime  *taskLLMRuntime
	mainRuntime    *taskLLMRuntime
	pl             *agent.Planner
	wk             *agent.Worker
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：多模型池槽位
	// 缓存与池配置（受 Server.taskAgentMu 保护）。空池时 workers 不参与。
	workers       map[string]*agent.Worker
	workerPoolIDs []int64
	workerPoolErr error
	workerSlots   int
	main          *agent.MainAgent
}

type llmAuditProfile struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Format string `json:"format"`
	Model  string `json:"model"`
}

type llmTransitionAudit struct {
	Mode     string           `json:"mode"` // automatic | manual | exhausted
	Reason   string           `json:"reason"`
	Previous *llmAuditProfile `json:"previous,omitempty"`
	Next     *llmAuditProfile `json:"next,omitempty"`
}

type llmActivityMetadata struct {
	LLMTransition llmTransitionAudit `json:"llm_transition"`
}

type taskLLMRuntime struct {
	s        *Server
	taskID   string
	agentKey string
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：Worker 模型池
	// 槽位（"work#N"）与池配置快照。workerPoolPinned=true 表示该 runtime 是该槽位的
	// 固定绑定，不再按槽位重新查库。
	workerSlot       string
	workerPoolIDs    []int64
	workerPoolErr    error
	workerPoolPinned bool
}

type taskLLMError struct {
	taskID         string
	chainExhausted bool
	cause          error
}

func (e *taskLLMError) Error() string {
	if e.chainExhausted {
		return fmt.Sprintf("task %s LLM profile chain exhausted: %v", e.taskID, e.cause)
	}
	return e.cause.Error()
}

func (e *taskLLMError) Unwrap() error { return e.cause }

func isTaskLLMRuntimeError(err error) bool {
	var target *taskLLMError
	return errors.As(err, &target)
}

func isTaskLLMChainExhausted(err error) bool {
	var target *taskLLMError
	return errors.As(err, &target) && target.chainExhausted
}

var errTaskDeadlineReached = errors.New("task deadline reached; refusing new model call")

// taskLLMCallAllowed is the pre-call hard-stop gate shared by every task model
// call. It refuses a new provider attempt after caller cancel/context expiry,
// after a fail-closed budget halt/hard-exhaustion, or once a non-final task
// deadline has been reached (the caller may inject a clock for deterministic
// tests). The terminal final planner round is allowed to run after deadline.
func taskLLMCallAllowed(ctx context.Context, now time.Time) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := budgetStopGateError(ctx); err != nil {
			return err
		}
		if tc := agent.TaskClockFrom(ctx); tc.DeadlineUnix > 0 && !tc.Final && now.Unix() >= tc.DeadlineUnix {
			return errTaskDeadlineReached
		}
	}
	return nil
}

// isQuotaExhaustedError is intentionally strict. A generic 429, auth error,
// network failure, or 5xx does not rotate providers; the response must explicitly
// identify quota, credits, billing balance, or payment exhaustion.
func isQuotaExhaustedError(err error) bool {
	return err != nil && agent.IsQuotaExhaustedMessage(err.Error())
}

type taskLLMSelection struct {
	task      *Task
	profileID int64
	revision  int64
	provider  llm.Provider
	// retry 是这次选中的配置解析出来的重试参数(profile 覆盖 → 全局策略 → 内置默认)。
	// 同 provider 安全窗口重试按它走,所以换了 profile 就换一套重试节奏。
	retry agent.RetryConfig
}

// llmProfilePin carries a per-run chain-head override (#85).
type llmProfilePinKey struct{}

func withLLMProfilePin(ctx context.Context, profileID int64) context.Context {
	return context.WithValue(ctx, llmProfilePinKey{}, profileID)
}
func llmProfilePinFrom(ctx context.Context) (int64, bool) {
	if ctx == nil {
		return 0, false
	}
	id, ok := ctx.Value(llmProfilePinKey{}).(int64)
	return id, ok
}

type taskLLMStreamHooks struct {
	current    func(context.Context) (taskLLMSelection, error)
	exhaust    func(taskLLMSelection, error) (db.TaskLLMTransition, error)
	transition func(taskLLMSelection, db.TaskLLMTransition, error)
	// transient tries the next configured task-chain profile for a temporary
	// provider/model-pool unavailability WITHOUT marking the current profile
	// quota-exhausted in the DB. This keeps transient gateway outages from
	// permanently poisoning the whole chain.
	transient func(context.Context, taskLLMSelection, map[int64]bool) (taskLLMSelection, bool)
}

// current resolves the provider this role runs on, by precedence:
// Agent 绑定 → 任务 LLM 配置链 → 全局/环境配置。
// 绑定优先于任务链：某个角色被显式指定了模型，就一直跑在那个模型上；绑定不存在或
// 构建失败时才降级到任务链，任务链为空时再降级到全局配置。
// 返回的 profile id 只有走任务链时才非零 —— streamTaskLLM 以此判断额度错误是否
// 应该推进任务的故障转移状态（绑定/全局路径不改任务链状态，沿用既有语义）。
func (r *taskLLMRuntime) current() (taskLLMSelection, error) {
	return r.currentFor(context.Background())
}

func (r *taskLLMRuntime) currentFor(ctx context.Context) (taskLLMSelection, error) {
	taskNum, err := parseTaskID(r.taskID)
	if err != nil {
		return taskLLMSelection{}, err
	}
	pt, err := r.s.m.pg.GetTask(taskNum)
	if err != nil {
		return taskLLMSelection{}, err
	}
	if pt == nil {
		return taskLLMSelection{}, fmt.Errorf("task %s not found", r.taskID)
	}
	r.s.syncTaskLLMState(pt)
	t, _ := r.s.m.Task(r.taskID)
	sel := taskLLMSelection{task: t, revision: pt.LLMChainRevision}
	if id := r.s.effectiveProfileForAgent(r.agentKey, nil); id != nil {
		if prov, cfg, ok := r.s.providerForRole(*id, r.agentKey); ok {
			prov = r.s.poolForBinding(*id, prov, cfg)
			sel.provider, sel.retry = prov, cfg.Retry
			return sel, nil
		}
	}
	if len(pt.LLMProfileIDs) > 0 {
		if pt.ActiveLLMProfileID == nil {
			return sel, &taskLLMError{taskID: r.taskID, chainExhausted: true, cause: errors.New("all selected profiles are quota exhausted")}
		}
		sel.profileID = *pt.ActiveLLMProfileID
		if pin, ok := llmProfilePinFrom(ctx); ok && pin != sel.profileID {
			for _, id := range pt.LLMProfileIDs {
				if id == pin {
					sel.profileID = pin
					break
				}
			}
		}
		prov, cfg, ok := r.s.providerForRole(sel.profileID, r.agentKey)
		if !ok {
			return sel, fmt.Errorf("LLM profile #%d is missing or invalid", sel.profileID)
		}
		sel.provider, sel.retry = prov, cfg.Retry
		return sel, nil
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：任务未配模型链
	// 时，worker 按槽位取 Worker 模型池里的绑定配置（池为空则 selected=false，走原路径）。
	if r.agentKey == "worker" {
		prov, cfg, selected, err := r.workerPoolProvider()
		if selected {
			if err != nil {
				return sel, err
			}
			sel.provider, sel.retry = prov, cfg.Retry
			return sel, nil
		}
	}
	if active, err := r.s.m.pg.ActiveProfile(); err == nil && active != nil && roleModelOverrideFor(active.RoleModelOverrides, r.agentKey) != "" {
		if prov, cfg, ok := r.s.providerForRole(active.ID, r.agentKey); ok {
			sel.provider, sel.retry = prov, cfg.Retry
			return sel, nil
		}
	}
	prov, cfg, ok := r.s.globalProvider()
	if !ok {
		return sel, fmt.Errorf("task %s has no available fallback LLM provider", r.taskID)
	}
	sel.provider, sel.retry = prov, cfg.Retry
	return sel, nil
}

// workerPoolProvider 按槽位取池内配置。池内槽位是**并行分工**而非故障转移链：
// 选中的配置不可用时直接报错，不静默漂移到别的模型。
// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）。
func (r *taskLLMRuntime) workerPoolProvider() (llm.Provider, agent.Config, bool, error) {
	if !r.workerPoolPinned {
		return r.s.workerPoolProvider(r.workerSlot)
	}
	if r.workerPoolErr != nil {
		return nil, agent.Config{}, true, r.workerPoolErr
	}
	id, selected := workerPoolProfileID(r.workerPoolIDs, r.workerSlot)
	if !selected {
		return nil, agent.Config{}, false, nil
	}
	prov, cfg, ok := r.s.providerForRole(id, r.agentKey)
	if !ok {
		return nil, agent.Config{}, true, fmt.Errorf("Worker slot %s profile #%d is missing or invalid", r.workerSlot, id)
	}
	return prov, cfg, true, nil
}

// reviewSignature 是收官终验的"档位签名"：终验结论只在同一模型档位下有效，
// 档位变化即视为旧结论过期。
// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go::reviewSignature（B3）。
func (r *taskLLMRuntime) reviewSignature() string {
	cfg, ok := r.activeCfg()
	if !ok {
		return "unavailable"
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "unavailable"
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// activeCfg resolves the task's currently-active LLM config, mirroring current()'s
// source precedence (agent binding → active chain profile → global). Read-only and
// best-effort: ok=false when nothing resolves, leaving the per-setting fallback to
// the caller. If failover switches profiles, the change takes effect on the next
// agent run (a fresh Session is built per run in captureRun).
func (r *taskLLMRuntime) activeCfg() (agent.Config, bool) {
	taskNum, err := parseTaskID(r.taskID)
	if err != nil {
		return agent.Config{}, false
	}
	pt, err := r.s.m.pg.GetTask(taskNum)
	if err != nil || pt == nil {
		return agent.Config{}, false
	}
	if id := r.s.effectiveProfileForAgent(r.agentKey, nil); id != nil {
		if _, cfg, ok := r.s.providerForRole(*id, r.agentKey); ok {
			return cfg, true
		}
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：配了模型链但
	// 当前无激活 profile（全链配额耗尽）时，不再回落到全局——否则档位签名/预算会与
	// 实际调用不一致。未配链的 worker 再按槽位取池。
	if len(pt.LLMProfileIDs) > 0 {
		if pt.ActiveLLMProfileID != nil {
			if _, cfg, ok := r.s.providerForRole(*pt.ActiveLLMProfileID, r.agentKey); ok {
				return cfg, true
			}
		}
		return agent.Config{}, false
	}
	if r.agentKey == "worker" {
		_, cfg, selected, err := r.workerPoolProvider()
		if selected {
			return cfg, err == nil
		}
	}
	if active, err := r.s.m.pg.ActiveProfile(); err == nil && active != nil && roleModelOverrideFor(active.RoleModelOverrides, r.agentKey) != "" {
		if _, cfg, ok := r.s.providerForRole(active.ID, r.agentKey); ok {
			return cfg, true
		}
	}
	if _, cfg, ok := r.s.globalProvider(); ok {
		return cfg, true
	}
	return agent.Config{}, false
}

// nonStreaming reports whether the task's currently-active LLM source is set to
// non-streaming. Unresolvable → streaming (false), the safe default.
func (r *taskLLMRuntime) nonStreaming() bool {
	cfg, ok := r.activeCfg()
	return ok && !cfg.Stream
}

// maxTokens returns the currently-active source's per-reply output cap.
// Unresolvable → 0, i.e. send no cap, matching the pre-setting behaviour.
func (r *taskLLMRuntime) maxTokens() int {
	cfg, _ := r.activeCfg() // 未解析出配置时是零值 0
	return cfg.MaxTokens
}

func parseTaskID(id string) (int64, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid task id %q", id)
	}
	return n, nil
}

// streamHooks builds the failover/exhaustion callbacks shared by Stream and
// Complete: how to read the current profile selection, how to mark it quota
// exhausted, and how to emit a failover transition.
func (r *taskLLMRuntime) streamHooks() taskLLMStreamHooks {
	return taskLLMStreamHooks{
		current:   r.currentFor,
		transient: r.transientFailover,
		exhaust: func(selection taskLLMSelection, cause error) (db.TaskLLMTransition, error) {
			taskNum, _ := parseTaskID(r.taskID)
			transition, err := r.s.m.pg.MarkTaskLLMProfileQuotaExhaustedAtRevision(taskNum, selection.profileID, selection.revision, cause.Error())
			if err != nil {
				return transition, err
			}
			if pt, getErr := r.s.m.pg.GetTask(taskNum); getErr == nil && pt != nil {
				r.s.syncTaskLLMState(pt)
			}
			return transition, nil
		},
		transition: func(selection taskLLMSelection, transition db.TaskLLMTransition, cause error) {
			r.s.emitTaskLLMTransition(selection.task, transition, cause)
		},
	}
}

// transientFailover returns the next usable profile in the explicit task chain
// after a transient provider-unavailable error. It records already-tried
// profiles in tried and skips entries already marked quota_exhausted. No DB
// state is mutated; a later successful call still starts from the task's active
// profile.
func (r *taskLLMRuntime) transientFailover(ctx context.Context, selection taskLLMSelection, tried map[int64]bool) (taskLLMSelection, bool) {
	if selection.profileID == 0 {
		return selection, false
	}
	if tried == nil {
		tried = map[int64]bool{}
	}
	tried[selection.profileID] = true
	taskNum, err := parseTaskID(r.taskID)
	if err != nil {
		return selection, false
	}
	pt, err := r.s.m.pg.GetTask(taskNum)
	if err != nil || pt == nil || len(pt.LLMProfileIDs) == 0 {
		return selection, false
	}
	chain, err := r.s.m.pg.TaskLLMProfiles(taskNum)
	if err != nil {
		return selection, false
	}
	status := make(map[int64]string, len(chain))
	for _, entry := range chain {
		status[entry.ProfileID] = entry.Status
	}
	start := -1
	for i, id := range pt.LLMProfileIDs {
		if id == selection.profileID {
			start = i
			break
		}
	}
	if start < 0 {
		return selection, false
	}
	for offset := 1; offset < len(pt.LLMProfileIDs); offset++ {
		id := pt.LLMProfileIDs[(start+offset)%len(pt.LLMProfileIDs)]
		if tried[id] || status[id] == "quota_exhausted" {
			continue
		}
		prov, cfg, ok := r.s.providerForProfile(id)
		if !ok {
			continue
		}
		tried[id] = true
		return taskLLMSelection{task: selection.task, profileID: id, revision: selection.revision, provider: prov, retry: cfg.Retry}, true
	}
	return selection, false
}

func (r *taskLLMRuntime) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	ctx = llmrec.WithTaskID(ctx, r.taskID)
	return streamTaskLLM(ctx, r.taskID, req, r.streamHooks())
}

// Complete is the non-streaming counterpart of Stream. A non-streaming call is
// atomic — it never delivers partial output — so every failure is safe to retry
// on the same provider or fail over to the next profile without risking
// duplicated model output or tool execution (the "committed" bookkeeping the
// streaming path needs is unnecessary here).
func (r *taskLLMRuntime) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	ctx = llmrec.WithTaskID(ctx, r.taskID)
	return completeTaskLLM(ctx, r.taskID, req, r.streamHooks())
}

func completeTaskLLM(ctx context.Context, taskID string, req llm.CompletionRequest, hooks taskLLMStreamHooks) (llm.Message, string, llm.Usage, error) {
	triedTransient := map[int64]bool{}
	var transientSelection *taskLLMSelection
	// One call of completeTaskLLM is one logical model request. Every provider
	// attempt below (same-provider retry or profile failover) shares this logical
	// id; the llmrec Recorder assigns the sequential attempt_no per metered call.
	ctx = llmrec.WithLogicalCallID(ctx, llmrec.NewLogicalCallID())
	for {
		if err := taskLLMCallAllowed(ctx, time.Now()); err != nil {
			return llm.Message{}, "", llm.Usage{}, err
		}
		var selection taskLLMSelection
		if transientSelection != nil {
			selection = *transientSelection
		} else {
			var err error
			selection, err = hooks.current(ctx)
			if err != nil {
				return llm.Message{}, "", llm.Usage{}, err
			}
		}
		var (
			msg     llm.Message
			sr      string
			usage   llm.Usage
			callErr error
		)
		// 同 provider 安全窗口重试:非流式调用要么整体成功、要么整体失败,没有
		// 中途已交付输出的问题,所以任何瞬时失败都可原样重试。
		retries, backoffOf := sameProviderRetryPolicy(selection.retry)
		for attempt := 0; ; attempt++ {
			if err := taskLLMCallAllowed(ctx, time.Now()); err != nil {
				return llm.Message{}, "", llm.Usage{}, err
			}
			msg, sr, usage, callErr = selection.provider.Complete(ctx, req)
			if callErr != nil && ctx.Err() == nil &&
				attempt < retries && isRetryableStreamError(callErr) {
				backoff := backoffOf(attempt)
				log.Printf("[task-llm] task %s 非流式调用失败,%v 后同 provider 重试 (%d/%d): %v",
					taskID, backoff, attempt+1, retries, callErr)
				if sleepCtx(ctx, backoff) {
					break // 退避期间 ctx 取消 → 停止重试
				}
				continue
			}
			break
		}
		if callErr == nil {
			return msg, sr, usage, nil
		}
		// profileID=0: 显式链已被清空;普通错误:透传。二者都不改任务 failover 状态。
		if selection.profileID == 0 {
			return llm.Message{}, "", llm.Usage{}, callErr
		}
		if !isQuotaExhaustedError(callErr) {
			if agent.IsProviderUnavailableMessage(callErr.Error()) && hooks.transient != nil {
				if next, ok := hooks.transient(ctx, selection, triedTransient); ok {
					log.Printf("[task-llm] task %s 模型池暂不可用，临时切换 profile %d → %d: %v", taskID, selection.profileID, next.profileID, callErr)
					transientSelection = &next
					continue
				}
			}
			return llm.Message{}, "", llm.Usage{}, callErr
		}
		transition, markErr := hooks.exhaust(selection, callErr)
		if markErr != nil {
			return llm.Message{}, "", llm.Usage{}, fmt.Errorf("mark profile quota exhausted after %v: %w", callErr, markErr)
		}
		if transition.Advanced && !transition.Stale && hooks.transition != nil {
			hooks.transition(selection, transition, callErr)
		}
		if !transition.Stale && transition.NextProfileID == nil {
			return llm.Message{}, "", llm.Usage{}, &taskLLMError{taskID: taskID, chainExhausted: transition.ChainExhausted, cause: callErr}
		}
		transientSelection = nil
		triedTransient = map[int64]bool{}
		// 没有任何输出交付给调用方,换下一个 profile 重放同一逻辑请求是安全的。
	}
}

func streamTaskLLM(ctx context.Context, taskID string, req llm.CompletionRequest, hooks taskLLMStreamHooks) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		// One iteration is one logical model request; pre-commit retries and
		// profile failover replay it under the same logical_call_id.
		ctx = llmrec.WithLogicalCallID(ctx, llmrec.NewLogicalCallID())
		triedTransient := map[int64]bool{}
		var transientSelection *taskLLMSelection
		for {
			if err := taskLLMCallAllowed(ctx, time.Now()); err != nil {
				yield(llm.StreamEvent{}, err)
				return
			}
			var selection taskLLMSelection
			if transientSelection != nil {
				selection = *transientSelection
			} else {
				var err error
				selection, err = hooks.current(ctx)
				if err != nil {
					yield(llm.StreamEvent{}, err)
					return
				}
			}
			committed := false
			var pending []llm.StreamEvent
			var streamErr error
			retries, backoffOf := sameProviderRetryPolicy(selection.retry)
			// 同 provider 安全窗口重试:committed 之前(还没向调用方交付任何输出)
			// 的瞬时失败可以原样重放,不会重复模型输出或工具执行。committed 之后、
			// ctx 取消、或确定性/额度错误则跳出,交给下方原有的透传/故障转移逻辑。
			for attempt := 0; ; attempt++ {
				committed = false
				pending = nil
				streamErr = nil
				if err := taskLLMCallAllowed(ctx, time.Now()); err != nil {
					yield(llm.StreamEvent{}, err)
					return
				}
				for event, err := range selection.provider.Stream(ctx, req) {
					if err != nil {
						streamErr = err
						break
					}
					if !committed && !streamEventCommitsOutput(event) {
						pending = append(pending, event)
						continue
					}
					if !committed {
						for _, buffered := range pending {
							if !yield(buffered, nil) {
								return
							}
						}
						pending = nil
						committed = true
					}
					if !yield(event, nil) {
						return
					}
				}
				if streamErr != nil && !committed && ctx.Err() == nil &&
					attempt < retries && isRetryableStreamError(streamErr) {
					backoff := backoffOf(attempt)
					log.Printf("[task-llm] task %s 提交前流失败,%v 后同 provider 重试 (%d/%d): %v",
						taskID, backoff, attempt+1, retries, streamErr)
					if sleepCtx(ctx, backoff) {
						break // 退避期间 ctx 取消 → 停止重试
					}
					continue
				}
				break
			}
			if streamErr == nil {
				for _, buffered := range pending {
					if !yield(buffered, nil) {
						return
					}
				}
				return
			}
			// profileID=0 means the explicit chain was cleared while this stable task
			// bundle was still in use. Agent/global fallback errors follow the legacy
			// behavior and never mutate task failover state.
			if selection.profileID != 0 && !committed && !isQuotaExhaustedError(streamErr) &&
				agent.IsProviderUnavailableMessage(streamErr.Error()) && hooks.transient != nil {
				if next, ok := hooks.transient(ctx, selection, triedTransient); ok {
					log.Printf("[task-llm] task %s 流式模型池暂不可用，临时切换 profile %d → %d: %v", taskID, selection.profileID, next.profileID, streamErr)
					transientSelection = &next
					continue
				}
			}
			if selection.profileID == 0 || !isQuotaExhaustedError(streamErr) {
				for _, buffered := range pending {
					if !yield(buffered, nil) {
						return
					}
				}
				yield(llm.StreamEvent{}, streamErr)
				return
			}
			transition, markErr := hooks.exhaust(selection, streamErr)
			if markErr != nil {
				cause := fmt.Errorf("mark profile quota exhausted after %v: %w", streamErr, markErr)
				if committed {
					// Output may already have driven tool execution. Report the persistence
					// failure, but classify it as router-handled so the worker does not
					// replay the entire intent and duplicate those side effects.
					yield(llm.StreamEvent{}, &taskLLMError{taskID: taskID, cause: cause})
				} else {
					yield(llm.StreamEvent{}, cause)
				}
				return
			}
			if transition.Advanced && !transition.Stale && hooks.transition != nil {
				hooks.transition(selection, transition, streamErr)
			}
			if committed || (!transition.Stale && transition.NextProfileID == nil) {
				yield(llm.StreamEvent{}, &taskLLMError{taskID: taskID, chainExhausted: transition.ChainExhausted, cause: streamErr})
				return
			}
			transientSelection = nil
			triedTransient = map[int64]bool{}
			// No event reached the caller, so replaying the same logical request on
			// the next profile cannot duplicate model output or tool execution.
		}
	}
}

func streamEventCommitsOutput(event llm.StreamEvent) bool {
	switch event.Type {
	case llm.SETextDelta, llm.SEThinkingDelta, llm.SEToolInputJSON:
		return event.Text != ""
	case llm.SEToolUseStart, llm.SEMessageDelta, llm.SEMessageStop:
		return true
	default:
		return false
	}
}

// 提交前安全窗口内、对同一 provider 的【默认】重试次数。SDK 的 doStream 只重试建连
// 阶段(拿到 200 之前);流一旦开始,中途断流 / overloaded / 流内 429 等瞬时故障会直接
// 冒泡成 model_error,零重试。只要一个 token 都还没交给调用方(!committed),重放
// 完全相同的请求就不会重复模型输出或工具副作用,因此这里补一层同 provider 退避重试,
// 把这类抖动挡在意图整体重跑之前。可被 LLM 配置的重试覆盖/全局重试策略改写。
const sameProviderStreamRetries = 2

// sameProviderRetryBackoff 是第 attempt 次重试前的【默认】退避(0.5s、1s…,上限 4s),
// 与 SDK 的指数梯度同风格但封顶更小,避免拖住 worker 的收尾/取消响应。
// 以变量形式暴露,便于测试将退避置零。
var sameProviderRetryBackoff = func(attempt int) time.Duration {
	return min(500*time.Millisecond*(1<<attempt), 4*time.Second)
}

// sameProviderRetryPolicy 解析这次调用用哪套同 provider 重试参数:配置里设了次数就
// 用配置的(负数 = 关掉这层重试),设了间隔就把指数退避换成固定间隔,两者都没设时
// 与改可配之前逐字节一致。
func sameProviderRetryPolicy(r agent.RetryConfig) (retries int, backoff func(int) time.Duration) {
	retries, backoff = sameProviderStreamRetries, sameProviderRetryBackoff
	if r.StreamAttempts != 0 {
		retries = max(r.StreamAttempts, 0)
	}
	if r.StreamInterval > 0 {
		d := r.StreamInterval
		backoff = func(int) time.Duration { return d }
	}
	return retries, backoff
}

// isRetryableStreamError 判断「提交前的流失败」是否值得在同一 provider 上重放。
// 瞬时的传输中断 / 供应商过载 / 限流 / 短暂空账号池会自行恢复,可安全重试;
// 而以下三类不重试:
//   - 额度耗尽:交给 profile 故障转移处理,别在这里白烧重试
//   - 模型级冷却/封禁(model_unavailable/model_blocked):直接交给 profile 故障转移
//   - 上下文过长:相同请求重放也没用,交给 harness 的 reactive 压缩兜底
//   - 4xx 确定性拒绝(400/401/403/404/422):到哪个 provider 都一样会失败
func isRetryableStreamError(err error) bool {
	if err == nil {
		return false
	}
	if isQuotaExhaustedError(err) {
		return false
	}
	if agent.IsProviderUnavailableMessage(err.Error()) &&
		!agent.IsTransientProviderUnavailableMessage(err.Error()) {
		return false
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "too long") || strings.Contains(s, "context length") ||
		strings.Contains(s, "context_length") || strings.Contains(s, "maximum context") ||
		strings.Contains(s, "status 413") {
		return false
	}
	for _, code := range []string{"status 400", "status 401", "status 403", "status 404", "status 422"} {
		if strings.Contains(s, code) {
			return false
		}
	}
	// 其余(传输 reset/EOF/timeout、408/429/5xx、流内 error 事件如 anthropic
	// overloaded_error 等)一律视为瞬时,允许重试。
	return true
}

// CompactionWindow mirrors current()'s precedence so the context window always
// matches the provider the role will actually stream on.
func (r *taskLLMRuntime) CompactionWindow() int {
	if _, cfg, ok := r.s.agentBindingProvider(r.agentKey); ok {
		return cfg.CompactionWindow()
	}
	taskNum, err := parseTaskID(r.taskID)
	if err != nil {
		return (agent.Config{}).CompactionWindow()
	}
	chain, err := r.s.m.pg.TaskLLMProfiles(taskNum)
	if err != nil {
		return (agent.Config{}).CompactionWindow()
	}
	if len(chain) == 0 {
		// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：池内槽位的
		// 压缩窗口按该槽位选中的配置算（槽位不可用时用默认窗口）。
		if r.agentKey == "worker" {
			_, cfg, selected, err := r.workerPoolProvider()
			if selected {
				if err == nil {
					return cfg.CompactionWindow()
				}
				return (agent.Config{}).CompactionWindow()
			}
		}
		if _, cfg, ok := r.s.globalProvider(); ok {
			return cfg.CompactionWindow()
		}
		return (agent.Config{}).CompactionWindow()
	}
	minimum := 0
	for _, entry := range chain {
		if cfg, ok := r.s.loadProfileConfig(entry.ProfileID); ok {
			window := cfg.CompactionWindow()
			if minimum == 0 || window < minimum {
				minimum = window
			}
		}
	}
	if minimum == 0 {
		return (agent.Config{}).CompactionWindow()
	}
	return minimum
}

// agentBindingProvider resolves the profile a role is explicitly bound to
// (agents.llm_profile_id) — the highest-precedence level for task agents. ok=false
// when the role has no binding or the bound profile no longer builds, so callers
// fall through to the task chain. A bound profile stays exclusive unless
// llm_pool_bind_fallback is on, which is what poolForBinding encodes.
func (s *Server) agentBindingProvider(agentKey string) (llm.Provider, agent.Config, bool) {
	id := s.effectiveProfileForAgent(agentKey, nil)
	if id == nil {
		return nil, agent.Config{}, false
	}
	prov, cfg, ok := s.providerForProfile(*id)
	if !ok {
		return nil, agent.Config{}, false
	}
	return s.poolForBinding(*id, prov, cfg), cfg, true
}

// globalProvider returns the process-wide provider (persisted active profile or
// environment config) — the last resort once a role has neither a binding nor a
// task chain.
func (s *Server) globalProvider() (llm.Provider, agent.Config, bool) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if !s.llmOn || s.llmProv == nil {
		return nil, agent.Config{}, false
	}
	return s.llmProv, s.llmCfg, true
}

// taskRuntimeAvailable reports whether every listed role can resolve a provider
// under the runtime precedence in current(): the role's own binding first, then
// the task chain, then global. An exhausted chain is a hard stop for unbound
// roles rather than a silent fall through to global — same as current().
func (s *Server) taskRuntimeAvailable(t *Task, agentKeys ...string) bool {
	if t == nil || len(agentKeys) == 0 {
		return false
	}
	state := t.llmStateSnapshot()
	unboundReady := false
	if len(state.ProfileIDs) > 0 {
		if state.ActiveID != nil {
			_, _, unboundReady = s.providerForProfile(*state.ActiveID)
		}
	} else {
		_, _, unboundReady = s.globalProvider()
	}
	for _, key := range agentKeys {
		if _, _, ok := s.agentBindingProvider(key); ok {
			continue
		}
		// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：worker 走
		// 模型池时，"可用"要按每个槽位选中的配置逐个校验——任一槽位配置无效即视为
		// 未就绪（否则会带着坏配置起 worker）。
		if key == "worker" && len(state.ProfileIDs) == 0 && s.m != nil && s.m.pg != nil {
			poolReady, selected := true, false
			ids, err := s.workerPoolProfilesForTask(t)
			if err != nil {
				return false
			}
			for slot := 1; slot <= s.workerSlotsForTask(t); slot++ {
				id, present := workerPoolProfileID(ids, fmt.Sprintf("work#%d", slot))
				selected = selected || present
				if present {
					_, _, ok := s.providerForProfile(id)
					poolReady = poolReady && ok
				}
			}
			if selected {
				if !poolReady {
					return false
				}
				continue
			}
		}
		if !unboundReady {
			return false
		}
	}
	return true
}

func (s *Server) invalidateTaskAgents() {
	s.taskAgentMu.Lock()
	defer s.taskAgentMu.Unlock()
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B5）：先撤销本实例
	// 的发布资格，再清空 bundle，避免旧实例在重建后继续提交旧契约的交接。
	for _, bundle := range s.taskAgents {
		if bundle.pl != nil {
			bundle.pl.RevokeHandoff()
		}
	}
	// 实例撤销独立于任务/证据结算：即使 PG 无法确认围栏，本地发布者也已停止。
	if s.m != nil && s.m.pg != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := s.m.pg.InvalidateAllPlannerHandoffInstances(ctx); err != nil {
			log.Printf("[planner handoff] instance revocation was not confirmed: %v", err)
		}
		cancel()
	}
	s.taskAgents = map[string]*taskAgentBundle{}
}

func (s *Server) agentsForTask(t *Task) *taskAgentBundle {
	s.taskAgentMu.Lock()
	defer s.taskAgentMu.Unlock()
	if bundle := s.taskAgents[t.ID]; bundle != nil {
		return bundle
	}
	goalRuntime := &taskLLMRuntime{s: s, taskID: t.ID, agentKey: "goals"}
	plannerRuntime := &taskLLMRuntime{s: s, taskID: t.ID, agentKey: "planner"}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：池配置随 bundle
	// 快照一次；work#1 固定绑定该快照（新槽位 runtime 也复用同一份，避免槽位间查库漂移）。
	poolIDs, poolErr := s.m.workerPoolProfileIDs()
	workerRuntime := &taskLLMRuntime{
		s: s, taskID: t.ID, agentKey: "worker", workerSlot: "work#1",
		workerPoolIDs: poolIDs, workerPoolErr: poolErr, workerPoolPinned: true,
	}
	mainRuntime := &taskLLMRuntime{s: s, taskID: t.ID, agentKey: "mainagent"}
	tx := transcript.NewStore(filepath.Join(s.m.dir, "transcripts"))
	wk := s.newTaskWorker(workerRuntime, tx)
	// Ported from IcebergN2026/artex-ld@f89a374 server/task_llm.go（B2）：任务级 Worker 提示词快照。
	// B13（0.1.8 场景组件）：按任务类别启用组件渲染 worker 角色提示词片段。
	wk.SetTaskPromptOverride(func() string {
		return t.WorkerPromptOverride + scenarioPromptSuffix(s.m.pg, t.CategoryName, "worker")
	})
	// B13：worker 只渲染未禁用组件的提示词/专属工具。
	if keys, err := s.m.pg.GetTaskCategoryScenarioComponentsByName(t.CategoryName); err == nil {
		wk.SetScenarioComponents(keys)
	}
	pl := agent.NewPlanner(plannerRuntime, "task-router", s.m.dir, tx, plannerRuntime.CompactionWindow(), s.agentMaxTurns("planner"))
	pl.SetHandoffStore(s.m.pg)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B5）：把本实例登记为该
	// 任务的合法发布者；登记失败仍按既有图规划，只是该实例不能发布交接。
	taskID, taskErr := parseTaskID(t.ID)
	regCtx, regCancel := context.WithTimeout(context.Background(), 3*time.Second)
	if taskErr == nil {
		taskErr = s.m.pg.RegisterPlannerHandoffInstance(regCtx, taskID, t.Store.ID(), pl.HandoffInstanceID())
	}
	regCancel()
	if taskErr != nil {
		log.Printf("[planner handoff] task %s instance registration failed: %v", t.ID, taskErr)
	}
	pl.SetFindingRecorder(s.evidenceStore())
	pl.SetCompactionWindowResolver(plannerRuntime.CompactionWindow)
	pl.SetNonStreaming(plannerRuntime.nonStreaming)
	pl.SetMaxTokens(plannerRuntime.maxTokens)
	pl.SetNoaEnabled(s.m.NoaCompactionEnabled) // 实验功能:noa 上下文压缩(平台级开关,每 run 读)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B3）：收官终验的
	// 预算与档位签名（setting → agent.ReviewOptions；档位变化使旧复核结论失效）。
	pl.SetReviewOptions(s.completionReviewOptions)
	pl.SetReviewSignature(plannerRuntime.reviewSignature)
	pl.SetKillWork(s.engine.KillWork)
	pl.SetSteerWork(s.engine.SteerWork)
	pl.SetWorkerSlotsFn(func() int { return s.workerSlotsForTask(t) })
	// Ported from IcebergN2026/artex-ld@f89a374 server/task_llm.go（B1 审核闸门）：
	// 送审即唤醒审核轮；审核开关每轮现读任务字段（跟随 PATCH 实时生效）。
	pl.SetNotifyReview(func(int64) { s.wakeReviewRunner() })
	pl.SetReviewEnabled(func(int64) bool { return t.ReviewEnabled })
	// Ported from IcebergN2026/artex-ld@f89a374 server/task_llm.go（B2）：任务级提示词快照。
	pl.SetTaskPromptOverride(func() string {
		// B13（0.1.8 场景组件）：planner 角色提示词片段。
		return t.PlannerPromptOverride + scenarioPromptSuffix(s.m.pg, t.CategoryName, "planner")
	})
	// Ported from IcebergN2026/artex-ld@f89a374 server/task_llm.go（B3）：target_executor 校验。
	pl.SetExecutorChecker(s.checkExecutorKey)
	pl.SetProxy(s.m.ProxyAddr(), s.m.ProxyCACert())
	pl.SetWebSearch(s.webSearchFor("planner"))
	pl.SetConstraintInject(s.constraintInjectPlanner) // 操作约束注入 planner(可配置,默认开)
	// cold-digest §7: 冷节点后台压缩。引擎经权威解析器实际驱动的就是这套 per-task planner
	// (agentsForTask),Compactor 必须接在这里。走任务路由的 planner provider(§4:与 agent
	// 同模型,随任务 LLM 链解析),压缩用 Complete 一次性生成 body。
	pl.SetCompactor(agent.NewCompactor(plannerRuntime, "task-router"))
	main := agent.NewMainAgent(mainRuntime, "task-router", s.m.dir, tx, mainRuntime.CompactionWindow(), s.agentMaxTurns("mainagent"))
	main.SetFindingRecorder(s.evidenceStore())
	main.SetCompactionWindowResolver(mainRuntime.CompactionWindow)
	main.SetNonStreaming(mainRuntime.nonStreaming)
	main.SetMaxTokens(mainRuntime.maxTokens)
	main.SetNoaEnabled(s.m.NoaCompactionEnabled) // 实验功能:noa 上下文压缩(平台级开关,每 run 读)
	main.SetProxy(s.m.ProxyAddr(), s.m.ProxyCACert())
	main.SetWebSearch(s.webSearchFor("mainagent"))
	main.SetSteerWork(s.engine.SteerWork) // steer_work：人对运行中 work 实时纠偏
	bundle := &taskAgentBundle{
		runtime: goalRuntime, plannerRuntime: plannerRuntime, workerRuntime: workerRuntime,
		mainRuntime: mainRuntime, pl: pl, wk: wk, main: main,
		// Ported from sharenjun/ARTEX-main@cf084b8 server/task_llm.go（B6）：池配置与槽数
		// 快照（槽数在任务装配时定一次，与既有 workers 语义一致）。
		workerPoolIDs: poolIDs, workerPoolErr: poolErr, workerSlots: s.m.Workers(),
	}
	s.taskAgents[t.ID] = bundle
	return bundle
}

func (s *Server) syncTaskLLMState(pt *db.Task) {
	if pt == nil {
		return
	}
	id := fmt.Sprintf("%d", pt.ID)
	s.m.mu.Lock()
	if task := s.m.tasks[id]; task != nil {
		task.setLLMState(pt.LLMProfileID, pt.ActiveLLMProfileID, pt.LLMProfileIDs, pt.LLMChainRevision, pt.LLMFailoverState, pt.LLMFailoverReason)
		task.setLLMRotate(pt.LLMRotate)
	}
	s.m.mu.Unlock()
}

func (s *Server) emitTaskLLMTransition(t *Task, transition db.TaskLLMTransition, cause error) {
	if t == nil {
		return
	}
	previous := s.llmAuditProfile(transition.PreviousProfileID)
	var next *llmAuditProfile
	if transition.NextProfileID != nil {
		next = s.llmAuditProfile(*transition.NextProfileID)
	}
	mode := "automatic"
	kind := "llm_switch"
	summary := fmt.Sprintf("%s 额度不足", llmAuditProfileLabel(previous))
	if transition.NextProfileID != nil {
		summary += fmt.Sprintf("，后续调用切换到 %s", llmAuditProfileLabel(next))
	} else {
		mode = "exhausted"
		kind = "llm_failover"
		summary += "，配置链已耗尽"
	}
	metadata, _ := json.Marshal(llmActivityMetadata{LLMTransition: llmTransitionAudit{
		Mode: mode, Reason: cause.Error(), Previous: previous, Next: next,
	}})
	s.engine.emitActivity(t, db.Activity{Worker: "system", Kind: kind, IsError: transition.ChainExhausted, Summary: summary, Detail: cause.Error(), Metadata: metadata})
	log.Printf("[llm-failover] task %s: %s", t.ID, summary)
}

func (s *Server) llmAuditProfile(id int64) *llmAuditProfile {
	if id <= 0 || s.m == nil || s.m.pg == nil {
		return nil
	}
	p, err := s.m.pg.ProfileByID(id)
	if err != nil || p == nil {
		return &llmAuditProfile{ID: id, Name: fmt.Sprintf("配置 #%d", id)}
	}
	return &llmAuditProfile{ID: p.ID, Name: p.Name, Format: p.Format, Model: p.Model}
}

func llmAuditProfileLabel(profile *llmAuditProfile) string {
	if profile == nil {
		return "默认配置"
	}
	name := profile.Name
	if name == "" {
		name = fmt.Sprintf("配置 #%d", profile.ID)
	}
	detail := []string{}
	if profile.Format != "" {
		detail = append(detail, profile.Format)
	}
	if profile.Model != "" {
		detail = append(detail, profile.Model)
	}
	if len(detail) == 0 {
		return name
	}
	return fmt.Sprintf("%s（%s）", name, strings.Join(detail, " / "))
}

func sameOptionalID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (s *Server) emitManualTaskLLMSwitch(t *Task, previousID, nextID *int64) db.Activity {
	previous := (*llmAuditProfile)(nil)
	next := (*llmAuditProfile)(nil)
	if previousID != nil {
		previous = s.llmAuditProfile(*previousID)
	}
	if nextID != nil {
		next = s.llmAuditProfile(*nextID)
	}
	summary := fmt.Sprintf("用户手动将任务 LLM 从 %s 切换到 %s", llmAuditProfileLabel(previous), llmAuditProfileLabel(next))
	metadata, _ := json.Marshal(llmActivityMetadata{LLMTransition: llmTransitionAudit{
		Mode: "manual", Reason: "用户手动切换任务 LLM", Previous: previous, Next: next,
	}})
	return s.engine.emitActivity(t, db.Activity{Worker: "system", Kind: "llm_switch", Summary: summary, Detail: summary, Metadata: metadata})
}
