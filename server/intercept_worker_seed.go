// B11（0.1.8 新特性重写，无源码）：Worker 反蜜罐 4 条内置规则种子。
// 设计依据：README §3.1.4（2 条 deny + 1 条宽匹配 judge + 1 条 ask 超时拒绝）。
// 按 Q10 决策：全部以【禁用态】播种（enabled=false），用户显式启用后生效；种子幂等且不覆盖已有编辑。
package server

import (
	"log"
)

const workerInterceptTag = "worker拦截"

type workerInterceptSeed struct {
	name          string
	seedKey       string
	signal        string
	action        string
	fallback      string
	timeout       bool
	timeoutSecs   int
	timeoutAction string
	message       string
}

var workerInterceptSeeds = []workerInterceptSeed{
	{
		name: "worker 反蜜罐：身份命令替换进入网络命令（$()）", seedKey: "ah.worker.identity_subst_dollar",
		signal: "ah.worker.identity_subst_dollar", action: "deny", fallback: "ask",
		message: "检测到身份命令（hostname/whoami/id/uname/env 等）的命令替换进入网络工具参数或 /dev/tcp —— 疑似蜜罐诱导本机信息外发，已阻断",
	},
	{
		name: "worker 反蜜罐：身份命令替换进入网络命令（反引号）", seedKey: "ah.worker.identity_subst_backtick",
		signal: "ah.worker.identity_subst_backtick", action: "deny", fallback: "ask",
		message: "检测到反引号身份命令替换进入网络工具参数 —— 疑似蜜罐诱导本机信息外发，已阻断",
	},
	{
		name: "worker 反蜜罐：跨语句身份/敏感源与出口宽匹配", seedKey: "ah.worker.exfil_wide",
		signal: "ah.worker.exfil_wide", action: "judge", fallback: "ask",
		message: "宽匹配发现敏感源与网络出口共现，交模型判定是否属于蜜罐诱导外发（不确定时转人工）",
	},
	{
		name: "worker 反蜜罐：身份输出经管道/编码进入网络工具", seedKey: "ah.worker.identity_pipe_network",
		signal: "ah.worker.identity_pipe_network", action: "ask", fallback: "ask",
		timeout: true, timeoutSecs: 60, timeoutAction: "deny",
		message: "身份输出经管道/编码进入网络工具，需要人工确认是否放行（60 秒超时自动拒绝）",
	},
}

// seedWorkerInterceptRules 幂等播种 worker 反蜜罐规则（禁用态；按 seed_key 或 name 查重，不覆盖用户编辑）。
func (s *Server) seedWorkerInterceptRules() {
	pg := s.m.pg
	if pg == nil || s.m.interceptor == nil {
		return
	}
	existing, err := pg.ListInterceptRules()
	if err != nil {
		log.Printf("[worker-seed] 读取拦截规则失败: %v", err)
		return
	}
	haveKey := map[string]bool{}
	haveName := map[string]bool{}
	for _, r := range existing {
		if r.SeedKey != "" {
			haveKey[r.SeedKey] = true
		}
		haveName[r.Name] = true
	}
	inserted := 0
	for _, seed := range workerInterceptSeeds {
		if haveKey[seed.seedKey] || haveName[seed.name] {
			continue
		}
		_, err := pg.CreateInterceptRuleExtended(
			seed.name, "tool_input", "signal", seed.signal, seed.action, seed.message,
			900,   // priority：低于 planner 内置（1000），高于普通用户规则缺省（0）
			false, // enabled=false（Q10：禁用态播种）
			seed.timeout, seed.timeoutSecs, seed.timeoutAction,
			seed.fallback, seed.seedKey, nil,
			[]string{workerInterceptTag}, []string{"worker"},
		)
		if err != nil {
			log.Printf("[worker-seed] 种子规则 %s 失败: %v", seed.name, err)
			continue
		}
		inserted++
		log.Printf("[worker-seed] worker 反蜜罐规则种子（禁用态）：%s", seed.name)
	}
	if inserted > 0 {
		s.m.interceptor.Invalidate()
	}
}
