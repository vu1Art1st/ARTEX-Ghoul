package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

// CoverageRecorder is injected by the server; nil makes record_coverage unavailable.
var CoverageRecorder func(taskID int64, riskClass, outcome, note, actor string) error

func (t *ToolSet) coverageEntries() ([]db.CoverageEntry, error) {
	if CoverageLister == nil || t.taskID <= 0 {
		return nil, nil
	}
	return CoverageLister(t.taskID)
}

// CoverageLister is injected by the server.
var CoverageLister func(taskID int64) ([]db.CoverageEntry, error)

func (t *ToolSet) recordCoverage() actool.CoreTool {
	return writeTool("record_coverage",
		"登记风险类别覆盖结论（BaaRai B4）。outcome: reported|no_issue_found|ruled_out|not_applicable|needs_follow_up；未覆盖的风险类别保持未检查，不得由缺少 finding 推断为无问题。",
		obj(map[string]any{
			"risk_class": str("风险类别（例如 SQL 注入/越权/上传）"),
			"outcome":    map[string]any{"type": "string", "enum": []string{"reported", "no_issue_found", "ruled_out", "not_applicable", "needs_follow_up"}},
			"note":       str("可选：依据、证据引用与未覆盖边界"),
		}, "risk_class", "outcome"), func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				RiskClass, Outcome, Note string
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.taskID <= 0 {
				return actool.Errorf("record_coverage 需要任务上下文"), nil
			}
			if CoverageRecorder == nil {
				return actool.Errorf("coverage ledger 未启用"), nil
			}
			if err := CoverageRecorder(t.taskID, a.RiskClass, a.Outcome, a.Note, t.worker); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return actool.Text(fmt.Sprintf("coverage recorded: %s => %s", strings.TrimSpace(a.RiskClass), strings.TrimSpace(a.Outcome))), nil
		})
}

// CoverageLedgerBlock returns a compact planner/worker prompt block when enabled.
func CoverageLedgerBlock(entries []db.CoverageEntry) string {
	var b strings.Builder
	b.WriteString("\n\n━━ 覆盖台账（风险类别维度，默认关闭时不会注入）━━\n已登记：")
	if len(entries) == 0 {
		b.WriteString("暂无；未登记的风险类别视为未检查，不得推断为无问题。")
		return b.String()
	}
	for _, e := range entries {
		b.WriteString(fmt.Sprintf("\n- %s：%s", e.RiskClass, e.Outcome))
		if strings.TrimSpace(e.Note) != "" {
			b.WriteString("（" + e.Note + "）")
		}
	}
	return b.String()
}

// CoverageFrontierLister is injected by the server.
var CoverageFrontierLister func(taskID int64) ([]db.CoverageFrontierCell, error)

func CoverageFrontierBlock(cells []db.CoverageFrontierCell) string {
	if len(cells) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n━━ 覆盖前沿（未覆盖优先）━━")
	sort.Slice(cells, func(i, j int) bool {
		if cells[i].State != cells[j].State {
			return cells[i].State == "untested"
		}
		return cells[i].RiskArea < cells[j].RiskArea
	})
	for i, c := range cells {
		if i >= 25 {
			break
		}
		b.WriteString("\n- " + c.Surface + " / " + c.RiskArea + "：" + c.State)
		if c.Vector != "" {
			b.WriteString("（vector=" + c.Vector + "）")
		}
	}
	return b.String()
}
