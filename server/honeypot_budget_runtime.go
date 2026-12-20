// A3（B12 C13-10）：消耗型蜜罐资源阈值的引擎接线（默认关闭）。
// 意图结束时由 runIntent 调用：按意图绑定资产统计“是否产出新证据”（yields→fact/finding），
// 连续无证据达到 vulnRounds → pause（暂停自动派发）；累计无成果达到 assetRounds → stop（停止分支）。
// 触发后写资产预算状态（Frontier/DispatchFrontier/Claim/add_intent 视为自动调度禁令）
// 与系统事实（classification=asset_budget）并发出 activity；可通过 db.ResetAssetBudget 手工重置。
package server

import (
	"encoding/json"
	"fmt"
	"log"

	"github.com/Autumn-27/artex/db"
)

// applyHoneypotBudget 对刚结束的意图执行一次预算轮次检查（可单测）。
func applyHoneypotBudget(pg *db.DB, emit func(db.Activity), taskID, intentID int64) {
	if pg == nil || taskID <= 0 || intentID <= 0 {
		return
	}
	cfg := honeypotBudgetConfig(pg)
	if !cfg.Enabled {
		return
	}
	yielded, err := pg.IntentYieldedEvidence(intentID)
	if err != nil {
		log.Printf("[honeypot-budget] 读取意图 #%d 证据产出失败: %v", intentID, err)
		return
	}
	assets, err := pg.IntentAssetIDs(intentID)
	if err != nil {
		log.Printf("[honeypot-budget] 读取意图 #%d 资产锚点失败: %v", intentID, err)
		return
	}
	for _, aid := range assets {
		st, action, err := pg.RecordAssetBudgetRound(taskID, aid, yielded, true, cfg.VulnRounds, cfg.AssetRounds)
		if err != nil {
			log.Printf("[honeypot-budget] 记录资产 #%d 预算失败: %v", aid, err)
			continue
		}
		if action == "" {
			continue
		}
		if err := pg.RecordBudgetFact(taskID, aid, intentID, action); err != nil {
			log.Printf("[honeypot-budget] 写入系统事实失败: %v", err)
		}
		log.Printf("[honeypot-budget] task %d 资产 #%d 触发 %s（连续无证据 %d 轮，累计无成果 %d 轮）",
			taskID, aid, action, st.NoEvidenceStreak, st.NoEvidenceTotal)
		if emit != nil {
			summary := fmt.Sprintf("资源阈值：资产 #%d 连续 %d 轮无新增有效证据，已暂停自动派发", aid, st.NoEvidenceStreak)
			if action == "stop" {
				summary = fmt.Sprintf("资源阈值：资产 #%d 累计 %d 轮无新增有效成果，已停止自动派发分支", aid, st.NoEvidenceTotal)
			}
			detail, _ := json.Marshal(map[string]any{
				"action": action, "asset_id": aid, "intent_id": intentID,
				"no_evidence_streak": st.NoEvidenceStreak, "no_evidence_total": st.NoEvidenceTotal,
				"paused": st.Paused, "stopped": st.Stopped, "yielded_evidence": yielded,
			})
			emit(db.Activity{Kind: "honeypot_budget", Summary: summary, Detail: string(detail)})
		}
	}
}

// applyHoneypotBudget 是 Engine 侧的调用包装：意图终态写入后、唤醒 planner 前执行。
func (e *Engine) applyHoneypotBudget(t *Task, intentID int64) {
	if e == nil || e.m == nil || t == nil {
		return
	}
	taskID, err := parseTaskID(t.ID)
	if err != nil {
		return
	}
	applyHoneypotBudget(e.m.pg, func(a db.Activity) { e.emitActivity(t, a) }, taskID, intentID)
}
