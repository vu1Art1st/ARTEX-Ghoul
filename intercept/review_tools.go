// Ported from IcebergN2026/artex-ld@f89a374 intercept/intercept.go（B1 审核闸门）
// 说明：源把 ReviewWriteTools / IsReviewWriteTool 放在 intercept/intercept.go；
// 本仓库共享文件只加不改，独立成文件。

package intercept

// ReviewWriteTools 是审核写工具名单：这五件工具的 ask 闸门只对 review 会话生效
// （会话轮写动作全部挂人工确认卡，授权由机制保证而非提示词纪律）。
var ReviewWriteTools = []string{"set_intent_status", "add_review_intent", "send_planner_hint", "update_intent", "cancel_intent"}

// IsReviewWriteTool 报告工具名是否在审核写名单内。
func IsReviewWriteTool(name string) bool {
	for _, n := range ReviewWriteTools {
		if n == name {
			return true
		}
	}
	return false
}
