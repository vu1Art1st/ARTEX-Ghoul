// C1（B12 反蜜罐处置闭环）：内建 worker 反蜜罐规则最终 deny 后的自动处置。
// 流程：资产排除 + 系统安全事实（同事务）→ KillWork 停止当前意图；host 模式无 Sandbox 可冻结，
// 系统事实中记录该说明。仅由 Guard 对 seed_key="ah.worker.*" 的规则调用（见 intercept.HoneypotEvent）。
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
)

// applyHoneypotExclusion 执行一次反蜜罐处置（可单测）：排除意图绑定的全部资产并写系统事实，
// 然后调用 kill 停止当前 work。资产已处于排除态时 ExcludeTaskAsset 幂等返回。
func applyHoneypotExclusion(pg *db.DB, kill func(int64) error, ev intercept.HoneypotEvent) (excluded int, killErr error) {
	if pg == nil {
		return 0, nil
	}
	anchors, err := pg.IntentAssetIDs(ev.IntentID)
	if err != nil {
		return 0, fmt.Errorf("读取意图资产锚点失败: %w", err)
	}
	sourceEvent := "intercept:" + ev.SeedKey
	for _, aid := range anchors {
		if err := pg.ExcludeTaskAsset(ev.TaskID, aid, ev.IntentID, db.HoneypotFactReason, sourceEvent, "system/guard"); err != nil {
			return excluded, fmt.Errorf("排除资产 #%d 失败: %w", aid, err)
		}
		excluded++
	}
	if kill != nil {
		killErr = kill(ev.IntentID)
	}
	return excluded, killErr
}

// wireInterceptHoneypot 注入反蜜罐 deny 处置回调（Server 启动/重建 interceptor 后调用）。
func (s *Server) wireInterceptHoneypot() {
	if s.m == nil || s.m.interceptor == nil {
		return
	}
	s.m.interceptor.SetOnHoneypot(func(ctx context.Context, ev intercept.HoneypotEvent) {
		var kill func(int64) error
		if s.engine != nil {
			kill = s.engine.KillWork
		}
		excluded, kerr := applyHoneypotExclusion(s.m.pg, kill, ev)
		if kerr != nil {
			// KillWork 失败通常表示 work 已结束/未登记；资产排除与系统事实已落库，不中断。
			log.Printf("[honeypot] 处置 %s：排除 %d 个资产，停止 work #%d 返回: %v", ev.SeedKey, excluded, ev.IntentID, kerr)
		} else {
			log.Printf("[honeypot] 处置 %s：排除 %d 个资产并停止 work #%d（host 模式无 Sandbox 可冻结）", ev.SeedKey, excluded, ev.IntentID)
		}
		if ev.Emit != nil {
			detail, _ := json.Marshal(map[string]any{
				"seed_key": ev.SeedKey, "intent_id": ev.IntentID, "rule_name": ev.RuleName,
				"tool": ev.ToolName, "excluded_assets": excluded, "sandbox_frozen": false,
				"message": ev.Message,
			})
			ev.Emit(db.Activity{
				Kind:    "honeypot_excluded",
				Summary: fmt.Sprintf("反蜜罐处置：排除 %d 个资产并停止 work #%d（%s）", excluded, ev.IntentID, ev.SeedKey),
				Detail:  string(detail),
			})
		}
		_ = ctx
	})
}
