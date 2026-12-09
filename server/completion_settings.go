// Ported from sharenjun/ARTEX-main@cf084b8 server/completion_settings.go
package server

import (
	"strconv"
	"time"

	"github.com/Autumn-27/artex/agent"
)

const (
	settingCompletionReviewSeconds = "completion_review_seconds"
	settingCompletionReviewTurns   = "completion_review_turns"
)

func (s *Server) completionReviewOptions() agent.ReviewOptions {
	opts := (agent.ReviewOptions{}).Normalized()
	if raw, ok, _ := s.m.pg.GetSetting(settingCompletionReviewSeconds); ok {
		if n, err := strconv.Atoi(raw); err == nil && n >= 15 && n <= 900 {
			opts.Duration = time.Duration(n) * time.Second
		}
	}
	if raw, ok, _ := s.m.pg.GetSetting(settingCompletionReviewTurns); ok {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 64 {
			opts.MaxTurns = n
		}
	}
	return opts
}

// completionReviewEnabled 是本仓库为 B3 增加的**总开关**（源侧没有）：
// 默认开启；GHOUL_COMPLETION_REVIEW=off（兼容 ARTEX_COMPLETION_REVIEW）
// 时整体回退到「planner 判定 met 即落 done 并取消在跑 worker」的旧行为。
// 关闭态与移植前逐字节等价：引擎侧只在开关为真时才走 requestCompletion。
func completionReviewEnabled() bool {
	return agent.CompletionReviewEnabled()
}
