// Ported from IcebergN2026/artex-ld@f89a374 server/engine.go（B3 自定义执行器分派/路由块）
// 说明：源把以下函数写在 server/engine.go；本仓库共享文件只加不改，独立成文件，
// 由 Engine.Run / runIntent 的少量 hook 调用。差异：源用 xlog（本仓库 B8 才移植，这里用 log）。
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"runtime/debug"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
)

// executorKeyForIntent 读取意图 payload.executor；空或 review 返回空串。
func executorKeyForIntent(intent *db.Node) string {
	if intent == nil {
		return ""
	}
	var p map[string]any
	_ = json.Unmarshal(intent.Payload, &p)
	ex, _ := p["executor"].(string)
	if ex == "" || ex == "review" {
		return ""
	}
	return ex
}

// queuedIntentState 恢复待执行状态：有自定义 executor 或 owner='exec:<unassigned>' 时回 proposed，
// 否则回 open（custom 意图永远回到等待原执行器的 proposed，不被默认 worker 误领）。
func queuedIntentState(intent *db.Node) string {
	if intent != nil {
		if executorKeyForIntent(intent) != "" || intent.Owner == "exec:<unassigned>" {
			return "proposed"
		}
	}
	return "open"
}

func llmProfileOrZero(id *int64) int64 {
	if id != nil {
		return *id
	}
	return 0
}

// resolveExecutor 解析并校验自定义执行器：必须是启用的非内置、声明了 executor_key 的 agent。
func (e *Engine) resolveExecutor(key string) (*db.Agent, error) {
	if e.m == nil || e.m.pg == nil {
		return nil, fmt.Errorf("数据库不可用")
	}
	if err := e.m.pg.CheckExecutorKey(key); err != nil {
		return nil, err
	}
	a, err := e.m.pg.GetAgentByExecutorKey(key)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("执行器 %q 未注册", key)
	}
	return a, nil
}

// CanDispatch 判断任务是否可以分派执行器工作：
//   - ReadyFor(t)=true：默认 planner/worker LLM 已就绪，走原逻辑。
//   - HasExecutorDispatchWork()=true：存在 custom open/proposed/running 工作，
//     即使默认 worker 不可用（无全局 LLM），也应允许任务启动并占一个并发槽。
func (e *Engine) CanDispatch(t *Task) bool {
	if e.ReadyFor(t) {
		return true
	}
	ok, err := t.Store.HasExecutorDispatchWork()
	return err == nil && ok
}

// customExecutorProvider 取执行器 agent 的 LLM：agent 绑定 profile → 全局激活 profile。
func (e *Engine) customExecutorProvider(a *db.Agent) llm.Provider {
	if e.providerFn == nil || e.m == nil || e.m.pg == nil {
		return nil
	}
	id := int64(0)
	if a != nil && a.LLMProfileID != nil {
		id = *a.LLMProfileID
	}
	if id <= 0 {
		if dp, err := e.m.pg.ActiveProfile(); err == nil && dp != nil {
			id = dp.ID
		}
	}
	if id <= 0 {
		return nil
	}
	prov, _, ok := e.providerFn(id)
	if !ok {
		return nil
	}
	return prov
}

// runCustomExecutorSafely 包装 agent.RunCustomExecutor，提供安全边界：
// nil Agent / nil Provider / panic → boundaryError=true，由 runIntent 写错误结果并快速 blocked。
func runCustomExecutorSafely(ctx context.Context, cfg agent.CustomExecutorConfig) (reason harness.TerminalReason, wrote agent.WriteCounts, err error, boundaryError bool) {
	if cfg.Agent == nil {
		return reason, wrote, fmt.Errorf("自定义执行器 agent 为空"), true
	}
	if cfg.Provider == nil {
		return reason, wrote, fmt.Errorf("没有可用的 LLM 配置"), true
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[executor] 自定义执行器 panic: %v\n%s", r, debug.Stack())
			err = fmt.Errorf("自定义执行器 panic: %v", r)
			boundaryError = true
		}
	}()
	reason, wrote, err = agent.RunCustomExecutor(ctx, cfg)
	return reason, wrote, err, false
}

// hasOnTaskCreateTrigger 报告该执行器 agent 是否配置了 on_task_create 触发器（对话型接管）。
// 与源的差异：本仓库 B3 尚未移植 on_task_create 触发器（属 C3-7 的既有触发器扩展），
// 恒返回 false，custom 阶段一律由 customExecutorLoop 执行。
func (e *Engine) hasOnTaskCreateTrigger(executorKey string) bool { return false }

// waitForCustomExecutorSettled 在 on_task_create 对话接管时等待其完成；本批无该触发器，
// 恒 false（没有可确认的领取结果，不启动默认 Worker）。
func (e *Engine) waitForCustomExecutorSettled(ctx context.Context, t *Task) bool { return false }

// customExecutorLoop 只向自定义 Agent 提供匹配的候选 intent。
// 真正的 proposed/open → running 由 Agent 调用 claim_executor_intent 工具完成。
// 返回 true 仅表示 Agent 至少成功领取并执行过一条 intent；无匹配退出时返回 false。
func (e *Engine) customExecutorLoop(ctx context.Context, t *Task) bool {
	executorKey := t.PreAgent
	claimedAny := false
	for {
		select {
		case <-ctx.Done():
			return claimedAny
		default:
		}
		if e.IsDeleting(t.ID) || e.isSettling(t.ID) || isTerminalStatus(e.m.TaskStatus(t.ID)) {
			return claimedAny
		}
		active, err := t.Store.HasCustomExecutorIntentActive(executorKey)
		if err != nil {
			log.Printf("[executor] task %s 查询 %q 活动 intent 失败: %v", t.ID, executorKey, err)
			if sleepCtx(ctx, 800*time.Millisecond) {
				return claimedAny
			}
			continue
		}
		if !active {
			return claimedAny
		}
		if e.IsPaused(t.ID) {
			if sleepCtx(ctx, 800*time.Millisecond) {
				return claimedAny
			}
			continue
		}
		if !e.beginTaskOperation(t.ID) {
			return claimedAny
		}
		intent, executionName := e.nextExecutorCandidate(t, executorKey)
		if intent == nil {
			e.decInflight(t.ID)
			if sleepCtx(ctx, 800*time.Millisecond) {
				return claimedAny
			}
			continue
		}
		log.Printf("[executor %s] task %s 启动 Agent 自领 intent #%d（当前状态 %s）", executionName, t.ID, intent.ID, intent.State)
		claimed := e.runIntent(ctx, t, executionName, nil, intent, "", "")
		e.decInflight(t.ID)
		if !claimed {
			return false // Agent 无匹配退出：保持 proposed，不启动默认 Worker。
		}
		claimedAny = true
	}
}

// nextExecutorCandidate 只选择匹配 intent，不修改状态或 owner。
func (e *Engine) nextExecutorCandidate(t *Task, executorKey string) (*db.Node, string) {
	fr, err := t.Store.DispatchFrontier(20)
	if err != nil {
		log.Printf("[executor] task %s 查询候选 intent 失败: %v", t.ID, err)
		return nil, ""
	}
	for _, in := range fr {
		if executorKeyForIntent(in) == executorKey {
			return in, "exec:" + executorKey
		}
	}
	return nil, ""
}

// checkExecutorKey 拒绝未注册、已禁用或内置的建议执行器（内部复用 engine.resolveExecutor）。
func (s *Server) checkExecutorKey(key string) error {
	_, err := s.engine.resolveExecutor(key)
	return err
}
