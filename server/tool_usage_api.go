// Ported from sharenjun/ARTEX-main@cf084b8 server/tools_api.go::pgToolUsage（B1 工具调用账本）
package server

import (
	"net/http"
	"strconv"
)

func (s *Server) pgToolUsage(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	taskID := int64(0)
	if raw := r.URL.Query().Get("task_id"); raw != "" {
		var err error
		taskID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || taskID <= 0 {
			writeErr(w, 400, "invalid task_id")
			return
		}
	}
	rows, err := pg.ToolUsageByAgent(taskID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"usage": rows, "task_id": taskID, "history_note": "旧记录和未返回的调用为 unknown；已归档任务的历史总量仍在 tools.calls，角色/结果明细仅包含当前账本。"})
}
