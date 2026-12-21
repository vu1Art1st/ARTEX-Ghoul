package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"

	"github.com/Autumn-27/artex/agent"
)

// Ported from wpsec/ARTEX-Pro@1bc088e server/orchestration.go (report prompt/tool migration)
const updateFindingReportLegacyDescription = `为已登记的漏洞写入/更新【详细报告】(Markdown 全文,整段覆盖旧内容)。finding_id 传 report_finding 返回的那个 id("finding recorded: <id>" 里的数字)。报告必须按顺序包含非空二级章节：## 概述、## 影响与危害、## 受影响范围、## 复现步骤、## 证据、## PoC、## 根因分析、## 修复建议。HTTP 漏洞的复现步骤和 PoC 都必须包含可直接粘贴到 Yakit 的原始请求包代码块（METHOD /path HTTP/1.1、Host 及必要请求头/请求体）；无独立 PoC 时在 PoC 章节明确写“复现步骤即为 PoC”。结构校验失败时报告不会入库。`

const findingReportToolDescription = "为已登记的漏洞一次写入/更新【详细报告】和【交付报告】(Markdown 全文，整段覆盖)。finding_id 传 finding_node_id（report_finding 第一行的数字）。" + agent.DeliveryReportSaveGuidance + "保存时由平台在证据说明内成对附加全部已绑定 HTTP 请求和响应。正文按材料用途称呼，不抄写内部证据 ID 或重复报文。cvss_vector 提供完整 CVSS 4.0 Base 向量。"

func (s *Server) migrateDeliveryReportPromptAndTool() {
	if !deliveryReportV2Enabled() {
		return
	}
	s.migrateFindingReportToolSchema()
	s.migrateReporterDefaultPromptV22()
	s.migrateReporterTriggerMessageDeliveryV2()
}

const reporterToolCallMessageLegacyDeliveryV1 = "上面刚有一个漏洞被 report_finding 登记。请读取返回 JSON 的 finding_id（独立漏洞记录 ID）与 finding_node_id（探索节点 ID），" +
	"先用 get_finding_traffic(finding_id) 读取当前证据清单及其 version（空清单是正常情况，照常写报告）；" +
	"若运行指引启用自动绑定，在读取前先核实并关联本次漏洞的流量。节点详情使用 finding_node_id。" +
	"最后调用 update_finding_report(finding_id=finding_node_id, report, evidence_version=实际读取版本) 保存，" +
	"evidence_version 必须传，否则报告会被永久标记为待更新。不要混用两种编号。"

func (s *Server) migrateReporterTriggerMessageDeliveryV2() {
	const flag = "reporter_trigger_delivery_v2"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }()
	triggers, err := s.m.pg.ListTriggersFor("reporter")
	if err != nil {
		log.Printf("[reporter] 读取触发器失败: %v", err)
		return
	}
	for _, t := range triggers {
		if !t.OnToolCall || t.ToolCallMessage != reporterToolCallMessageLegacyDeliveryV1 {
			continue
		}
		t.ToolCallMessage = reporterToolCallMessage
		if err := s.m.pg.UpdateTrigger(t); err != nil {
			log.Printf("[reporter] 升级交付报告触发消息失败: %v", err)
			return
		}
		log.Printf("[reporter] 触发消息已升级为一次保存详细报告与交付报告")
	}
}

func (s *Server) migrateFindingReportToolSchema() {
	const flag = "reporter_report_tool_schema_delivery_v2"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	tool := s.toolUpdateFindingReport()
	current, err := s.m.pg.GetTool(tool.Name())
	if err != nil {
		log.Printf("[reporter] 读取报告工具配置失败: %v", err)
		return
	}
	if current == nil || !current.System {
		return
	}
	description := current.Description
	if description == updateFindingReportLegacyDescription {
		description = tool.Description()
	}
	schema, err := json.Marshal(tool.InputSchema())
	if err != nil {
		log.Printf("[reporter] 编码报告工具 schema 失败: %v", err)
		return
	}
	if err := s.m.pg.RefreshToolDefaults(tool.Name(), description, schema); err != nil {
		log.Printf("[reporter] 刷新报告工具 schema 失败: %v", err)
		return
	}
	if err := s.m.pg.SetSetting(flag, "true"); err != nil {
		log.Printf("[reporter] 保存报告工具 schema 迁移标记失败: %v", err)
		return
	}
	log.Printf("[reporter] 已更新报告工具参数 schema（支持交付报告与 CVSS 4.0 向量）")
}

func reporterPromptHashNeedsDeliveryUpgrade(hash string) bool {
	switch hash {
	case "42f7eee6674be2cb290535cddf0e8ea052665a3ad7f6c4cdf5060d611e0e64e1": // 本仓库旧版 8 章节详细报告默认提示词
		return true
	}
	return false
}

func (s *Server) migrateReporterDefaultPromptV22() {
	const flag = "reporter_prompt_delivery_template_v22"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	agentRow, err := s.m.pg.GetAgentByKey("reporter")
	if err != nil {
		log.Printf("[reporter] 读取 agent 失败: %v", err)
		return
	}
	if agentRow == nil {
		return
	}
	current, err := s.m.pg.CurrentPrompt(agentRow.ID)
	if err != nil {
		log.Printf("[reporter] 读取 prompt 失败: %v", err)
		return
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(current)))
	if reporterPromptHashNeedsDeliveryUpgrade(hash) {
		if _, err := s.m.pg.ResetPromptToDefault(agentRow.ID, agent.ReporterDefaultPrompt); err != nil {
			log.Printf("[reporter] 升级默认交付报告提示词失败: %v", err)
			return
		}
		log.Printf("[reporter] 默认提示词已升级为详细报告 + 交付报告双报告规范")
	}
	if err := s.m.pg.SetSetting(flag, "true"); err != nil {
		log.Printf("[reporter] 保存默认提示词迁移标记失败: %v", err)
	}
}
