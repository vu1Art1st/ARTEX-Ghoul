// Ported from RuoJi6/ARTEX@c556195 server/mcp_server_test.go（P19，去掉需要 mcphttp 客户端与 Postgres 的端到端用例，另见 mcp_server_e2e_test.go）
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"golang.org/x/crypto/bcrypt"
)

// mcpTestBasicAuthStore 让 Basic Auth 门处于关闭态：MCP 用例只验证令牌路径，
// 不关心 Basic Auth 配置来源。
type mcpTestBasicAuthStore struct{}

func (mcpTestBasicAuthStore) GetSetting(string) (string, bool, error) { return "", false, nil }

func (mcpTestBasicAuthStore) SetSettingContext(context.Context, string, string) error { return nil }

// mcpMemoryStore backs the endpoint without PostgreSQL.
type mcpMemoryStore struct {
	mu      sync.Mutex
	enabled bool
	tokens  map[string]*db.APIToken
	access  string // JSON stored under db.SettingMCPServerAccess
	touched []int64
	audit   []db.MCPAuditEntry
}

func (m *mcpMemoryStore) GetBool(key string, def bool) bool {
	if key == db.SettingMCPServerEnabled {
		return m.enabled
	}
	return def
}

func (m *mcpMemoryStore) GetSetting(key string) (string, bool, error) {
	if key == db.SettingMCPServerAccess && m.access != "" {
		return m.access, true, nil
	}
	return "", false, nil
}

func (m *mcpMemoryStore) APITokenByHash(hash string) (*db.APIToken, error) {
	return m.tokens[hash], nil
}

func (m *mcpMemoryStore) TouchAPIToken(id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.touched = append(m.touched, id)
	return nil
}

func (m *mcpMemoryStore) InsertMCPAudit(e db.MCPAuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit = append(m.audit, e)
	return nil
}

func (m *mcpMemoryStore) add(id int64, plaintext string, scopes ...string) *db.APIToken {
	token := &db.APIToken{ID: id, Name: "token-" + strconv.FormatInt(id, 10), Scopes: scopes}
	m.tokens[db.HashAPIToken(plaintext)] = token
	return token
}

const (
	mcpTestReadToken = db.APITokenPrefix + "read-only"
	mcpTestFullToken = db.APITokenPrefix + "full"
)

func mcpTestServer(t *testing.T) (*Server, *mcpMemoryStore) {
	t.Helper()
	store := &mcpMemoryStore{enabled: true, tokens: map[string]*db.APIToken{}}
	store.add(1, mcpTestReadToken, db.APIScopeRead)
	store.add(2, mcpTestFullToken, db.APIScopeRead, db.APIScopeTaskCreate, db.APIScopeTaskControl)
	s := &Server{jwtKey: []byte("test-only-signing-key-32-characters"), mcpStoreOverride: store}
	if err := s.basicAuth.load(mcpTestBasicAuthStore{}); err != nil {
		t.Fatal(err)
	}
	return s, store
}

func mcpPost(s *Server, token, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, mcpEndpointPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

type mcpTestResponse struct {
	ID     json.RawMessage `json:"id"`
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Tools           []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
			Annotations struct {
				ReadOnlyHint bool `json:"readOnlyHint"`
			} `json:"annotations"`
		} `json:"tools"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *mcpRPCError `json:"error"`
}

func decodeMCP(t *testing.T, w *httptest.ResponseRecorder) mcpTestResponse {
	t.Helper()
	var out mcpTestResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return out
}

func TestMCPServerDisabledByDefault(t *testing.T) {
	s, store := mcpTestServer(t)
	store.enabled = false
	if w := mcpPost(s, mcpTestFullToken, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); w.Code != http.StatusNotFound {
		t.Fatalf("disabled endpoint status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestMCPServerAuthentication(t *testing.T) {
	s, store := mcpTestServer(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	past := time.Now().Add(-time.Minute)
	store.add(3, db.APITokenPrefix+"revoked", db.APIScopeRead).RevokedAt = &past
	store.add(4, db.APITokenPrefix+"expired", db.APIScopeRead).ExpiresAt = &past
	adminJWT, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{
		"missing": "", "unknown": db.APITokenPrefix + "nope", "revoked": db.APITokenPrefix + "revoked",
		"expired": db.APITokenPrefix + "expired", "admin jwt": adminJWT,
	} {
		w := mcpPost(s, token, ping)
		if w.Code != http.StatusUnauthorized || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: status=%d challenge=%q", name, w.Code, w.Header().Get("WWW-Authenticate"))
		}
	}
	if w := mcpPost(s, mcpTestReadToken, ping); w.Code != http.StatusOK || decodeMCP(t, w).Error != nil {
		t.Fatalf("valid token status=%d body=%s", w.Code, w.Body.String())
	}
	if len(store.touched) != 1 || store.touched[0] != 1 {
		t.Fatalf("touched=%v, want only the valid token", store.touched)
	}
	// The token is accepted from the Authorization header only.
	r := httptest.NewRequest(http.MethodPost, mcpEndpointPath+"?token="+mcpTestReadToken, strings.NewReader(ping))
	r.AddCookie(&http.Cookie{Name: "artex_token", Value: mcpTestReadToken})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("query/cookie token status=%d", w.Code)
	}
}

// /mcp must stay reachable with an access token while the Basic Auth gate is
// on, and Basic credentials must not open it.
func TestMCPServerBypassesBasicAuthGate(t *testing.T) {
	s, _ := mcpTestServer(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("gate-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	s.basicAuth.cfg = basicAuthConfig{Enabled: true, Username: "gate", PasswordHash: string(hash), Revision: "r1"}

	health := httptest.NewRecorder()
	s.Handler().ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	// 本仓的 Basic Auth 门只回标准 WWW-Authenticate，不带源侧的 X-Artex-Auth
	// 会话恢复头（该头属未移植的 X-Artex-Auth 能力，见台账 B1 偏差 2）。
	if health.Code != http.StatusUnauthorized || health.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("gate should still protect /api: status=%d", health.Code)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if w := mcpPost(s, mcpTestReadToken, ping); w.Code != http.StatusOK {
		t.Fatalf("token behind gate status=%d body=%s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest(http.MethodPost, mcpEndpointPath, strings.NewReader(ping))
	r.SetBasicAuth("gate", "gate-password")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("basic credentials on /mcp status=%d, want 401", w.Code)
	}
}

func TestMCPServerTransportRules(t *testing.T) {
	s, _ := mcpTestServer(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if w := mcpPost(s, mcpTestReadToken, ping, "Origin", "https://evil.example"); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status=%d", w.Code)
	}
	if w := mcpPost(s, mcpTestReadToken, ping, "Origin", "http://example.com"); w.Code != http.StatusOK {
		t.Fatalf("same-origin status=%d", w.Code)
	}
	if w := mcpPost(s, mcpTestReadToken, ping); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("/mcp must not send CORS headers")
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		r := httptest.NewRequest(method, mcpEndpointPath, nil)
		r.Header.Set("Authorization", "Bearer "+mcpTestReadToken)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
			t.Errorf("%s status=%d allow=%q", method, w.Code, w.Header().Get("Allow"))
		}
	}
	if w := mcpPost(s, mcpTestReadToken, `[`+ping+`]`); w.Code != http.StatusBadRequest || decodeMCP(t, w).Error.Code != rpcInvalidRequest {
		t.Fatalf("batch status=%d body=%s", w.Code, w.Body.String())
	}
	if w := mcpPost(s, mcpTestReadToken, `{not json`); w.Code != http.StatusBadRequest || decodeMCP(t, w).Error.Code != rpcParseError {
		t.Fatalf("bad json status=%d body=%s", w.Code, w.Body.String())
	}
	if w := mcpPost(s, mcpTestReadToken, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); w.Code != http.StatusAccepted || w.Body.Len() != 0 {
		t.Fatalf("notification status=%d body=%q", w.Code, w.Body.String())
	}
	if out := decodeMCP(t, mcpPost(s, mcpTestReadToken, `{"jsonrpc":"2.0","id":"a","method":"resources/list"}`)); out.Error == nil || out.Error.Code != rpcMethodNotFound || string(out.ID) != `"a"` {
		t.Fatalf("unknown method: %+v", out)
	}
	if w := mcpPost(s, mcpTestReadToken, `{"jsonrpc":"2.0","id":1,"method":"ping","params":"`+strings.Repeat("x", mcpMaxBodyBytes)+`"}`); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status=%d", w.Code)
	}
}

// mcpPostFrom sends a ping from a given TCP peer with optional X-Forwarded-For.
func mcpPostFrom(s *Server, peer string, forwarded ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, mcpEndpointPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	r.RemoteAddr = peer
	r.Header.Set("Authorization", "Bearer "+mcpTestReadToken)
	for _, value := range forwarded {
		r.Header.Add("X-Forwarded-For", value)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestMCPServerSourceAllowlist(t *testing.T) {
	s, store := mcpTestServer(t)
	// No allowlist: any source.
	if w := mcpPostFrom(s, "203.0.113.9:4000"); w.Code != http.StatusOK {
		t.Fatalf("no allowlist status=%d", w.Code)
	}

	store.access = `{"allowed_ips":["198.51.100.7","10.1.0.0/16","2001:db8::/32"]}`
	for peer, want := range map[string]int{
		"198.51.100.7:1":          http.StatusOK,
		"10.1.200.3:1":            http.StatusOK,
		"[2001:db8::5]:1":         http.StatusOK,
		"[::ffff:198.51.100.7]:1": http.StatusOK, // IPv4-mapped peer matches the IPv4 entry
		"198.51.100.8:1":          http.StatusForbidden,
		"10.2.0.1:1":              http.StatusForbidden,
		"[2001:db9::1]:1":         http.StatusForbidden,
		"not-an-address":          http.StatusForbidden,
	} {
		if w := mcpPostFrom(s, peer); w.Code != want {
			t.Errorf("peer %s status=%d want %d", peer, w.Code, want)
		}
	}
	// The allowlist is checked before the token: a blocked source gets 403
	// whether or not it holds a valid token, and the token is never touched.
	before := len(store.touched)
	r := httptest.NewRequest(http.MethodPost, mcpEndpointPath, strings.NewReader(`{}`))
	r.RemoteAddr = "198.51.100.8:1"
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "198.51.100.8") {
		t.Fatalf("blocked source without token status=%d body=%s", w.Code, w.Body.String())
	}
	mcpPostFrom(s, "198.51.100.8:1")
	if len(store.touched) != before {
		t.Fatal("token was looked up for a blocked source")
	}

	// Without a trusted proxy, X-Forwarded-For is ignored: it cannot be used to
	// claim an allowed address, and an allowed peer is not affected by it.
	if w := mcpPostFrom(s, "203.0.113.9:1", "198.51.100.7"); w.Code != http.StatusForbidden {
		t.Fatalf("spoofed X-Forwarded-For status=%d", w.Code)
	}
	if w := mcpPostFrom(s, "198.51.100.7:1", "203.0.113.9"); w.Code != http.StatusOK {
		t.Fatalf("allowed peer with foreign X-Forwarded-For status=%d", w.Code)
	}

	// Behind a trusted proxy the rightmost untrusted hop is the client.
	store.access = `{"allowed_ips":["198.51.100.7"],"trusted_proxies":["127.0.0.1","10.9.0.0/24"]}`
	for name, tc := range map[string]struct {
		peer      string
		forwarded []string
		want      int
	}{
		"client via proxy":               {"127.0.0.1:1", []string{"198.51.100.7"}, http.StatusOK},
		"other client via proxy":         {"127.0.0.1:1", []string{"203.0.113.9"}, http.StatusForbidden},
		"client forges leftmost entry":   {"127.0.0.1:1", []string{"198.51.100.7, 203.0.113.9"}, http.StatusForbidden},
		"two trusted proxies":            {"127.0.0.1:1", []string{"203.0.113.1, 198.51.100.7, 10.9.0.4"}, http.StatusOK},
		"header split across lines":      {"127.0.0.1:1", []string{"198.51.100.7", "10.9.0.4"}, http.StatusOK},
		"proxy sends no header":          {"127.0.0.1:1", nil, http.StatusForbidden},
		"malformed hop stops the chain":  {"127.0.0.1:1", []string{"198.51.100.7, garbage, 10.9.0.4"}, http.StatusForbidden},
		"untrusted peer ignores header":  {"203.0.113.9:1", []string{"198.51.100.7"}, http.StatusForbidden},
		"allowed client connects direct": {"198.51.100.7:1", nil, http.StatusOK},
	} {
		if w := mcpPostFrom(s, tc.peer, tc.forwarded...); w.Code != tc.want {
			t.Errorf("%s: status=%d want %d", name, w.Code, tc.want)
		}
	}

	// The audit records the resolved client, not the proxy.
	call := httptest.NewRequest(http.MethodPost, mcpEndpointPath, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"spawn_task","arguments":{"goal":"x"}}}`))
	call.RemoteAddr = "127.0.0.1:1"
	call.Header.Set("Authorization", "Bearer "+mcpTestReadToken)
	call.Header.Set("X-Forwarded-For", "198.51.100.7")
	s.Handler().ServeHTTP(httptest.NewRecorder(), call)
	if len(store.audit) != 1 || store.audit[0].RemoteAddr != "198.51.100.7" {
		t.Fatalf("audit=%+v", store.audit)
	}

	// A corrupt configuration refuses requests instead of opening the endpoint.
	store.access = `{"allowed_ips":["nonsense"]}`
	if w := mcpPostFrom(s, "198.51.100.7:1"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("corrupt config status=%d", w.Code)
	}
}

func TestNormalizeMCPAccessConfig(t *testing.T) {
	cfg, _, err := normalizeMCPAccessConfig(mcpAccessConfig{
		AllowedIPs:     []string{" 10.0.0.5 ", "10.0.0.5/32", "192.168.1.77/24", "", "::ffff:1.2.3.4", "2001:DB8::1"},
		TrustedProxies: []string{"127.0.0.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cfg.AllowedIPs, " "); got != "10.0.0.5 192.168.1.0/24 1.2.3.4 2001:db8::1" {
		t.Fatalf("allowed=%q", got)
	}
	if len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0] != "127.0.0.1" {
		t.Fatalf("proxies=%v", cfg.TrustedProxies)
	}
	for _, bad := range []string{"example.com", "10.0.0.1/33", "10.0.0", "1.2.3.4:80", "fe80::1%eth0/64"} {
		if _, _, err := normalizeMCPAccessConfig(mcpAccessConfig{AllowedIPs: []string{bad}}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, _, err := normalizeMCPAccessConfig(mcpAccessConfig{TrustedProxies: []string{"bad"}}); err == nil || !strings.Contains(err.Error(), "可信代理") {
		t.Fatalf("proxy error=%v", err)
	}
	tooMany := make([]string, 0, maxMCPAccessEntries+1)
	for i := 0; i <= maxMCPAccessEntries; i++ {
		tooMany = append(tooMany, "10.0."+strconv.Itoa(i/256)+"."+strconv.Itoa(i%256))
	}
	if _, _, err := normalizeMCPAccessConfig(mcpAccessConfig{AllowedIPs: tooMany}); err == nil {
		t.Fatal("oversized list accepted")
	}
}

func TestMCPServerInitializeNegotiatesVersion(t *testing.T) {
	s, _ := mcpTestServer(t)
	for requested, want := range map[string]string{
		"2025-03-26": "2025-03-26", "2024-11-05": "2024-11-05", "1999-01-01": mcpProtocolVersions[0], "": mcpProtocolVersions[0],
	} {
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + requested + `","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
		if got := decodeMCP(t, mcpPost(s, mcpTestReadToken, body)).Result.ProtocolVersion; got != want {
			t.Errorf("requested %q: got %q want %q", requested, got, want)
		}
	}
}

func TestMCPServerToolsFollowTokenScopes(t *testing.T) {
	s, store := mcpTestServer(t)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	names := func(token string) map[string]bool {
		out := map[string]bool{}
		for _, tool := range decodeMCP(t, mcpPost(s, token, list)).Result.Tools {
			if tool.InputSchema["type"] != "object" {
				t.Errorf("%s: inputSchema.type=%v", tool.Name, tool.InputSchema["type"])
			}
			out[tool.Name] = tool.Annotations.ReadOnlyHint
		}
		return out
	}
	read := names(mcpTestReadToken)
	for _, name := range []string{"list_tasks", "get_task", "get_task_graph", "list_task_findings", "list_companies", "list_task_categories", "list_llm_profiles"} {
		if readOnly, ok := read[name]; !ok || !readOnly {
			t.Errorf("read token: %s listed=%v readOnly=%v", name, ok, readOnly)
		}
	}
	for _, name := range []string{"spawn_task", "pause_task", "resume_task", "add_task_hint"} {
		if _, ok := read[name]; ok {
			t.Errorf("read token must not list %s", name)
		}
	}
	full := names(mcpTestFullToken)
	if len(full) != 11 || full["spawn_task"] || full["pause_task"] {
		t.Fatalf("full token tools=%v", full)
	}
	// Nothing that edits tools, skills, MCP servers, files or settings is exposed.
	for name := range full {
		for _, banned := range []string{"custom", "skill", "mcp", "workspace", "_file", "setting", "report", "create_", "update_", "delete_"} {
			if strings.Contains(name, banned) {
				t.Errorf("tool %s must not be exposed", name)
			}
		}
	}

	// A write tool called with a read-only token is refused and audited.
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"spawn_task","arguments":{"goal":"https://example.com"}}}`
	out := decodeMCP(t, mcpPost(s, mcpTestReadToken, call))
	if out.Error != nil || !out.Result.IsError || !strings.Contains(out.Result.Content[0].Text, db.APIScopeTaskCreate) {
		t.Fatalf("scope refusal: %+v", out)
	}
	if len(store.audit) != 1 || store.audit[0].OK || store.audit[0].Tool != "spawn_task" || store.audit[0].TokenID != 1 ||
		!strings.Contains(store.audit[0].Args, "example.com") {
		t.Fatalf("audit=%+v", store.audit)
	}
	unknown := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_custom_tool","arguments":{}}}`
	if out := decodeMCP(t, mcpPost(s, mcpTestFullToken, unknown)); out.Error == nil || out.Error.Code != rpcInvalidParams {
		t.Fatalf("unknown tool: %+v", out)
	}
	if len(store.audit) != 1 {
		t.Fatalf("unknown tool must not be audited as a call: %+v", store.audit)
	}
}

func TestNormalizeAPITokenInput(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	for name, in := range map[string]db.APITokenInput{
		"empty name":    {Scopes: []string{db.APIScopeRead}},
		"no scope":      {Name: "x"},
		"unknown scope": {Name: "x", Scopes: []string{"admin"}},
		"bad company":   {Name: "x", Scopes: []string{db.APIScopeRead}, CompanyIDs: []int64{0}},
		"bad limit":     {Name: "x", Scopes: []string{db.APIScopeRead}, MaxActiveTasks: -1},
		"past expiry":   {Name: "x", Scopes: []string{db.APIScopeRead}, ExpiresAt: &past},
	} {
		if _, err := db.NormalizeAPITokenInput(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	got, err := db.NormalizeAPITokenInput(db.APITokenInput{
		Name: "  my   bot ", Scopes: []string{db.APIScopeTaskCreate, db.APIScopeRead, db.APIScopeRead}, CompanyIDs: []int64{7, 3, 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "my bot" || strings.Join(got.Scopes, ",") != "read,task:create" || len(got.CompanyIDs) != 2 || got.CompanyIDs[0] != 3 {
		t.Fatalf("normalized=%+v", got)
	}
}
