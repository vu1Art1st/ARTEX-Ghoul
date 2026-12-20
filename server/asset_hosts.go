// Ported from IcebergN2026/artex-ld@f89a374 server/assets.go（B7 主机内外网分区与内网资产端点）
// 说明：源把这两个函数放在 server/assets.go；本仓库共享文件只加不改，独立成文件。
package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// parseBoolTriState 把 "true"/"false" 查询参数解析为三态指针；空或非法值返回 nil（不过滤）。
func parseBoolTriState(v string) *bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1":
		t := true
		return &t
	case "false", "0":
		f := false
		return &f
	}
	return nil
}

// getIntranetTaskAssets 返回任务范围内网（RFC1918）资产：主机信息 KV（extra）、C 段、端口与凭据。
// task_id 必填；查询失败按 writeErr 返回 500，绝不把数据库异常伪装成空资产列表。
func (s *Server) getIntranetTaskAssets(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	taskID, err := strconv.ParseInt(r.URL.Query().Get("task_id"), 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, 400, "task_id required")
		return
	}
	rows, err := as.Credentials().QueryIntranetAssetsByTask(taskID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if rows == nil {
		rows = []db.IntranetAssetRow{}
	}
	writeJSON(w, 200, map[string]any{"count": len(rows), "assets": rows})
}
