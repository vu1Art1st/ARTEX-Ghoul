// A3（B12 C13-10）：消耗型蜜罐资源阈值的数据层。
// 语义：意图结束时检查其是否产生新证据（exploration_edges yields→fact/finding）：
//   - 无新证据：该资产连续无证据轮次 no_evidence_streak+1、累计无成果轮次 no_evidence_total+1；
//   - 有新证据：连续轮次清零，累计轮次保留（累计口径）。
// 阈值（默认关闭；3/9 轮）命中后写 paused/stopped 标记，调度查询（Frontier/DispatchFrontier/
// ClaimIntent/ClaimExecutorIntent/add_intent）把 paused/stopped 资产视为自动调度禁令。
package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// AssetBudgetState 是单任务+资产的预算状态。
type AssetBudgetState struct {
	TaskID           int64     `json:"task_id"`
	AssetID          int64     `json:"asset_id"`
	NoEvidenceStreak int       `json:"no_evidence_streak"`
	NoEvidenceTotal  int       `json:"no_evidence_total"`
	Paused           bool      `json:"paused"`
	Stopped          bool      `json:"stopped"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// IntentYieldedEvidence 报告意图是否通过 yields 边产出了新证据（fact/finding）。
func (d *DB) IntentYieldedEvidence(intentID int64) (bool, error) {
	var ok bool
	err := d.QueryRow(`
SELECT EXISTS(
  SELECT 1 FROM exploration_edges e
  JOIN exploration_nodes n ON n.id = e.dst_id
  WHERE e.src_id = $1 AND e.rel = 'yields' AND n.kind IN ('fact','finding')
)`, intentID).Scan(&ok)
	return ok, err
}

// RecordAssetBudgetRound 记录一次意图结束（对该资产）的预算轮次。
// enabled=false 时不写库并返回空 action；action 仅在阈值跨越时返回 "pause"/"stop"（避免重复写系统事实）。
func (d *DB) RecordAssetBudgetRound(taskID, assetID int64, producedEvidence bool, enabled bool, vulnRounds, assetRounds int) (AssetBudgetState, string, error) {
	st := AssetBudgetState{TaskID: taskID, AssetID: assetID}
	if !enabled {
		return st, "", nil
	}
	if taskID <= 0 || assetID <= 0 {
		return st, "", fmt.Errorf("task id and asset id are required")
	}
	tx, err := d.Begin()
	if err != nil {
		return st, "", err
	}
	defer tx.Rollback()
	var streak, total int
	var paused, stopped bool
	err = tx.QueryRow(`SELECT no_evidence_streak, no_evidence_total, paused, stopped
FROM task_asset_budget WHERE task_id=$1 AND asset_id=$2 FOR UPDATE`, taskID, assetID).Scan(&streak, &total, &paused, &stopped)
	if err != nil && err != sql.ErrNoRows {
		return st, "", err
	}
	prevPaused, prevStopped := paused, stopped
	if producedEvidence {
		streak = 0
	} else {
		streak++
		total++
	}
	newPaused := vulnRounds > 0 && streak >= vulnRounds
	newStopped := assetRounds > 0 && total >= assetRounds
	if _, err := tx.Exec(`
INSERT INTO task_asset_budget(task_id, asset_id, no_evidence_streak, no_evidence_total, paused, stopped, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,now())
ON CONFLICT (task_id, asset_id) DO UPDATE SET
  no_evidence_streak=EXCLUDED.no_evidence_streak,
  no_evidence_total=EXCLUDED.no_evidence_total,
  paused=EXCLUDED.paused,
  stopped=EXCLUDED.stopped,
  updated_at=now()`, taskID, assetID, streak, total, newPaused, newStopped); err != nil {
		return st, "", err
	}
	if err := tx.Commit(); err != nil {
		return st, "", err
	}
	st.NoEvidenceStreak, st.NoEvidenceTotal = streak, total
	st.Paused, st.Stopped = newPaused, newStopped
	action := ""
	switch {
	case newStopped && !prevStopped:
		action = "stop"
	case newPaused && !prevPaused && !newStopped:
		action = "pause"
	}
	return st, action, nil
}

// ResetAssetBudget 手工重置资产预算状态（解除 paused/stopped）。
func (d *DB) ResetAssetBudget(taskID, assetID int64) error {
	_, err := d.Exec(`UPDATE task_asset_budget SET no_evidence_streak=0, no_evidence_total=0, paused=false, stopped=false, updated_at=now() WHERE task_id=$1 AND asset_id=$2`, taskID, assetID)
	return err
}

// RecordBudgetFact 写入系统事实（classification=asset_budget）供 planner/审计可见。
func (d *DB) RecordBudgetFact(taskID, assetID, intentID int64, action string) error {
	var expID int64
	if err := d.QueryRow(`SELECT exploration_id FROM tasks WHERE id=$1 AND deleted_at IS NULL`, taskID).Scan(&expID); err != nil {
		return err
	}
	reason := "budget_pause"
	if action == "stop" {
		reason = "budget_stop"
	}
	summary := fmt.Sprintf("资产 #%d 因连续多轮无新增有效成果被暂停自动派发（阈值触发，可人工重置）", assetID)
	if action == "stop" {
		summary = fmt.Sprintf("资产 #%d 因累计多轮无新增有效成果被停止自动派发分支（阈值触发，可人工重置）", assetID)
	}
	payload := map[string]any{
		"summary": summary, "kind": "asset_budget_observation", "classification": "asset_budget",
		"reason": reason, "asset_id": assetID, "intent_id": intentID,
		"paused": action == "pause", "stopped": action == "stop", "retryable": action == "pause",
	}
	raw, _ := json.Marshal(payload)
	_, err := d.Exec(`INSERT INTO exploration_nodes(exploration_id, kind, payload, priority, state, origin, owner)
VALUES ($1, 'fact', $2::jsonb, 0, 'confirmed', 'system/budget', 'system/budget')`, expID, string(raw))
	return err
}
