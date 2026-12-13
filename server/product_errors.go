// Ported from RuoJi6/ARTEX@c556195 server/product_errors.go（P21 备份/恢复的错误信封）。
package server

import "net/http"

// writeProductError writes a machine-readable error envelope: {"error","code"}
// plus optional params, so the settings UI can branch on the code (e.g. 备份忙、
// 有运行中任务) instead of matching localized text.
func writeProductError(w http.ResponseWriter, status int, code, message string, params map[string]any) {
	payload := map[string]any{"error": message, "code": code}
	if len(params) > 0 {
		payload["params"] = params
	}
	writeJSON(w, status, payload)
}
