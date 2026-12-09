// Ported from sharenjun/ARTEX-main@cf084b8 server/finding_cases.go（B9 归并判断融合）：
// 建议池列表与裁决两个入口。接受建议走与人工归并相同的落库路径；否决建议会写入
// finding_case_blocks，成为自动归并的永久否定约束。
package server

import (
	"net/http"

	"github.com/Autumn-27/artex/db"
)

func (s *Server) caseSuggestions(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	items, err := pg.FindingCaseSuggestions(int64(atoiDefault(r.URL.Query().Get("task_id"), 0)))
	if err != nil {
		writeErr(w, 500, "读取归并建议失败: "+err.Error())
		return
	}
	writeJSON(w, 200, items)
}

func (s *Server) resolveCaseSuggestion(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "无效的归并建议编号")
		return
	}
	var req struct {
		Accept bool `json:"accept"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	caseID, err := pg.ResolveFindingCaseSuggestion(r.Context(), id, req.Accept)
	if err != nil {
		if err == db.ErrFindingCaseConflict {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 409, err.Error())
		return
	}
	// 报告重排沿用本仓库既有入口（POST .../regenerate）：这里只落归并决定，
	// 与人工归并的行为保持一致，避免两条路径产生不同的报告触发语义。
	writeJSON(w, http.StatusOK, map[string]any{"case_id": i64s(caseID), "accepted": req.Accept})
}
