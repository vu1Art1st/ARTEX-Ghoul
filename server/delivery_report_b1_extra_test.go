package server

import (
	"os"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
)

func TestDeliveryReportV2Enabled(t *testing.T) {
	t.Setenv("GHOUL_DELIVERY_REPORT_V2", "")
	t.Setenv("ARTEX_DELIVERY_REPORT_V2", "")
	if !deliveryReportV2Enabled() {
		t.Fatal("default must be enabled")
	}
	t.Setenv("GHOUL_DELIVERY_REPORT_V2", "off")
	if deliveryReportV2Enabled() {
		t.Fatal("off must disable")
	}
	// GHOUL_* wins over legacy ARTEX_*.
	t.Setenv("GHOUL_DELIVERY_REPORT_V2", "true")
	t.Setenv("ARTEX_DELIVERY_REPORT_V2", "off")
	if !deliveryReportV2Enabled() {
		t.Fatal("GHOUL_* must take precedence")
	}
}

func TestValidateDeliveryReportTemplateFixture(t *testing.T) {
	vector := "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:L/VI:N/VA:N/SC:N/SI:N/SA:N"
	valid := deliveryReportFixture("重复请求的实际影响未验证。", vector)
	if err := validateDeliveryReportTemplate(valid, vector); err != nil {
		t.Fatalf("fixture must validate: %v", err)
	}
	bad := []struct{ name, report string }{
		{"wrong section order", strings.Replace(valid, "## 修复建议", "## 测试过程", 1)},
		{"missing section", strings.Replace(valid, "## Burp 复现", "## 其他标题", 1)},
		{"invalid vector", strings.Replace(valid, vector, "CVSS:4.0/AV:N", 1)},
		{"attack chain without tree", strings.Replace(valid, "└─ 请求结果和业务影响未验证", "请求结果和业务影响未验证", 1)},
		{"duplicate section", valid + "\n\n## 描述\n重复章节。"},
	}
	for _, tc := range bad {
		if err := validateDeliveryReportTemplate(tc.report, vector); err == nil {
			t.Errorf("%s: invalid report accepted", tc.name)
		}
	}
}

func TestReporterDeliveryPromptMigration(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	agentRow, err := s.m.pg.GetAgentByKey("reporter")
	if err != nil || agentRow == nil {
		t.Fatalf("reporter agent: %v", err)
	}
	if reporterPromptHashNeedsDeliveryUpgrade("42f7eee6674be2cb290535cddf0e8ea052665a3ad7f6c4cdf5060d611e0e64e1") != true {
		t.Fatal("known legacy default hash must be recognized")
	}
	if reporterPromptHashNeedsDeliveryUpgrade("deadbeef") {
		t.Fatal("unknown hash must not be upgraded")
	}
	legacy, err := os.ReadFile("testdata/reporter-default-legacy-8section.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.pg.SavePrompt(agentRow.ID, string(legacy), "legacy default", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.pg.Exec(`DELETE FROM settings WHERE key='reporter_prompt_delivery_template_v22'`); err != nil {
		t.Fatal(err)
	}
	s.migrateReporterDefaultPromptV22()
	got, err := s.m.pg.CurrentPrompt(agentRow.ID)
	if err != nil || got != agent.ReporterDefaultPrompt {
		t.Fatalf("legacy default was not upgraded: err=%v", err)
	}
	// A user-edited prompt must be preserved.
	if _, err := s.m.pg.SavePrompt(agentRow.ID, "my custom reporter prompt", "custom", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.pg.Exec(`DELETE FROM settings WHERE key='reporter_prompt_delivery_template_v22'`); err != nil {
		t.Fatal(err)
	}
	s.migrateReporterDefaultPromptV22()
	got, _ = s.m.pg.CurrentPrompt(agentRow.ID)
	if got != "my custom reporter prompt" {
		t.Fatal("custom reporter prompt was overwritten")
	}
}

func TestFindingReportToolSchemaMigration(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	tool := s.toolUpdateFindingReport()
	if err := s.m.pg.RefreshToolDefaults(tool.Name(), updateFindingReportLegacyDescription, []byte(`{"type":"object"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.pg.Exec(`DELETE FROM settings WHERE key='reporter_report_tool_schema_delivery_v2'`); err != nil {
		t.Fatal(err)
	}
	s.migrateFindingReportToolSchema()
	current, err := s.m.pg.GetTool(tool.Name())
	if err != nil || current == nil {
		t.Fatalf("tool after migration: %v", err)
	}
	if current.Description != findingReportToolDescription {
		t.Fatal("legacy report tool description was not upgraded")
	}
	if !strings.Contains(string(current.Schema), "delivery_report") {
		t.Fatalf("new report tool schema missing delivery_report: %s", current.Schema)
	}
}
