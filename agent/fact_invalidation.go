package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

// G3.5 记忆失效（MemoryInvalidation）。
//
// 确定性触发条件（满足其一）：
//  1. 新写入的 positive Fact 与某条 active negative Fact 具有相同 state_key；
//  2. positive Fact 带来不同的目标 version_hash；
//  3. 显式调用 MarkNegativeFactsForPlannerReview（全局 Planner 判卡住时请复核）。
//
// 处理：受影响 negative Fact 的 validity.status 设为 stale 并写审计活动；节点
// 不删除、不丢失，Planner 态势把它折叠到“待复核历史结论”区。

func factPayloadIsNegative(p map[string]any) bool {
	if strings.EqualFold(factMapString(p, "claim_type"), factClaimTypeNegative) {
		return true
	}
	summary := factMapString(p, "summary")
	if summary == "" {
		if s, ok := p["summary"].(string); ok {
			summary = s
		}
	}
	return factSummaryHasUniversalNegation(summary)
}

func factPayloadIsPositive(p map[string]any) bool {
	return strings.EqualFold(factMapString(p, "claim_type"), factClaimTypePositive)
}

func factValidityStatus(p map[string]any) string {
	v := factMapValue(p["validity"])
	return strings.ToLower(strings.TrimSpace(factMapString(v, "status")))
}

func factValidityVersionHash(p map[string]any) string {
	v := factMapValue(p["validity"])
	return strings.TrimSpace(factMapString(v, "target_version_hash"))
}

func factStateKeyValue(p map[string]any) string {
	return strings.TrimSpace(factMapString(p, "state_key"))
}

func markFactPayloadStale(p map[string]any, reason string, byFactID int64, at time.Time) {
	validity := factMapValue(p["validity"])
	if validity == nil {
		validity = map[string]any{}
	}
	validity["status"] = "stale"
	validity["stale_reason"] = reason
	validity["stale_at"] = at.UTC().Format(time.RFC3339)
	if byFactID > 0 {
		validity["stale_by_fact_id"] = byFactID
	}
	p["validity"] = validity
}

func appendInvalidationAudit(ts *db.ExplorationStore, factID int64, summary, detail string) {
	if ts == nil {
		return
	}
	nid := factID
	_, _ = ts.AppendActivity(db.Activity{
		NodeID: &nid, Worker: "system", Kind: "system", Tool: "memory_invalidation",
		Summary: summary, Detail: detail,
	})
}

// invalidateAfterFactWrite 在新 Fact 落库后执行确定性失效检查。
func (t *ToolSet) invalidateAfterFactWrite(newID int64, payload map[string]any) {
	if t == nil || t.ts == nil || !factPayloadIsPositive(payload) {
		return
	}
	now := time.Now()
	facts, err := t.ts.ListByKind(db.KindFact, 1000)
	if err != nil {
		return
	}
	newKey := factStateKeyValue(payload)
	newVersion := factValidityVersionHash(payload)
	for _, n := range facts {
		if n == nil || n.ID == newID {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil || !factPayloadIsNegative(p) {
			continue
		}
		if factValidityStatus(p) == "stale" {
			continue
		}
		sameState := newKey != "" && factStateKeyValue(p) == newKey
		oldVersion := factValidityVersionHash(p)
		versionChanged := newVersion != "" && oldVersion != "" && oldVersion != newVersion
		if !sameState && !versionChanged {
			continue
		}
		reason := "positive_counterexample_same_state_key"
		if !sameState {
			reason = "target_version_hash_changed"
		}
		markFactPayloadStale(p, reason, newID, now)
		if err := t.ts.UpdateNodePayload(n.ID, p); err != nil {
			continue
		}
		detail, _ := json.Marshal(map[string]any{
			"stale_fact_id":    n.ID,
			"by_fact_id":       newID,
			"reason":           reason,
			"state_key":        newKey,
			"new_version_hash": newVersion,
			"old_version_hash": oldVersion,
			"marked_stale_at":  now.UTC().Format(time.RFC3339),
		})
		appendInvalidationAudit(t.ts, n.ID,
			fmt.Sprintf("negative fact #%d marked stale by positive fact #%d (%s)", n.ID, newID, reason),
			string(detail))
	}
}

// MarkNegativeFactsForPlannerReview 是触发条件③的确定性入口：全局 Planner 判定
// 卡住并要求复核旧结论时，把所有 active negative Fact 标 stale（保留历史、可检索）。
func MarkNegativeFactsForPlannerReview(ts *db.ExplorationStore, reason string) (int, error) {
	if ts == nil {
		return 0, fmt.Errorf("exploration store is required")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "planner_stuck_review"
	}
	facts, err := ts.ListByKind(db.KindFact, 1000)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	marked := 0
	for _, n := range facts {
		if n == nil {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil || !factPayloadIsNegative(p) {
			continue
		}
		if factValidityStatus(p) == "stale" {
			continue
		}
		markFactPayloadStale(p, reason, 0, now)
		if err := ts.UpdateNodePayload(n.ID, p); err != nil {
			continue
		}
		detail, _ := json.Marshal(map[string]any{
			"stale_fact_id":   n.ID,
			"reason":          reason,
			"marked_stale_at": now.UTC().Format(time.RFC3339),
		})
		appendInvalidationAudit(ts, n.ID,
			fmt.Sprintf("negative fact #%d marked stale for planner review (%s)", n.ID, reason),
			string(detail))
		marked++
	}
	return marked, nil
}
