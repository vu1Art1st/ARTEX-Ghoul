// Ported from IcebergN2026/artex-ld@f89a374 intercept/intercept.go（B6 规则作用域与审核闸门来源校验）
// 说明：源把 Match 签名改为携带 context；本仓库保留原 Match 签名（既有调用点不变），
// 新增 MatchCtx 带身份过滤，guard 改用 MatchCtx。
package intercept

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// reviewGateRulePrefix 是 seedReviewIntercept 种下的审核写工具 ask 规则的名称前缀。
const reviewGateRulePrefix = "[内置] 审核写动作确认："

// AgentNameFromContext returns the agent identity bound by WithTaskContext.
func AgentNameFromContext(ctx context.Context) string {
	_, agentName := taskInfoFromCtx(ctx)
	return agentName
}

// SkipReviewGateFor 来源校验：工具在审核写名单内、但调用方不是 review 会话
// （agentName 经 WithTaskContext 绑定；review 会话固定绑 "review"）→ 整个绕过拦截评估。
func SkipReviewGateFor(ctx context.Context, toolName string) bool {
	if !IsReviewWriteTool(toolName) {
		return false
	}
	_, agentName := taskInfoFromCtx(ctx)
	return agentName != "review"
}

// agentBaseName 把 WithTaskContext 绑定的身份归一为 agent 基名：
//   - "agentKey · #intentID" → "agentKey"；
//   - 内置 worker 池的执行名 "work#N" → "worker"（agents=["worker"] 规则才能命中）。
func agentBaseName(agentName string) string {
	if i := strings.Index(agentName, " · #"); i > 0 {
		agentName = agentName[:i]
	}
	if rest, ok := strings.CutPrefix(agentName, "work#"); ok {
		if _, err := strconv.Atoi(rest); err == nil {
			return "worker"
		}
	}
	return agentName
}

// ruleAppliesToAgent reports whether a rule's agent scope covers agentName.
// "all"(或空列表,向后兼容旧行)覆盖所有 agent;否则要求精确命中。
func ruleAppliesToAgent(agents []string, agentName string) bool {
	if len(agents) == 0 {
		return true
	}
	for _, a := range agents {
		if a == "all" || a == agentName {
			return true
		}
	}
	return false
}

// MatchCtx evaluates the rule list (priority DESC) against a tool call with the
// agent identity bound in ctx. Returns (Decision, true) for the first matching
// enabled rule, or (Decision{}, false) if no rule matches.
func (i *Interceptor) MatchCtx(ctx context.Context, toolName string, input []byte) (Decision, bool) {
	rules, err := i.rules()
	if err != nil || len(rules) == 0 {
		return Decision{}, false
	}
	values := inputStrings(input)
	agentName := agentBaseName(AgentNameFromContext(ctx))
	for _, r := range rules {
		if !ruleAppliesToAgent(r.Agents, agentName) {
			continue
		}
		// B10：单规则工具范围（tool_names 非空时仅匹配其中工具名）。
		if len(r.ToolNames) > 0 && !containsString(r.ToolNames, toolName) {
			continue
		}
		var hit bool
		if r.MatchType == "signal" {
			hit = SignalMatches(r.Pattern, toolName, input)
		} else {
			hit = ruleMatches(r, toolName, input, values)
		}
		if hit {
			msg := r.Message
			if msg == "" {
				msg = defaultMessage(r.Action, r.Name)
			}
			configJSON, _ := json.Marshal(r.InterceptRule)
			return Decision{
				RuleName: r.Name, ConfigDigest: digestInput(configJSON),
				Action:         r.Action,
				Message:        msg,
				RuleID:         r.ID,
				TimeoutEnabled: r.TimeoutEnabled,
				TimeoutSeconds: r.TimeoutSeconds,
				TimeoutAction:  r.TimeoutAction,
				FallbackAction: r.FallbackAction,
				Source:         "rule",
				SeedKey:        r.SeedKey,
			}, true
		}
	}
	return Decision{}, false
}

// 确保 db 包在只导入本文件时也被引用（拦截规则类型来自 db.InterceptRule）。
var _ = db.InterceptRule{}

func containsString(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}
