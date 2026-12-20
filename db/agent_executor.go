// Ported from IcebergN2026/artex-ld@f89a374 db/config.go（B3 executor_key / planner_controlled 数据层）
// 说明：Agent 结构字段追加在 db/config.go；查询/更新方法独立成文件。
package db

import (
	"database/sql"
	"fmt"
	"regexp"
)

// GetAgentByExecutorKey 按 executor_key 找 agent（不存在/空返回 nil,nil）。
func (d *DB) GetAgentByExecutorKey(key string) (*Agent, error) {
	if key == "" {
		return nil, nil
	}
	a, err := scanAgent(d.QueryRow(`SELECT `+agentCols+` FROM agents WHERE executor_key=$1`, key))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

// CheckExecutorKey 校验一个 executor_key 是否对应当前启用的非内置自定义 Agent。
func (d *DB) CheckExecutorKey(key string) error {
	a, err := d.GetAgentByExecutorKey(key)
	if err != nil {
		return err
	}
	if a == nil {
		return fmt.Errorf("执行器标识 %q 未注册", key)
	}
	if !a.Enabled {
		return fmt.Errorf("执行器 %q 所属 agent 已禁用", key)
	}
	if a.Builtin {
		return fmt.Errorf("内置 agent 不能作为自定义执行器（executor_key 只面向自定义 agent）")
	}
	return nil
}

// SetAgentExecutorKey 更新/清除 agent 的执行器标识。
// 内置 agent 禁止设置（空串清除视为空操作）；格式与 DB CHECK 约束同款。
var executorKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func (d *DB) SetAgentExecutorKey(agentKey, executorKey string) error {
	if executorKey != "" && !executorKeyRe.MatchString(executorKey) {
		return fmt.Errorf("executor_key 格式非法（小写蛇形，字母开头）: %q", executorKey)
	}
	var builtin bool
	switch err := d.QueryRow(`SELECT builtin FROM agents WHERE key=$1`, agentKey).Scan(&builtin); {
	case err == sql.ErrNoRows:
		return fmt.Errorf("agent %q 不存在", agentKey)
	case err != nil:
		return err
	}
	if builtin {
		if executorKey != "" {
			return fmt.Errorf("内置 agent 不能声明 executor_key（executor_key 只面向自定义 agent）")
		}
		return nil
	}
	res, err := d.Exec(`UPDATE agents SET executor_key=NULLIF($2,'') WHERE key=$1 AND builtin=false`, agentKey, executorKey)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %q 不存在或是内置 agent（内置 agent 不可设置 executor_key）", agentKey)
	}
	return nil
}

// SetAgentPlannerControlled 更新 agent 的全局 Planner 门控开关（内置禁止）。
func (d *DB) SetAgentPlannerControlled(agentKey string, on bool) error {
	res, err := d.Exec(`UPDATE agents SET planner_controlled=$2 WHERE key=$1 AND builtin=false`, agentKey, on)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %q 不存在或是内置 agent（内置 agent 不可修改 planner_controlled）", agentKey)
	}
	return nil
}
