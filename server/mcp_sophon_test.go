package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
	actool "github.com/Autumn-27/norma/tool"
)

const mcpFixtureServer = `#!/usr/bin/env python3
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        req = json.loads(line)
    except Exception:
        continue
    method = req.get("method")
    rid = req.get("id")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1.0"}}})
    elif method == "notifications/initialized":
        continue
    elif method == "tools/list":
        send({"jsonrpc":"2.0","id":rid,"result":{"tools":[
            {"name":"echo","description":"echo fixture tool","inputSchema":{"type":"object","properties":{"text":{"type":"string"}}}},
            {"name":"disabled_tool","description":"should be disableable","inputSchema":{"type":"object"}}
        ]}})
    elif method == "tools/call":
        params = req.get("params") or {}
        args = params.get("arguments") or {}
        if params.get("name") == "echo":
            text = str(args.get("text", ""))
            send({"jsonrpc":"2.0","id":rid,"result":{"content":[{"type":"text","text":text}],"structuredContent":{"echo":text}}})
        else:
            send({"jsonrpc":"2.0","id":rid,"result":{"content":[{"type":"text","text":"disabled"}],"isError":True}})
    else:
        if rid is not None:
            send({"jsonrpc":"2.0","id":rid,"result":{}})
`

func openB1TestDB(t *testing.T) *db.DB {
	t.Helper()
	if _, err := testdb.ConfiguredDSN(); err != nil {
		t.Skipf("no isolated test DB (GHOUL_TEST_PG_DSN): %v", err)
	}
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config: %v", err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = pg.Close() })
	return pg
}

func TestMCPRuntimeStateAndToolSettings(t *testing.T) {
	pg := openB1TestDB(t)
	root := t.TempDir()
	script := filepath.Join(root, "mcp_fixture.py")
	if err := os.WriteFile(script, []byte(mcpFixtureServer), 0o755); err != nil {
		t.Fatal(err)
	}
	name := "sophon-fixture-" + time.Now().Format("150405.000000")
	id, err := pg.SaveMCP(&db.MCPServer{
		Name: name, Transport: "stdio", Command: "python3", Args: json.RawMessage(`["` + script + `"]`), Env: json.RawMessage(`{}`), Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteMCP(id) })

	s := &Server{m: &Manager{pg: pg}}
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/"+strconvItoa(id)+"/test", nil)
	req.SetPathValue("id", strconvItoa(id))
	rr := httptest.NewRecorder()
	s.mcpTestConnection(rr, req)
	if rr.Code != 200 {
		t.Fatalf("test status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK        bool `json:"ok"`
		ToolCount int  `json:"tool_count"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v body=%s", err, rr.Body.String())
	}
	if !resp.OK || resp.ToolCount != 2 {
		t.Fatalf("test connection resp = %+v body=%s", resp, rr.Body.String())
	}
	// status persisted
	all, err := pg.ListMCP()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range all {
		if m.ID == id {
			found = true
			if m.Status != "connected" || m.ToolCount != 2 || m.LastError != "" {
				t.Fatalf("persisted status = %+v", m)
			}
		}
	}
	if !found {
		t.Fatal("saved MCP row missing from ListMCP")
	}
	// cached schema written
	tools, err := pg.MCPToolsDetailed(id)
	if err != nil || len(tools) != 2 {
		t.Fatalf("cached tools = %+v err=%v", tools, err)
	}
	for _, tool := range tools {
		if tool.Name == "echo" && len(tool.Schema) == 0 {
			t.Fatal("cached schema missing for echo")
		}
	}

	// disable one tool via API
	body, _ := json.Marshal(map[string]any{"items": []map[string]any{{"server_name": name, "tool_name": "disabled_tool", "enabled": false}}})
	putReq := httptest.NewRequest(http.MethodPut, "/api/mcp/tools", bytes.NewReader(body))
	putRR := httptest.NewRecorder()
	s.pgSaveMCPToolSettings(putRR, putReq)
	if putRR.Code != 200 {
		t.Fatalf("put tool settings status=%d body=%s", putRR.Code, putRR.Body.String())
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/mcp/tools", nil)
	listRR := httptest.NewRecorder()
	s.pgMCPToolSettings(listRR, listReq)
	if listRR.Code != 200 || !strings.Contains(listRR.Body.String(), "disabled_tool") {
		t.Fatalf("list tool settings status=%d body=%s", listRR.Code, listRR.Body.String())
	}
	// filter drops disabled tool
	cl, err := connectMCP(context.Background(), &db.MCPServer{Name: name, Transport: "stdio", Command: "python3", Args: json.RawMessage(`["` + script + `"]`), Env: json.RawMessage(`{}`), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ts, err := cl.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	filtered := filterMCPToolsBySettings(context.Background(), pg, name, ts)
	if len(filtered) != 1 || filtered[0].Name() != "mcp__"+name+"__echo" {
		t.Fatalf("filtered tools = %v", toolNames(filtered))
	}
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM mcp_tool_settings WHERE server_name=$1`, name) })
}

func toolNames(ts []actool.CoreTool) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Name())
	}
	return out
}

func strconvItoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

func TestMCPConcurrencyGate(t *testing.T) {
	oldHook := mcpRuntimeHook
	defer func() { mcpRuntimeHook = oldHook }()
	mcpRuntimeHook = func() (int, int, bool) { return 1, 0, false }
	g := &mcpGate{per: map[string]chan struct{}{}}
	release, err := g.acquire(context.Background(), "srv")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := g.acquire(ctx, "srv"); err == nil {
		t.Fatal("expected timeout acquiring second slot")
	}
	release()
	release2, err := g.acquire(context.Background(), "srv")
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	release2()
	// 0 limits => no-op and no wrapping
	mcpRuntimeHook = func() (int, int, bool) { return 0, 0, false }
}

func TestSophonSettingsPatchAndEnvOverride(t *testing.T) {
	for _, k := range []string{
		"GHOUL_YAML_TOOLS", "ARTEX_YAML_TOOLS", "GHOUL_TOOLS_DIR", "ARTEX_TOOLS_DIR", "GHOUL_TOOLS_PATH_EXTRA",
		"GHOUL_AGENT_TOOL_REGISTRY", "ARTEX_AGENT_TOOL_REGISTRY", "GHOUL_TOOL_CATALOG", "GHOUL_TOOL_CATALOG_SOURCE_BUILD",
		"GHOUL_TOOL_CATALOG_AGENT_INSTALL", "GHOUL_MCP_MAX_CONCURRENT_PER_SERVER", "GHOUL_MCP_MAX_CONCURRENT_TOTAL",
		"GHOUL_GODZILLA_JAR", "ARTEX_GODZILLA_JAR", "GHOUL_JDK17_DIR", "ARTEX_JDK17_DIR",
	} {
		t.Setenv(k, "")
	}
	pg := openB1TestDB(t)
	s := &Server{m: &Manager{pg: pg}}
	on := true
	off := false
	mode := "reviewed"
	limit := 3
	jar := "/tmp/x/gsl5.jar"
	if err := s.applySophonSettings(sophonSettingsPatch{
		YAMLToolsEnabled: &mode, AgentToolRegistryEnabled: &on, ToolCatalogSourceBuildEnabled: &off,
		MCPMaxConcurrentPerServer: &limit, GodzillaJar: &jar,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, k := range []string{settingYAMLToolsEnabled, settingAgentToolRegistryEnabled, settingToolCatalogSourceBuildEnabled, settingMCPMaxConcurrentPerServer, settingGodzillaJar} {
			_, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, k)
		}
	})
	if s.yamlToolsMode() != "reviewed" || !s.agentToolRegistryEnabled() || s.toolCatalogSourceBuildEnabled() || s.mcpMaxConcurrentPerServer() != 3 || s.godzillaJarPath() != jar {
		t.Fatalf("unexpected getters: yaml=%s reg=%v src=%v conc=%d jar=%s", s.yamlToolsMode(), s.agentToolRegistryEnabled(), s.toolCatalogSourceBuildEnabled(), s.mcpMaxConcurrentPerServer(), s.godzillaJarPath())
	}
	// invalid values rejected
	bad := "bogus"
	if err := s.applySophonSettings(sophonSettingsPatch{YAMLToolsEnabled: &bad}); err == nil {
		t.Fatal("expected invalid yaml mode error")
	}
	t.Setenv("GHOUL_YAML_TOOLS", "on")
	if s.yamlToolsMode() != "on" {
		t.Fatalf("env should win, got %s", s.yamlToolsMode())
	}
	if !sophonEnvOverrides()[settingYAMLToolsEnabled] {
		t.Fatal("env override map missing yaml key")
	}
}
