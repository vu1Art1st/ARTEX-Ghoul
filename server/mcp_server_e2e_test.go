// Ported from RuoJi6/ARTEX@c556195 server/mcp_server_test.go 的端到端用例，
// 改为直接用 HTTP JSON-RPC 驱动（源侧用仓库内 mcphttp 客户端，本仓未移植该客户端）。
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

type mcpE2E struct {
	s     *Server
	token string // 只读令牌明文
	full  string // 全权限令牌明文
	id    int64
}

func mcpE2ESetup(t *testing.T) *mcpE2E {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	if err := m.pg.SetBool(db.SettingMCPServerEnabled, true); err != nil {
		t.Fatal(err)
	}
	readTok, readPlain, err := m.pg.CreateAPIToken(db.APITokenInput{Name: "e2e-read", Scopes: []string{db.APIScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	fullTok, fullPlain, err := m.pg.CreateAPIToken(db.APITokenInput{
		Name:   "e2e-full",
		Scopes: []string{db.APIScopeRead, db.APIScopeTaskCreate, db.APIScopeTaskControl},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = m.pg.DeleteAPIToken(readTok.ID)
		_ = m.pg.DeleteAPIToken(fullTok.ID)
	})
	return &mcpE2E{s: s, token: readPlain, full: fullPlain, id: readTok.ID}
}

func (e *mcpE2E) post(t *testing.T, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, mcpEndpointPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.s.Handler().ServeHTTP(w, r)
	return w
}

func mcpToolNames(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	names := make([]string, 0, len(out.Result.Tools))
	for _, tool := range out.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// 端到端：真实 Postgres 令牌 → initialize / tools 可见性 / 调用 / 审计 / 吊销。
func TestMCPServerPostgresEndToEnd(t *testing.T) {
	e := mcpE2ESetup(t)

	init := e.post(t, e.token, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if init.Code != http.StatusOK || !strings.Contains(init.Body.String(), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("initialize status=%d body=%s", init.Code, init.Body.String())
	}

	readNames := mcpToolNames(t, e.post(t, e.token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	hasSpawn := false
	for _, n := range readNames {
		if n == "spawn_task" {
			hasSpawn = true
		}
	}
	if hasSpawn || len(readNames) == 0 {
		t.Fatalf("read token saw spawn_task=%v tools=%v", hasSpawn, readNames)
	}
	fullNames := mcpToolNames(t, e.post(t, e.full, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
	found := false
	for _, n := range fullNames {
		if n == "spawn_task" {
			found = true
		}
	}
	if !found {
		t.Fatalf("full token cannot see spawn_task: %v", fullNames)
	}

	// 只读令牌越权调用写工具 → isError 结果 + 审计仍在。
	call := e.post(t, e.token, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"spawn_task","arguments":{"goal":"x"}}}`)
	if call.Code != http.StatusOK || !strings.Contains(call.Body.String(), `"isError":true`) {
		t.Fatalf("scope violation status=%d body=%s", call.Code, call.Body.String())
	}
	// 只读工具可调用并返回 JSON 文本。
	list := e.post(t, e.token, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_task_categories","arguments":{}}}`)
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), `"isError":true`) {
		t.Fatalf("list_task_categories status=%d body=%s", list.Code, list.Body.String())
	}
	audit, err := e.s.m.pg.ListMCPAudit(e.id, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) != 2 {
		t.Fatalf("audit rows=%d, want 2 (one denied, one ok)", len(audit))
	}

	// 吊销后立即失效。
	if err := e.s.m.pg.RevokeAPIToken(e.id); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, e.token, `{"jsonrpc":"2.0","id":6,"method":"ping"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status=%d", w.Code)
	}

	// 关闭开关后 /mcp 一律 404（与未知路径不可区分）。
	if err := e.s.m.pg.SetBool(db.SettingMCPServerEnabled, false); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, e.full, `{"jsonrpc":"2.0","id":7,"method":"ping"}`); w.Code != http.StatusNotFound {
		t.Fatalf("disabled status=%d", w.Code)
	}
}
