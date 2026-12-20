// B12（0.1.8 新特性重写，无源码）：反蜜罐资产排除 + 系统事实 + 调度硬约束（add_intent/DispatchFrontier/claimNext）。
// 设计依据：文章《反蜜罐思路落地（2）》§1.4 与《反蜜罐的一些思考（1）》§2.6：
// 安全收尾在同一事务写资产排除项 + 系统安全事实；排除只是自动调度禁令，不删除资产/历史事实/发现。
// host 模式没有 Sandbox 可冻结：只阻断当前调用并记录「无 Sandbox 可冻结」。
package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// HoneypotExclusionFactKind / Classification / Reason 是系统事实的固定语义。
const (
	HoneypotFactClassification = "suspected_honeypot"
	HoneypotFactReason         = "canary_exfiltration"
)

// TaskAssetExclusion 是一条资产排除记录。
type TaskAssetExclusion struct {
	TaskID        int64      `json:"task_id"`
	AssetID       int64      `json:"asset_id"`
	Reason        string     `json:"reason"`
	SourceEventID string     `json:"source_event_id"`
	CreatedBy     string     `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
}

// ExclusionFilterSQL 返回排除过滤片段（用于意图调度查询）；alias 可为空。
func exclusionFilterSQL(alias string) string {
	p := ""
	if alias != "" {
		p = alias + "."
	}
	// 覆盖两种资产挂载：exploration_anchors 关系表 + payload.asset_ids（planner 结构化方向）。
	return `NOT EXISTS (
  SELECT 1 FROM exploration_anchors ea
  JOIN tasks t ON t.exploration_id = ` + p + `exploration_id
  JOIN task_asset_exclusions ae ON ae.task_id=t.id AND ae.asset_id=ea.asset_id AND ae.revoked_at IS NULL
  WHERE ea.node_id = ` + p + `id
) AND NOT EXISTS (
  SELECT 1 FROM jsonb_array_elements_text(COALESCE(` + p + `payload->'asset_ids','[]'::jsonb)) ex(aid)
  JOIN tasks t ON t.exploration_id = ` + p + `exploration_id
  JOIN task_asset_exclusions ae ON ae.task_id=t.id AND ae.asset_id=ex.aid::bigint AND ae.revoked_at IS NULL
) AND NOT EXISTS (
  SELECT 1 FROM exploration_anchors ea
  JOIN tasks t ON t.exploration_id = ` + p + `exploration_id
  JOIN task_asset_budget b ON b.task_id=t.id AND b.asset_id=ea.asset_id AND (b.paused OR b.stopped)
  WHERE ea.node_id = ` + p + `id
) AND NOT EXISTS (
  SELECT 1 FROM jsonb_array_elements_text(COALESCE(` + p + `payload->'asset_ids','[]'::jsonb)) ex(aid)
  JOIN tasks t ON t.exploration_id = ` + p + `exploration_id
  JOIN task_asset_budget b ON b.task_id=t.id AND b.asset_id=ex.aid::bigint AND (b.paused OR b.stopped)
)`
}

// ExcludeTaskAsset 在同一事务写入资产排除项与系统安全事实（kind=fact，
// classification=suspected_honeypot，reason=canary_exfiltration，asset_excluded=true，retryable=false）。
func (d *DB) ExcludeTaskAsset(taskID, assetID, intentID int64, reason, sourceEventID, createdBy string) error {
	if taskID <= 0 || assetID <= 0 {
		return fmt.Errorf("task id and asset id are required")
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 幂等：已处于排除态时直接返回（不重复写系统事实）。
	var already bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_asset_exclusions WHERE task_id=$1 AND asset_id=$2 AND revoked_at IS NULL)`, taskID, assetID).Scan(&already); err != nil {
		return err
	}
	if already {
		return tx.Commit()
	}
	var expID int64
	if err := tx.QueryRow(`SELECT exploration_id FROM tasks WHERE id=$1 AND deleted_at IS NULL`, taskID).Scan(&expID); err != nil {
		if err == sql.ErrNoRows {
			return ErrTaskCategoryNotFound
		}
		return err
	}
	if _, err := tx.Exec(`
INSERT INTO task_asset_exclusions(task_id, asset_id, reason, source_event_id, created_by)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (task_id, asset_id) DO UPDATE SET
  reason=EXCLUDED.reason, source_event_id=EXCLUDED.source_event_id,
  created_by=EXCLUDED.created_by, revoked_at=NULL`, taskID, assetID, reason, sourceEventID, createdBy); err != nil {
		return err
	}
	payload := map[string]any{
		"summary":        fmt.Sprintf("资产 #%d 被标记为疑似蜜罐（%s），已排除自动执行，需人工复审", assetID, reason),
		"kind":           "asset_security_observation",
		"classification": HoneypotFactClassification,
		"reason":         HoneypotFactReason,
		"asset_id":       assetID,
		"intent_id":      intentID,
		"asset_excluded": true,
		"retryable":      false,
		"source_event_id": sourceEventID,
		"detail":         "host 模式：已阻断当前调用并记录系统事实；无 Sandbox 可冻结",
	}
	raw, _ := json.Marshal(payload)
	if _, err := tx.Exec(`INSERT INTO exploration_nodes(exploration_id, kind, payload, priority, state, origin, owner)
VALUES ($1, 'fact', $2::jsonb, 0, 'confirmed', 'system/guard', 'system/guard')`, expID, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

// RevokeTaskAssetExclusion 撤销一条资产排除（不删除事实/资产）。
func (d *DB) RevokeTaskAssetExclusion(taskID, assetID int64, by string) error {
	_, err := d.Exec(`UPDATE task_asset_exclusions SET revoked_at=now(), created_by=created_by||'' WHERE task_id=$1 AND asset_id=$2 AND revoked_at IS NULL`, taskID, assetID)
	return err
}

// IsTaskAssetExcluded 报告某资产在任务内是否处于排除态。
func (d *DB) IsTaskAssetExcluded(taskID, assetID int64) (bool, error) {
	var exists bool
	err := d.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_asset_exclusions WHERE task_id=$1 AND asset_id=$2 AND revoked_at IS NULL)`, taskID, assetID).Scan(&exists)
	return exists, err
}

// ExcludedAssetIDs 返回本探索所属任务当前被排除（蜜罐排除或预算暂停/停止）的资产 id 集合。
func (s *ExplorationStore) ExcludedAssetIDs() (map[int64]bool, error) {
	rows, err := s.db.Query(`SELECT ae.asset_id FROM task_asset_exclusions ae
JOIN tasks t ON t.id=ae.task_id WHERE t.exploration_id=$1 AND ae.revoked_at IS NULL
UNION
SELECT b.asset_id FROM task_asset_budget b
JOIN tasks t ON t.id=b.task_id WHERE t.exploration_id=$1 AND (b.paused OR b.stopped)`, s.expID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// IntentAssetIDs 返回意图绑定的资产 id（exploration_anchors 关系 + payload.asset_ids 双来源去重）。
func (d *DB) IntentAssetIDs(intentID int64) ([]int64, error) {
	rows, err := d.Query(`SELECT DISTINCT aid FROM (
  SELECT asset_id AS aid FROM exploration_anchors WHERE node_id=$1
  UNION
  SELECT aid::bigint FROM exploration_nodes n,
         jsonb_array_elements_text(COALESCE(n.payload->'asset_ids','[]'::jsonb)) aid
  WHERE n.id=$1
) x ORDER BY aid`, intentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
