// Ported from IcebergN2026/artex-ld@f89a374 server/manager.go（B1 审核闸门）
// 说明：源把 review 会话取消/驳回触发方法与 Task 结构放在 server/manager.go；
// 本仓库为共享文件只加不改，独立成文件。
package server

import (
	"context"
	"strings"

	"github.com/Autumn-27/artex/agent"
)

// setReviewCancel 注册当前 review 会话的取消函数；reviewBusy 保证同时只有一个会话。
func (t *Task) setReviewCancel(cancel context.CancelFunc) {
	t.reviewMu.Lock()
	t.reviewCancel = cancel
	t.reviewMu.Unlock()
}

// cancelReview 取消当前 review 会话，供任务删除和归档在 drain 前调用。
func (t *Task) cancelReview() {
	t.reviewMu.Lock()
	cancel := t.reviewCancel
	t.reviewMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// clearReviewCancel 在会话完全退出后清除取消函数，避免保留已结束的上下文。
func (t *Task) clearReviewCancel() {
	t.reviewMu.Lock()
	t.reviewCancel = nil
	t.reviewMu.Unlock()
}

// NotifyRevisionRequested 记录一次驳回并唤醒 planner（revision_requested 事件带
// IntentID + 理由），驱动其用 update_intent 修订原稿后自动重送审。
func (t *Task) NotifyRevisionRequested(intentID int64, reason string) {
	reason = strings.TrimSpace(reason)
	if intentID <= 0 || reason == "" {
		return
	}
	t.trigMu.Lock()
	t.pendingTriggers = append(t.pendingTriggers, agent.TriggerEvent{
		Kind:     "revision_requested",
		IntentID: intentID,
		Detail:   reason,
	})
	t.trigMu.Unlock()
	t.Notify()
}
