package agent

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// G3.5 跨意图进展窗口绩效门（与 StuckDetector 的单意图同输出检测不同）。
//
// 某运行中 work 在 ProgressWindow 内没有产生新 Fact、新凭据、新 Stage 证据或
// 文件版本变化时：第一次 Check 发出一次 steer 警告（要求 WarningGrace 内给出新
// 判据或交接）；仍无产出则返回 escalate，由 server 生成高优 TriggerEvent 建议
// Planner 调用 kill_work，而不是绕过 Planner 直接强杀进程。

const (
	DefaultProgressWindow             = 25 * time.Minute
	DefaultProgressWarningGrace       = 5 * time.Minute
	DefaultProgressIntentBudgetFactor = 0.6
)

type ProgressWindowConfig struct {
	Window               time.Duration
	WarningGrace         time.Duration
	IntentBudgetFraction float64
}

func DefaultProgressWindowConfig() ProgressWindowConfig {
	return ProgressWindowConfig{
		Window:               DefaultProgressWindow,
		WarningGrace:         DefaultProgressWarningGrace,
		IntentBudgetFraction: DefaultProgressIntentBudgetFactor,
	}
}

type ProgressCheckState struct {
	LongCommandActive   bool
	CommandWhitelisted  bool
	ChildHeartbeatFresh bool
}

type ProgressDecision struct {
	Action          string // none | warn | escalate
	EffectiveWindow time.Duration
	Idle            time.Duration
	Reason          string
	Message         string
	SuggestedTool   string
	ResumeCondition string
}

type ProgressWindowChecker struct {
	mu               sync.Mutex
	cfg              ProgressWindowConfig
	startedAt        time.Time
	intentBudget     time.Duration
	lastProgressAt   time.Time
	lastProgressKind string
	progressCount    int
	warnedAt         *time.Time
	escalated        bool
}

func NewProgressWindowChecker(cfg ProgressWindowConfig, startedAt time.Time, intentBudget time.Duration) *ProgressWindowChecker {
	if cfg.Window <= 0 {
		cfg.Window = DefaultProgressWindow
	}
	if cfg.WarningGrace <= 0 {
		cfg.WarningGrace = DefaultProgressWarningGrace
	}
	if cfg.IntentBudgetFraction <= 0 {
		cfg.IntentBudgetFraction = DefaultProgressIntentBudgetFactor
	}
	if startedAt.IsZero() {
		startedAt = time.Now()
	}
	return &ProgressWindowChecker{
		cfg:            cfg,
		startedAt:      startedAt,
		intentBudget:   intentBudget,
		lastProgressAt: startedAt,
	}
}

// EffectiveWindow 取 ProgressWindow 与“意图预算 * 60%”中先到者。
func (c *ProgressWindowChecker) EffectiveWindow() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.effectiveWindowLocked()
}

func (c *ProgressWindowChecker) effectiveWindowLocked() time.Duration {
	w := c.cfg.Window
	if w <= 0 {
		w = DefaultProgressWindow
	}
	if c.intentBudget > 0 && c.cfg.IntentBudgetFraction > 0 {
		budgetWindow := time.Duration(float64(c.intentBudget) * c.cfg.IntentBudgetFraction)
		if budgetWindow > 0 && budgetWindow < w {
			w = budgetWindow
		}
	}
	return w
}

// ObserveProgress 记录一次有效进展（Fact/凭据/Stage 证据/文件版本变化）。
func (c *ProgressWindowChecker) ObserveProgress(at time.Time, kind, detail string) {
	if at.IsZero() {
		at = time.Now()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.escalated {
		return
	}
	if at.After(c.lastProgressAt) {
		c.lastProgressAt = at
	}
	c.lastProgressKind = strings.TrimSpace(kind)
	c.progressCount++
	c.warnedAt = nil // 新进展清掉尚未升级的警告，等待下一个无进展窗口
}

// ProgressCount 返回累计观察到的进展事件数（观测/测试用）。
func (c *ProgressWindowChecker) ProgressCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.progressCount
}

func (c *ProgressWindowChecker) Check(now time.Time, state ProgressCheckState) ProgressDecision {
	if now.IsZero() {
		now = time.Now()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	eff := c.effectiveWindowLocked()
	decision := ProgressDecision{Action: "none", EffectiveWindow: eff, Idle: now.Sub(c.lastProgressAt)}
	if decision.Idle < 0 {
		decision.Idle = 0
	}
	if c.escalated {
		return decision
	}
	// 长耗时命令的配置白名单豁免，或先检查子进程心跳仍新鲜。
	if state.LongCommandActive && (state.CommandWhitelisted || state.ChildHeartbeatFresh) {
		return decision
	}
	if decision.Idle < eff {
		return decision
	}
	if c.warnedAt == nil {
		warned := now
		c.warnedAt = &warned
		decision.Action = "warn"
		decision.Reason = fmt.Sprintf("progress window exceeded: no new Fact/credential/stage/file-version for %s (effective window %s)", decision.Idle.Round(time.Second), eff)
		decision.Message = fmt.Sprintf(
			"【无进展绩效门】本 work 已连续 %s 未产生新 Fact、新凭据、新 Stage 证据或文件版本变化（进度窗口 %s，意图预算 60%%=%s）。请在 %s 内给出新的判据/证据，或写交接说明；否则 Planner 将收到高优 TriggerEvent 评估是否 kill_work。不要空转同轴重试。",
			decision.Idle.Round(time.Second), eff.Round(time.Second),
			func() time.Duration {
				if c.intentBudget > 0 {
					return time.Duration(float64(c.intentBudget) * c.cfg.IntentBudgetFraction).Round(time.Second)
				}
				return time.Duration(0)
			}(),
			c.cfg.WarningGrace.Round(time.Second),
		)
		return decision
	}
	if now.Sub(*c.warnedAt) < c.cfg.WarningGrace {
		return decision
	}
	c.escalated = true
	decision.Action = "escalate"
	decision.Reason = fmt.Sprintf("no progress for %s after warning; no new Fact/credential/stage/file-version within %s grace", decision.Idle.Round(time.Second), c.cfg.WarningGrace.Round(time.Second))
	decision.SuggestedTool = "kill_work"
	decision.ResumeCondition = "保留已写回的 Fact/凭据与工作目录；Planner 复核后可从该意图当前状态重新派生续打意图（不重放已产生副作用的动作）"
	decision.Message = fmt.Sprintf(
		"【无进展绩效门升级】work 在警告后 %s 内仍无新产出。建议 Planner 调用 kill_work 终止该 work，而不是绕过 Planner 盲目强杀进程。挂起回捡条件：%s。",
		c.cfg.WarningGrace.Round(time.Second), decision.ResumeCondition,
	)
	return decision
}

// ProgressActivityKind 将 worker 活动映射为进度类别；空字符串表示不构成进展。
func ProgressActivityKind(tool, kind string, isError bool) string {
	if isError {
		return ""
	}
	tool = strings.TrimSpace(tool)
	switch tool {
	case "record_fact":
		return "fact"
	case "report_finding", "record_coverage", "capture_finding_screenshot", "save_evidence":
		return "stage_evidence"
	case "record_credential", "mark_credential_verified":
		return "credential"
	case "Write", "Edit", "MultiEdit":
		return "file_version"
	}
	switch strings.TrimSpace(kind) {
	case "finding":
		return "stage_evidence"
	}
	return ""
}
