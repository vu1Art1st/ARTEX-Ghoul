// Ported from IcebergN2026/artex-ld@f89a374 agent/tools.go（listTaskConstraints 工具，B2）
// 说明：源把该工具放在 agent/tools.go；本仓库共享文件只加不改，独立成文件。
package agent

import (
	"context"
	"encoding/json"

	actool "github.com/Autumn-27/norma/tool"
)

// ListConstraintsTool 暴露 list_task_constraints（供服务端按 agent 绑定装配）。
func (t *ToolSet) ListConstraintsTool() actool.CoreTool { return t.listTaskConstraints() }

// listTaskConstraints 只读列出本任务的操作约束（allow/deny，task_constraints 表）。
// 供跨任务只读委派：派生子任务前据此判断方向是否被明确禁止。
func (t *ToolSet) listTaskConstraints() actool.CoreTool {
	return t.readExpTool("list_task_constraints", "只读列出本任务的操作约束（allow/deny 列表，含来源 origin）。派生子任务或执行敏感行动前先读。",
		obj(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			if t.ts == nil {
				return actool.Errorf("任务上下文不可用"), nil
			}
			cs, err := t.ts.ListConstraints()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			list := make([]map[string]any, 0, len(cs))
			for _, c := range cs {
				list = append(list, map[string]any{"kind": c.Kind, "text": c.Text, "origin": c.Origin})
			}
			return jsonResult(map[string]any{"count": len(list), "constraints": list})
		})
}
