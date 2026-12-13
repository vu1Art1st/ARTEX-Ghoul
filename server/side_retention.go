// 本仓为 P17 审批页旁路问答补充的保留策略（非源文件直搬）：
// 审批旁路会把命令/脚本原文再存一份，且审批行删除时历史随外键级联消失。
// 这里按「审批已终结 + 超过保留期」定时收敛，pending 的审批一律保留。
package server

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/internal/envcompat"
)

const (
	settingSideApprovalRetentionEnv = "GHOUL_SIDE_APPROVAL_RETENTION_DAYS"
	// 0 = 不清理。默认 30 天：审批历史本身已经很长，追问记录留一个月够复盘用。
	defaultSideApprovalRetentionDays = 30
	sideApprovalSweepInterval        = 6 * time.Hour
)

// sideApprovalRetentionDays 读环境变量，非法值回落默认；<=0 关闭清理。
func sideApprovalRetentionDays() int {
	raw := strings.TrimSpace(envcompat.Get(settingSideApprovalRetentionEnv, "ARTEX_SIDE_APPROVAL_RETENTION_DAYS"))
	if raw == "" {
		return defaultSideApprovalRetentionDays
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		log.Printf("[side-questions] %s=%q 不是合法天数，按默认 %d 天处理", settingSideApprovalRetentionEnv, raw, defaultSideApprovalRetentionDays)
		return defaultSideApprovalRetentionDays
	}
	return n
}

func (s *Server) startApprovalSideRetention(ctx context.Context) {
	if s.m == nil || s.m.pg == nil {
		return
	}
	days := sideApprovalRetentionDays()
	if days <= 0 {
		log.Printf("[side-questions] 审批旁路历史保留策略已关闭（%s<=0）", settingSideApprovalRetentionEnv)
		return
	}
	retention := time.Duration(days) * 24 * time.Hour
	sweep := func() {
		sweepCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		n, err := s.m.pg.PurgeApprovalSideSessions(sweepCtx, retention)
		if err != nil {
			log.Printf("[side-questions] 清理过期审批旁路历史失败: %v", err)
			return
		}
		if n > 0 {
			log.Printf("[side-questions] 清理过期审批旁路历史 %d 个会话（保留 %d 天）", n, days)
		}
	}
	sweep()
	go func() {
		t := time.NewTicker(sideApprovalSweepInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				sweep()
			}
		}
	}()
}
