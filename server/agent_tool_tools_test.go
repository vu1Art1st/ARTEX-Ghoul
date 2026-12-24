package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/shared"
	actool "github.com/Autumn-27/norma/tool"
)

// --- agent tool registry test helpers (B4) ---

type agentToolTestFixture struct {
	t         *testing.T
	pg        *db.DB
	server    *Server
	root      string
	shared    *shared.Service
	taskID    int64
	projectID string
	workdir   string
	prefix    string
}

// newAgentToolTestFixture opens the isolated test DB (skips when unconfigured)
// and builds a minimal Server around a temp dataDir + real shared.Service. Every
// row created under the test prefix / temp root is removed on cleanup.
func newAgentToolTestFixture(t *testing.T) *agentToolTestFixture {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	root := t.TempDir()
	// Shared versions are made read-only on publish; restore permissions before
	// t.TempDir's RemoveAll runs (cleanups are LIFO).
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				_ = os.Chmod(p, 0o755)
			} else {
				_ = os.Chmod(p, 0o644)
			}
			return nil
		})
	})
	svc, err := shared.New(root, pg)
	if err != nil {
		t.Fatalf("shared.New: %v", err)
	}
	prefix := fmt.Sprintf("agt-%d", time.Now().UnixNano())
	// Keep the synthetic task id below int32 max: shared.Publish passes
	// source_task_id through NULLIF($13,0), which PostgreSQL infers as int4.
	taskID := int64(1500000000) + time.Now().UnixNano()%100000000
	projectID := strconv.FormatInt(taskID, 10)
	workdir := filepath.Join(root, "tasks", projectID)
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatalf("mkdir workdir: %v", err)
	}
	fx := &agentToolTestFixture{
		t: t, pg: pg, root: root, shared: svc, taskID: taskID,
		projectID: projectID, workdir: workdir, prefix: prefix,
	}
	m := &Manager{dir: root, pg: pg, interceptor: intercept.New(pg)}
	fx.server = &Server{m: m, dataDir: root, shared: svc, jwtKey: []byte("agent-tool-test-key")}
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM shared_assets WHERE name LIKE $1`, prefix+"%")
		_, _ = pg.Exec(`DELETE FROM agent_tool_registry WHERE name LIKE $1`, prefix+"%")
		_, _ = pg.Exec(`DELETE FROM agent_tool_paths WHERE path LIKE $1`, root+string(os.PathSeparator)+"%")
		_, _ = pg.Exec(`DELETE FROM tool_usage WHERE tool_key LIKE $1`, "agent_tool:"+prefix+"%")
		_, _ = pg.Exec(`DELETE FROM intercept_rules WHERE name LIKE $1`, prefix+"%")
		_ = pg.Close()
	})
	// Registry switch on for most tests; extra PATH empty so each test opts in.
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "on")
	t.Setenv("ARTEX_AGENT_TOOL_REGISTRY", "")
	t.Setenv("GHOUL_TOOLS_PATH_EXTRA", "")
	t.Setenv("ARTEX_TOOLS_PATH_EXTRA", "")
	t.Setenv("GHOUL_GODZILLA_JAR", "")
	t.Setenv("GHOUL_JDK17_DIR", "")
	return fx
}

func (fx *agentToolTestFixture) taskCtx() context.Context {
	return agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: fx.taskID, WorkDir: fx.workdir})
}

func (fx *agentToolTestFixture) chatCtx() context.Context {
	return agent.WithRunInfo(context.Background(), agent.RunInfo{SessionID: fx.prefix + "-chat", WorkDir: fx.workdir})
}

func (fx *agentToolTestFixture) toolContext() *actool.ToolContext {
	return &actool.ToolContext{WorkingDir: fx.workdir}
}

func agentToolTestJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	return b
}

func agentToolTestFind(t *testing.T, tools []actool.CoreTool, name string) actool.CoreTool {
	t.Helper()
	for _, tool := range tools {
		if tool.Name() == name {
			return tool
		}
	}
	t.Fatalf("tool %s not found in %v", name, agentToolTestNames(tools))
	return nil
}

func agentToolTestNames(tools []actool.CoreTool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name())
	}
	return names
}

// agentToolTestCall invokes a CoreTool directly (bypassing the permission
// pipeline, which in agent runs is bypass mode anyway) and returns its text.
func agentToolTestCall(t *testing.T, tool actool.CoreTool, ctx context.Context, tc *actool.ToolContext, input any) (actool.Result, string) {
	t.Helper()
	res, err := tool.Call(ctx, agentToolTestJSON(t, input), tc)
	if err != nil {
		t.Fatalf("tool %s returned err: %v", tool.Name(), err)
	}
	return res, res.Flatten()
}

func agentToolTestMap(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("result is not JSON: %v | %s", err, text)
	}
	return m
}

// agentToolTestScript is a harmless fake CLI: it echoes pwd/env/argv, or simulates
// failure, sleep, or large output when asked via flags.
const agentToolTestScript = `#!/bin/sh
for a in "$@"; do
  case "$a" in
    --fail) echo "boom" >&2; exit 3 ;;
    --sleep) sleep 5; exit 0 ;;
    --big) yes a | head -c 400000; exit 0 ;;
  esac
done
echo "PWD=$(pwd)"
echo "TOKEN=$FAKE_TOKEN"
echo "REF=$FAKE_REF"
i=0
for a in "$@"; do
  i=$((i+1))
  echo "ARG$i=$a"
done
`

func (fx *agentToolTestFixture) writeScript(path string) {
	fx.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fx.t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(agentToolTestScript), 0o755); err != nil {
		fx.t.Fatalf("write script %s: %v", path, err)
	}
}

func agentToolTestPathList(parts ...string) string {
	return strings.Join(parts, string(os.PathListSeparator))
}

func agentToolTestStringField(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, _ := m[key].(string)
	return v
}

func agentToolTestBoolField(t *testing.T, m map[string]any, key string) bool {
	t.Helper()
	v, _ := m[key].(bool)
	return v
}

// --- pure mapping / switch / PATH tests ---

func TestAgentToolContextScopeMapping(t *testing.T) {
	taskCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 42})
	c := agentToolContextFrom(taskCtx)
	if c.ProjectID != "42" || c.ConversationID != "" {
		t.Fatalf("task mapping = %+v", c)
	}
	chatCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{SessionID: "conv-9"})
	c = agentToolContextFrom(chatCtx)
	if c.ProjectID != "" || c.ConversationID != "conv-9" {
		t.Fatalf("chat mapping = %+v", c)
	}
	emptyCtx := context.Background()
	if c = agentToolContextFrom(emptyCtx); c.ProjectID != "" || c.ConversationID != "" {
		t.Fatalf("empty mapping = %+v", c)
	}
	s := &Server{}
	cases := []struct {
		ctx       context.Context
		requested string
		wantScope string
		wantProj  string
		wantConv  string
		wantErr   bool
	}{
		{taskCtx, "", db.AgentToolScopeProject, "42", "", false},
		{taskCtx, "project", db.AgentToolScopeProject, "42", "", false},
		{taskCtx, "session", db.AgentToolScopeSession, "42", "", false},
		{taskCtx, "global", db.AgentToolScopeGlobal, "", "", false},
		{taskCtx, "bogus", "", "", "", true},
		{chatCtx, "", "", "", "", true}, // project requires a task
		{chatCtx, "session", db.AgentToolScopeSession, "", "conv-9", false},
		{chatCtx, "conversation", db.AgentToolScopeSession, "", "conv-9", false},
		{chatCtx, "global", db.AgentToolScopeGlobal, "", "", false},
		{emptyCtx, "project", "", "", "", true},
		{emptyCtx, "session", "", "", "", true},
		{emptyCtx, "global", db.AgentToolScopeGlobal, "", "", false},
	}
	for i, tc := range cases {
		scope, proj, conv, err := s.resolveAgentToolScope(tc.ctx, tc.requested)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("case %d (%q): expected error", i, tc.requested)
			}
			continue
		}
		if err != nil || scope != tc.wantScope || proj != tc.wantProj || conv != tc.wantConv {
			t.Fatalf("case %d (%q): got scope=%q proj=%q conv=%q err=%v, want %q/%q/%q", i, tc.requested, scope, proj, conv, err, tc.wantScope, tc.wantProj, tc.wantConv)
		}
	}

	// Visibility helper mirrors the DB predicate.
	if !agentToolRowVisible(db.AgentToolScopeGlobal, "", "", "42", "") {
		t.Fatal("global row should be visible everywhere")
	}
	if !agentToolRowVisible(db.AgentToolScopeProject, "42", "", "42", "") {
		t.Fatal("project row should be visible in its task")
	}
	if agentToolRowVisible(db.AgentToolScopeProject, "42", "", "43", "") {
		t.Fatal("project row must not be visible in another task")
	}
	if agentToolRowVisible(db.AgentToolScopeProject, "42", "", "", "conv-9") {
		t.Fatal("project row must not be visible in chat")
	}
	if !agentToolRowVisible(db.AgentToolScopeSession, "", "conv-9", "", "conv-9") {
		t.Fatal("chat session row should be visible in its chat")
	}
	if agentToolRowVisible(db.AgentToolScopeSession, "", "conv-9", "", "conv-10") {
		t.Fatal("chat session row must not be visible in another chat")
	}
	if !agentToolRowVisible(db.AgentToolScopeSession, "42", "", "42", "") {
		t.Fatal("task session row should be visible in its task")
	}
	if agentToolRowVisible(db.AgentToolScopeSession, "42", "", "43", "") {
		t.Fatal("task session row must not be visible in another task")
	}
}

func TestAgentToolDisabledRegistryAndToolList(t *testing.T) {
	root := t.TempDir()
	s := &Server{dataDir: root}
	t.Setenv("ARTEX_AGENT_TOOL_REGISTRY", "")
	t.Setenv("ARTEX_TOOLS_PATH_EXTRA", "")
	t.Setenv("GHOUL_TOOLS_PATH_EXTRA", "")
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "off")

	if tools := s.agentToolTools(); tools != nil {
		t.Fatalf("registry off must return nil tools, got %v", agentToolTestNames(tools))
	}
	if got := s.agentToolSearchPaths(context.Background()); got != nil {
		t.Fatalf("registry off + empty extra must return nil PATH, got %v", got)
	}
	if p := s.registeredToolPath(context.Background(), "anything"); p != "" {
		t.Fatalf("registry off registeredToolPath = %q, want empty", p)
	}
	if built := s.buildAgentToolList(); len(built) != 5 {
		t.Fatalf("buildAgentToolList len = %d, want 5", len(built))
	}

	// Explicit extra dirs are honored even while the registry is off.
	extra := filepath.Join(root, "extra-dir")
	if err := os.MkdirAll(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GHOUL_TOOLS_PATH_EXTRA", extra+string(os.PathListSeparator)+filepath.Join(root, "missing"))
	paths := s.agentToolSearchPaths(context.Background())
	if len(paths) != 1 || paths[0] != extra {
		t.Fatalf("registry off + extra: paths = %v, want [%s]", paths, extra)
	}
	if p := s.registeredToolPath(context.Background(), "anything"); p != "" {
		t.Fatalf("registry off must not resolve registry rows even with extra dirs: %q", p)
	}

	// Enabled => the five tools in a stable order.
	t.Setenv("GHOUL_TOOLS_PATH_EXTRA", "")
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "on")
	tools := s.agentToolTools()
	if len(tools) != 5 {
		t.Fatalf("registry on: got %d tools (%v), want 5", len(tools), agentToolTestNames(tools))
	}
	for i, name := range agentToolKeys {
		if tools[i].Name() != name {
			t.Fatalf("tool %d = %s, want %s (%v)", i, tools[i].Name(), name, agentToolTestNames(tools))
		}
	}
	for _, tool := range tools {
		if tool.Description() == "" {
			t.Fatalf("tool %s has empty description", tool.Name())
		}
		schema := tool.InputSchema()
		if schema["type"] != "object" {
			t.Fatalf("tool %s schema type = %v", tool.Name(), schema["type"])
		}
	}
}

func TestAgentToolSearchPathsAndRegisteredPath(t *testing.T) {
	fx := newAgentToolTestFixture(t)
	s := fx.server
	ctx := fx.taskCtx()

	// Layout: <root>/tools and <root>/tools/bin are the registry-enabled tool dirs.
	toolsDir := filepath.Join(fx.root, "tools")
	toolsBin := filepath.Join(toolsDir, "bin")
	for _, dir := range []string{toolsDir, toolsBin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	extraDir := filepath.Join(fx.root, "extra-bin")
	extraFile := filepath.Join(fx.root, "extra-file")
	if err := os.MkdirAll(extraDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extraFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Registry rows: one project dir, one global dir, one chat-session dir.
	projectDir := filepath.Join(fx.workdir, "proj-bin")
	globalDir := filepath.Join(fx.root, "global-bin")
	chatDir := filepath.Join(fx.root, "chat-bin")
	for _, dir := range []string{projectDir, globalDir, chatDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fx.pg.UpsertAgentPath(ctx, db.AgentToolPath{Scope: "project", ProjectID: fx.projectID, Path: projectDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.pg.UpsertAgentPath(ctx, db.AgentToolPath{Scope: "global", Path: globalDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.pg.UpsertAgentPath(ctx, db.AgentToolPath{Scope: "session", ConversationID: fx.prefix + "-chat", Path: chatDir}); err != nil {
		t.Fatal(err)
	}

	// Extra list: valid dir, duplicate, missing, relative, dotdot, a file.
	badDotDot := filepath.Join(extraDir, "..", "escape")
	t.Setenv("GHOUL_TOOLS_PATH_EXTRA", agentToolTestPathList(extraDir, extraDir, filepath.Join(fx.root, "missing"), "relative/bin", badDotDot, extraFile))
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "on")

	wantTask := []string{projectDir, globalDir, toolsDir, toolsBin, extraDir}
	got := s.agentToolSearchPaths(ctx)
	if len(got) != len(wantTask) {
		t.Fatalf("task search paths = %v, want %v", got, wantTask)
	}
	for i := range wantTask {
		if got[i] != wantTask[i] {
			t.Fatalf("task search paths = %v, want %v", got, wantTask)
		}
	}
	chatCtx := fx.chatCtx()
	wantChat := []string{chatDir, globalDir, toolsDir, toolsBin, extraDir}
	gotChat := s.agentToolSearchPaths(chatCtx)
	if len(gotChat) != len(wantChat) {
		t.Fatalf("chat search paths = %v, want %v", gotChat, wantChat)
	}
	for i := range wantChat {
		if gotChat[i] != wantChat[i] {
			t.Fatalf("chat search paths = %v, want %v", gotChat, wantChat)
		}
	}

	// Registry off: no registry dirs, no <dataDir>/tools* — only the explicit extra.
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "off")
	offPaths := s.agentToolSearchPaths(ctx)
	if len(offPaths) != 1 || offPaths[0] != extraDir {
		t.Fatalf("registry off search paths = %v, want [%s]", offPaths, extraDir)
	}
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "on")

	// --- registeredToolPath ---
	absTool := filepath.Join(projectDir, "abs-tool")
	if err := os.WriteFile(absTool, []byte("#!/bin/sh\\necho abs\\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bareName := "bare-tool-" + fx.prefix
	barePath := filepath.Join(projectDir, bareName)
	if err := os.WriteFile(barePath, []byte("#!/bin/sh\\necho bare\\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A project-scoped tool with an absolute command and a global tool with a bare
	// command resolved through the dynamic search dirs.
	if _, err := fx.pg.UpsertAgentTool(ctx, db.AgentTool{Scope: "project", ProjectID: fx.projectID, Name: fx.prefix + "-abs", Command: absTool, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.pg.UpsertAgentTool(ctx, db.AgentTool{Scope: "global", Name: fx.prefix + "-bare", Command: bareName, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.pg.UpsertAgentTool(ctx, db.AgentTool{Scope: "project", ProjectID: fx.projectID, Name: fx.prefix + "-disabled", Command: absTool, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if got := s.registeredToolPath(ctx, fx.prefix+"-abs"); got != absTool {
		t.Fatalf("registeredToolPath(abs) = %q, want %q", got, absTool)
	}
	if got := s.registeredToolPath(ctx, fx.prefix+"-bare"); got != barePath {
		t.Fatalf("registeredToolPath(bare) = %q, want %q", got, barePath)
	}
	if got := s.registeredToolPath(ctx, fx.prefix+"-disabled"); got != "" {
		t.Fatalf("registeredToolPath(disabled) = %q, want empty", got)
	}
	if got := s.registeredToolPath(ctx, fx.prefix+"-missing"); got != "" {
		t.Fatalf("registeredToolPath(missing) = %q, want empty", got)
	}
	if got := s.registeredToolPath(chatCtx, fx.prefix+"-abs"); got != "" {
		t.Fatalf("project tool must not resolve from chat: %q", got)
	}
	// Global bare tool resolves in chat too (global path dir + project dir? chat only
	// sees chat + global dirs; bare-tool lives in projectDir, so it must NOT resolve).
	if got := s.registeredToolPath(chatCtx, fx.prefix+"-bare"); got != "" {
		t.Fatalf("project-dir bare tool must not resolve from chat: %q", got)
	}
	// Turn off: helper returns "" even though rows exist.
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "off")
	if got := s.registeredToolPath(ctx, fx.prefix+"-abs"); got != "" {
		t.Fatalf("registry off registeredToolPath = %q, want empty", got)
	}
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "on")
	if got := s.registeredToolPath(ctx, fx.prefix+"-abs"); got != absTool {
		t.Fatalf("registry re-enabled registeredToolPath = %q, want %q", got, absTool)
	}
}

// TestToolRegistryAPI covers the authenticated admin API: env masking, scoped
// rows across contexts, env override reporting, and delete by id + kind.
func TestToolRegistryAPI(t *testing.T) {
	fx := newAgentToolTestFixture(t)
	s := fx.server
	ctx := context.Background()

	tool1, err := fx.pg.UpsertAgentTool(ctx, db.AgentTool{
		Scope: "project", ProjectID: fx.projectID, Name: fx.prefix + "-api1", Command: "/bin/true",
		Args: []string{"-a"}, Env: map[string]string{"SECRET_KEY": "topsecret", "OTHER": "x"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tool2, err := fx.pg.UpsertAgentTool(ctx, db.AgentTool{
		Scope: "global", Name: fx.prefix + "-api2", Command: "/bin/echo", Env: map[string]string{"Z": "1"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	apiBin := filepath.Join(fx.root, "api-bin")
	apiGlobal := filepath.Join(fx.root, "api-global")
	for _, dir := range []string{apiBin, apiGlobal} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path1, err := fx.pg.UpsertAgentPath(ctx, db.AgentToolPath{Scope: "project", ProjectID: fx.projectID, Path: apiBin})
	if err != nil {
		t.Fatal(err)
	}
	path2, err := fx.pg.UpsertAgentPath(ctx, db.AgentToolPath{Scope: "global", Path: apiGlobal})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	s.registerAgentToolRoutes(mux)
	handler := s.requireAuth(mux)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, target string, authed bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, nil)
		if authed {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated requests are rejected by the auth wrapper (routes are wired
	// through s.requireAuth in server.Handler).
	if rec := do(http.MethodGet, "/api/tools/registry", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status = %d, want 401 (%s)", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodDelete, "/api/tools/registry/"+strconv.FormatInt(tool1.ID, 10)+"?kind=tool", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated DELETE status = %d, want 401", rec.Code)
	}

	// GET: tools + paths + env_overrides; env values are masked and never returned.
	rec := do(http.MethodGet, "/api/tools/registry", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET registry status = %d body=%s", rec.Code, rec.Body.String())
	}
	rawBody := rec.Body.String()
	for _, secret := range []string{"topsecret", "OTHER", "\"x\""} {
		if strings.Contains(rawBody, secret) && secret != "OTHER" {
			t.Fatalf("GET registry leaked secret %q: %s", secret, rawBody)
		}
	}
	var body struct {
		Tools        []map[string]any `json:"tools"`
		Paths        []map[string]any `json:"paths"`
		EnvOverrides map[string]bool  `json:"env_overrides"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode GET registry: %v (%s)", err, rawBody)
	}
	if len(body.Tools) != 2 {
		t.Fatalf("registry tools = %d, want 2: %s", len(body.Tools), rawBody)
	}
	byName := map[string]map[string]any{}
	for _, tm := range body.Tools {
		name, _ := tm["name"].(string)
		byName[name] = tm
	}
	got1 := byName[fx.prefix+"-api1"]
	if got1 == nil {
		t.Fatalf("api1 missing from registry: %s", rawBody)
	}
	env1, _ := got1["env"].(map[string]any)
	if env1["SECRET_KEY"] != "***" || env1["OTHER"] != "***" {
		t.Fatalf("api1 env not masked: %v", got1["env"])
	}
	keys1, _ := got1["env_keys"].([]any)
	if len(keys1) != 2 || keys1[0] != "OTHER" || keys1[1] != "SECRET_KEY" {
		t.Fatalf("api1 env_keys = %v (raw %s)", got1["env_keys"], rawBody)
	}
	if got1["scope"] != "project" || got1["project_id"] != fx.projectID || got1["command"] != "/bin/true" {
		t.Fatalf("api1 fields wrong: %v", got1)
	}
	args1, _ := got1["args"].([]any)
	if len(args1) != 1 || args1[0] != "-a" {
		t.Fatalf("api1 args = %v", got1["args"])
	}
	if _, ok := got1["created_at"].(string); !ok {
		t.Fatalf("api1 missing created_at: %v", got1)
	}
	got2 := byName[fx.prefix+"-api2"]
	if got2 == nil || got2["scope"] != "global" || got2["project_id"] != "" {
		t.Fatalf("api2 missing/global wrong: %v", got2)
	}
	paths := map[string]map[string]any{}
	for _, pm := range body.Paths {
		p, _ := pm["path"].(string)
		paths[p] = pm
	}
	if paths[apiBin] == nil || paths[apiBin]["scope"] != "project" || paths[apiBin]["project_id"] != fx.projectID {
		t.Fatalf("apiBin path missing/wrong: %v", body.Paths)
	}
	if paths[apiGlobal] == nil || paths[apiGlobal]["scope"] != "global" {
		t.Fatalf("apiGlobal path missing/wrong: %v", body.Paths)
	}
	if !body.EnvOverrides["agent_tool_registry_enabled"] {
		t.Fatalf("env_overrides missing agent_tool_registry_enabled: %v", body.EnvOverrides)
	}
	if body.EnvOverrides["tools_path_extra"] {
		t.Fatalf("tools_path_extra must not be reported as env-overridden when unset: %v", body.EnvOverrides)
	}
	t.Setenv("GHOUL_TOOLS_PATH_EXTRA", filepath.Join(fx.root, "extra"))
	rec = do(http.MethodGet, "/api/tools/registry", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET registry with extra env status = %d", rec.Code)
	}
	body = struct {
		Tools        []map[string]any `json:"tools"`
		Paths        []map[string]any `json:"paths"`
		EnvOverrides map[string]bool  `json:"env_overrides"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.EnvOverrides["tools_path_extra"] {
		t.Fatalf("env_overrides missing tools_path_extra: %v", body.EnvOverrides)
	}
	t.Setenv("GHOUL_TOOLS_PATH_EXTRA", "")

	// Read-only summary helper (for hostenv/runtime_status/doctor) is secret-free.
	summary := s.agentToolRegistrySummary(ctx)
	if summary["enabled"] != true || summary["tool_count"] != 2 || summary["path_count"] != 2 {
		t.Fatalf("registry summary counts wrong: %v", summary)
	}
	summaryJSON, _ := json.Marshal(summary)
	if strings.Contains(string(summaryJSON), "topsecret") {
		t.Fatalf("registry summary leaked env values: %s", string(summaryJSON))
	}
	summaryTools, _ := summary["tools"].([]agentToolView)
	if len(summaryTools) != 2 {
		t.Fatalf("registry summary tools = %d, want 2", len(summaryTools))
	}
	// DELETE tool by id + kind=tool.
	rec = do(http.MethodDelete, "/api/tools/registry/"+strconv.FormatInt(tool1.ID, 10)+"?kind=tool", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE tool status = %d body=%s", rec.Code, rec.Body.String())
	}
	var delResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &delResp); err != nil {
		t.Fatalf("decode delete response: %v", err)
	}
	if delResp["ok"] != true || delResp["kind"] != "tool" {
		t.Fatalf("delete tool response = %v", delResp)
	}
	if row, _ := fx.pg.GetAgentTool(ctx, tool1.ID); row != nil {
		t.Fatalf("tool1 survived delete: %+v", row)
	}
	if row, _ := fx.pg.GetAgentTool(ctx, tool2.ID); row == nil {
		t.Fatalf("tool2 must not be deleted by deleting tool1")
	}

	// DELETE path by id + kind=path.
	if rec := do(http.MethodDelete, "/api/tools/registry/"+strconv.FormatInt(path1.ID, 10)+"?kind=path", true); rec.Code != http.StatusOK {
		t.Fatalf("DELETE path status = %d body=%s", rec.Code, rec.Body.String())
	}
	if row, _ := fx.pg.GetAgentToolPath(ctx, path1.ID); row != nil {
		t.Fatalf("path1 survived delete: %+v", row)
	}
	if row, _ := fx.pg.GetAgentToolPath(ctx, path2.ID); row == nil {
		t.Fatalf("path2 must not be deleted by deleting path1")
	}

	// Default kind is tool when omitted; tool2 is removed then.
	if rec := do(http.MethodDelete, "/api/tools/registry/"+strconv.FormatInt(tool2.ID, 10), true); rec.Code != http.StatusOK {
		t.Fatalf("DELETE tool default kind status = %d body=%s", rec.Code, rec.Body.String())
	}
	if row, _ := fx.pg.GetAgentTool(ctx, tool2.ID); row != nil {
		t.Fatalf("tool2 survived default-kind delete")
	}

	// Error paths.
	if rec := do(http.MethodDelete, "/api/tools/registry/999999999?kind=tool", true); rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing tool status = %d, want 404", rec.Code)
	}
	if rec := do(http.MethodDelete, "/api/tools/registry/999999999?kind=path", true); rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing path status = %d, want 404", rec.Code)
	}
	if rec := do(http.MethodDelete, "/api/tools/registry/not-a-number?kind=tool", true); rec.Code != http.StatusBadRequest {
		t.Fatalf("DELETE bad id status = %d, want 400", rec.Code)
	}
	if rec := do(http.MethodDelete, "/api/tools/registry/"+strconv.FormatInt(path2.ID, 10)+"?kind=bogus", true); rec.Code != http.StatusBadRequest {
		t.Fatalf("DELETE bad kind status = %d, want 400", rec.Code)
	}
	if row, _ := fx.pg.GetAgentToolPath(ctx, path2.ID); row == nil {
		t.Fatalf("path2 must survive a rejected delete")
	}
}

// TestAgentToolProvisioningFlow exercises the five tools end to end against the
// isolated DB + a temp dataDir: probe, register (health verified/unverified,
// scope rules, env masking/refs, auto PATH, upsert), run (argv, env, cwd, bare
// command resolution, timeout, output cap, intercept deny, usage ledger),
// env_add_path validation and unregister (visibility, file preservation).
func TestAgentToolProvisioningFlow(t *testing.T) {
	fx := newAgentToolTestFixture(t)
	s := fx.server
	ctx := fx.taskCtx()
	tc := fx.toolContext()
	tools := s.agentToolTools()
	probe := agentToolTestFind(t, tools, "tool_probe")
	register := agentToolTestFind(t, tools, "tool_register")
	run := agentToolTestFind(t, tools, "tool_run")
	envAdd := agentToolTestFind(t, tools, "tool_env_add_path")
	unregister := agentToolTestFind(t, tools, "tool_unregister")

	toolsDir := filepath.Join(fx.root, "tools")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(fx.workdir, "bin")
	script := filepath.Join(binDir, "fake-tool")
	fx.writeScript(script)
	binResolved, err := filepath.EvalSymlinks(binDir)
	if err != nil {
		t.Fatalf("eval bin dir: %v", err)
	}
	t.Setenv("FAKE_ENV_REF", "ref-value")

	// ---------- tool_probe: missing tool still returns the environment overview ----------
	res, text := agentToolTestCall(t, probe, ctx, tc, map[string]any{"name": fx.prefix + "-missing"})
	if res.IsError {
		t.Fatalf("probe missing tool returned error: %s", text)
	}
	pm := agentToolTestMap(t, text)
	if pm["found"] != false {
		t.Fatalf("probe missing tool found=%v", pm["found"])
	}
	for _, key := range []string{"searched_paths", "candidate_dirs", "package_managers", "compilers", "registered_tools", "shared_tools", "hosttools", "jdk", "jar", "registry_count", "recommended_tool_dir"} {
		if _, ok := pm[key]; !ok {
			t.Fatalf("probe result missing %q: %s", key, text)
		}
	}
	// Probe an executable that is certainly on PATH ("sh").
	res, text = agentToolTestCall(t, probe, ctx, tc, map[string]any{"name": "sh"})
	if res.IsError {
		t.Fatalf("probe sh error: %s", text)
	}
	pm = agentToolTestMap(t, text)
	if pm["found"] != true || agentToolTestStringField(t, pm, "path") == "" {
		t.Fatalf("probe sh should find it on PATH: %s", text)
	}
	// Catalog hook.
	origProbeHook := toolCatalogStatusForProbe
	toolCatalogStatusForProbe = func(_ context.Context, name string) (map[string]any, bool) {
		return map[string]any{"name": name, "state": "available"}, true
	}
	res, text = agentToolTestCall(t, probe, ctx, tc, map[string]any{"name": fx.prefix + "-catalog"})
	toolCatalogStatusForProbe = origProbeHook
	if res.IsError {
		t.Fatalf("probe with catalog hook error: %s", text)
	}
	pm = agentToolTestMap(t, text)
	catalog, _ := pm["catalog"].(map[string]any)
	if catalog == nil || catalog["state"] != "available" || catalog["name"] != fx.prefix+"-catalog" {
		t.Fatalf("probe catalog = %v", pm["catalog"])
	}

	// ---------- tool_register: happy path, verified health check, masked env ----------
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-fake", "command": script, "args": []string{"--default"},
		"env":          map[string]string{"FAKE_TOKEN": "s3cr3t-value", "FAKE_REF": "env:FAKE_ENV_REF"},
		"version":      "1.2.3",
		"source":       "build",
		"health_check": []string{"--default"},
		"scope":        "project",
	})
	if res.IsError {
		t.Fatalf("register fake: %s", text)
	}
	if strings.Contains(text, "s3cr3t-value") || strings.Contains(text, "ref-value") {
		t.Fatalf("register result leaked env values: %s", text)
	}
	rm := agentToolTestMap(t, text)
	fakeTool, _ := rm["tool"].(map[string]any)
	if fakeTool == nil {
		t.Fatalf("register result missing tool: %s", text)
	}
	fakeID := int64(fakeTool["id"].(float64))
	if fakeTool["status"] != "verified" {
		t.Fatalf("fake status = %v, want verified (%s)", fakeTool["status"], text)
	}
	if agentToolTestBoolField(t, rm, "health_ok") != true || agentToolTestStringField(t, rm, "health_error") != "" {
		t.Fatalf("fake health ok/error wrong: %s", text)
	}
	if !strings.Contains(agentToolTestStringField(t, rm, "health_output"), "ARG1=--default") {
		t.Fatalf("fake health output = %q", agentToolTestStringField(t, rm, "health_output"))
	}
	if !strings.Contains(agentToolTestStringField(t, rm, "health_output"), "TOKEN=***") || !strings.Contains(agentToolTestStringField(t, rm, "health_output"), "REF=***") {
		t.Fatalf("health output must redact resolved env values: %q", agentToolTestStringField(t, rm, "health_output"))
	}
	if agentToolTestStringField(t, rm, "path_added") != binResolved {
		t.Fatalf("auto path_added = %q, want %q", agentToolTestStringField(t, rm, "path_added"), binResolved)
	}
	fakeEnv, _ := fakeTool["env"].(map[string]any)
	if fakeEnv["FAKE_TOKEN"] != "***" || fakeEnv["FAKE_REF"] != "***" {
		t.Fatalf("fake env not masked: %v", fakeTool["env"])
	}
	fakeKeys, _ := fakeTool["env_keys"].([]any)
	if len(fakeKeys) != 2 || fakeKeys[0] != "FAKE_REF" || fakeKeys[1] != "FAKE_TOKEN" {
		t.Fatalf("fake env_keys = %v", fakeTool["env_keys"])
	}
	fakeArgs, _ := fakeTool["args"].([]any)
	if len(fakeArgs) != 1 || fakeArgs[0] != "--default" {
		t.Fatalf("fake args = %v", fakeTool["args"])
	}
	// DB row keeps the env reference (not the resolved secret) and the verified status.
	storedFake, err := fx.pg.ResolveAgentTool(ctx, fx.projectID, "", fx.prefix+"-fake")
	if err != nil || storedFake == nil {
		t.Fatalf("resolve registered fake: %+v err=%v", storedFake, err)
	}
	if storedFake.ID != fakeID || storedFake.Command != script || storedFake.Status != "verified" || storedFake.Env["FAKE_REF"] != "env:FAKE_ENV_REF" || storedFake.Env["FAKE_TOKEN"] != "s3cr3t-value" {
		t.Fatalf("stored fake wrong: %+v", storedFake)
	}
	pathsAfterReg, err := fx.pg.ListAgentPaths(ctx, "", fx.projectID, "")
	if err != nil {
		t.Fatal(err)
	}
	foundAutoPath := false
	for _, p := range pathsAfterReg {
		if p.Path == binResolved && p.Scope == db.AgentToolScopeProject {
			foundAutoPath = true
		}
	}
	if !foundAutoPath {
		t.Fatalf("auto path %s not registered: %+v", binResolved, pathsAfterReg)
	}

	// Probe now finds the registered tool, its path and its directory.
	res, text = agentToolTestCall(t, probe, ctx, tc, map[string]any{"name": fx.prefix + "-fake"})
	if res.IsError {
		t.Fatalf("probe registered error: %s", text)
	}
	pm = agentToolTestMap(t, text)
	if pm["found"] != true || agentToolTestStringField(t, pm, "path") == "" {
		t.Fatalf("probe registered tool not found: %s", text)
	}
	regTools, _ := pm["registered_tools"].([]any)
	if len(regTools) == 0 {
		t.Fatalf("probe registered_tools empty: %s", text)
	}
	res, text = agentToolTestCall(t, probe, ctx, tc, map[string]any{"command": "fake-tool"})
	if res.IsError {
		t.Fatalf("probe command error: %s", text)
	}
	pm = agentToolTestMap(t, text)
	if pm["found"] != true {
		t.Fatalf("probe by bare command should find fake-tool via dynamic PATH: %s", text)
	}
	probePath := agentToolTestStringField(t, pm, "path")
	if probePath != script && probePath != filepath.Join(binResolved, "fake-tool") {
		t.Fatalf("probe path = %q, want %q", probePath, script)
	}

	// ---------- health_check unverified paths (registration still succeeds) ----------
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-bad", "command": script, "health_check": []string{"--fail"}, "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register with failing health check must still succeed: %s", text)
	}
	rm = agentToolTestMap(t, text)
	badTool, _ := rm["tool"].(map[string]any)
	if badTool["status"] != "unverified" {
		t.Fatalf("bad status = %v, want unverified (%s)", badTool["status"], text)
	}
	if agentToolTestBoolField(t, rm, "health_ok") != false {
		t.Fatalf("bad health_ok should be false: %s", text)
	}
	badErr := agentToolTestStringField(t, rm, "health_error")
	if !strings.Contains(badErr, "退出码 3") || !strings.Contains(badErr, "boom") {
		t.Fatalf("bad health_error = %q", badErr)
	}
	storedBad, _ := fx.pg.GetAgentTool(ctx, int64(badTool["id"].(float64)))
	if storedBad == nil || storedBad.Status != "unverified" || storedBad.LastError == "" {
		t.Fatalf("bad row not persisted as unverified: %+v", storedBad)
	}

	// Shell-string health check: pass and fail.
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-shellok", "command": script, "health_check": "test -x " + shellQuote(script), "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register shell health ok: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if agentToolTestBoolField(t, rm, "health_ok") != true {
		t.Fatalf("shell health ok should verify: %s", text)
	}
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-shellbad", "command": script, "health_check": "echo nope; exit 1", "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register shell health bad must still succeed: %s", text)
	}
	rm = agentToolTestMap(t, text)
	shellBadTool, _ := rm["tool"].(map[string]any)
	if shellBadTool["status"] != "unverified" || !strings.Contains(agentToolTestStringField(t, rm, "health_error"), "退出码 1") {
		t.Fatalf("shell health bad result wrong: %s", text)
	}

	// ---------- scope / input validation errors ----------
	badRegisters := []struct {
		label string
		ctx   context.Context
		tc    *actool.ToolContext
		input map[string]any
		want  string
	}{
		{"project in chat", fx.chatCtx(), tc, map[string]any{"name": fx.prefix + "-badproj", "command": script, "scope": "project"}, "项目级"},
		{"session without context", context.Background(), tc, map[string]any{"name": fx.prefix + "-badsess", "command": script, "scope": "session"}, "会话级"},
		{"invalid scope", ctx, tc, map[string]any{"name": fx.prefix + "-badscope", "command": script, "scope": "bogus"}, "scope 必须"},
		{"missing name", ctx, tc, map[string]any{"command": script, "scope": "project"}, "name 不能为空"},
		{"invalid name", ctx, tc, map[string]any{"name": "bad name!", "command": script, "scope": "project"}, "工具名不合法"},
		{"relative command", ctx, tc, map[string]any{"name": fx.prefix + "-badcmd", "command": "bin/tool", "scope": "project"}, "command 需为绝对路径"},
		{"bad args type", ctx, tc, map[string]any{"name": fx.prefix + "-badargs", "command": script, "args": 123, "scope": "project"}, "args 解析失败"},
		{"bad env type", ctx, tc, map[string]any{"name": fx.prefix + "-badenv", "command": script, "env": "nope", "scope": "project"}, "env 必须是"},
		{"bad health type", ctx, tc, map[string]any{"name": fx.prefix + "-badhealth", "command": script, "health_check": 123, "scope": "project"}, "health_check 解析失败"},
		{"bad env reference", ctx, tc, map[string]any{"name": fx.prefix + "-badref", "command": script, "env": map[string]string{"X": "env:NO_SUCH_VAR_FOR_AGENT_TOOL_TEST"}, "scope": "project"}, "env 变量 X 引用无效"},
	}
	for _, bc := range badRegisters {
		res, text = agentToolTestCall(t, register, bc.ctx, bc.tc, bc.input)
		if !res.IsError || !strings.Contains(text, bc.want) {
			t.Fatalf("%s: expected error containing %q, got isError=%v text=%s", bc.label, bc.want, res.IsError, text)
		}
	}

	// ---------- bare command registration resolves through the dynamic PATH ----------
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-bare", "command": "fake-tool", "health_check": []string{"--default"}, "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register bare: %s", text)
	}
	rm = agentToolTestMap(t, text)
	bareTool, _ := rm["tool"].(map[string]any)
	if bareTool["command"] != "fake-tool" || bareTool["status"] != "verified" {
		t.Fatalf("bare tool wrong: %s", text)
	}

	// ---------- disabled tool: registered but not resolvable ----------
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-off", "command": script, "enabled": false, "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register disabled: %s", text)
	}
	rm = agentToolTestMap(t, text)
	offTool, _ := rm["tool"].(map[string]any)
	if offTool["enabled"] != false {
		t.Fatalf("off tool enabled=%v", offTool["enabled"])
	}
	if resolved, _ := fx.pg.ResolveAgentTool(ctx, fx.projectID, "", fx.prefix+"-off"); resolved != nil {
		t.Fatalf("disabled tool must not resolve: %+v", resolved)
	}

	// ---------- upsert: same name in same scope updates in place ----------
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-upsert", "command": script, "args": []string{"--one"},
		"health_check": []string{"--version"}, "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register upsert first: %s", text)
	}
	rm = agentToolTestMap(t, text)
	upTool, _ := rm["tool"].(map[string]any)
	upID := int64(upTool["id"].(float64))
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-upsert", "command": script, "args": []string{"--two"}, "version": "2", "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register upsert second: %s", text)
	}
	rm = agentToolTestMap(t, text)
	upTool2, _ := rm["tool"].(map[string]any)
	if int64(upTool2["id"].(float64)) != upID || upTool2["version"] != "2" {
		t.Fatalf("upsert should reuse id and update version: %s", text)
	}
	upArgs, _ := upTool2["args"].([]any)
	if len(upArgs) != 1 || upArgs[0] != "--two" {
		t.Fatalf("upsert args = %v", upTool2["args"])
	}
	var upCount int
	if err := fx.pg.QueryRow(`SELECT count(*) FROM agent_tool_registry WHERE name=$1`, fx.prefix+"-upsert").Scan(&upCount); err != nil || upCount != 1 {
		t.Fatalf("upsert duplicated rows: count=%d err=%v", upCount, err)
	}

	// ---------- global scope: visible from every context ----------
	// Use a script in its own directory so the global auto-PATH row does not point at
	// the same directory as the project tools (the PATH-unregister check below relies
	// on removing the only project row for binDir).
	globalScript := filepath.Join(fx.root, "global-bin", "global-tool")
	fx.writeScript(globalScript)
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-global", "command": globalScript, "scope": "global", "health_check": []string{"--version"},
	})
	if res.IsError {
		t.Fatalf("register global: %s", text)
	}
	rm = agentToolTestMap(t, text)
	globTool, _ := rm["tool"].(map[string]any)
	if globTool["scope"] != "global" || globTool["project_id"] != "" || globTool["conversation_id"] != "" {
		t.Fatalf("global tool keying wrong: %s", text)
	}
	otherTaskID := fx.taskID + 777
	otherTaskCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: otherTaskID, WorkDir: fx.workdir})
	if resolved, _ := fx.pg.ResolveAgentTool(otherTaskCtx, strconv.FormatInt(otherTaskID, 10), "", fx.prefix+"-global"); resolved == nil {
		t.Fatalf("global tool must resolve from another task")
	}

	// ---------- tool_run: default args + call args, env overlay, refs, cwd ----------
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{
		"name": fx.prefix + "-fake", "args": []string{"--call", "x y"},
		"env": map[string]string{"FAKE_TOKEN": "override-token"},
	})
	if res.IsError {
		t.Fatalf("run fake: %s", text)
	}
	runMap := agentToolTestMap(t, text)
	out := agentToolTestStringField(t, runMap, "output")
	wantPWD, _ := filepath.EvalSymlinks(fx.workdir)
	for _, want := range []string{"ARG1=--default", "ARG2=--call", "ARG3=x y", "TOKEN=override-token", "REF=ref-value", "PWD=" + wantPWD} {
		if !strings.Contains(out, want) {
			t.Fatalf("run output missing %q: %s", want, out)
		}
	}
	if runMap["exit_code"].(float64) != 0 || runMap["timed_out"] != false || runMap["truncated"] != false {
		t.Fatalf("run flags wrong: %s", text)
	}

	// Relative workdir inside the workspace.
	subDir := filepath.Join(fx.workdir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "args": []string{"--sub"}, "workdir": "sub"})
	if res.IsError {
		t.Fatalf("run in relative workdir: %s", text)
	}
	runMap = agentToolTestMap(t, text)
	subResolved, _ := filepath.EvalSymlinks(subDir)
	if !strings.Contains(agentToolTestStringField(t, runMap, "output"), "PWD="+subResolved) {
		t.Fatalf("relative workdir not honored: %s", text)
	}

	// Workdir outside dataDir/workspace → rejected.
	outside := t.TempDir()
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "workdir": outside})
	if !res.IsError || !strings.Contains(text, "workdir 超出允许范围") {
		t.Fatalf("outside workdir should be rejected: isError=%v text=%s", res.IsError, text)
	}
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "workdir": filepath.Join(fx.workdir, "no-such-sub")})
	if !res.IsError || !strings.Contains(text, "workdir 不存在") {
		t.Fatalf("missing workdir should be rejected: %s", text)
	}

	// Missing / disabled tools.
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-nope"})
	if !res.IsError || !strings.Contains(text, "未找到已注册工具") || !strings.Contains(text, "tool_probe") || !strings.Contains(text, "tool_register") {
		t.Fatalf("missing tool error unhelpful: %s", text)
	}
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-off"})
	if !res.IsError || !strings.Contains(text, "被禁用") {
		t.Fatalf("disabled tool error wrong: %s", text)
	}

	// Bare command tool runs through the dynamic PATH.
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-bare", "args": []string{"--hello"}})
	if res.IsError {
		t.Fatalf("run bare tool: %s", text)
	}
	runMap = agentToolTestMap(t, text)
	if !strings.Contains(agentToolTestStringField(t, runMap, "output"), "ARG1=--hello") || runMap["exit_code"].(float64) != 0 {
		t.Fatalf("bare tool output wrong: %s", text)
	}

	// Timeout (1s) kills the process group and reports timed_out.
	start := time.Now()
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "args": []string{"--sleep"}, "timeout": 1})
	elapsed := time.Since(start)
	if !res.IsError {
		t.Fatalf("timeout run must be an error: %s", text)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timeout run took %s, process group was not killed promptly", elapsed)
	}
	runMap = agentToolTestMap(t, text)
	if runMap["timed_out"] != true || !strings.Contains(agentToolTestStringField(t, runMap, "error"), "命令超时") {
		t.Fatalf("timeout result wrong (elapsed %s): %s", elapsed, text)
	}

	// Bounded output: 400000 bytes in, at most 256 KiB out + truncation note.
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "args": []string{"--big"}})
	if res.IsError {
		t.Fatalf("big output run should succeed: %s", text)
	}
	runMap = agentToolTestMap(t, text)
	bigOut := agentToolTestStringField(t, runMap, "output")
	if runMap["truncated"] != true {
		t.Fatalf("big output truncated flag false: len=%d", len(bigOut))
	}
	if len(bigOut) < 256<<10 || len(bigOut) > (256<<10)+64 {
		t.Fatalf("big output len = %d, want ~262144 (+note)", len(bigOut))
	}
	if !strings.HasSuffix(bigOut, "[output truncated at 262144 bytes]") {
		t.Fatalf("big output missing truncation note (tail=%q)", bigOut[len(bigOut)-60:])
	}

	// Intercept rules: a deny rule matching the rendered command blocks tool_run
	// (existing Bash-shaped rule path), and execution resumes after the rule is gone.
	rule, err := fx.pg.CreateInterceptRule(fx.prefix+"-deny-rule", "tool_input", "string", fx.prefix+"-blocked-marker", "deny", "测试拦截命中", 200, true, false, 60, "deny")
	if err != nil {
		t.Fatalf("create intercept rule: %v", err)
	}
	s.m.interceptor.Invalidate()
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "args": []string{fx.prefix + "-blocked-marker"}})
	if !res.IsError || !strings.Contains(text, "平台拦截规则拒绝执行") || !strings.Contains(text, "测试拦截命中") {
		t.Fatalf("intercept deny not enforced: isError=%v text=%s", res.IsError, text)
	}
	if err := fx.pg.DeleteInterceptRule(rule.ID); err != nil {
		t.Fatalf("delete intercept rule: %v", err)
	}
	s.m.interceptor.Invalidate()
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "args": []string{"--after-rule"}})
	if res.IsError {
		t.Fatalf("run after removing intercept rule failed: %s", text)
	}

	// Usage ledger: executions create agent_tool:<name> rows with an outcome.
	var usageRows int
	if err := fx.pg.QueryRow(`SELECT count(*) FROM tool_usage WHERE tool_key=$1 AND outcome='success'`, "agent_tool:"+fx.prefix+"-fake").Scan(&usageRows); err != nil {
		t.Fatalf("query tool_usage: %v", err)
	}
	if usageRows == 0 {
		t.Fatal("expected agent_tool usage rows for successful runs")
	}

	// ---------- tool_env_add_path ----------
	customDir := filepath.Join(fx.root, "custom-bin")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	customResolved, _ := filepath.EvalSymlinks(customDir)
	res, text = agentToolTestCall(t, envAdd, ctx, tc, map[string]any{"path": customDir, "scope": "project"})
	if res.IsError {
		t.Fatalf("env_add_path: %s", text)
	}
	em := agentToolTestMap(t, text)
	ep, _ := em["path"].(map[string]any)
	if ep == nil || ep["path"] != customResolved || ep["scope"] != "project" || ep["project_id"] != fx.projectID {
		t.Fatalf("env_add_path result wrong: %s", text)
	}
	customPathID := int64(ep["id"].(float64))
	if !contains(s.agentToolSearchPaths(ctx), customResolved) {
		t.Fatalf("search paths missing custom dir: %v", s.agentToolSearchPaths(ctx))
	}
	res, text = agentToolTestCall(t, envAdd, ctx, tc, map[string]any{"path": customDir, "scope": "project"})
	if res.IsError {
		t.Fatalf("env_add_path repeat: %s", text)
	}
	em = agentToolTestMap(t, text)
	ep2, _ := em["path"].(map[string]any)
	if int64(ep2["id"].(float64)) != customPathID {
		t.Fatalf("env_add_path repeat created a new row: %v vs %d", ep2["id"], customPathID)
	}

	// Chat-session path is visible to chat only.
	chatCustom := filepath.Join(fx.root, "chat-custom")
	if err := os.MkdirAll(chatCustom, 0o755); err != nil {
		t.Fatal(err)
	}
	chatCustomResolved, _ := filepath.EvalSymlinks(chatCustom)
	res, text = agentToolTestCall(t, envAdd, fx.chatCtx(), tc, map[string]any{"path": chatCustom, "scope": "session"})
	if res.IsError {
		t.Fatalf("env_add_path chat: %s", text)
	}
	if contains(s.agentToolSearchPaths(ctx), chatCustomResolved) {
		t.Fatalf("chat path leaked into task context: %v", s.agentToolSearchPaths(ctx))
	}
	if !contains(s.agentToolSearchPaths(fx.chatCtx()), chatCustomResolved) {
		t.Fatalf("chat path missing from chat context: %v", s.agentToolSearchPaths(fx.chatCtx()))
	}

	// Symlink to a real directory is resolved and stored canonically.
	realDir := filepath.Join(fx.root, "real-bin")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realResolved, _ := filepath.EvalSymlinks(realDir)
	linkDir := filepath.Join(fx.root, "link-bin")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	res, text = agentToolTestCall(t, envAdd, ctx, tc, map[string]any{"path": linkDir, "scope": "project"})
	if res.IsError {
		t.Fatalf("env_add_path symlink: %s", text)
	}
	em = agentToolTestMap(t, text)
	ep, _ = em["path"].(map[string]any)
	if ep["path"] != realResolved {
		t.Fatalf("symlink path stored as %v, want resolved %s", ep["path"], realResolved)
	}
	realPathID := int64(ep["id"].(float64))
	if contains(s.agentToolSearchPaths(ctx), linkDir) || !contains(s.agentToolSearchPaths(ctx), realResolved) {
		t.Fatalf("symlink resolution wrong in search paths: %v", s.agentToolSearchPaths(ctx))
	}

	// Invalid paths / scopes.
	notDir := filepath.Join(fx.root, "not-a-dir.txt")
	if err := os.WriteFile(notDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	badPaths := []struct {
		label string
		ctx   context.Context
		input map[string]any
		want  string
	}{
		{"relative", ctx, map[string]any{"path": "relative/dir", "scope": "project"}, "必须为绝对路径"},
		{"dotdot", ctx, map[string]any{"path": customDir + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "other-bin", "scope": "project"}, "不允许包含 .."},
		{"root", ctx, map[string]any{"path": "/", "scope": "project"}, "根目录"},
		{"missing", ctx, map[string]any{"path": filepath.Join(fx.root, "no-such-dir"), "scope": "project"}, "目录不存在"},
		{"file", ctx, map[string]any{"path": notDir, "scope": "project"}, "必须是目录"},
		{"project in chat", fx.chatCtx(), map[string]any{"path": realDir, "scope": "project"}, "项目级"},
	}
	for _, bp := range badPaths {
		res, text = agentToolTestCall(t, envAdd, bp.ctx, tc, bp.input)
		if !res.IsError || !strings.Contains(text, bp.want) {
			t.Fatalf("env_add_path %s: expected error containing %q, got isError=%v text=%s", bp.label, bp.want, res.IsError, text)
		}
	}

	// ---------- tool_unregister ----------
	// 1) Tool by name; the file on disk is preserved.
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"name": fx.prefix + "-bad"})
	if res.IsError {
		t.Fatalf("unregister bad by name: %s", text)
	}
	um := agentToolTestMap(t, text)
	if um["deleted"] != true || um["kind"] != "tool" {
		t.Fatalf("unregister bad result wrong: %s", text)
	}
	if resolved, _ := fx.pg.GetAgentToolByName(ctx, "", fx.projectID, "", fx.prefix+"-bad"); resolved != nil {
		t.Fatalf("bad tool survived unregister: %+v", resolved)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("unregister must not delete files: %v", err)
	}

	// 2) Global tool by name from a task context (global rows are visible everywhere).
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"name": fx.prefix + "-global"})
	if res.IsError {
		t.Fatalf("unregister global by name: %s", text)
	}
	if resolved, _ := fx.pg.ResolveAgentTool(otherTaskCtx, strconv.FormatInt(otherTaskID, 10), "", fx.prefix+"-global"); resolved != nil {
		t.Fatalf("global tool survived unregister: %+v", resolved)
	}

	// 3) PATH entry by path string and by id.
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"kind": "path", "path": customResolved})
	if res.IsError {
		t.Fatalf("unregister path by path: %s", text)
	}
	um = agentToolTestMap(t, text)
	if um["deleted"] != true || um["kind"] != "path" {
		t.Fatalf("unregister path result wrong: %s", text)
	}
	if contains(s.agentToolSearchPaths(ctx), customResolved) {
		t.Fatalf("custom path still present after unregister: %v", s.agentToolSearchPaths(ctx))
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"kind": "path", "id": realPathID})
	if res.IsError {
		t.Fatalf("unregister path by id: %s", text)
	}
	if row, _ := fx.pg.GetAgentToolPath(ctx, realPathID); row != nil {
		t.Fatalf("real path row survived unregister: %+v", row)
	}

	// 4) Cross-context ownership is enforced for both tools and paths.
	otherProjectID := strconv.FormatInt(otherTaskID, 10)
	otherWorkdir := filepath.Join(fx.root, "tasks", otherProjectID)
	if err := os.MkdirAll(otherWorkdir, 0o755); err != nil {
		t.Fatal(err)
	}
	otherRunCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: otherTaskID, WorkDir: otherWorkdir})
	otherTC := &actool.ToolContext{WorkingDir: otherWorkdir}
	res, text = agentToolTestCall(t, register, otherRunCtx, otherTC, map[string]any{
		"name": fx.prefix + "-other", "command": script, "scope": "project", "health_check": []string{"--version"},
	})
	if res.IsError {
		t.Fatalf("register other task tool: %s", text)
	}
	rm = agentToolTestMap(t, text)
	otherTool, _ := rm["tool"].(map[string]any)
	otherToolID := int64(otherTool["id"].(float64))
	if otherTool["project_id"] != otherProjectID {
		t.Fatalf("other tool project_id = %v, want %s", otherTool["project_id"], otherProjectID)
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"id": otherToolID})
	if !res.IsError || !strings.Contains(text, "不属于当前") {
		t.Fatalf("cross-task tool delete must be rejected: isError=%v text=%s", res.IsError, text)
	}
	if row, _ := fx.pg.GetAgentTool(ctx, otherToolID); row == nil {
		t.Fatalf("other task tool was deleted despite cross-context rejection")
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"name": fx.prefix + "-other"})
	if !res.IsError || !strings.Contains(text, "未找到当前上下文") {
		t.Fatalf("cross-task unregister by name must not find the row: isError=%v text=%s", res.IsError, text)
	}
	otherDir := filepath.Join(otherWorkdir, "other-bin")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, text = agentToolTestCall(t, envAdd, otherRunCtx, otherTC, map[string]any{"path": otherDir, "scope": "project"})
	if res.IsError {
		t.Fatalf("add other task path: %s", text)
	}
	em = agentToolTestMap(t, text)
	otherPath, _ := em["path"].(map[string]any)
	otherPathID := int64(otherPath["id"].(float64))
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"kind": "path", "id": otherPathID})
	if !res.IsError || !strings.Contains(text, "不属于当前") {
		t.Fatalf("cross-task path delete must be rejected: isError=%v text=%s", res.IsError, text)
	}
	if row, _ := fx.pg.GetAgentToolPath(ctx, otherPathID); row == nil {
		t.Fatalf("other task path was deleted despite cross-context rejection")
	}
	// The owning context can clean both up.
	res, text = agentToolTestCall(t, unregister, otherRunCtx, otherTC, map[string]any{"id": otherToolID})
	if res.IsError {
		t.Fatalf("owner unregister tool: %s", text)
	}
	res, text = agentToolTestCall(t, unregister, otherRunCtx, otherTC, map[string]any{"kind": "path", "id": otherPathID})
	if res.IsError {
		t.Fatalf("owner unregister path: %s", text)
	}

	// 5) Removing the auto-added PATH directory breaks bare-name resolution until
	// re-registered, while unregistering the tools keeps the script on disk.
	fakePaths, _ := fx.pg.ListAgentPaths(ctx, "", fx.projectID, "")
	binPathID := int64(0)
	for _, p := range fakePaths {
		if p.Path == binResolved {
			binPathID = p.ID
		}
	}
	if binPathID == 0 {
		t.Fatalf("auto path row for %s not found", binResolved)
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"kind": "path", "id": binPathID})
	if res.IsError {
		t.Fatalf("unregister bin path: %s", text)
	}
	if contains(s.agentToolSearchPaths(ctx), binResolved) {
		t.Fatalf("bin dir still on dynamic PATH after unregister: %v", s.agentToolSearchPaths(ctx))
	}
	if got := s.registeredToolPath(ctx, fx.prefix+"-bare"); got != "" {
		t.Fatalf("registeredToolPath(bare) = %q after removing its PATH dir, want empty", got)
	}
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-bare", "args": []string{"--hello"}})
	if !res.IsError || !strings.Contains(text, "工具命令不可用") {
		t.Fatalf("bare command should fail without its PATH dir: isError=%v text=%s", res.IsError, text)
	}
	// Absolute-command tool still runs via its absolute path.
	res, text = agentToolTestCall(t, run, ctx, tc, map[string]any{"name": fx.prefix + "-fake", "args": []string{"--still"}})
	if res.IsError {
		t.Fatalf("abs tool should still run without PATH dir: %s", text)
	}
	// Unregister the tools by id/name; the FILES stay untouched.
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"id": fakeID})
	if res.IsError {
		t.Fatalf("unregister fake by id: %s", text)
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"name": fx.prefix + "-bare"})
	if res.IsError {
		t.Fatalf("unregister bare by name: %s", text)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("files must be preserved after unregister: %v", err)
	}
	if resolved, _ := fx.pg.ResolveAgentTool(ctx, fx.projectID, "", fx.prefix+"-fake"); resolved != nil {
		t.Fatalf("fake survived unregister: %+v", resolved)
	}

	// 6) Not-found and bad-kind cases.
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"name": fx.prefix + "-never"})
	if !res.IsError || !strings.Contains(text, "未找到") {
		t.Fatalf("unregister missing name: isError=%v text=%s", res.IsError, text)
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"id": 999999999})
	if !res.IsError || !strings.Contains(text, "未找到") {
		t.Fatalf("unregister missing id: isError=%v text=%s", res.IsError, text)
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"kind": "bogus", "id": 1})
	if !res.IsError || !strings.Contains(text, "kind 必须") {
		t.Fatalf("unregister bad kind: isError=%v text=%s", res.IsError, text)
	}
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"kind": "path", "path": filepath.Join(fx.root, "never-added")})
	if !res.IsError || !strings.Contains(text, "未找到") {
		t.Fatalf("unregister missing path: isError=%v text=%s", res.IsError, text)
	}
}

// TestAgentToolPublishAndFromShared covers shared-space integration: publishing a
// tool directory package (kind=tool, versioning on re-publish), rejecting single
// files / shared sources / bad names while keeping the registration, and
// registering a tool from a shared asset via Materialize.
func TestAgentToolPublishAndFromShared(t *testing.T) {
	fx := newAgentToolTestFixture(t)
	s := fx.server
	ctx := fx.taskCtx()
	tc := fx.toolContext()
	tools := s.agentToolTools()
	register := agentToolTestFind(t, tools, "tool_register")
	run := agentToolTestFind(t, tools, "tool_run")
	unregister := agentToolTestFind(t, tools, "tool_unregister")
	t.Setenv("FAKE_ENV_REF", "ref-value")

	// A dedicated directory package: executable entry + an extra file.
	pkgDir := filepath.Join(fx.workdir, "mytoolpkg")
	entry := filepath.Join(pkgDir, "mytool")
	fx.writeScript(entry)
	readme := filepath.Join(pkgDir, "README.txt")
	if err := os.WriteFile(readme, []byte("mytool package\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sharedName := fx.prefix + "-sharedpkg"

	res, text := agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-pub", "command": entry, "scope": "project",
		"publish_shared": true, "shared_name": sharedName,
		"shared_usage": "用法：mytool [参数]", "shared_dependencies": []string{"bash"},
		"health_check": []string{"--version"},
	})
	if res.IsError {
		t.Fatalf("register with publish_shared: %s", text)
	}
	rm := agentToolTestMap(t, text)
	if agentToolTestStringField(t, rm, "shared_error") != "" {
		t.Fatalf("publish_shared failed: %s", text)
	}
	pubTool, _ := rm["tool"].(map[string]any)
	assetID := int64(pubTool["shared_asset_id"].(float64))
	if assetID <= 0 || int(pubTool["shared_version"].(float64)) != 1 {
		t.Fatalf("tool shared link wrong: %s", text)
	}
	sharedInfo, _ := rm["shared"].(map[string]any)
	if sharedInfo == nil || int64(sharedInfo["asset_id"].(float64)) != assetID || int(sharedInfo["version"].(float64)) != 1 {
		t.Fatalf("shared result wrong: %s", text)
	}
	if filepath.Base(agentToolTestStringField(t, sharedInfo, "entrypoint")) != "mytool" {
		t.Fatalf("shared entrypoint = %v", sharedInfo["entrypoint"])
	}
	// DB asset metadata: kind=tool, entrypoint=mytool, version=1, source task linked.
	var kind, dbEntrypoint, usage string
	var currentVersion int
	var sourceTaskID int64
	if err := fx.pg.QueryRow(`SELECT kind, entrypoint, current_version, usage, source_task_id FROM shared_assets WHERE id=$1`, assetID).Scan(&kind, &dbEntrypoint, &currentVersion, &usage, &sourceTaskID); err != nil {
		t.Fatalf("query shared asset: %v", err)
	}
	if kind != "tool" || dbEntrypoint != "mytool" || currentVersion != 1 || usage != "用法：mytool [参数]" || sourceTaskID != fx.taskID {
		t.Fatalf("shared asset row wrong: kind=%q entrypoint=%q version=%d usage=%q source_task=%d", kind, dbEntrypoint, currentVersion, usage, sourceTaskID)
	}
	var versionCount int
	if err := fx.pg.QueryRow(`SELECT count(*) FROM shared_asset_versions WHERE asset_id=$1`, assetID).Scan(&versionCount); err != nil || versionCount != 1 {
		t.Fatalf("shared versions = %d err=%v, want 1", versionCount, err)
	}
	// Published assets are visible to shared_search's published-only listing.
	listed, err := fx.shared.List(context.Background(), sharedName, true)
	if err != nil {
		t.Fatalf("shared.List: %v", err)
	}
	foundAsset := false
	for _, a := range listed {
		if a != nil && a.ID == assetID && a.Name == sharedName && a.Kind == "tool" && a.Status == "published" {
			foundAsset = true
		}
	}
	if !foundAsset {
		t.Fatalf("published tool asset not listed as published: %+v", listed)
	}

	// Re-registering the same tool re-publishes as version 2 of the same asset.
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-pub", "command": entry, "args": []string{"--v2"}, "scope": "project",
		"publish_shared": true, "shared_name": sharedName, "health_check": []string{"--version"},
	})
	if res.IsError {
		t.Fatalf("re-register publish: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if agentToolTestStringField(t, rm, "shared_error") != "" {
		t.Fatalf("re-publish failed: %s", text)
	}
	pubTool2, _ := rm["tool"].(map[string]any)
	if int64(pubTool2["shared_asset_id"].(float64)) != assetID || int(pubTool2["shared_version"].(float64)) != 2 {
		t.Fatalf("re-publish should version the same asset: %s", text)
	}
	if err := fx.pg.QueryRow(`SELECT current_version FROM shared_assets WHERE id=$1`, assetID).Scan(&currentVersion); err != nil || currentVersion != 2 {
		t.Fatalf("asset current_version = %d err=%v, want 2", currentVersion, err)
	}
	if err := fx.pg.QueryRow(`SELECT count(*) FROM shared_asset_versions WHERE asset_id=$1`, assetID).Scan(&versionCount); err != nil || versionCount != 2 {
		t.Fatalf("shared versions = %d err=%v, want 2", versionCount, err)
	}

	// --- rejections: registration is kept, shared_error is reported ---
	// Single file directly in the workspace root: not a directory package.
	solo := filepath.Join(fx.workdir, "solo-tool")
	fx.writeScript(solo)
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-solo", "command": solo, "scope": "project",
		"publish_shared": true, "shared_name": fx.prefix + "-soloshared",
	})
	if res.IsError {
		t.Fatalf("single-file publish rejection must keep registration: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if !strings.Contains(agentToolTestStringField(t, rm, "shared_error"), "目录包") {
		t.Fatalf("single-file shared_error = %q", agentToolTestStringField(t, rm, "shared_error"))
	}
	soloTool, _ := rm["tool"].(map[string]any)
	if int64(soloTool["shared_asset_id"].(float64)) != 0 {
		t.Fatalf("single-file tool must not be linked to an asset: %s", text)
	}
	if row, _ := fx.pg.ResolveAgentTool(ctx, fx.projectID, "", fx.prefix+"-solo"); row == nil {
		t.Fatalf("single-file registration should be kept in the registry")
	}
	if assets, _ := fx.shared.List(context.Background(), fx.prefix+"-soloshared", false); len(assets) != 0 {
		t.Fatalf("single-file publish created an asset: %+v", assets)
	}

	// Command under dataDir/shared: shared versions cannot be a publish source.
	sharedSrcDir := filepath.Join(fx.root, "shared", "manual-src")
	sharedSrcEntry := filepath.Join(sharedSrcDir, "tool")
	fx.writeScript(sharedSrcEntry)
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-sharedsrc", "command": sharedSrcEntry, "scope": "project",
		"publish_shared": true, "shared_name": fx.prefix + "-srcasset",
	})
	if res.IsError {
		t.Fatalf("shared-source publish rejection must keep registration: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if !strings.Contains(agentToolTestStringField(t, rm, "shared_error"), "共享空间") {
		t.Fatalf("shared-source shared_error = %q", agentToolTestStringField(t, rm, "shared_error"))
	}
	if row, _ := fx.pg.ResolveAgentTool(ctx, fx.projectID, "", fx.prefix+"-sharedsrc"); row == nil {
		t.Fatalf("shared-source registration should be kept")
	}

	// Single file directly in <dataDir>/tools: generic dir, must not be swept.
	toolsSolo := filepath.Join(fx.root, "tools", "solo2")
	fx.writeScript(toolsSolo)
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-toolsolo", "command": toolsSolo, "scope": "project",
		"publish_shared": true, "shared_name": fx.prefix + "-toolsoloasset",
	})
	if res.IsError {
		t.Fatalf("tools-dir publish rejection must keep registration: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if !strings.Contains(agentToolTestStringField(t, rm, "shared_error"), "目录包") {
		t.Fatalf("tools-dir shared_error = %q", agentToolTestStringField(t, rm, "shared_error"))
	}

	// Publish failure from shared.Publish (invalid asset name) keeps registration.
	pkg2Dir := filepath.Join(fx.workdir, "pkg2")
	pkg2Entry := filepath.Join(pkg2Dir, "run")
	fx.writeScript(pkg2Entry)
	res, text = agentToolTestCall(t, register, ctx, tc, map[string]any{
		"name": fx.prefix + "-badname", "command": pkg2Entry, "scope": "project",
		"publish_shared": true, "shared_name": "bad name!",
	})
	if res.IsError {
		t.Fatalf("bad shared name rejection must keep registration: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if !strings.Contains(agentToolTestStringField(t, rm, "shared_error"), "稳定路径标识") {
		t.Fatalf("bad-name shared_error = %q", agentToolTestStringField(t, rm, "shared_error"))
	}
	if row, _ := fx.pg.ResolveAgentTool(ctx, fx.projectID, "", fx.prefix+"-badname"); row == nil {
		t.Fatalf("bad-name registration should be kept")
	}

	// --- from_shared_asset_id: Materialize into the current workspace, register the entry ---
	fromDir := filepath.Join(fx.workdir, "from-run")
	if err := os.MkdirAll(fromDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fromCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: fx.taskID, WorkDir: fromDir})
	tcFrom := &actool.ToolContext{WorkingDir: fromDir}
	expectedEntry := filepath.Join(fromDir, "shared", sharedName, "mytool")
	res, text = agentToolTestCall(t, register, fromCtx, tcFrom, map[string]any{
		"name": fx.prefix + "-fromshared", "from_shared_asset_id": assetID, "scope": "project",
		"health_check": []string{"--version"}, "env": map[string]string{"FAKE_REF": "env:FAKE_ENV_REF"},
	})
	if res.IsError {
		t.Fatalf("register from shared: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if rm["from_shared"] != true || agentToolTestStringField(t, rm, "shared_error") != "" {
		t.Fatalf("from_shared result wrong: %s", text)
	}
	fromTool, _ := rm["tool"].(map[string]any)
	if fromTool["command"] != expectedEntry || fromTool["status"] != "verified" {
		t.Fatalf("from_shared tool = %+v (want command %s, verified)", fromTool, expectedEntry)
	}
	if int64(fromTool["shared_asset_id"].(float64)) != assetID || int(fromTool["shared_version"].(float64)) != 2 {
		t.Fatalf("from_shared link wrong (want asset %d version 2): %s", assetID, text)
	}
	info, err := os.Stat(expectedEntry)
	if err != nil || info.IsDir() {
		t.Fatalf("materialized entry missing: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("materialized entry is not executable: %v", info.Mode())
	}
	// Run the materialized tool.
	res, text = agentToolTestCall(t, run, fromCtx, tcFrom, map[string]any{
		"name": fx.prefix + "-fromshared", "args": []string{"--hello"},
	})
	if res.IsError {
		t.Fatalf("run from-shared tool: %s", text)
	}
	runMap := agentToolTestMap(t, text)
	fromOut := agentToolTestStringField(t, runMap, "output")
	if !strings.Contains(fromOut, "ARG1=--hello") || !strings.Contains(fromOut, "REF=ref-value") {
		t.Fatalf("from-shared run output wrong: %s", text)
	}

	// Omitting name defaults to the shared asset name; materialize into a fresh dir.
	fromDir2 := filepath.Join(fx.workdir, "from-run2")
	if err := os.MkdirAll(fromDir2, 0o755); err != nil {
		t.Fatal(err)
	}
	fromCtx2 := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: fx.taskID, WorkDir: fromDir2})
	tcFrom2 := &actool.ToolContext{WorkingDir: fromDir2}
	res, text = agentToolTestCall(t, register, fromCtx2, tcFrom2, map[string]any{
		"from_shared_asset_id": assetID, "scope": "project",
	})
	if res.IsError {
		t.Fatalf("register from shared without name: %s", text)
	}
	rm = agentToolTestMap(t, text)
	fromTool2, _ := rm["tool"].(map[string]any)
	if fromTool2["name"] != sharedName {
		t.Fatalf("from_shared default name = %v, want %s", fromTool2["name"], sharedName)
	}
	if fromTool2["command"] != filepath.Join(fromDir2, "shared", sharedName, "mytool") {
		t.Fatalf("from_shared command = %v", fromTool2["command"])
	}

	// --- from_shared error cases ---
	res, text = agentToolTestCall(t, register, fromCtx, tcFrom, map[string]any{
		"name": fx.prefix + "-frommissing", "from_shared_asset_id": 999999999, "scope": "project",
	})
	if !res.IsError || !strings.Contains(text, "复制工具失败") {
		t.Fatalf("missing shared asset error wrong: isError=%v text=%s", res.IsError, text)
	}
	res, text = agentToolTestCall(t, register, fromCtx, tcFrom, map[string]any{
		"name": fx.prefix + "-fromver", "from_shared_asset_id": assetID, "shared_version": 99, "scope": "project",
	})
	if !res.IsError || !strings.Contains(text, "复制工具失败") {
		t.Fatalf("missing shared version error wrong: isError=%v text=%s", res.IsError, text)
	}
	res, text = agentToolTestCall(t, register, fromCtx, tcFrom, map[string]any{
		"name": fx.prefix + "-fromboth", "from_shared_asset_id": assetID, "publish_shared": true, "scope": "project",
	})
	if !res.IsError || !strings.Contains(text, "不能同时使用") {
		t.Fatalf("from_shared+publish_shared should be rejected: isError=%v text=%s", res.IsError, text)
	}

	// Without a shared service: from_shared errors, publish_shared reports shared_error
	// while keeping the registration.
	s2 := &Server{m: s.m, dataDir: fx.root}
	register2 := agentToolTestFind(t, s2.buildAgentToolList(), "tool_register")
	res, text = agentToolTestCall(t, register2, fromCtx, tcFrom, map[string]any{
		"name": fx.prefix + "-nosharedfs", "from_shared_asset_id": assetID, "scope": "project",
	})
	if !res.IsError || !strings.Contains(text, "共享空间服务不可用") {
		t.Fatalf("from_shared without shared service: isError=%v text=%s", res.IsError, text)
	}
	res, text = agentToolTestCall(t, register2, ctx, tc, map[string]any{
		"name": fx.prefix + "-nosharedpub", "command": entry, "scope": "project", "publish_shared": true,
	})
	if res.IsError {
		t.Fatalf("publish without shared service must keep registration: %s", text)
	}
	rm = agentToolTestMap(t, text)
	if !strings.Contains(agentToolTestStringField(t, rm, "shared_error"), "共享空间服务不可用") {
		t.Fatalf("shared service missing shared_error = %q", agentToolTestStringField(t, rm, "shared_error"))
	}
	if row, _ := fx.pg.ResolveAgentTool(ctx, fx.projectID, "", fx.prefix+"-nosharedpub"); row == nil {
		t.Fatalf("publish-without-shared registration should be kept")
	}

	// Unregistering a tool never deletes its shared asset.
	res, text = agentToolTestCall(t, unregister, ctx, tc, map[string]any{"name": fx.prefix + "-pub"})
	if res.IsError {
		t.Fatalf("unregister published tool: %s", text)
	}
	if a, err := fx.shared.Get(context.Background(), assetID); err != nil || a == nil {
		t.Fatalf("shared asset disappeared after unregister: %+v err=%v", a, err)
	}
}

// TestAgentToolSeed verifies the tools-table seed: five system tools bound to
// worker/planner/mainagent/auto, idempotent on repeat, and runtime availability
// still gated by the switch (rows remain for a later page toggle).
func TestAgentToolSeed(t *testing.T) {
	fx := newAgentToolTestFixture(t)
	s := fx.server
	keys := []string{"tool_probe", "tool_register", "tool_run", "tool_env_add_path", "tool_unregister"}
	cleanup := func() {
		for _, k := range keys {
			_, _ = fx.pg.Exec(`DELETE FROM tools WHERE key=$1`, k)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	s.seedAgentToolTools(context.Background())
	s.seedAgentToolTools(context.Background()) // idempotent
	for _, key := range keys {
		var system, enabled bool
		var desc string
		var schemaRaw, agentsRaw []byte
		if err := fx.pg.QueryRow(`SELECT system, enabled, description, schema, agents FROM tools WHERE key=$1`, key).Scan(&system, &enabled, &desc, &schemaRaw, &agentsRaw); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
		if !system || !enabled || strings.TrimSpace(desc) == "" {
			t.Fatalf("seed %s row wrong: system=%v enabled=%v desc=%q", key, system, enabled, desc)
		}
		var schema map[string]any
		if err := json.Unmarshal(schemaRaw, &schema); err != nil || schema["type"] != "object" {
			t.Fatalf("seed %s schema invalid: %v (%s)", key, err, string(schemaRaw))
		}
		var agents []string
		if err := json.Unmarshal(agentsRaw, &agents); err != nil {
			t.Fatalf("seed %s agents invalid: %v", key, err)
		}
		for _, want := range agentToolDefaultBindings {
			n := 0
			for _, a := range agents {
				if a == want {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("seed %s bindings = %v (want each of %v once)", key, agents, agentToolDefaultBindings)
			}
		}
	}

	// Rows remain after turning the switch off, but the runtime tool set is empty;
	// turning it back on exposes the five tools immediately (no re-seed needed).
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "off")
	if got := s.agentToolTools(); got != nil {
		t.Fatalf("registry off after seed must expose no tools, got %v", agentToolTestNames(got))
	}
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "on")
	if got := s.agentToolTools(); len(got) != 5 {
		t.Fatalf("registry on after seed: got %d tools (%v), want 5", len(got), agentToolTestNames(got))
	}
}
