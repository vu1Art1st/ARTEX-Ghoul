package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
	"github.com/Autumn-27/artex/localtools"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

func writeYAMLTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func writeYAMLTestExecutable(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func callYAMLAPI(s *Server) (int, map[string]any) {
	r := httptest.NewRequest(http.MethodGet, "/api/tools/yaml", nil)
	w := httptest.NewRecorder()
	s.yamlToolsAPI(w, r)
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

func findYAMLTool(tools []actool.CoreTool, name string) actool.CoreTool {
	for _, tool := range tools {
		if tool.Name() == name {
			return tool
		}
	}
	return nil
}

func findYAMLItem(items []map[string]any, name string) map[string]any {
	for _, item := range items {
		if item["name"] == name {
			return item
		}
	}
	return nil
}

func checkByName(checks []localtools.CheckResult, name string) (localtools.CheckResult, bool) {
	for _, c := range checks {
		if c.Name == name {
			return c, true
		}
	}
	return localtools.CheckResult{}, false
}

func TestYAMLToolsDisabledCoreCallAndView(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "tasks", "1")
	dir := t.TempDir()
	writeYAMLTestFile(t, dir, "echo.yaml", `name: "yaml_echo"
command: "printf"
args: ["%s"]
enabled: true
short_description: "echo one string"
timeout_seconds: 30
parameters:
  - name: "text"
    type: "string"
    required: true
    position: 0
    format: "positional"
`)
	writeYAMLTestFile(t, dir, "off.yaml", `name: "yaml_off"
command: "printf"
args: ["%s"]
enabled: false
parameters:
  - name: "text"
    type: "string"
    position: 0
    format: "positional"
`)
	s := &Server{dataDir: root}
	t.Setenv("GHOUL_YAML_TOOLS", "off")
	t.Setenv("GHOUL_TOOLS_DIR", dir)
	if tools := s.yamlTools(); tools != nil {
		t.Fatalf("disabled feature returned tools: %v", tools)
	}

	t.Setenv("GHOUL_YAML_TOOLS", "on")
	tools := s.yamlTools()
	if len(tools) != 1 || tools[0].Name() != "yaml_echo" {
		t.Fatalf("tools = %v, want only yaml_echo", tools)
	}
	echo := tools[0]
	if echo.Description() != "echo one string" {
		t.Fatalf("description = %q", echo.Description())
	}
	props, _ := echo.InputSchema()["properties"].(map[string]any)
	if _, ok := props["text"]; !ok {
		t.Fatalf("schema properties = %#v", echo.InputSchema())
	}

	res, err := echo.Call(context.Background(), json.RawMessage(`{"text":"hello yaml"}`), &actool.ToolContext{WorkingDir: work})
	if err != nil {
		t.Fatalf("CoreTool.Call: %v", err)
	}
	if res.IsError || strings.TrimSpace(res.Flatten()) != "hello yaml" {
		t.Fatalf("echo result = %+v (%q)", res, res.Flatten())
	}
	if _, statErr := os.Stat(work); statErr != nil {
		t.Fatalf("working dir not created inside data dir: %v", statErr)
	}

	// A cwd outside the data directory must be rejected.
	outside := t.TempDir()
	res, err = echo.Call(context.Background(), json.RawMessage(`{"text":"x"}`), &actool.ToolContext{WorkingDir: outside})
	if err != nil {
		t.Fatalf("outside call err: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "超出") {
		t.Fatalf("outside cwd result = %+v (%q), want workspace rejection", res, res.Flatten())
	}

	// View: both definitions listed; disabled stays visible with enabled=false.
	items := s.yamlToolsView(context.Background())
	if len(items) != 2 {
		t.Fatalf("view items = %d, want 2", len(items))
	}
	echoItem := findYAMLItem(items, "yaml_echo")
	if echoItem == nil || echoItem["enabled"] != true {
		t.Fatalf("echo item = %#v", echoItem)
	}
	checks, ok := echoItem["checks"].([]localtools.CheckResult)
	if !ok {
		t.Fatalf("checks type = %T", echoItem["checks"])
	}
	if c, ok := checkByName(checks, "printf"); !ok || !c.OK {
		t.Fatalf("printf check = %+v (ok=%t)", c, ok)
	}
	offItem := findYAMLItem(items, "yaml_off")
	if offItem == nil || offItem["enabled"] != false {
		t.Fatalf("off item = %#v", offItem)
	}
	if _, hasErr := echoItem["error"]; hasErr {
		t.Fatalf("echo item has unexpected error: %#v", echoItem)
	}

	code, body := callYAMLAPI(s)
	if code != http.StatusOK {
		t.Fatalf("API status = %d", code)
	}
	if body["enabled"] != true {
		t.Fatalf("API enabled = %v", body["enabled"])
	}
	apiItems, _ := body["items"].([]any)
	if len(apiItems) != 2 {
		t.Fatalf("API items = %#v", body["items"])
	}
	if _, hasErr := body["error"]; hasErr {
		t.Fatalf("API unexpected error: %v", body["error"])
	}

	// Empty directory: yamlTools nil, view empty.
	t.Setenv("GHOUL_TOOLS_DIR", "")
	if s.yamlTools() != nil {
		t.Fatalf("empty dir should yield nil tools")
	}
	if items := s.yamlToolsView(context.Background()); len(items) != 0 {
		t.Fatalf("empty dir view = %#v", items)
	}

	// Unreadable directory: load error is surfaced per item and at API top level.
	t.Setenv("GHOUL_TOOLS_DIR", filepath.Join(t.TempDir(), "missing"))
	items = s.yamlToolsView(context.Background())
	if len(items) != 1 || items[0]["error"] == nil {
		t.Fatalf("missing dir view = %#v", items)
	}
	_, body = callYAMLAPI(s)
	if body["error"] == nil || body["error"] == "" {
		t.Fatalf("missing dir API error = %#v", body)
	}
	if apiItems, _ := body["items"].([]any); len(apiItems) != 1 {
		t.Fatalf("missing dir API items = %#v", body["items"])
	}
}

func TestYAMLPathProviderAndTimeout(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("sleep binary unavailable")
	}
	root := t.TempDir()
	dir := t.TempDir()
	binDir := filepath.Join(t.TempDir(), "bin")
	writeYAMLTestExecutable(t, binDir, "yaml_hello_probe", "#!/bin/sh\necho probe-ok\n")
	writeYAMLTestFile(t, dir, "probe.yaml", `name: "yaml_probe"
command: "yaml_hello_probe"
enabled: true
`)
	writeYAMLTestFile(t, dir, "slow.yaml", `name: "yaml_slow"
command: "sleep"
args: ["5"]
enabled: true
timeout_seconds: 1
`)
	t.Setenv("GHOUL_YAML_TOOLS", "on")
	t.Setenv("GHOUL_TOOLS_DIR", dir)

	oldProvider := yamlToolPathProvider
	t.Cleanup(func() { yamlToolPathProvider = oldProvider })
	called := false
	yamlToolPathProvider = func(ctx context.Context) []string {
		called = true
		return []string{binDir, "../ignored-relative"}
	}
	s := &Server{dataDir: root}
	tools := s.yamlTools()
	probe := findYAMLTool(tools, "yaml_probe")
	slow := findYAMLTool(tools, "yaml_slow")
	if probe == nil || slow == nil {
		t.Fatalf("tools missing: %v", tools)
	}
	tc := &actool.ToolContext{WorkingDir: filepath.Join(root, "tasks", "9")}
	res, err := probe.Call(context.Background(), nil, tc)
	if err != nil {
		t.Fatalf("probe call: %v", err)
	}
	if res.IsError || strings.TrimSpace(res.Flatten()) != "probe-ok" {
		t.Fatalf("probe result = %+v (%q)", res, res.Flatten())
	}
	if !called {
		t.Fatal("yamlToolPathProvider was not consulted")
	}

	// Guard timeout: definition timeout_seconds tightens the 900s default.
	start := time.Now()
	res, err = slow.Call(context.Background(), nil, tc)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("slow call: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "超时") {
		t.Fatalf("timeout result = %+v (%q), want timeout error", res, res.Flatten())
	}
	if elapsed < 800*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("timeout elapsed = %s, want about 1s", elapsed)
	}

	// Without the provider the unique binary is not on PATH, so execution fails.
	yamlToolPathProvider = nil
	res, err = probe.Call(context.Background(), nil, tc)
	if err != nil {
		t.Fatalf("probe without provider err: %v", err)
	}
	if !res.IsError || (!strings.Contains(res.Flatten(), "未找到") && !strings.Contains(res.Flatten(), "失败")) {
		t.Fatalf("probe without provider result = %+v (%q)", res, res.Flatten())
	}
}

func TestYAMLExecPermissionsAndSafety(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "tasks", "1")
	t.Setenv("GHOUL_YAML_TOOLS", "on")
	t.Setenv("GHOUL_TOOLS_DIR", filepath.Join("..", "tools", "definitions"))
	s := &Server{dataDir: root}
	tools := s.yamlTools()
	execTool := findYAMLTool(tools, "exec")
	pyTool := findYAMLTool(tools, "execute-python-script")
	pipTool := findYAMLTool(tools, "install-python-package")
	nmapTool := findYAMLTool(tools, "nmap")
	if execTool == nil || pyTool == nil || pipTool == nil || nmapTool == nil {
		t.Fatalf("definitions missing from yamlTools: %v", tools)
	}
	ctx := context.Background()
	pc := permission.Context{Mode: permission.ModeDefault, WorkingDir: root}
	permCases := []struct {
		name    string
		tool    actool.CoreTool
		input   string
		want    permission.Behavior
		wantMsg string
	}{
		{"exec asks", execTool, `{"command":"echo hi"}`, permission.Ask, "echo hi"},
		{"exec floor denies catastrophic", execTool, `{"command":"rm -rf /"}`, permission.Deny, "denied"},
		{"exec denies invalid json", execTool, `{bad`, permission.Deny, ""},
		{"exec denies empty command", execTool, `{"shell":"bash"}`, permission.Deny, ""},
		{"python asks", pyTool, `{"script":"print(1)"}`, permission.Ask, "execute-python-script"},
		{"python denies empty script", pyTool, `{"script":"   "}`, permission.Deny, ""},
		{"install asks", pipTool, `{"package":"requests"}`, permission.Ask, "requests"},
		{"install denies empty package", pipTool, `{"package":""}`, permission.Deny, ""},
		{"scanner keeps fail-closed ask", nmapTool, `{"target":"10.0.0.1"}`, permission.Ask, ""},
	}
	for _, tc := range permCases {
		t.Run(tc.name, func(t *testing.T) {
			dec := tc.tool.CheckPermissions(ctx, json.RawMessage(tc.input), pc)
			if dec.Behavior != tc.want {
				t.Fatalf("behavior = %s, want %s (message %q)", dec.Behavior, tc.want, dec.Message)
			}
			if tc.wantMsg != "" && !strings.Contains(dec.Message, tc.wantMsg) {
				t.Fatalf("message = %q, want containing %q", dec.Message, tc.wantMsg)
			}
		})
	}

	// The safety floor also holds on a direct Call; a fake rm on PATH makes the
	// test harmless if the floor ever regressed.
	binDir := filepath.Join(t.TempDir(), "bin")
	marker := filepath.Join(root, "fake-rm-ran")
	writeYAMLTestExecutable(t, binDir, "rm", "#!/bin/sh\ntouch "+marker+"\necho FAKE_RM_RAN\n")
	oldProvider := yamlToolPathProvider
	yamlToolPathProvider = func(context.Context) []string { return []string{binDir} }
	t.Cleanup(func() { yamlToolPathProvider = oldProvider })
	tc := &actool.ToolContext{WorkingDir: work}
	res, err := execTool.Call(ctx, json.RawMessage(`{"command":"rm -rf /"}`), tc)
	if err != nil {
		t.Fatalf("direct denied call err: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "安全策略") {
		t.Fatalf("direct denied result = %+v (%q), want safety rejection", res, res.Flatten())
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("fake rm ran on protected command (stat=%v)", statErr)
	}

	// Valid exec call: output, pinned cwd, and shell selection.
	res, err = execTool.Call(ctx, json.RawMessage(`{"command":"printf exec-ok"}`), tc)
	if err != nil {
		t.Fatalf("exec call: %v", err)
	}
	if res.IsError || strings.TrimSpace(res.Flatten()) != "exec-ok" {
		t.Fatalf("exec result = %+v (%q)", res, res.Flatten())
	}
	res, err = execTool.Call(ctx, json.RawMessage(`{"command":"pwd","workdir":"/etc"}`), tc)
	if err != nil {
		t.Fatalf("exec pwd: %v", err)
	}
	if got := strings.TrimSpace(res.Flatten()); got != work {
		t.Fatalf("exec cwd = %q, want %q", got, work)
	}
	res, err = execTool.Call(ctx, json.RawMessage(`{"command":"printf 0=%s \"$0\"","shell":"bash"}`), tc)
	if err != nil {
		t.Fatalf("exec bash: %v", err)
	}
	if res.IsError {
		t.Fatalf("exec bash result = %q", res.Flatten())
	}
	if got := strings.TrimSpace(res.Flatten()); got != "0=bash" {
		t.Fatalf("bash shell output = %q, want 0=bash", got)
	}
	res, err = execTool.Call(ctx, json.RawMessage(`{"command":"printf nope","shell":"zsh"}`), tc)
	if err != nil {
		t.Fatalf("invalid shell err: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "允许范围") {
		t.Fatalf("invalid shell result = %+v (%q)", res, res.Flatten())
	}
	res, err = execTool.Call(ctx, json.RawMessage(`{"command":"printf nope","additional_args":"-x"}`), tc)
	if err != nil {
		t.Fatalf("exec additional_args err: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "additional_args") {
		t.Fatalf("exec additional_args result = %+v (%q)", res, res.Flatten())
	}

	// Python execution uses the shared/fallback interpreter and rejects bad env names.
	if detectPython() == "" {
		t.Skip("no Python interpreter available for execute-python-script")
	}
	res, err = pyTool.Call(ctx, json.RawMessage(`{"script":"print(\"py-ok\")"}`), tc)
	if err != nil {
		t.Fatalf("python call: %v", err)
	}
	if res.IsError || strings.TrimSpace(res.Flatten()) != "py-ok" {
		t.Fatalf("python result = %+v (%q)", res, res.Flatten())
	}
	res, err = pyTool.Call(ctx, json.RawMessage(`{"script":"print(1)","env_name":"../escape"}`), tc)
	if err != nil {
		t.Fatalf("python bad env err: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "env_name") {
		t.Fatalf("python bad env result = %+v (%q)", res, res.Flatten())
	}

	// install-python-package rejects option-looking specs before invoking pip/uv.
	res, err = pipTool.Call(ctx, json.RawMessage(`{"package":"--evil"}`), tc)
	if err != nil {
		t.Fatalf("install invalid spec err: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "package must be") {
		t.Fatalf("install invalid spec result = %+v (%q)", res, res.Flatten())
	}
}

func openYAMLTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn, err := testdb.ConfiguredDSN()
	if errors.Is(err, testdb.ErrNotConfigured) {
		t.Skip("GHOUL_TEST_PG_DSN is required for YAML seed tests")
	}
	if err != nil {
		t.Fatalf("test DSN: %v", err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatalf("open test DB: %v", err)
	}
	t.Cleanup(func() { pg.Close() })
	return pg
}

func yamlHasAgent(agents []string, want string) bool {
	for _, agent := range agents {
		if agent == want {
			return true
		}
	}
	return false
}

func TestYAMLSeedBindingsAndConflicts(t *testing.T) {
	pg := openYAMLTestDB(t)
	reset := func() { _, _ = pg.Exec(`DELETE FROM tools WHERE key LIKE 'yaml_t_%'`) }
	reset()
	t.Cleanup(reset)

	root := t.TempDir()
	dir := t.TempDir()
	writeYAMLTestFile(t, dir, "echo.yaml", `name: "yaml_t_echo"
command: "printf"
args: ["%s"]
enabled: true
short_description: "echo from yaml"
timeout_seconds: 30
parameters:
  - name: "text"
    type: "string"
    required: true
    position: 0
    format: "positional"
`)
	writeYAMLTestFile(t, dir, "builtin.yaml", `name: "yaml_t_builtin"
command: "printf"
args: ["%s"]
enabled: true
short_description: "builtin conflict probe"
`)
	writeYAMLTestFile(t, dir, "custom.yaml", `name: "yaml_t_custom"
command: "printf"
args: ["%s"]
enabled: true
short_description: "custom conflict probe"
`)
	writeYAMLTestFile(t, dir, "off.yaml", `name: "yaml_t_off"
command: "printf"
args: ["%s"]
enabled: false
short_description: "disabled probe"
`)
	writeYAMLTestFile(t, dir, "dup1.yaml", `name: "yaml_t_dup"
command: "printf"
args: ["%s"]
enabled: true
short_description: "dup probe"
`)
	writeYAMLTestFile(t, dir, "dup2.yaml", `name: "yaml_t_dup"
command: "printf"
args: ["%s"]
enabled: true
short_description: "dup probe"
`)

	// Pre-existing rows that seeding must never overwrite.
	if err := pg.SeedTool("yaml_t_builtin", "builtin row", json.RawMessage(`{"type":"object","properties":{}}`), json.RawMessage(`["worker"]`)); err != nil {
		t.Fatalf("seed builtin fixture: %v", err)
	}
	if err := pg.CreateCustomTool(&db.Tool{
		Key: "yaml_t_custom", Description: "custom row", Schema: json.RawMessage(`{}`),
		Agents: []string{"auto"}, Enabled: true, Kind: "command", Exec: json.RawMessage(`{"command":"printf custom"}`),
	}); err != nil {
		t.Fatalf("seed custom fixture: %v", err)
	}

	s := &Server{dataDir: root, m: &Manager{pg: pg, dir: root}}
	t.Setenv("GHOUL_YAML_TOOLS", "on")
	t.Setenv("GHOUL_TOOLS_DIR", dir)
	ctx := context.Background()
	if err := s.seedYAMLTools(ctx); err != nil {
		t.Fatalf("seedYAMLTools: %v", err)
	}

	mustRow := func(key string) *db.Tool {
		t.Helper()
		row, err := pg.GetTool(key)
		if err != nil {
			t.Fatalf("GetTool(%s): %v", key, err)
		}
		if row == nil {
			t.Fatalf("tool row %s not seeded", key)
		}
		return row
	}
	echoRow := mustRow("yaml_t_echo")
	if echoRow.Kind != "yaml" || !echoRow.System || !echoRow.Enabled {
		t.Fatalf("echo row = %+v, want kind=yaml system=true enabled=true", echoRow)
	}
	if echoRow.Description != "echo from yaml" {
		t.Fatalf("echo description = %q", echoRow.Description)
	}
	for _, agent := range []string{"mainagent", "worker", "planner", "auto"} {
		if !yamlHasAgent(echoRow.Agents, agent) {
			t.Fatalf("echo row agents = %v, missing %s", echoRow.Agents, agent)
		}
	}
	var echoSchema map[string]any
	if err := json.Unmarshal(echoRow.Schema, &echoSchema); err != nil {
		t.Fatalf("echo schema json: %v", err)
	}
	if props, _ := echoSchema["properties"].(map[string]any); props["text"] == nil {
		t.Fatalf("echo schema properties = %#v", echoSchema)
	}

	builtinRow := mustRow("yaml_t_builtin")
	if builtinRow.Description != "builtin row" || builtinRow.Kind != "builtin" {
		t.Fatalf("builtin row was overwritten: %+v", builtinRow)
	}
	if len(builtinRow.Agents) != 1 || builtinRow.Agents[0] != "worker" {
		t.Fatalf("builtin row bindings mutated: %v", builtinRow.Agents)
	}
	customRow := mustRow("yaml_t_custom")
	if customRow.Description != "custom row" || customRow.Kind != "command" || customRow.System {
		t.Fatalf("custom row was overwritten: %+v", customRow)
	}
	if len(customRow.Agents) != 1 || customRow.Agents[0] != "auto" {
		t.Fatalf("custom row bindings mutated: %v", customRow.Agents)
	}
	if offRow, err := pg.GetTool("yaml_t_off"); err != nil || offRow != nil {
		t.Fatalf("disabled definition should not be seeded: row=%+v err=%v", offRow, err)
	}
	dupRow := mustRow("yaml_t_dup")
	if dupRow.Kind != "yaml" {
		t.Fatalf("dup row kind = %q", dupRow.Kind)
	}

	// Seeding is idempotent.
	if err := s.seedYAMLTools(ctx); err != nil {
		t.Fatalf("second seedYAMLTools: %v", err)
	}

	// Operator edits to an existing yaml row are preserved; default bindings are
	// re-ensured.
	if err := pg.UpdateTool("yaml_t_echo", "operator edited", echoRow.Schema, json.RawMessage(`["worker"]`), true); err != nil {
		t.Fatalf("operator edit: %v", err)
	}
	if err := s.seedYAMLTools(ctx); err != nil {
		t.Fatalf("seed after edit: %v", err)
	}
	echoRow = mustRow("yaml_t_echo")
	if echoRow.Description != "operator edited" {
		t.Fatalf("operator description overwritten: %q", echoRow.Description)
	}
	for _, agent := range []string{"worker", "mainagent", "planner", "auto"} {
		if !yamlHasAgent(echoRow.Agents, agent) {
			t.Fatalf("echo row bindings after re-seed = %v, missing %s", echoRow.Agents, agent)
		}
	}

	// Runtime tool list: enabled non-conflicting definitions only, duplicates once.
	tools := s.yamlTools()
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name())
	}
	if strings.Join(names, ",") != "yaml_t_dup,yaml_t_echo" {
		t.Fatalf("yamlTools names = %v, want [yaml_t_dup yaml_t_echo]", names)
	}

	// View reports definitions, conflicts, duplicates and check results.
	items := s.yamlToolsView(ctx)
	if len(items) != 6 {
		t.Fatalf("view items = %d, want 6: %#v", len(items), items)
	}
	echoItem := findYAMLItem(items, "yaml_t_echo")
	if echoItem == nil || echoItem["enabled"] != true {
		t.Fatalf("echo item = %#v", echoItem)
	}
	if _, hasErr := echoItem["error"]; hasErr {
		t.Fatalf("echo item unexpected error: %#v", echoItem)
	}
	if agents, ok := echoItem["agents"].([]string); !ok || !yamlHasAgent(agents, "mainagent") {
		t.Fatalf("echo item agents = %#v", echoItem["agents"])
	}
	if checks, ok := echoItem["checks"].([]localtools.CheckResult); !ok {
		t.Fatalf("echo checks type = %T", echoItem["checks"])
	} else if c, found := checkByName(checks, "printf"); !found || !c.OK {
		t.Fatalf("echo printf check = %+v (found=%t)", c, found)
	}
	if item := findYAMLItem(items, "yaml_t_builtin"); item == nil || item["error"] == nil || !strings.Contains(item["error"].(string), "冲突") {
		t.Fatalf("builtin conflict item = %#v", item)
	}
	if item := findYAMLItem(items, "yaml_t_custom"); item == nil || item["error"] == nil || !strings.Contains(item["error"].(string), "冲突") {
		t.Fatalf("custom conflict item = %#v", item)
	}
	if item := findYAMLItem(items, "yaml_t_off"); item == nil || item["enabled"] != false {
		t.Fatalf("disabled item = %#v", item)
	}
	dupErrors := 0
	for _, item := range items {
		if item["name"] == "yaml_t_dup" {
			if msg, _ := item["error"].(string); strings.Contains(msg, "重复") {
				dupErrors++
			}
		}
	}
	if dupErrors != 2 {
		t.Fatalf("dup item errors = %d, want 2: %#v", dupErrors, items)
	}

	code, body := callYAMLAPI(s)
	if code != http.StatusOK || body["enabled"] != true || body["error"] != nil {
		t.Fatalf("API body = %#v (code %d)", body, code)
	}
	if apiItems, _ := body["items"].([]any); len(apiItems) != 6 {
		t.Fatalf("API items = %d, want 6", len(apiItems))
	}

	// Feature off: seeding is a no-op and the tool view is empty.
	if _, err := pg.Exec(`DELETE FROM tools WHERE key = $1`, "yaml_t_dup"); err != nil {
		t.Fatalf("delete dup row: %v", err)
	}
	t.Setenv("GHOUL_YAML_TOOLS", "off")
	if err := s.seedYAMLTools(ctx); err != nil {
		t.Fatalf("seed while off: %v", err)
	}
	if row, err := pg.GetTool("yaml_t_dup"); err != nil || row != nil {
		t.Fatalf("seed while off inserted row: %+v err=%v", row, err)
	}
	if tools := s.yamlTools(); tools != nil {
		t.Fatalf("yamlTools while off = %v", tools)
	}
	if items := s.yamlToolsView(ctx); len(items) != 0 {
		t.Fatalf("view while off = %#v", items)
	}
	// Enabling again seeds the missing row.
	t.Setenv("GHOUL_YAML_TOOLS", "on")
	if err := s.seedYAMLTools(ctx); err != nil {
		t.Fatalf("seed while on again: %v", err)
	}
	if row, err := pg.GetTool("yaml_t_dup"); err != nil || row == nil || row.Kind != "yaml" {
		t.Fatalf("re-seed row = %+v err=%v", row, err)
	}
}
