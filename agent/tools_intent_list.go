// Ported from IcebergN2026/artex-ld@f89a374 agent/tools.go（list_intents 与 compactIntent）
// 说明：源把这两个函数放在 agent/tools.go；本仓库共享文件只加不改，独立成文件。

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

// listIntentStates intent 合法 state 全集（K5 白名单校验；与 db/schema.sql ck_node_state 对齐）。
var listIntentStates = []string{"open", "running", "paused", "done", "blocked", "exhausted", "stopped", "deleted", "proposed"}

// listIntents 分页列本任务及直接关联任务的意图（紧凑行 + 游标分页）。
func (t *ToolSet) listIntents() actool.CoreTool {
	return t.readExpTool("list_intents",
		"分页列本任务及直接关联任务的【意图】，最新在前（紧凑：id+state+priority+summary+executor，摘要截断，全文用 node_detail(id)）。参数均可选：states(状态过滤数组，枚举 open/running/paused/done/blocked/exhausted/stopped/deleted/proposed；省略=全部)、q(按摘要关键词过滤)、limit(默认 20，上限 100)、before(游标，传上一页 next_before)。返回 {intents,total,has_more,next_before}。关联任务条目带 source_task_id/inherited=true 且只读。待审意图用 states=[\"proposed\"]。",
		obj(map[string]any{
			"states": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "意图状态过滤数组（枚举见描述）；省略或空 = 全部状态"},
			"q":      str("按意图摘要关键词过滤（不区分大小写）；省略 = 不过滤"),
			"limit":  intp("返回条数，默认 20，上限 100"),
			"before": intp("分页游标：只返回 id 小于该值的更早意图；省略或 0 = 最新一页"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				States []string `json:"states"`
				Q      string   `json:"q"`
				Limit  int      `json:"limit"`
				Before int64    `json:"before"`
			}
			_ = json.Unmarshal(in, &a)
			limit := a.Limit
			if limit <= 0 {
				limit = factsPageSize
			}
			if limit > 100 {
				limit = 100
			}
			// K5 白名单校验：非法状态直接报错附合法清单，防幻觉值查空结果误导推理
			var states []string
			for _, st := range a.States {
				ok := false
				for _, v := range listIntentStates {
					if st == v {
						ok = true
						break
					}
				}
				if !ok {
					return actool.Errorf(fmt.Sprintf("非法意图状态 %q；合法值：%s", st, strings.Join(listIntentStates, "/"))), nil
				}
				states = append(states, st)
			}
			ns, hasMore, total, err := t.ts.ListIntentsPageWithSources(states, a.Before, limit, strings.TrimSpace(a.Q))
			if err != nil {
				return actool.Result{}, err
			}
			out := make([]map[string]any, 0, len(ns))
			for _, n := range ns {
				out = append(out, compactIntent(n))
			}
			res := map[string]any{"intents": out, "total": total, "has_more": hasMore}
			if hasMore && len(ns) > 0 {
				res["next_before"] = ns[len(ns)-1].ID // 传回它取下一页（更旧的）
			}
			return jsonResult(res)
		})
}

// ═══ ARTEX 二开 · [LIST-INTENTS·A2 意图紧凑行] ═══
// 功能介绍：compactIntent——compactNode 加 intent 特有字段（priority/executor/pending_executor/review_note/
//
//	replaces/asset_ids/blocked_reason/delete_reason），summary 160 符文截断（factSummaryMax 同款）。
//	pending_executor/review_note 使 K4 取代后 review agent 看到的字段与旧 get_proposed_intents 等价。
const intentSummaryMax = 160

func compactIntent(n *db.Node) map[string]any {
	m := compactNode(n)
	m["priority"] = n.Priority
	// 【二开·审核流 PR2】乐观锁版本号：update_intent/set_intent_status 的 expected_version 依据。
	m["content_version"] = n.ContentVersion
	var p map[string]any
	_ = json.Unmarshal(n.Payload, &p)
	if ex, ok := p["executor"].(string); ok && ex != "" {
		m["executor"] = ex
	}
	if ex, ok := p["pending_executor"].(string); ok && ex != "" {
		m["pending_executor"] = ex // 建议执行器（approve 转正），审核场景关键
	}
	// 【二开·审核流 PR2】审核子状态：pending/rejected（审核域意图才有）。
	if rs, ok := p["review_status"].(string); ok && rs != "" {
		m["review_status"] = rs
	}
	if note, ok := p["review_note"].(string); ok && note != "" {
		m["review_note"] = note // 驳回理由/预审优化建议（需要优化的内容）
	}
	if rc, ok := p["revision_count"]; ok && rc != nil {
		m["revision_count"] = rc
	}
	if rp, ok := p["replaces"]; ok && rp != nil {
		m["replaces"] = rp
	}
	if ids, ok := p["asset_ids"].([]any); ok && len(ids) > 0 {
		m["asset_ids"] = ids
	}
	if n.BlockedReason != "" {
		m["blocked_reason"] = n.BlockedReason
	}
	if n.DeleteReason != "" {
		m["delete_reason"] = n.DeleteReason // 驳回理由对 review 场景关键
	}
	if s, ok := m["summary"].(string); ok && len([]rune(s)) > intentSummaryMax {
		m["summary"] = string([]rune(s)[:intentSummaryMax]) + "…"
		m["summary_truncated"] = true
	}
	return m
}
