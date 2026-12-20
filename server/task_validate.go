// Ported from IcebergN2026/artex-ld@f89a374 server/task_validate.go（B2）
// 说明：本批移植建任务快照链需要的默认提示词读取与 worker_count 校验；
// validatePreAgent（pre_agent / executor_key）属 B3，届时再移植。
package server

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// errWorkerCountOutOfRange 是 validateWorkerCount 的哨兵错误：worker_count 越界。
var errWorkerCountOutOfRange = errors.New("worker_count out of range")

// errPreAgentUnavailable 是 validatePreAgent 的哨兵错误：pre_agent（executor_key）不可用。
var errPreAgentUnavailable = errors.New("pre_agent unavailable")

// validatePreAgent 判定 pre_agent（executor_key）是否可用：须为已启用且非内置的自定义 agent。
func validatePreAgent(pg *db.DB, key string) error {
	if key == "" {
		return nil
	}
	ea, err := pg.GetAgentByExecutorKey(key)
	if err != nil || ea == nil || !ea.Enabled || ea.Builtin {
		return errPreAgentUnavailable
	}
	return nil
}

// normalizeSourceTaskIDs 解析/去重/校验关联任务 id 列表（HTTP 建任务与 spawn_task 同款规则）。
func normalizeSourceTaskIDs(raw []string, exists func(id int64) bool) ([]int64, error) {
	if len(raw) > db.MaxTaskSourceCount {
		return nil, fmt.Errorf("关联任务最多选择 %d 个", db.MaxTaskSourceCount)
	}
	ids := make([]int64, 0, len(raw))
	seen := map[int64]bool{}
	for _, r := range raw {
		id, err := strconv.ParseInt(strings.TrimSpace(r), 10, 64)
		if err != nil || id <= 0 || seen[id] {
			return nil, fmt.Errorf("关联任务 id 无效或重复")
		}
		if !exists(id) {
			return nil, fmt.Errorf("关联任务 #%d 不存在", id)
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// validateWorkerCount 判定 worker_count 是否合法（0~16；0=跟随全局）。
// 注意：本仓库既有任务级并发上限为 50（db.MaxTaskWorkerCount）；该 helper 仅用于
// 保持源的建任务校验口径（0~16），不改变既有 PATCH worker_count 的 0~50 校验。
func validateWorkerCount(n int) error {
	if n < 0 || n > 16 {
		return errWorkerCountOutOfRange
	}
	return nil
}

// defaultPlannerPrompt 读取默认 planner 模板正文快照。
func defaultPlannerPrompt(pg *db.DB) (string, error) {
	return pg.DefaultPlannerTemplateBody()
}

// defaultWorkerPrompt 读取默认 worker 模板正文快照。
func defaultWorkerPrompt(pg *db.DB) (string, error) {
	return pg.DefaultWorkerTemplateBody()
}
