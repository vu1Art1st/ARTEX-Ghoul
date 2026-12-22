package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/report"
)

// reportCoverage builds the Pojun B6 coverage/exclusion section from the
// read-only asset x dimension matrix. Disabled by default.
func (s *Server) reportCoverage(t *Task) *report.CoverageSection {
	if t == nil || t.Store == nil || !s.coverageMatrixEnabled() {
		return nil
	}
	tid, _ := strconv.ParseInt(t.ID, 10, 64)
	m := agent.CoverageMatrixForTask(s.m.Assets(), t.Store, tid)
	if m == nil || m.Assets == 0 {
		return nil
	}
	rows := make([]report.CoverageRow, 0, len(m.TopGaps))
	for _, g := range m.TopGaps {
		rows = append(rows, report.CoverageRow{Dimension: agent.DimensionLabel(g.Dimension), AssetType: g.AssetType, Untested: g.Untested, Samples: strings.Join(g.Samples, "、")})
	}
	return &report.CoverageSection{Assets: m.Assets, Tested: m.Tested, InProgress: m.InProgress, Findings: m.Findings, Rows: rows, Note: "覆盖按「资产 × 维度」计算；未测不等于有漏洞，零产出方向也计入排除范围。"}
}

func (s *Server) taskCoverageMatrix(w http.ResponseWriter, r *http.Request) {
	if !s.coverageMatrixEnabled() {
		writeErr(w, 404, "coverage matrix disabled")
		return
	}
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	tid, _ := strconv.ParseInt(t.ID, 10, 64)
	m := agent.CoverageMatrixForTask(s.m.Assets(), t.Store, tid)
	if m == nil {
		writeErr(w, 500, "coverage matrix unavailable")
		return
	}
	writeJSON(w, 200, m)
}
