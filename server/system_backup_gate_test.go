// 本仓为 P21 补充的用例（非源文件直搬）：恢复开关与显式确认的守护，
// 对应台账里「恢复需 GHOUL_RESTORE=on + 显式确认」。
package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBackupRestoreGate(t *testing.T) {
	s := &Server{}

	t.Run("disabled by default", func(t *testing.T) {
		t.Setenv("GHOUL_RESTORE", "")
		t.Setenv("ARTEX_RESTORE", "")
		w := httptest.NewRecorder()
		s.gateBackupRestore(w, httptest.NewRequest(http.MethodPost, "/api/system/backup/restore?confirm=restore", strings.NewReader("x")))
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"restore_disabled"`) {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("enabled but unconfirmed", func(t *testing.T) {
		t.Setenv("GHOUL_RESTORE", "on")
		w := httptest.NewRecorder()
		s.gateBackupRestore(w, httptest.NewRequest(http.MethodPost, "/api/system/backup/restore", strings.NewReader("x")))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"restore_unconfirmed"`) {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("legacy env still works", func(t *testing.T) {
		t.Setenv("GHOUL_RESTORE", "")
		t.Setenv("ARTEX_RESTORE", "1")
		if !restoreEnabled() {
			t.Fatal("ARTEX_RESTORE=1 should enable restore")
		}
	})
}
