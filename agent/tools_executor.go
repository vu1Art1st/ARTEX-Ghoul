// Ported from IcebergN2026/artex-ld@f89a374 agent/tools_intent.go（claim_executor_intent）与 agent/tools_insert.go（CustomExecutorTools）
// 说明：B1 移植 tools_intent.go 时按批次范围拆出 claim_executor_intent；B3 在此恢复。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

// CustomExecutorTools 在 Worker 工具底座上增加自定义执行器的查询与领取能力。
// 默认 Worker 不注入这些工具，避免普通 Worker 绕过既有调度路径。
func (t *ToolSet) CustomExecutorTools() []actool.CoreTool {
	return append(t.WorkerTools(), t.listIntents(), t.claimExecutorIntent())
}

// claimExecutorIntent 让当前自定义执行器直接领取一条匹配的 intent。
// executor_key 只从 ToolSet.worker 的服务端身份派生，模型不能指定其他执行器。
// 同一个 CAS 同时完成 proposed/open → running 和 owner=exec:<key>，确保不会重复领取。
func (t *ToolSet) claimExecutorIntent() actool.CoreTool {
	return t.writeExpTool("claim_executor_intent",
		"【自定义执行器领取】把一条 proposed/open 且 payload.executor 与当前 Agent executor_key 完全匹配的 intent 原子改为 running。只能由声明了 executor_key 的自定义 Agent 或其内部 exec:<key> 身份调用；不经过默认 Worker。返回 {claimed,state,owner,intent_id,reason}。重复领取、executor 不匹配或状态已变化均返回 claimed=false，不修改原 intent。",
		obj(map[string]any{
			"intent_id": idp("要领取的探索意图 id（先用 list_intents 查询）"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			executorKey := ""
			if strings.HasPrefix(t.worker, "exec:") {
				executorKey = strings.TrimPrefix(t.worker, "exec:")
			} else {
				if t.worker == "" || t.checkExecutor == nil {
					return actool.Errorf("仅自定义执行器可以调用 claim_executor_intent"), nil
				}
				if err := t.checkExecutor(t.worker); err != nil {
					return actool.Errorf(fmt.Sprintf("当前 Agent 不是有效的自定义执行器：%v", err)), nil
				}
				executorKey = t.worker
			}
			var req struct {
				IntentID int64 `json:"intent_id"`
			}
			if err := json.Unmarshal(in, &req); err != nil {
				return actool.Errorf(fmt.Sprintf("invalid input: %v", err)), nil
			}
			if req.IntentID <= 0 {
				return actool.Errorf("intent_id 必填且必须为正整数"), nil
			}
			n, err := t.ts.GetNode(req.IntentID)
			if err != nil {
				return actool.Result{}, err
			}
			if n == nil {
				return jsonResult(map[string]any{"claimed": false, "reason": "intent 不存在或已删除"})
			}
			if n.State != "proposed" && n.State != "open" {
				return jsonResult(map[string]any{"claimed": false, "reason": "intent 当前不是 proposed/open", "state": n.State})
			}
			var payload map[string]any
			if err := json.Unmarshal(n.Payload, &payload); err != nil {
				return jsonResult(map[string]any{"claimed": false, "reason": "intent payload.executor 无效"})
			}
			executor, _ := payload["executor"].(string)
			if executor == "" || executor == "review" || executor != executorKey {
				return jsonResult(map[string]any{"claimed": false, "reason": "payload.executor 与当前执行器不匹配", "expected_executor": executorKey, "actual_executor": executor})
			}
			owner := "exec:" + executorKey
			claimed, err := t.ts.ClaimExecutorIntent(n.ID, n.State, executorKey, owner)
			if err != nil {
				return actool.Result{}, err
			}
			if !claimed {
				return jsonResult(map[string]any{"claimed": false, "reason": "领取冲突：状态或 executor 已变化"})
			}
			log.Printf("[executor] %s 通过 claim_executor_intent 领取 intent #%d：%s → running", t.worker, n.ID, n.State)
			return jsonResult(map[string]any{
				"claimed": true, "intent_id": n.ID, "state": "running", "owner": owner,
			})
		})
}
