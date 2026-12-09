// 本仓库移植前的 Planner 交接简版读写（todos + 版本 CAS，写 planner_handoffs 的旧列）。
// B5 起由 GHOUL_PLANNER_HANDOFF=legacy 选用；默认走 db/planner_handoff.go 的 v2 协议。
// 旧列 version/todos/updated_at 一直保留（schema.sql 只做追加列，不删列），因此回退路径可用。
package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// PlannerHandoffOptions 返回保存/恢复两个开关（默认开，与本仓库移植前一致）。
func (d *DB) PlannerHandoffOptions() (save, restore bool) {
	return d.GetBool(PlannerHandoffSaveSetting, true), d.GetBool(PlannerHandoffRestoreSetting, true)
}

// LoadPlannerHandoffLegacy 读旧列并按 v2 结构返回（Content.Todos 承载旧 todos）。
func (d *DB) LoadPlannerHandoffLegacy(ctx context.Context, taskID int64) (*PlannerHandoff, error) {
	var out PlannerHandoff
	var raw []byte
	var updatedAt time.Time
	err := d.QueryRowContext(ctx, `SELECT task_id,version,todos,updated_at FROM planner_handoffs WHERE task_id=$1`, taskID).
		Scan(&out.TaskID, &out.Version, &raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var todos []PlannerHandoffTodo
	if err := json.Unmarshal(raw, &todos); err != nil {
		return nil, fmt.Errorf("decode planner handoff: %w", err)
	}
	out.Content = PlannerHandoffContent{FormatVersion: PlannerHandoffFormatVersion, Todos: todos}
	out.GeneratedAt, out.CommittedAt, out.CheckedAt = updatedAt, updatedAt, updatedAt
	return &out, nil
}

// SavePlannerHandoffLegacy 保持移植前的版本 CAS 语义（expected<=0 视为首次写入）。
func (d *DB) SavePlannerHandoffLegacy(ctx context.Context, taskID, expectedVersion int64, todos []PlannerHandoffTodo) (int64, error) {
	raw, err := json.Marshal(todos)
	if err != nil {
		return 0, err
	}
	if expectedVersion <= 0 {
		var version int64
		err := d.QueryRowContext(ctx, `
INSERT INTO planner_handoffs(task_id,version,todos,updated_at)
VALUES($1,1,$2,now())
ON CONFLICT(task_id) DO NOTHING
RETURNING version`, taskID, string(raw)).Scan(&version)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlannerHandoffConflict
		}
		return version, err
	}
	var version int64
	err = d.QueryRowContext(ctx, `
UPDATE planner_handoffs
SET version=version+1,todos=$3,updated_at=now()
WHERE task_id=$1 AND version=$2
RETURNING version`, taskID, expectedVersion, string(raw)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrPlannerHandoffConflict
	}
	return version, err
}

// legacyHandoffContent 把 v2 内容里的 todos 还原成旧列形状（回退写入时用）。
func legacyHandoffTodos(content PlannerHandoffContent) []PlannerHandoffTodo {
	return content.Todos
}
