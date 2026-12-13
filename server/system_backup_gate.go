// P21（RuoJi6/ARTEX@c556195 server/system_backup.go）的恢复开关：本仓要求显式
// GHOUL_RESTORE=on 才允许上传备份，且请求必须带 confirm=restore，避免误触。
package server

import (
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/internal/envcompat"
)

const settingRestoreEnabledEnv = "GHOUL_RESTORE"

// restoreEnabled reports whether this deployment allows restoring a backup.
func restoreEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(envcompat.Get(settingRestoreEnabledEnv, "ARTEX_RESTORE"))) {
	case "1", "on", "true", "yes":
		return true
	}
	return false
}

// gateBackupRestore wraps the restore handler with the env switch and an explicit
// confirmation marker, so a stray POST cannot replace the whole database.
func (s *Server) gateBackupRestore(w http.ResponseWriter, r *http.Request) {
	if !restoreEnabled() {
		writeProductError(w, http.StatusForbidden, "restore_disabled",
			"恢复功能未启用：请设置 GHOUL_RESTORE=on 后重启，再从设置页上传备份", nil)
		return
	}
	if strings.TrimSpace(r.URL.Query().Get("confirm")) != "restore" {
		writeProductError(w, http.StatusBadRequest, "restore_unconfirmed",
			"缺少确认参数 confirm=restore", nil)
		return
	}
	s.backupRestore(w, r)
}
