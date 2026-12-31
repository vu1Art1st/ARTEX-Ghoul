package agent

import (
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
)

func existingReviewTaskForFact(intents []*db.Node, factID int64) bool {
	for _, n := range intents {
		if n == nil || n.Kind != db.KindIntent {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil {
			continue
		}
		if rt, _ := p["review_type"].(string); rt != "negative_conclusion" {
			continue
		}
		if src, ok := anyToInt64(p["source_fact_id"]); ok && src == factID {
			return true
		}
	}
	return false
}

func hintsCacheHasText(hints []*db.Node, text string) bool {
	for _, n := range hints {
		if n == nil {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil {
			continue
		}
		if existing, _ := p["text"].(string); existing == text {
			return true
		}
	}
	return false
}

func addReviewerHint(store *db.ExplorationStore, text string, hints *[]*db.Node, created *[]int64, notify *[]string) {
	text = strings.TrimSpace(text)
	if store == nil || text == "" || hintsCacheHasText(*hints, text) {
		return
	}
	id, err := store.AddNode(db.KindHint, map[string]any{"text": text}, 0, "active", "reviewer", nil)
	if err != nil {
		log.Printf("[reviewer] 写回 hint 失败: %v", err)
		return
	}
	*created = append(*created, id)
	*notify = append(*notify, text)
	raw, _ := json.Marshal(map[string]any{"text": text})
	*hints = append(*hints, &db.Node{Kind: db.KindHint, Payload: raw})
}

func applyPeriodicReviewActions(store *db.ExplorationStore, cfg PeriodicReviewConfig, res *PeriodicReviewResult) {
	if store == nil || res == nil {
		return
	}
	facts, _ := store.ListByKind(db.KindFact, 1000)
	intents, _ := store.ListByKind(db.KindIntent, 1000)
	hints, _ := store.ListByKind(db.KindHint, 300)
	factByID := map[int64]map[string]any{}
	for _, n := range facts {
		if n == nil {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) == nil {
			factByID[n.ID] = p
		}
	}

	// 1) Negative conclusion review tasks: union of Reviewer suggestions and
	// deterministic missing-control-evidence candidates, linked back to the Fact.
	want := map[int64]string{}
	for _, nr := range res.NegativeReviews {
		want[nr.FactID] = nr.Reason
	}
	for id, p := range factByID {
		if factNeedsControlReview(p) {
			if _, ok := want[id]; !ok {
				want[id] = "vector_tested/counterexample_confirmed 否定结论缺少对照组证据（evidence_refs 为空）"
			}
		}
	}
	ids := make([]int64, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var notifyTexts []string
	for _, id := range ids {
		p, ok := factByID[id]
		if !ok || !isNegativeFactPayload(p) {
			continue
		}
		if existingReviewTaskForFact(intents, id) {
			continue
		}
		reason := strings.TrimSpace(want[id])
		if reason == "" {
			reason = "Reviewer 建议复核该否定结论"
		}
		reason, _ = truncateRunesWithEllipsis(reason, 500)
		summary, _ := truncateRunesWithEllipsis(fmt.Sprintf("复核否定结论 #%d：%s", id, reason), 300)
		payload := map[string]any{
			"summary":                  summary,
			"review_task":              true,
			"review_type":              "negative_conclusion",
			"source_fact_id":           id,
			"reason":                   reason,
			"review_origin":            "periodic_reviewer",
			"missing_control_evidence": factNeedsControlReview(p),
		}
		if v, ok := p["claim_scope"]; ok && v != nil {
			payload["claim_scope"] = v
		}
		var anchors []int64
		if m, err := store.NodeAssets([]int64{id}); err == nil {
			anchors = m[id]
		}
		newID, err := store.AddIntent(payload, 7, anchors, "reviewer")
		if err != nil {
			log.Printf("[reviewer] 生成复核任务失败 fact #%d: %v", id, err)
			continue
		}
		if err := store.Link(id, db.RelDerivedFrom, newID); err != nil {
			log.Printf("[reviewer] 复核任务链接回 Fact #%d 失败: %v", id, err)
		}
		res.CreatedReviewTasks = append(res.CreatedReviewTasks, newID)
		notifyTexts = append(notifyTexts, fmt.Sprintf("Reviewer 生成复核任务 #%d：复核否定结论 #%d", newID, id))
		raw, _ := json.Marshal(payload)
		intents = append(intents, &db.Node{ID: newID, Kind: db.KindIntent, Payload: raw})
	}

	// 2) Duplicate/conflict open intent merge proposals -> hint for Planner review only.
	seenGroup := map[string]bool{}
	proposalText := func(ids []int64, reason string) string {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = fmt.Sprintf("#%d", id)
		}
		text := "Reviewer 重复/冲突意图合并提案：意图 " + strings.Join(parts, ", ")
		if reason = strings.TrimSpace(reason); reason != "" {
			text += "（" + reason + "）"
		}
		return text + "；请 Planner 审核后合并/收敛，不自动删除意图。"
	}
	for _, g := range res.DuplicateProposals {
		valid := make([]int64, 0, len(g.IntentIDs))
		for _, id := range g.IntentIDs {
			for _, n := range intents {
				if n != nil && n.ID == id && n.Kind == db.KindIntent && (n.State == "open" || n.State == "running" || n.State == "assigned") {
					valid = append(valid, id)
					break
				}
			}
		}
		if len(valid) < 2 {
			continue
		}
		sort.Slice(valid, func(i, j int) bool { return valid[i] < valid[j] })
		key := fmt.Sprintf("%v", valid)
		if seenGroup[key] {
			continue
		}
		seenGroup[key] = true
		addReviewerHint(store, proposalText(valid, g.Reason), &hints, &res.CreatedHints, &notifyTexts)
	}
	openBySummary := map[string][]int64{}
	for _, n := range intents {
		if n == nil || n.State != "open" {
			continue
		}
		var p map[string]any
		_ = json.Unmarshal(n.Payload, &p)
		if rt, _ := p["review_task"].(bool); rt {
			continue
		}
		summary, _ := p["summary"].(string)
		key := strings.ToLower(strings.Join(strings.Fields(summary), " "))
		if key == "" {
			continue
		}
		openBySummary[key] = append(openBySummary[key], n.ID)
	}
	keys := make([]string, 0, len(openBySummary))
	for k := range openBySummary {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		groupIDs := openBySummary[k]
		if len(groupIDs) < 2 {
			continue
		}
		sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })
		key := fmt.Sprintf("%v", groupIDs)
		if seenGroup[key] {
			continue
		}
		seenGroup[key] = true
		addReviewerHint(store, proposalText(groupIDs, "同一摘要重复出现"), &hints, &res.CreatedHints, &notifyTexts)
	}

	// 3) Strategy suggestions -> hint for Planner.
	if len(res.StrategySuggestions) > 0 {
		var parts []string
		for _, s := range res.StrategySuggestions {
			if s = strings.TrimSpace(s); s != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			text, _ := truncateRunesWithEllipsis("Reviewer 周期复核策略建议："+strings.Join(parts, "；"), 1000)
			addReviewerHint(store, text, &hints, &res.CreatedHints, &notifyTexts)
		}
	}
	if cfg.NotifyHint != nil && len(notifyTexts) > 0 {
		cfg.NotifyHint(notifyTexts)
	}
}
