// Ported from IcebergN2026/artex-ld@f89a374 db/exploration.go（B3 执行器意图查询块）
// 说明：本仓库共享文件只加不改，执行器路由相关查询独立成文件。
package db

import (
	"fmt"
)

// customExecutorCols 生成自定义执行器过滤片段：payload.executor 非空且非 review。
// 用于区分「由自定义 agent 执行的意图」与「默认 worker 执行的意图」以及「人工审核意图」。
// alias 为空时不加表前缀（单表查询）；非空时自动附加 "alias." 前缀（JOIN 查询用）。
func customExecutorCols(alias string) string {
	p := ""
	if alias != "" {
		p = alias + "."
	}
	return `COALESCE(` + p + `payload->>'executor','') NOT IN ('','review')`
}

// executorDispatchProposedCols 生成待分派 proposed 过滤片段（含空 executor，
// 使畸形 proposed 也能被领取后直接 blocked，而不是永久僵尸）。
// 设计要点：COALESCE(...,”)<>'review' 同时匹配「有自定义 executor」和「无 executor」，
// 确保空 executor 的 proposed 不会被永久滞留——它会被 exec:<unassigned> 领取并快速 blocked。
func executorDispatchProposedCols(alias string) string {
	p := ""
	if alias != "" {
		p = alias + "."
	}
	return p + `kind='intent' AND ` + p + `state='proposed' AND COALESCE(` + p + `payload->>'executor','')<>'review'`
}

// assignedIntentCols 生成有效自定义待执行意图过滤片段（非空 executor 且非 review）。
// 仅表示「已明确指定执行器、等待领取」的意图，供 planner 去重和心跳抑制使用。
// 与 executorDispatchProposedCols 的区别：排除了空 executor 的畸形 proposed。
func assignedIntentCols(alias string) string {
	return executorDispatchProposedCols(alias) + ` AND ` + customExecutorCols(alias)
}

// queuedIntentStateExpr 生成恢复待执行状态的 SQL 表达式：
// 有自定义 executor 或 owner='exec:<unassigned>' 时回 proposed，否则回 open。
// 所有批量恢复语句（ResetRunningIntents/ReopenIntent/ReopenBlockedIntents 等）共用此表达式，
// 保证恢复语义一致：custom 意图永远回到 proposed 等待原执行器，不会被默认 worker 错误领取。
// owner 在表达式求值后再清空（SQL 的 SET 子句顺序保证）。
func queuedIntentStateExpr(alias string) string {
	p := ""
	if alias != "" {
		p = alias + "."
	}
	return `CASE WHEN ` + customExecutorCols(alias) + ` OR ` + p + `owner='exec:<unassigned>' THEN 'proposed' ELSE 'open' END`
}

// DispatchFrontier 返回可分派的意图列表：open + custom proposed（排除 review proposed）。
// 与 Frontier() 的区别：Frontier 只返回 open（默认 worker 池专用），
// DispatchFrontier  additionally 包含 custom proposed（自定义执行器待领取）。
// 统一 ORDER BY priority DESC, id ASC，保证高优先级意图先被领取、同优先级按创建顺序 FIFO。
// review proposed（executor='review'）被明确排除，永不进入执行分派流程。
func (s *ExplorationStore) DispatchFrontier(limit int) ([]*Node, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT `+nodeCols+` FROM exploration_nodes
WHERE exploration_id=$1 AND (state='open' OR `+executorDispatchProposedCols("")+`)
  AND `+exclusionFilterSQL("")+`
ORDER BY priority DESC, id ASC LIMIT $2`, s.expID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

// ClaimExecutorIntent 原子领取一条 open 或 proposed 意图，将其状态置为 running 并记录执行者 owner。
// 与 ClaimIntent 的区别：ClaimIntent 只认 open（默认 worker 池），
// ClaimExecutorIntent 支持 open/proposed 两种起始状态，且通过 executorKey 匹配确保只有指定的执行器能领取。
// expectedState 仅允许 open/proposed；非空 key 必须非 review（防止人工审核意图被执行器领取）；
// 空 key 仅允许 proposed（对应 exec:<unassigned> 场景，领取后由 runIntent 直接 blocked）。
// SQL 同时匹配 id/exploration_id/kind/state/executor，任何不匹配返回 (false, nil) 表示领取失败。
// 并发安全：通过数据库行级 CAS 保证同一时刻只有一个执行器能成功领取。
func (s *ExplorationStore) ClaimExecutorIntent(id int64, expectedState, executorKey, owner string) (bool, error) {
	if expectedState != "open" && expectedState != "proposed" {
		return false, fmt.Errorf("invalid expectedState %q", expectedState)
	}
	if executorKey == "review" {
		return false, fmt.Errorf("review executor cannot be claimed")
	}
	if executorKey == "" && expectedState != "proposed" {
		return false, fmt.Errorf("empty executor only allowed for proposed")
	}
	res, err := s.db.Exec(`UPDATE exploration_nodes SET state='running', owner=$1
WHERE id=$2 AND exploration_id=$3 AND kind='intent' AND state=$4
  AND COALESCE(payload->>'executor','')=$5
  AND `+exclusionFilterSQL("")+``, owner, id, s.expID, expectedState, executorKey)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// AssignedIntents lists valid custom-executor proposed intents (non-empty executor, not review).
func (s *ExplorationStore) AssignedIntents(limit int) ([]*Node, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT `+nodeCols+` FROM exploration_nodes
WHERE exploration_id=$1 AND `+assignedIntentCols("")+`
ORDER BY priority DESC, id ASC LIMIT $2`, s.expID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

// HasAssignedIntent reports whether any valid custom-executor proposed intent exists.
func (s *ExplorationStore) HasAssignedIntent() (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM exploration_nodes
WHERE exploration_id=$1 AND `+assignedIntentCols("")+`)`, s.expID).Scan(&exists)
	return exists, err
}

// HasExecutorDispatchWork reports whether there is work that requires an executor:
// open/running custom intents, or any dispatchable proposed intent (including empty executor).
// Plain default open intents do not count.
func (s *ExplorationStore) HasExecutorDispatchWork() (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM exploration_nodes
WHERE exploration_id=$1 AND kind='intent' AND (
  (state IN ('open','running') AND `+customExecutorCols("")+`)
  OR `+executorDispatchProposedCols("")+`
))`, s.expID).Scan(&exists)
	return exists, err
}

// HasPendingUncontrolledCustomIntent 是「不受 Planner 控制」意图的单一门控查询（全局权威语义）：
// kind='intent'、payload.executor 非空且非 'review'、且该执行器 Agent 的当前配置
// planner_controlled=false（LEFT JOIN agents a ON a.executor_key=payload->>'executor'；
// Agent 缺失按默认 true 即不受门控），state 未达放行终态（done 放行；deleted/物理删除无行即放行）。
// 不再匹配 origin 或 payload.planner_policy 快照——Agent 当前配置即时生效，已有 intent 也按当前配置判定。
// proposed/open/running/paused/stopped/blocked/exhausted 一律视为 pending ⇒ true。
// 多条匹配 intent 时任一未放行即 true；Agent 开关切换立即反映到本查询。
func (s *ExplorationStore) HasPendingUncontrolledCustomIntent() (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM exploration_nodes
LEFT JOIN agents a ON a.executor_key=exploration_nodes.payload->>'executor'
WHERE exploration_id=$1 AND kind='intent'
  AND COALESCE(payload->>'executor','') NOT IN ('','review')
  AND COALESCE(a.planner_controlled,true)=false
  AND state NOT IN ('done','deleted'))`, s.expID).Scan(&exists)
	return exists, err
}

// HasCustomExecutorIntentActive 报告指定自定义执行器是否仍有活动中的意图：
// kind='intent'、payload.executor=executorKey（非空且非 review）、state IN ('proposed','open','running','paused')。
// 不限制 origin、不读 payload.planner_policy 或 agents 配置——只回答「该 executor 的 custom 阶段是否还没结束」。
// 多条匹配时任一 active 即 true；done/blocked/exhausted/stopped/deleted（含软删无行）= false；
// 其他 executor 的意图不影响本查询。executorKey 为空或 'review' 时恒 false。
func (s *ExplorationStore) HasCustomExecutorIntentActive(executorKey string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM exploration_nodes
WHERE exploration_id=$1 AND kind='intent'
  AND $2 NOT IN ('','review')
  AND COALESCE(payload->>'executor','')=$2
  AND state IN ('proposed','open','running','paused'))`, s.expID, executorKey).Scan(&exists)
	return exists, err
}

