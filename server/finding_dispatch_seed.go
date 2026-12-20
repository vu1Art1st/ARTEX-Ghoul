// Ported from IcebergN2026/artex-ld@f89a374 server/orchestration.go（seedVulnDispatcherAgent 与相关常量，B4）
// 说明：本批只移植首次播种当前版本；源的存量提示词/触发消息一次性升级（upgradeVulnDispatcherV2 等）
// 面向其历史库，新仓库无旧行，未移植（见台账偏差）。
package server

import (
	"log"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

const vulnDispatcherDescription = "由 planner 确认 finding 满足当前 execution mode 的处置前提后显式调用：执行约束检查、资产去重，并按漏洞类型派发或追加内网渗透子任务。"

const vulnDispatcherFindingMessage = "Planner 已确认以下 finding 需要评估后续处置：[vulnclass=__VULNCLASS__/severity=__SEVERITY__] __SUMMARY__。先读显式派发上下文的 execution_mode：" +
	"foothold 或缺失时，仅 vulnclass ∈ {getshell,webshell,reverse_shell} 且 severity ∈ {critical,high}，并有 WebShell 可连接、交互命令回显或 C2/反弹会话上线证据才评估派发；" +
	"vulnerability_only 时，vulnclass ∈ {rce,file_upload,deserialization,privesc,获取目标权限} 且 severity ∈ {critical,high}、已有可复现确认证据，可评估派发内网渗透子任务，不要求立足点。" +
	"其他漏洞档不派。派发前按提示词查父任务图去重。"

// vulnDispatcherLegacyTemplateRefs 只用于兼容旧默认提示词；新提示词直接保存稳定 nkey。
var vulnDispatcherLegacyTemplateRefs = map[string]string{
	"内网渗透": "【TPL_ID_内网渗透】",
	"权限提升": "【TPL_ID_权限提升】",
	"漏洞利用": "【TPL_ID_漏洞利用】",
	"漏洞挖掘": "【TPL_ID_漏洞挖掘】",
	"代码审计": "【TPL_ID_代码审计】",
}

func (s *Server) resolveVulnDispatcherPrompt(tmpl string) string {
	prompt := tmpl
	for key, placeholder := range vulnDispatcherLegacyTemplateRefs {
		prompt = strings.ReplaceAll(prompt, "planner_template_id="+placeholder, "planner_template_nkey="+key)
	}
	return prompt
}

// seedVulnDispatcherAgent 预置「漏洞派发」自定义 agent：Planner 确认 execution mode 证据前提后显式派发。
func (s *Server) seedVulnDispatcherAgent() {
	const flag = "vuln_dispatcher_seed_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }() // 无论成功与否只尝试一次

	if exist, _ := s.m.pg.GetAgentByKey("vuln_dispatcher"); exist != nil {
		return // key 已被占用(用户手建过)——不覆盖
	}
	a, err := s.m.pg.CreateAgent("vuln_dispatcher", "漏洞派发", vulnDispatcherDescription)
	if err != nil {
		log.Printf("[vuln_dispatcher] 创建 agent 失败: %v", err)
		return
	}
	prompt := s.resolveVulnDispatcherPrompt(agent.VulnDispatcherDefaultPrompt)
	if err := s.m.pg.SeedPromptIfEmpty(a.ID, prompt); err != nil {
		log.Printf("[vuln_dispatcher] seed prompt 失败: %v", err)
	}
	if err := s.m.pg.SetAgentTriggerBehavior("vuln_dispatcher", "serial", "by_task", 0); err != nil {
		log.Printf("[vuln_dispatcher] 设置触发运行策略失败: %v", err)
	}
	// 最小工具面：只读 + 新建子任务 + 向同血缘运行中内网子任务补充 Finding。
	if err := s.m.pg.AddAgentToToolBinding("vuln_dispatcher", []string{
		"spawn_task", "check_internal_asset_task", "append_finding_to_task", "list_llm_profiles", "get_task_node_detail", "list_task_findings", "get_task_graph", "list_task_constraints",
	}); err != nil {
		log.Printf("[vuln_dispatcher] 绑定工具失败: %v", err)
	}
	if _, err := s.m.pg.CreateTrigger(&db.AgentTrigger{
		AgentKey:       "vuln_dispatcher",
		Enabled:        true,
		OnFinding:      false,
		FindingMessage: vulnDispatcherFindingMessage,
	}); err != nil {
		log.Printf("[vuln_dispatcher] 创建触发器失败: %v", err)
	}
	log.Printf("[vuln_dispatcher] 已预置「漏洞派发」agent + finding 触发器")
}
