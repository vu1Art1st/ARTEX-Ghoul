// Ported from IcebergN2026/artex-ld@f89a374 agent/tools.go（createIntent 内核）
// 说明：源把 createIntent 放在 agent/tools.go 并供 add_intent / add_review_intent 共用；
// 本仓库 add_intent 已有自有 addOneIntent，为不覆盖共享文件，这里独立移植 createIntent，
// 供 tools_review.go 的 addReviewIntent 使用（proposed=true 路径）。
package agent

import (
	"fmt"
	"log"
	"strings"

	"github.com/Autumn-27/artex/agent/chainskel"
	"github.com/Autumn-27/artex/db"
)

// createIntent 创建一条意图节点并连上游血缘，返回 id。
//
//	proposed=true  → AddProposedIntent，永远创建 proposed 并强制 review_status=pending +
//	                 executor='review'（待审闸门双条件，§2.9.5；禁止 extraPayload 覆盖）
//
// extraPayload 只承载调用方白名单字段（pending_executor/replaces/review_reason），且必须
// 先经服务端校验（如 target_executor 的 checkExecutor 校验在送审工具侧完成）。
// origin 传空时兜底为 t.worker（实际调用方），不再硬编码 "planner"。
// 与源的差异：本仓库 intentItem 带 chain_tags（Ghoul 自有链标签特征），这里保留其校验与落库，
// 这是本仓库既有行为，不因移植而丢弃。
func (t *ToolSet) createIntent(it intentItem, proposed bool, origin string, extraPayload map[string]any) (int64, error) {
	if strings.TrimSpace(it.Summary) == "" {
		return 0, fmt.Errorf("summary 不能为空")
	}
	// chain_tags（本仓库既有特征，保留）：取值 ∈ chainskel.Categories，至多 2 个。
	tags := chainskel.NormalizeChainTags(it.ChainTags)
	if err := chainskel.ValidateChainTags(tags); err != nil {
		return 0, err
	}
	// 先校验锚点（建节点前，避免坏锚点留下孤儿意图）。
	// parent_ids 只建 derived_from 血缘，绝不产生资产锚点（E1 修复）。
	parents := pidList(it.ParentIDs)
	for _, pidv := range parents {
		n, err := t.ts.GetNodeWithSources(pidv)
		if err != nil || n == nil {
			return 0, fmt.Errorf("parent_id %d 不存在于本任务或直接关联任务：parent_ids 必须是已存在的【事实(fact)/发现(finding)】节点 id；顶层全新方向请留空 parent_ids", pidv)
		}
		if n.Kind != db.KindFact && n.Kind != db.KindFinding {
			return 0, fmt.Errorf("parent_id %d 是 %q 节点，不能作为意图锚点：意图只能锚在已确认的【事实(fact)/发现(finding)】上，不能挂在意图/目标/提示上；顶层全新方向请留空 parent_ids", pidv, n.Kind)
		}
	}
	priority := it.Priority
	if priority <= 0 {
		priority = 5
	}
	if priority > 10 {
		priority = 10
	}
	anchors := pidList(it.AssetIDs)
	// 资产拦截：意图绑定的资产若命中系统资产拦截规则，则禁止下发该意图。
	if t.as != nil && len(anchors) > 0 {
		hits, err := t.as.CheckAssetsIntercept(t.taskID, anchors)
		if err != nil {
			return 0, fmt.Errorf("资产拦截校验失败：%w", err)
		}
		if len(hits) > 0 {
			var b strings.Builder
			fmt.Fprintf(&b, "意图「%s」绑定的资产未通过测试范围校验，请停止对相关资产进行测试：", it.Summary)
			for _, h := range hits {
				fmt.Fprintf(&b, "\n - %s", h.Describe())
			}
			return 0, fmt.Errorf("%s", b.String())
		}
	}
	if err := t.checkExcludedAnchors(anchors); err != nil {
		return 0, err
	}
	payload := map[string]any{"summary": it.Summary}
	if len(tags) > 0 {
		payload["chain_tags"] = tags
	}
	for k, v := range extraPayload {
		payload[k] = v // 调用方白名单字段（pending_executor/replaces/review_reason）
	}
	if len(anchors) > 0 {
		payload["asset_ids"] = anchors
	}
	if err := applyIntentTemplateToPayload(payload, it.Template); err != nil {
		return 0, err
	}
	if err := t.applyBoundedBranchPayload(payload, it); err != nil {
		return 0, err
	}
	if proposed {
		// 待审闸门双条件（§2.9.5）：强制写入，禁止 extraPayload 覆盖。
		payload["review_status"] = "pending"
		payload["executor"] = "review"
	}
	if origin == "" {
		origin = t.worker // 实际调用方（planner/review/...），不再硬编码
	}
	var id int64
	var err error
	if proposed {
		id, err = t.ts.AddProposedIntent(payload, priority, anchors, origin)
	} else {
		id, err = t.ts.AddIntent(payload, priority, anchors, origin)
	}
	if err != nil {
		return 0, err
	}
	// upstream lineage: link each (validated) fact/finding parent → this intent, so
	// "multiple facts combine into one new intent" is expressible.
	for _, parent := range parents {
		if err := t.ts.Link(parent, db.RelDerivedFrom, id); err != nil {
			log.Printf("[intent] ⚠ 意图 #%d 血缘建立失败（parent #%d → derived_from）: %v", id, parent, err)
		}
	}
	// a top-level intent (no explicit parent) connects to the origin fact, so every
	// intent still traces back to a fact node — at task start the only fact is the
	// origin, and the first intents derive from it.
	if len(parents) == 0 {
		if originFact, _ := t.ts.OriginFactID(); originFact > 0 {
			if err := t.ts.Link(originFact, db.RelDerivedFrom, id); err != nil {
				log.Printf("[intent] ⚠ 意图 #%d 血缘建立失败（origin fact #%d → derived_from）: %v", id, originFact, err)
			}
		}
	}
	return id, nil
}
