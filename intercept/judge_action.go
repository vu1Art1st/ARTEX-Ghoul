// B10（0.1.8 新特性重写，无源码）：规则级 judge 动作与 ask 模型预审（llm_judge_pre_ask_enabled）。
// 设计依据：README §3.1.1 + 开发文章《反蜜罐思路落地（2）》；默认全部关闭，关闭态与现有行为一致。
package intercept

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Autumn-27/artex/llmrec"
)

// settingPreAskJudgeEnabled 控制 ask 规则在人工审批前是否先交模型预审（默认关闭）。
const settingPreAskJudgeEnabled = "llm_judge_pre_ask_enabled"

// preAskJudgeEnabled 读设置（默认 false）。
func (i *Interceptor) preAskJudgeEnabled() bool {
	if i == nil || i.db == nil {
		return false
	}
	v, ok, err := i.db.GetSetting(settingPreAskJudgeEnabled)
	return err == nil && ok && (v == "true" || v == "1")
}

// RunRuleJudge 对一条命中规则跑模型判定（供规则级 judge 动作与 ask 预审复用）。
// 返回 (决策, true) 表示得到了可用裁决；(Decision{}, false) 表示 judge 未启用/未接线或调用失败。
func (i *Interceptor) RunRuleJudge(ctx context.Context, rule Decision, toolName string, input []byte) (Decision, bool) {
	cfg, err := i.judgeConfig()
	if err != nil || !cfg.Enabled {
		return Decision{}, false
	}
	i.mu.RLock()
	rv := i.reviewer
	i.mu.RUnlock()
	if rv == nil {
		return Decision{}, false
	}
	cctx := ctx
	if cfg.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		cctx, cancel = context.WithTimeout(ctx, time.Duration(cfg.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	// B10：Judge 审查不让 llmrec 落原始正文（审计/日志只留脱敏元数据）。
	cctx = llmrec.WithNoRawBodies(cctx)
	ri, cerr := BuildRuleReviewInput(cctx, toolName, json.RawMessage(input))
	if cerr != nil {
		// 输入不完整/非法：不信任模型，固定转人工。
		return Decision{Action: "ask", ModelFallback: true, Message: "审查上下文不完整，需要人工确认：" + cerr.Error(),
			RuleID: rule.RuleID, RuleName: rule.RuleName, Source: "rule:judge", SeedKey: rule.SeedKey}, true
	}
	cfg.Prompt = EffectiveJudgePrompt(cfg.Prompt)
	out, rerr := rv(cctx, cfg.ProfileID, cfg.Prompt, ri)
	if rerr != nil {
		// 模型失败/超时：规则级 judge 固定转人工（不采用 fail_action 自动放行/拦截）。
		return Decision{Action: "ask", ModelFallback: true, Message: "模型审批失败，固定转人工: " + rerr.Error(),
			RuleID: rule.RuleID, RuleName: rule.RuleName, Source: "rule:judge", SeedKey: rule.SeedKey}, true
	}
	if out.Action != "allow" && out.Action != "ask" && out.Action != "deny" {
		return Decision{Action: "ask", ModelFallback: true, Message: "模型输出无法解析，固定转人工",
			RuleID: rule.RuleID, RuleName: rule.RuleName, Source: "rule:judge", SeedKey: rule.SeedKey}, true
	}
	// 保留规则归属与超时语义，供审批记录/审计关联。
	out.RuleID = rule.RuleID
	out.RuleName = rule.RuleName
	out.SeedKey = rule.SeedKey
	out.TimeoutEnabled = rule.TimeoutEnabled
	out.TimeoutSeconds = rule.TimeoutSeconds
	out.TimeoutAction = rule.TimeoutAction
	out.FallbackAction = rule.FallbackAction
	out.Source = "rule:judge"
	return out, true
}

// ResolveRuleDecision 归一化规则命中后的最终动作：
//   - action=judge：规则宽匹配交模型分析；模型失败/超时/非法输出固定转人工；
//     judge 未启用/未接线按规则级 fallback_action（allow/ask/deny，默认 ask）降级。
//   - action=ask：若开启 llm_judge_pre_ask_enabled 且模型可用，先预审；模型给出 allow/deny 即生效，
//     否则保留人工审批（来源 rule+judge-preask）。
func (i *Interceptor) ResolveRuleDecision(ctx context.Context, dec Decision, toolName string, input []byte) Decision {
	if dec.RuleID == 0 {
		return dec
	}
	switch dec.Action {
	case "judge":
		if out, ok := i.RunRuleJudge(ctx, dec, toolName, input); ok {
			if out.Action == "ask" {
				out.Source = "rule:judge"
			}
			return out
		}
		fb := strings.TrimSpace(dec.FallbackAction)
		if fb != "allow" && fb != "deny" {
			fb = "ask"
		}
		dec.Action = fb
		dec.ModelFallback = true
		dec.Source = "rule:judge-fallback"
		dec.Message = "规则级 judge 未启用或模型不可用，按 fallback_action(" + fb + ") 处理"
		return dec
	case "ask":
		if i.preAskJudgeEnabled() {
			if out, ok := i.RunRuleJudge(ctx, dec, toolName, input); ok {
				out.Source = "rule+judge-preask"
				if out.Action == "allow" || out.Action == "deny" {
					return out
				}
				// 预审未给出明确结论 → 仍走人工审批，保留来源标注。
				dec.Source = "rule+judge-preask"
				return dec
			}
		}
	}
	return dec
}
