package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/hosttools"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/artex/shared"
	"github.com/Autumn-27/artex/xlog"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// Agent tool registry (B4).
//
// An agent can register executables it downloaded, unpacked or built for itself,
// put their directories on a dynamic PATH that is injected into subprocesses only
// (never into shell rc files), and run them directly as argv (never through a
// shell). The whole surface is gated by GHOUL_AGENT_TOOL_REGISTRY; when off, none
// of the five tools are offered and the dynamic PATH only carries the explicitly
// configured GHOUL_TOOLS_PATH_EXTRA directories.
//
// Context mapping (agent.RunInfoFrom):
//   - Task runs:  project_id = decimal TaskID, conversation_id = "" (SessionID is empty)
//   - Chat runs:  project_id = "", conversation_id = SessionID
//   - owner_user_id is always "" (Ghoul's single platform/admin owner)
//
// Scope semantics follow db/agent_tool_registry.go: global rows are keyed by
// ("",""), project rows by (project_id,""), session rows by conversation_id when a
// chat conversation exists and by project_id otherwise. Resolution precedence is
// session -> project -> global.
//
// tool_run reuses the platform guardrails rather than replacing Bash: it executes
// through internal/toolguard (process group kill, timeout, bounded output), runs
// the same egress fingerprint check as Bash and evaluates the configured intercept
// rules against a Bash-shaped command (plus any tool_run-specific rules). It never
// blocks Bash itself and never acts as a tool allowlist.

const (
	agentToolMaxOutputBytes    = 256 << 10
	agentToolMaxHealthBytes    = 64 << 10
	agentToolHealthTimeout     = 15 * time.Second
	agentToolDefaultTimeoutSec = 120
	agentToolMaxTimeoutSec     = 600
	agentToolMaxArgs           = 256
	agentToolMaxArgBytes       = 16 << 10
	agentToolMaxEnvKeys        = 128
	agentToolMaxEnvValueBytes  = 64 << 10
	agentToolMaxHealthArgs     = 64
	agentToolMaxNameLen        = 80
	agentToolMaxCommandLen     = 4096
	agentToolMaxLastErrorRunes = 1000
)

const (
	agentToolNameProbe         = "tool_probe"
	agentToolNameRegister      = "tool_register"
	agentToolNameRun           = "tool_run"
	agentToolNameEnvAddPath    = "tool_env_add_path"
	agentToolNameUnregister    = "tool_unregister"
	agentToolOwner             = ""
	agentToolSharedAssetKind   = "tool"
	agentToolDefaultToolSource = "shared"
)

// agentToolKeys lists the five registry tools in a stable order. It is handy for
// seeding and for schema refresh passes.
var agentToolKeys = []string{
	agentToolNameProbe,
	agentToolNameRegister,
	agentToolNameRun,
	agentToolNameEnvAddPath,
	agentToolNameUnregister,
}

// agentToolDefaultBindings are the built-in agents that receive the registry
// tools when they are enabled. Per-agent visibility still comes from the tools
// table, so a page edit can change bindings later.
var agentToolDefaultBindings = []string{"worker", "planner", "mainagent", "auto"}

// toolCatalogStatusForProbe is an optional hook installed by the tool catalog
// block (B3): it receives the requested tool name and returns (status, true) when
// the catalog knows the tool. The probe reports it under "catalog"; nil disables
// the section. Kept as a package variable so the catalog and registry blocks can
// land independently.
var toolCatalogStatusForProbe func(context.Context, string) (map[string]any, bool)

var agentToolNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)

// ---------------------------------------------------------------- context helpers

type agentToolScopeContext struct {
	ProjectID      string
	ConversationID string
}

// agentToolContextFrom maps the run attribution onto the registry's key fields.
func agentToolContextFrom(ctx context.Context) agentToolScopeContext {
	ri := agent.RunInfoFrom(ctx)
	var c agentToolScopeContext
	if ri.TaskID > 0 {
		c.ProjectID = strconv.FormatInt(ri.TaskID, 10)
	}
	c.ConversationID = strings.TrimSpace(ri.SessionID)
	return c
}

// agentToolWorkdir returns the active run working directory (tool context wins
// over RunInfo, which is what existing custom tools do).
func agentToolWorkdir(ctx context.Context, tc *actool.ToolContext) string {
	if tc != nil && strings.TrimSpace(tc.WorkingDir) != "" {
		return strings.TrimSpace(tc.WorkingDir)
	}
	if ri := agent.RunInfoFrom(ctx); strings.TrimSpace(ri.WorkDir) != "" {
		return strings.TrimSpace(ri.WorkDir)
	}
	return ""
}

func (s *Server) agentToolDB() *db.DB {
	if s == nil || s.m == nil {
		return nil
	}
	return s.m.pg
}

// agentToolDataDir returns the absolute data directory backing tool uploads and
// the shared space. s.dataDir is authoritative in production; s.m.dir is a test
// fallback.
func (s *Server) agentToolDataDir() string {
	if s == nil {
		return ""
	}
	dir := strings.TrimSpace(s.dataDir)
	if dir == "" && s.m != nil {
		dir = strings.TrimSpace(s.m.dir)
	}
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return filepath.Clean(dir)
}

// resolveAgentToolScope validates the requested scope against the current call
// context. Project scope requires a task, session scope requires a chat session
// or a task, and global scope is allowed from any context (still audited).
func (s *Server) resolveAgentToolScope(ctx context.Context, requested string) (scope, projectID, conversationID string, err error) {
	c := agentToolContextFrom(ctx)
	switch strings.ToLower(strings.TrimSpace(requested)) {
	case "", db.AgentToolScopeProject:
		if c.ProjectID == "" {
			return "", "", "", fmt.Errorf("项目级工具需要当前任务上下文（task_id 缺失）；对话会话请使用 scope=session 或 scope=global")
		}
		return db.AgentToolScopeProject, c.ProjectID, "", nil
	case db.AgentToolScopeSession, "conversation":
		if c.ProjectID == "" && c.ConversationID == "" {
			return "", "", "", fmt.Errorf("会话级工具需要当前会话或任务上下文")
		}
		return db.AgentToolScopeSession, c.ProjectID, c.ConversationID, nil
	case db.AgentToolScopeGlobal:
		return db.AgentToolScopeGlobal, "", "", nil
	default:
		return "", "", "", fmt.Errorf("scope 必须为 session/project/global")
	}
}

// agentToolRowVisible reports whether a row scoped/keyed as given belongs to the
// current context (or is global). It mirrors db.visibleAgentToolWhere.
func agentToolRowVisible(scope, rowProject, rowConversation, projectID, conversationID string) bool {
	projectID = strings.TrimSpace(projectID)
	conversationID = strings.TrimSpace(conversationID)
	switch scope {
	case db.AgentToolScopeGlobal:
		return rowProject == "" && rowConversation == ""
	case db.AgentToolScopeProject:
		return projectID != "" && rowProject == projectID && rowConversation == ""
	case db.AgentToolScopeSession:
		if conversationID != "" {
			return rowProject == projectID && rowConversation == conversationID
		}
		return projectID != "" && rowProject == projectID && rowConversation == ""
	}
	return false
}

// ---------------------------------------------------------------- value parsing

// agentToolFlexInt accepts a JSON number or a numeric string, so models that quote
// ids/timeouts still work.
type agentToolFlexInt int64

func (n *agentToolFlexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	if s[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		v = strings.TrimSpace(v)
		if v == "" {
			*n = 0
			return nil
		}
		x, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("需要整数: %s", v)
		}
		*n = agentToolFlexInt(x)
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("需要整数: %s", s)
	}
	*n = agentToolFlexInt(int64(f))
	return nil
}

// agentToolSplitArgs tokenizes a whitespace-separated argument string with single
// and double quotes. It performs no variable expansion, globbing or backslash
// escapes, so a quoted or unquoted string is never interpreted by a shell.
func agentToolSplitArgs(raw string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inToken := false
	quote := rune(0)
	for _, r := range raw {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			inToken = true
		case r == 0x27 || r == '"':
			quote = r
			inToken = true
		case r == ' ' || r == 0x09 || r == 0x0a || r == 0x0d:
			if inToken {
				out = append(out, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("引号未闭合")
	}
	if inToken {
		out = append(out, cur.String())
	}
	return out, nil
}

// agentToolParseStringList accepts either a JSON string array or one string (which
// is tokenized with agentToolSplitArgs). Empty/null yields nil.
func agentToolParseStringList(raw json.RawMessage) ([]string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	switch trimmed[0] {
	case '[':
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("需要字符串数组: %w", err)
		}
		return list, nil
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		return agentToolSplitArgs(strings.TrimSpace(s))
	default:
		return nil, fmt.Errorf("需要字符串数组或字符串")
	}
}

func agentToolValidateArgs(args []string) error {
	if len(args) > agentToolMaxArgs {
		return fmt.Errorf("参数数量不能超过 %d", agentToolMaxArgs)
	}
	for i, a := range args {
		if len(a) > agentToolMaxArgBytes {
			return fmt.Errorf("第 %d 个参数过长（上限 %d 字节）", i+1, agentToolMaxArgBytes)
		}
		if strings.ContainsAny(a, "\x00") {
			return fmt.Errorf("第 %d 个参数包含非法字符", i+1)
		}
	}
	return nil
}

// agentToolParseEnv decodes and validates an env object. Values may be plain text
// or env:/file: references; references are validated now and resolved at execution
// time (so referenced secrets are not materialized into the registry table).
func agentToolParseEnv(raw json.RawMessage) (map[string]string, error) {
	out := map[string]string{}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return out, nil
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("env 必须是字符串键值对象")
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("env 必须是字符串键值对象: %w", err)
	}
	if len(m) > agentToolMaxEnvKeys {
		return nil, fmt.Errorf("env 变量数量不能超过 %d", agentToolMaxEnvKeys)
	}
	for k, v := range m {
		if strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("env 变量名不能为空")
		}
		if len(k) > 128 {
			return nil, fmt.Errorf("env 变量名过长: %s", k)
		}
		if strings.ContainsAny(k, "=\x00 \t\r\n") {
			return nil, fmt.Errorf("env 变量名非法: %q", k)
		}
		if len(v) > agentToolMaxEnvValueBytes {
			return nil, fmt.Errorf("env 变量 %s 的值过长（上限 %d 字节）", k, agentToolMaxEnvValueBytes)
		}
		if strings.ContainsAny(v, "\x00") {
			return nil, fmt.Errorf("env 变量 %s 的值包含非法字符", k)
		}
		if strings.HasPrefix(strings.TrimSpace(v), "env:") || strings.HasPrefix(strings.TrimSpace(v), "file:") {
			if _, err := resolveMCPValue(v); err != nil {
				return nil, fmt.Errorf("env 变量 %s 引用无效: %w", k, err)
			}
		}
		out[k] = v
	}
	return out, nil
}

// agentToolResolveEnv expands env:/file: references at execution time. Plain
// values pass through unchanged.
func agentToolResolveEnv(m map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(m))
	for k, v := range m {
		r, err := resolveMCPValue(v)
		if err != nil {
			return nil, fmt.Errorf("env 变量 %s 解析失败: %w", k, err)
		}
		out[k] = r
	}
	return out, nil
}

// agentToolRedactEnv replaces resolved env values in diagnostic text (health
// check output/errors) with "***" so a tool that echoes its environment cannot
// leak secrets back through the registration result or the stored last_error.
// Short values (< 3 bytes) are left alone to avoid mangling ordinary words.
func agentToolRedactEnv(text string, layers ...map[string]string) string {
	if text == "" {
		return text
	}
	for _, layer := range layers {
		if len(layer) == 0 {
			continue
		}
		resolved, err := agentToolResolveEnv(layer)
		if err != nil {
			continue
		}
		values := make([]string, 0, len(resolved))
		for _, v := range resolved {
			if len(v) >= 3 {
				values = append(values, v)
			}
		}
		sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
		for _, v := range values {
			text = strings.ReplaceAll(text, v, "***")
		}
	}
	return text
}

// agentToolBuildRunEnv overlays tc.Env and the supplied layers (later layers win)
// onto the process environment, then prepends the dynamic search paths to PATH.
// It is the single env builder shared by tool_run and health checks.
func agentToolBuildRunEnv(tc *actool.ToolContext, searchPaths []string, layers ...map[string]string) ([]string, error) {
	overrides := make([]string, 0, 16)
	if tc != nil {
		overrides = append(overrides, tc.Env...)
	}
	for _, layer := range layers {
		if len(layer) == 0 {
			continue
		}
		resolved, err := agentToolResolveEnv(layer)
		if err != nil {
			return nil, err
		}
		keys := make([]string, 0, len(resolved))
		for k := range resolved {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			overrides = append(overrides, k+"="+resolved[k])
		}
	}
	merged := toolguard.MergeEnv(os.Environ(), overrides)
	if len(searchPaths) > 0 {
		parts := make([]string, 0, len(searchPaths)+8)
		seen := map[string]bool{}
		add := func(dir string) {
			dir = strings.TrimSpace(dir)
			if dir == "" || seen[dir] {
				return
			}
			seen[dir] = true
			parts = append(parts, dir)
		}
		for _, dir := range searchPaths {
			add(dir)
		}
		for _, dir := range strings.Split(agentToolEnvValue(merged, "PATH"), string(os.PathListSeparator)) {
			add(dir)
		}
		merged = toolguard.MergeEnv(merged, []string{"PATH=" + strings.Join(parts, string(os.PathListSeparator))})
	}
	return merged, nil
}

func agentToolEnvValue(env []string, key string) string {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == key {
			return v
		}
	}
	return ""
}

// ---------------------------------------------------------------- filesystem helpers

func agentToolIsExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}

func agentToolWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

func agentToolPathHasDotDot(raw string) bool {
	for _, part := range strings.Split(filepath.ToSlash(raw), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// agentToolLookupExecutable resolves a command name or absolute path. Absolute
// paths must be executable files; bare names are searched in the dynamic search
// dirs first and then the process PATH.
func agentToolLookupExecutable(command string, searchPaths []string) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", fmt.Errorf("命令为空")
	}
	if filepath.IsAbs(command) {
		info, err := os.Stat(command)
		if err != nil {
			return "", fmt.Errorf("命令不存在: %s", command)
		}
		if info.IsDir() {
			return "", fmt.Errorf("命令是目录: %s", command)
		}
		if info.Mode().Perm()&0o111 == 0 {
			return "", fmt.Errorf("命令不可执行: %s", command)
		}
		return command, nil
	}
	if strings.ContainsRune(command, '/') || strings.ContainsRune(command, filepath.Separator) {
		return "", fmt.Errorf("相对路径命令不受支持（需绝对路径或 PATH 中的命令名）: %s", command)
	}
	seen := map[string]bool{}
	for _, dir := range searchPaths {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		candidate := filepath.Join(dir, command)
		if agentToolIsExecutableFile(candidate) {
			return candidate, nil
		}
	}
	for _, dir := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		candidate := filepath.Join(dir, command)
		if agentToolIsExecutableFile(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("命令不在 PATH 或已注册工具目录中")
}

// agentToolAvailableCommands returns sorted absolute paths for the requested
// command names, searched in the dynamic dirs and then the process PATH.
func agentToolAvailableCommands(searchPaths []string, names ...string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if p, err := agentToolLookupExecutable(name, searchPaths); err == nil {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// agentToolSearchPaths is the dynamic PATH for the current call context:
//
//	[registry session -> project -> global dirs] + [<dataDir>/tools, <dataDir>/tools/bin] + [GHOUL_TOOLS_PATH_EXTRA]
//
// Only existing absolute directories are returned, deduplicated in that order.
// Registry rows and <dataDir>/tools* are only included while the registry switch
// is on; the explicit extra list is honored even when the switch is off. When the
// switch is off and extra is empty the result is nil, which keeps the subprocess
// PATH byte-for-byte unchanged.
func (s *Server) agentToolSearchPaths(ctx context.Context) []string {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || !filepath.IsAbs(raw) || agentToolPathHasDotDot(raw) {
			return
		}
		clean := filepath.Clean(raw)
		if clean == string(filepath.Separator) || seen[clean] {
			return
		}
		info, err := os.Stat(clean)
		if err != nil || !info.IsDir() {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	if s.agentToolRegistryEnabled() {
		c := agentToolContextFrom(ctx)
		if pg := s.agentToolDB(); pg != nil {
			if paths, err := pg.ResolveOrderedPaths(ctx, c.ProjectID, c.ConversationID); err == nil {
				for _, p := range paths {
					add(p)
				}
			} else {
				xlog.Warnf("[agent-tool] resolve paths: %v", err)
			}
		}
		if dataDir := s.agentToolDataDir(); dataDir != "" {
			add(filepath.Join(dataDir, "tools"))
			add(filepath.Join(dataDir, "tools", "bin"))
		}
	}
	for _, part := range strings.Split(s.toolsPathExtra(), string(os.PathListSeparator)) {
		add(part)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// registeredToolPath resolves a registered tool name to an existing executable
// path for callers outside tool_run (e.g. the suo5 tunnel resolver). It returns
// "" when the registry switch is off, when the tool is missing/disabled, or when
// no executable can be located. Absolute command paths are returned directly;
// bare command names are looked up in agentToolSearchPaths.
func (s *Server) registeredToolPath(ctx context.Context, name string) string {
	if s == nil || !s.agentToolRegistryEnabled() {
		return ""
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pg := s.agentToolDB()
	if pg == nil {
		return ""
	}
	c := agentToolContextFrom(ctx)
	tool, err := pg.ResolveAgentTool(ctx, c.ProjectID, c.ConversationID, name)
	if err != nil || tool == nil {
		return ""
	}
	if filepath.IsAbs(tool.Command) {
		if agentToolIsExecutableFile(tool.Command) {
			return tool.Command
		}
		return ""
	}
	resolved, err := agentToolLookupExecutable(tool.Command, s.agentToolSearchPaths(ctx))
	if err != nil {
		return ""
	}
	return resolved
}

// ---------------------------------------------------------------- runtime probe

const agentToolJDKDirMarker = "bin"

func agentToolDirHasJDK(dir string) (javaPath, javacPath string, ok bool) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", "", false
	}
	javaPath = filepath.Join(dir, agentToolJDKDirMarker, "java")
	javacPath = filepath.Join(dir, agentToolJDKDirMarker, "javac")
	if agentToolIsExecutableFile(javaPath) && agentToolIsExecutableFile(javacPath) {
		return javaPath, javacPath, true
	}
	return "", "", false
}

// agentToolJDKStatus reports the resolved JDK17 candidates in the same order the
// Godzilla bridge uses: configured dir, dataDir/tools/jdk17, then host PATH.
func (s *Server) agentToolJDKStatus(searchPaths []string) map[string]any {
	configured := strings.TrimSpace(s.jdk17Dir())
	dataDir := s.agentToolDataDir()
	defaultDir := ""
	if dataDir != "" {
		defaultDir = filepath.Join(dataDir, "tools", "jdk17")
	}
	out := map[string]any{
		"configured_dir": configured,
		"default_dir":    defaultDir,
		"dir":            "",
		"java":           "",
		"javac":          "",
		"host_java":      "",
		"host_javac":     "",
		"available":      false,
	}
	for _, candidate := range []string{configured, defaultDir} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if !filepath.IsAbs(candidate) && dataDir != "" {
			candidate = filepath.Join(dataDir, candidate)
		}
		javaPath, javacPath, ok := agentToolDirHasJDK(candidate)
		if ok {
			out["dir"] = candidate
			out["java"] = javaPath
			out["javac"] = javacPath
			out["available"] = true
			break
		}
	}
	if javaPath, err := agentToolLookupExecutable("java", searchPaths); err == nil {
		out["host_java"] = javaPath
	}
	if javacPath, err := agentToolLookupExecutable("javac", searchPaths); err == nil {
		out["host_javac"] = javacPath
	}
	if out["java"] == "" && out["host_java"] != "" && out["host_javac"] != "" {
		out["java"] = out["host_java"]
		out["javac"] = out["host_javac"]
		out["available"] = true
	}
	return out
}

// agentToolJarStatus reports the Godzilla JAR candidates (configured path first,
// then dataDir/tools and packaging/godzilla relative to the process cwd).
func (s *Server) agentToolJarStatus() map[string]any {
	configured := strings.TrimSpace(s.godzillaJarPath())
	candidates := make([]string, 0, 4)
	if configured != "" {
		candidates = append(candidates, configured)
	}
	if dataDir := s.agentToolDataDir(); dataDir != "" {
		candidates = append(candidates, filepath.Join(dataDir, "tools", "gsl5.jar"))
	}
	candidates = append(candidates, filepath.Join("packaging", "godzilla", "gsl5.jar"))
	out := map[string]any{"configured": configured, "path": "", "exists": false, "size": int64(0)}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if !filepath.IsAbs(candidate) {
			if abs, err := filepath.Abs(candidate); err == nil {
				candidate = abs
			}
		}
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		out["path"] = candidate
		out["exists"] = true
		out["size"] = info.Size()
		break
	}
	return out
}

func agentToolCandidateDirs(s *Server, workdir string) []map[string]any {
	dirs := make([]string, 0, 5)
	if dataDir := s.agentToolDataDir(); dataDir != "" {
		dirs = append(dirs, filepath.Join(dataDir, "tools"), filepath.Join(dataDir, "tools", "bin"))
	}
	if workdir != "" {
		dirs = append(dirs, workdir, filepath.Join(workdir, "tools"), filepath.Join(workdir, "tools", "bin"))
	}
	out := make([]map[string]any, 0, len(dirs))
	seen := map[string]bool{}
	for _, dir := range dirs {
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		info, err := os.Stat(clean)
		out = append(out, map[string]any{"path": clean, "exists": err == nil && info.IsDir()})
	}
	return out
}

// ---------------------------------------------------------------- tool registration / seeding

// buildAgentToolList builds the five registry tools regardless of the switch. Tests
// and seeding can use it; hostTools only ever sees agentToolTools().
func (s *Server) buildAgentToolList() []actool.CoreTool {
	return []actool.CoreTool{
		s.agentToolProbe(),
		s.agentToolRegister(),
		s.agentToolRun(),
		s.agentToolEnvAddPath(),
		s.agentToolUnregister(),
	}
}

// agentToolTools returns the five registry tools only while
// GHOUL_AGENT_TOOL_REGISTRY is on; otherwise nil, so hostTools() is unchanged.
func (s *Server) agentToolTools() []actool.CoreTool {
	if s == nil || !s.agentToolRegistryEnabled() {
		return nil
	}
	return s.buildAgentToolList()
}

// seedAgentToolTools registers the five tools in the tools table and binds them to
// worker/planner/mainagent/auto. Seeding is intentionally unconditional (like the
// traffic host tools): rows carry per-agent bindings and descriptions, while
// runtime availability is gated by agentToolTools() reading the switch live. That
// way turning the switch on from the settings page takes effect without a restart.
// Lead wires this call from the startup seed path; call it again after a binding
// reset if needed.
func (s *Server) seedAgentToolTools(ctx context.Context) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	bindings, _ := json.Marshal(agentToolDefaultBindings)
	for _, t := range s.buildAgentToolList() {
		schema, _ := json.Marshal(t.InputSchema())
		if err := s.m.pg.SeedTool(t.Name(), t.Description(), schema, bindings); err != nil {
			xlog.Warnf("[agent-tool] seed %s: %v", t.Name(), err)
			continue
		}
		for _, key := range agentToolDefaultBindings {
			if err := s.m.pg.AddAgentToToolBinding(key, []string{t.Name()}); err != nil {
				xlog.Warnf("[agent-tool] bind %s -> %s: %v", t.Name(), key, err)
			}
		}
	}
}

// ---------------------------------------------------------------- agentToolView / API

// agentToolView is the admin/API shape of a registry row: env values are always
// replaced by "***" and the variable names are returned separately in env_keys.
type agentToolView struct {
	ID             int64             `json:"id"`
	OwnerUserID    string            `json:"owner_user_id"`
	ProjectID      string            `json:"project_id"`
	ConversationID string            `json:"conversation_id"`
	Scope          string            `json:"scope"`
	Name           string            `json:"name"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Env            map[string]string `json:"env"`
	EnvKeys        []string          `json:"env_keys"`
	Version        string            `json:"version"`
	Source         string            `json:"source"`
	HealthCheck    []string          `json:"health_check"`
	Enabled        bool              `json:"enabled"`
	Status         string            `json:"status"`
	LastError      string            `json:"last_error"`
	SharedAssetID  int64             `json:"shared_asset_id"`
	SharedVersion  int               `json:"shared_version"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

func agentToolViewFor(t db.AgentTool) agentToolView {
	keys := make([]string, 0, len(t.Env))
	env := make(map[string]string, len(t.Env))
	for k := range t.Env {
		keys = append(keys, k)
		env[k] = "***"
	}
	sort.Strings(keys)
	args := t.Args
	if args == nil {
		args = []string{}
	}
	health := t.HealthCheck
	if health == nil {
		health = []string{}
	}
	return agentToolView{
		ID: t.ID, OwnerUserID: t.OwnerUserID, ProjectID: t.ProjectID, ConversationID: t.ConversationID,
		Scope: t.Scope, Name: t.Name, Command: t.Command, Args: args, Env: env, EnvKeys: keys,
		Version: t.Version, Source: t.Source, HealthCheck: health, Enabled: t.Enabled,
		Status: t.Status, LastError: t.LastError, SharedAssetID: t.SharedAssetID,
		SharedVersion: t.SharedVersion, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

// agentToolRegistrySummary returns a read-only, secret-free view of the registry
// for the hostenv / runtime_status union and diagnostics: the live switch state,
// counts by status, and the masked rows. It is also a ready-made shape for a
// doctor self-check (env values never leave this function).
func (s *Server) agentToolRegistrySummary(ctx context.Context) map[string]any {
	if ctx == nil {
		ctx = context.Background()
	}
	out := map[string]any{
		"enabled":    s != nil && s.agentToolRegistryEnabled(),
		"tool_count": 0,
		"path_count": 0,
		"verified":   0,
		"unverified": 0,
		"registered": 0,
		"tools":      []agentToolView{},
		"paths":      []db.AgentToolPath{},
	}
	pg := s.agentToolDB()
	if pg == nil {
		return out
	}
	if rows, err := pg.ListAllAgentTools(ctx, agentToolOwner); err == nil {
		views := make([]agentToolView, 0, len(rows))
		verified, unverified, registered := 0, 0, 0
		for _, row := range rows {
			views = append(views, agentToolViewFor(row))
			switch row.Status {
			case db.AgentToolStatusVerified:
				verified++
			case db.AgentToolStatusUnverified:
				unverified++
			default:
				registered++
			}
		}
		out["tools"] = views
		out["tool_count"] = len(rows)
		out["verified"] = verified
		out["unverified"] = unverified
		out["registered"] = registered
	} else {
		out["error"] = err.Error()
	}
	if paths, err := pg.ListAllAgentPaths(ctx, agentToolOwner); err == nil {
		if paths == nil {
			paths = []db.AgentToolPath{}
		}
		out["paths"] = paths
		out["path_count"] = len(paths)
	} else {
		out["error"] = err.Error()
	}
	return out
}

// registerAgentToolRoutes installs the registry admin API. The caller registers
// it on the authenticated mux (so unauthenticated requests get the usual 401):
//
//	GET    /api/tools/registry             -> {tools, paths, env_overrides}
//	DELETE /api/tools/registry/{id}?kind=  -> {ok, kind, id}
func (s *Server) registerAgentToolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tools/registry", s.agentToolRegistryList)
	mux.HandleFunc("DELETE /api/tools/registry/{id}", s.agentToolRegistryDelete)
}

func (s *Server) agentToolRegistryList(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	ctx := r.Context()
	rows, err := pg.ListAllAgentTools(ctx, agentToolOwner)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	tools := make([]agentToolView, 0, len(rows))
	for _, row := range rows {
		tools = append(tools, agentToolViewFor(row))
	}
	paths, err := pg.ListAllAgentPaths(ctx, agentToolOwner)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if paths == nil {
		paths = []db.AgentToolPath{}
	}
	all := sophonEnvOverrides()
	overrides := map[string]bool{}
	for _, key := range []string{settingYAMLToolsEnabled, settingYAMLToolsDir, settingToolsPathExtra, settingAgentToolRegistryEnabled} {
		if all[key] {
			overrides[key] = true
		}
	}
	writeJSON(w, 200, map[string]any{
		"tools":         tools,
		"paths":         paths,
		"env_overrides": overrides,
	})
}

func (s *Server) agentToolRegistryDelete(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "无效的 id")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	switch kind {
	case "", "tool":
		kind = "tool"
		row, err := pg.GetAgentTool(r.Context(), id)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if row == nil {
			writeErr(w, 404, "工具注册不存在")
			return
		}
		if _, err := pg.DeleteAgentTool(r.Context(), id); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	case "path":
		row, err := pg.GetAgentToolPath(r.Context(), id)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if row == nil {
			writeErr(w, 404, "PATH 条目不存在")
			return
		}
		if _, err := pg.DeleteAgentPath(r.Context(), id); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	default:
		writeErr(w, 400, "kind 必须为 tool 或 path")
		return
	}
	xlog.Infof("[agent-tool] admin delete kind=%s id=%d", kind, id)
	writeJSON(w, 200, map[string]any{"ok": true, "kind": kind, "id": id})
}

// ---------------------------------------------------------------- tool_probe

func (s *Server) agentToolProbe() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: agentToolNameProbe,
		Description: "只读探测：检查命令是否在动态 PATH、已注册工具或常见工具目录中，并汇总共享空间工具、宿主工具清单、包管理器/编译器、JDK17 与 Godzilla JAR 状态。" +
			"name/command 都不传时返回环境概览。未找到时可继续用 Bash 自行下载/构建，再用 tool_register 注册；本工具不安装任何东西。",
		Schema: objSchema(map[string]any{
			"name":    strParam("可选：工具名（如 nuclei）。与 command 至少给一个；两者都给时以 command 为查找目标"),
			"command": strParam("可选：命令名或绝对路径；为空时使用 name"),
		}),
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			pg := s.agentToolDB()
			if pg == nil {
				return actool.Errorf("Agent 工具注册表数据源不可用"), nil
			}
			var in struct {
				Name    string `json:"name"`
				Command string `json:"command"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("参数解析失败: " + err.Error()), nil
			}
			name := strings.TrimSpace(in.Name)
			command := strings.TrimSpace(in.Command)
			lookup := firstNonEmpty(command, name)
			c := agentToolContextFrom(ctx)
			workdir := agentToolWorkdir(ctx, tc)
			searchPaths := s.agentToolSearchPaths(ctx)

			result := map[string]any{
				"name":                 name,
				"command":              lookup,
				"found":                false,
				"path":                 "",
				"lookup_error":         "",
				"project_id":           c.ProjectID,
				"conversation_id":      c.ConversationID,
				"searched_paths":       searchPaths,
				"candidate_dirs":       agentToolCandidateDirs(s, workdir),
				"recommended_tool_dir": "",
				"registered_tools":     []agentToolView{},
				"registry_count":       0,
				"package_managers":     agentToolAvailableCommands(searchPaths, "apt", "apt-get", "dnf", "yum", "apk", "pip", "pip3", "uv", "npm", "pnpm", "cargo", "go"),
				"compilers":            agentToolAvailableCommands(searchPaths, "gcc", "g++", "clang", "make", "cmake", "javac", "java", "go", "rustc", "dotnet"),
				"jdk":                  s.agentToolJDKStatus(searchPaths),
				"jar":                  s.agentToolJarStatus(),
			}
			if workdir != "" {
				result["recommended_tool_dir"] = filepath.Join(workdir, "tools", "bin")
			} else if dataDir := s.agentToolDataDir(); dataDir != "" {
				result["recommended_tool_dir"] = filepath.Join(dataDir, "tools")
			}

			allRows, err := pg.ListAgentTools(ctx, agentToolOwner, c.ProjectID, c.ConversationID)
			if err != nil {
				return actool.Errorf("读取工具注册表失败: " + err.Error()), nil
			}
			result["registry_count"] = len(allRows)
			foundPath := ""
			if lookup != "" {
				if resolved, err := agentToolLookupExecutable(lookup, searchPaths); err == nil {
					foundPath = resolved
				} else {
					result["lookup_error"] = err.Error()
				}
			}
			matched := make([]agentToolView, 0, len(allRows))
			registeredUsable := false
			for _, row := range allRows {
				match := name == "" && command == ""
				if !match && name != "" && strings.EqualFold(row.Name, name) {
					match = true
				}
				if !match && command != "" {
					if strings.EqualFold(row.Command, command) || strings.EqualFold(filepath.Base(row.Command), command) {
						match = true
					} else if foundPath != "" && row.Command == foundPath {
						match = true
					}
				}
				if !match {
					continue
				}
				matched = append(matched, agentToolViewFor(row))
				if row.Enabled {
					if resolved, err := agentToolLookupExecutable(row.Command, searchPaths); err == nil {
						registeredUsable = true
						if foundPath == "" {
							foundPath = resolved
						}
					}
				}
			}
			result["registered_tools"] = matched
			result["found"] = foundPath != "" || registeredUsable
			result["path"] = foundPath

			if s.shared != nil {
				assets, err := s.shared.List(ctx, name, false)
				if err == nil {
					sharedTools := make([]map[string]any, 0, 8)
					for _, a := range assets {
						if a == nil || a.Kind != agentToolSharedAssetKind {
							continue
						}
						sharedTools = append(sharedTools, map[string]any{
							"id": a.ID, "name": a.Name, "display_name": a.DisplayName,
							"description": a.Description, "entrypoint": a.Entrypoint,
							"version": a.CurrentVersion, "status": a.Status,
						})
						if len(sharedTools) >= 20 {
							break
						}
					}
					result["shared_tools"] = sharedTools
				} else {
					result["shared_tools"] = []map[string]any{}
					result["shared_error"] = err.Error()
				}
				result["hosttools"] = hosttools.Inventory(s.shared.Python())
			} else {
				result["shared_tools"] = []map[string]any{}
				result["hosttools"] = []hosttools.Tool{}
			}
			if toolCatalogStatusForProbe != nil {
				probeName := firstNonEmpty(name, command)
				if st, ok := toolCatalogStatusForProbe(ctx, probeName); ok {
					result["catalog"] = st
				}
			}
			result["note"] = "tool_probe 只读；未找到时可继续用 Bash 下载/构建，然后用 tool_register 注册（也可用 tool_env_add_path 把目录加入动态 PATH）。"
			return jsonResult(result)
		},
	})
}

// ---------------------------------------------------------------- tool_register

func (s *Server) agentToolRegister() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: agentToolNameRegister,
		Description: "注册 Agent 自己下载、解压或编译的工具（命令、默认参数、环境变量、版本、来源、健康检查）。支持 session/project/global 作用域；" +
			"重复注册同名工具会更新原记录；绝对路径命令会自动登记其所在目录到动态 PATH；健康检查失败只标 unverified，不阻止注册；" +
			"publish_shared=true 时把命令所在独立目录作为工具目录包发布到共享空间；from_shared_asset_id 时先把共享资产复制到当前工作目录再登记入口。不会限制 Bash 自行下载/构建。",
		Schema: objSchema(map[string]any{
			"name":                 strParam("工具名（1-80 位字母/数字/点/下划线/连字符）；from_shared_asset_id 时可省略，默认取共享资产名"),
			"command":              strParam("命令名（PATH 中可解析）或绝对路径；from_shared_asset_id 时省略，由共享资产入口决定"),
			"args":                 map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "运行时默认参数（字符串数组；也接受单个字符串，按空白/引号切分）"},
			"env":                  map[string]any{"type": "object", "description": "运行时环境变量；值支持 env:VAR / file:/path 引用（执行时解析，引用值不落库）", "additionalProperties": map[string]any{"type": "string"}},
			"version":              strParam("工具版本（可选）"),
			"source":               strParam("来源，例如 release/git/build/manual（可选）"),
			"health_check":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "健康检查：字符串数组=作为参数追加到已注册命令后执行；单个字符串=用 sh -c 执行的命令；退出码 0 才标记 verified"},
			"enabled":              map[string]any{"type": "boolean", "description": "是否启用，默认 true"},
			"scope":                map[string]any{"type": "string", "enum": []string{"session", "project", "global"}, "description": "会话/项目/全局，默认 project"},
			"publish_shared":       map[string]any{"type": "boolean", "description": "是否把命令所在独立目录包发布到共享空间（kind=tool）；默认 false；单文件不会自动打包"},
			"from_shared_asset_id": map[string]any{"type": "integer", "description": "从共享资产登记：先 Materialize 到当前工作目录，再以复制后的入口作为命令"},
			"shared_version":       map[string]any{"type": "integer", "description": "from_shared_asset_id 时指定共享版本；0=当前版本"},
			"shared_name":          strParam("publish_shared 时的共享资产名；默认同工具名"),
			"shared_entrypoint":    strParam("publish_shared 时的入口文件（相对目录包）；默认命令文件名"),
			"shared_usage":         strParam("publish_shared 时的使用说明（可选）"),
			"shared_dependencies":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "publish_shared 时的依赖说明（可选）"},
		}),
		Permissions: func(_ context.Context, in json.RawMessage, _ permission.Context) permission.Decision {
			var head struct {
				Name          string `json:"name"`
				Scope         string `json:"scope"`
				PublishShared bool   `json:"publish_shared"`
			}
			_ = json.Unmarshal(in, &head)
			msg := "注册 Agent 工具到注册表"
			if strings.TrimSpace(head.Name) != "" {
				msg += "：" + strings.TrimSpace(head.Name)
			}
			if strings.EqualFold(strings.TrimSpace(head.Scope), "global") {
				msg += "（全局作用域，单管理员可写，会记审计日志）"
			}
			if head.PublishShared {
				msg += "（并发布到共享空间）"
			}
			return permission.AskUser(msg)
		},
		Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			pg := s.agentToolDB()
			if pg == nil {
				return actool.Errorf("Agent 工具注册表数据源不可用"), nil
			}
			var in struct {
				Name               string           `json:"name"`
				Command            string           `json:"command"`
				Args               json.RawMessage  `json:"args"`
				Env                json.RawMessage  `json:"env"`
				Version            string           `json:"version"`
				Source             string           `json:"source"`
				HealthCheck        json.RawMessage  `json:"health_check"`
				Enabled            *bool            `json:"enabled"`
				Scope              string           `json:"scope"`
				PublishShared      bool             `json:"publish_shared"`
				FromSharedAssetID  agentToolFlexInt `json:"from_shared_asset_id"`
				SharedVersion      agentToolFlexInt `json:"shared_version"`
				SharedName         string           `json:"shared_name"`
				SharedEntrypoint   string           `json:"shared_entrypoint"`
				SharedUsage        string           `json:"shared_usage"`
				SharedDependencies json.RawMessage  `json:"shared_dependencies"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("参数解析失败: " + err.Error()), nil
			}
			fromShared := int64(in.FromSharedAssetID)
			if fromShared > 0 && in.PublishShared {
				return actool.Errorf("from_shared_asset_id 与 publish_shared 不能同时使用（共享版本不能作为发布源）"), nil
			}
			scope, projectID, conversationID, err := s.resolveAgentToolScope(ctx, in.Scope)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			args, err := agentToolParseStringList(in.Args)
			if err != nil {
				return actool.Errorf("args 解析失败: " + err.Error()), nil
			}
			if err := agentToolValidateArgs(args); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			env, err := agentToolParseEnv(in.Env)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			healthArgs, healthShell, hasHealth, err := agentToolParseHealthCheck(in.HealthCheck)
			if err != nil {
				return actool.Errorf("health_check 解析失败: " + err.Error()), nil
			}

			name := strings.TrimSpace(in.Name)
			command := strings.TrimSpace(in.Command)
			source := strings.TrimSpace(in.Source)
			ri := agent.RunInfoFrom(ctx)
			workdir := agentToolWorkdir(ctx, tc)
			sharedAssetID := int64(0)
			sharedVersion := 0
			fromSharedUsed := false
			if fromShared > 0 {
				if s.shared == nil {
					return actool.Errorf("共享空间服务不可用，无法从共享资产登记"), nil
				}
				if workdir == "" {
					return actool.Errorf("从共享资产登记需要当前工作目录（tc.WorkingDir 或 RunInfo.WorkDir）"), nil
				}
				version := int(in.SharedVersion)
				if version < 0 {
					version = 0
				}
				entry, err := s.shared.Materialize(ctx, fromShared, version, workdir)
				if err != nil {
					return actool.Errorf("从共享空间复制工具失败: " + err.Error()), nil
				}
				asset, err := s.shared.Get(ctx, fromShared)
				if err != nil || asset == nil {
					return actool.Errorf(fmt.Sprintf("共享资产不存在或未发布: %d", fromShared)), nil
				}
				if name == "" {
					name = strings.TrimSpace(asset.Name)
				}
				command = entry
				sharedAssetID = fromShared
				if version == 0 {
					sharedVersion = asset.CurrentVersion
				} else {
					sharedVersion = version
				}
				fromSharedUsed = true
				if source == "" {
					source = agentToolDefaultToolSource
				}
				// Shared versions are stored read-only with normalized permissions; the
				// materialized workspace copy needs its execute bit restored before it can
				// be run directly as argv.
				info, statErr := os.Stat(entry)
				if statErr != nil || info.IsDir() {
					return actool.Errorf(fmt.Sprintf("共享入口文件不可用: %s", entry)), nil
				}
				if info.Mode().Perm()&0o111 == 0 {
					if chmodErr := os.Chmod(entry, info.Mode().Perm()|0o111); chmodErr != nil {
						return actool.Errorf("共享入口文件无法设置可执行权限: " + chmodErr.Error()), nil
					}
				}
			}
			if name == "" {
				return actool.Errorf("name 不能为空"), nil
			}
			if len(name) > agentToolMaxNameLen || !agentToolNameRE.MatchString(name) {
				return actool.Errorf(fmt.Sprintf("工具名不合法（需 1-80 位字母/数字/点/下划线/连字符，且以字母或数字开头）: %q", name)), nil
			}
			if !fromSharedUsed {
				command, err = agentToolValidateCommand(command)
				if err != nil {
					return actool.Errorf(err.Error()), nil
				}
			}
			enabled := true
			if in.Enabled != nil {
				enabled = *in.Enabled
			}
			item := db.AgentTool{
				OwnerUserID:    agentToolOwner,
				ProjectID:      projectID,
				ConversationID: conversationID,
				Scope:          scope,
				Name:           name,
				Command:        command,
				Args:           args,
				Env:            env,
				Version:        strings.TrimSpace(in.Version),
				Source:         source,
				HealthCheck:    healthCheckList(healthArgs, healthShell),
				Enabled:        enabled,
				Status:         db.AgentToolStatusRegistered,
				SharedAssetID:  sharedAssetID,
				SharedVersion:  sharedVersion,
			}
			stored, err := pg.UpsertAgentTool(ctx, item)
			if err != nil {
				return actool.Errorf("写入工具注册表失败: " + err.Error()), nil
			}
			xlog.Infof("[agent-tool] register id=%d name=%s scope=%s enabled=%t source=%s", stored.ID, stored.Name, stored.Scope, stored.Enabled, stored.Source)

			// Absolute command paths auto-register their directory on the dynamic PATH
			// for the same scope. Failures here never fail the registration.
			pathAdded := ""
			if filepath.IsAbs(stored.Command) {
				dir := filepath.Dir(stored.Command)
				if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
					target := dir
					if resolved, err := filepath.EvalSymlinks(dir); err == nil {
						target = resolved
					}
					if _, err := pg.UpsertAgentPath(ctx, db.AgentToolPath{
						OwnerUserID: agentToolOwner, ProjectID: projectID, ConversationID: conversationID,
						Scope: scope, Path: target,
					}); err != nil {
						xlog.Warnf("[agent-tool] auto path %s: %v", target, err)
					} else {
						pathAdded = target
					}
				}
			}

			// Health check: 15s, run through the same guardrail executor as tool_run.
			healthChecked := false
			healthOK := true
			healthOutput := ""
			healthError := ""
			if hasHealth {
				healthChecked = true
				runDir := workdir
				if runDir == "" {
					runDir = s.agentToolDataDir()
				}
				out, herr := s.runAgentToolHealthCheck(ctx, *stored, healthArgs, healthShell, runDir)
				out = agentToolRedactEnv(out, env)
				healthOutput = limitStringRunes(strings.TrimSpace(out), 4096)
				if herr != nil {
					healthOK = false
					healthError = limitStringRunes(agentToolRedactEnv(herr.Error(), env), agentToolMaxLastErrorRunes)
					if uerr := pg.UpdateAgentToolStatus(ctx, stored.ID, db.AgentToolStatusUnverified, healthError); uerr != nil {
						xlog.Warnf("[agent-tool] status unverified id=%d: %v", stored.ID, uerr)
					}
				} else if uerr := pg.UpdateAgentToolStatus(ctx, stored.ID, db.AgentToolStatusVerified, ""); uerr != nil {
					xlog.Warnf("[agent-tool] status verified id=%d: %v", stored.ID, uerr)
				}
				if fresh, gerr := pg.GetAgentTool(ctx, stored.ID); gerr == nil && fresh != nil {
					stored = fresh
				}
			}

			// Optional shared publication: only a dedicated directory package under
			// dataDir is accepted. Failures are reported as shared_error and never undo
			// the registration.
			sharedError := ""
			var sharedInfo map[string]any
			if in.PublishShared {
				asset, entrypoint, err := s.publishAgentToolShared(ctx, stored, workdir, in.SharedName, in.SharedEntrypoint, in.SharedUsage, in.SharedDependencies, ri.TaskID)
				if err != nil {
					sharedError = err.Error()
					xlog.Warnf("[agent-tool] publish shared name=%s: %v", stored.Name, err)
				} else {
					if serr := pg.SetAgentToolShared(ctx, stored.ID, asset.ID, asset.CurrentVersion); serr != nil {
						sharedError = "共享发布成功但关联记录失败: " + serr.Error()
						xlog.Warnf("[agent-tool] link shared id=%d: %v", stored.ID, serr)
					} else {
						sharedInfo = map[string]any{
							"asset_id": asset.ID, "version": asset.CurrentVersion,
							"name": asset.Name, "entrypoint": asset.Entrypoint,
						}
					}
					if fresh, gerr := pg.GetAgentTool(ctx, stored.ID); gerr == nil && fresh != nil {
						stored = fresh
					}
				}
				_ = entrypoint
			}

			result := map[string]any{
				"registered":     true,
				"tool":           agentToolViewFor(*stored),
				"scope":          stored.Scope,
				"path_added":     pathAdded,
				"health_checked": healthChecked,
				"health_ok":      healthOK,
				"health_output":  healthOutput,
				"health_error":   healthError,
				"shared_error":   sharedError,
				"shared":         sharedInfo,
				"from_shared":    fromSharedUsed,
				"next":           "可直接使用 tool_run 运行；如需在 Bash 中按命令名调用，可用 tool_env_add_path 把工具目录加入动态 PATH（不会写 .bashrc/profile）。",
			}
			return jsonResult(result)
		},
	})
}

// healthCheckList stores the canonical health-check spec in the row: tokenized
// arguments as an array, or a single shell command as a one-element slice. It is
// informational (execution uses the original input spec); the row keeps the
// health_check JSONB non-empty for display.
func healthCheckList(args []string, shell string) []string {
	if strings.TrimSpace(shell) != "" {
		return []string{shell}
	}
	if len(args) == 0 {
		return []string{}
	}
	return append([]string{}, args...)
}

// agentToolParseHealthCheck accepts: empty/null (none), a JSON string (shell
// command via sh -c) or a JSON string array (arguments appended to the registered
// command). An empty array/string means no health check.
func agentToolParseHealthCheck(raw json.RawMessage) (args []string, shell string, ok bool, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, "", false, nil
	}
	switch trimmed[0] {
	case '[':
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, "", false, fmt.Errorf("需要字符串数组或字符串: %w", err)
		}
		if len(list) == 0 {
			return nil, "", false, nil
		}
		if len(list) > agentToolMaxHealthArgs {
			return nil, "", false, fmt.Errorf("健康检查参数不能超过 %d 项", agentToolMaxHealthArgs)
		}
		for i, a := range list {
			if len(a) > 4096 {
				return nil, "", false, fmt.Errorf("健康检查第 %d 个参数过长", i+1)
			}
			if strings.ContainsAny(a, "\x00") {
				return nil, "", false, fmt.Errorf("健康检查第 %d 个参数包含非法字符", i+1)
			}
		}
		return list, "", true, nil
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, "", false, err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, "", false, nil
		}
		if len(s) > 4096 {
			return nil, "", false, fmt.Errorf("健康检查命令过长")
		}
		if strings.ContainsAny(s, "\x00") {
			return nil, "", false, fmt.Errorf("健康检查命令包含非法字符")
		}
		return nil, s, true, nil
	default:
		return nil, "", false, fmt.Errorf("需要字符串数组或字符串")
	}
}

// agentToolValidateCommand checks the registered command shape. Commands are
// either absolute paths or bare names; relative paths with separators are rejected
// so execution never depends on the process working directory.
func agentToolValidateCommand(raw string) (string, error) {
	cmd := strings.TrimSpace(raw)
	if cmd == "" {
		return "", fmt.Errorf("command 不能为空")
	}
	if len(cmd) > agentToolMaxCommandLen {
		return "", fmt.Errorf("command 过长（上限 %d 字节）", agentToolMaxCommandLen)
	}
	if strings.ContainsAny(cmd, "\x00\r\n") {
		return "", fmt.Errorf("command 不能包含控制字符")
	}
	if filepath.IsAbs(cmd) {
		return filepath.Clean(cmd), nil
	}
	if strings.ContainsRune(cmd, '/') || strings.ContainsRune(cmd, filepath.Separator) {
		return "", fmt.Errorf("command 需为绝对路径或 PATH 中的命令名: %s", cmd)
	}
	return cmd, nil
}

// agentToolPublishPackageDir validates that command lives in a dedicated package
// directory under dataDir. The package root is directory(command); the entrypoint
// is basename(command) unless overridden. Single files dropped directly into a
// generic location (dataDir itself, tools/, tools/bin/, the workspace root or its
// bin/tools folders, the task/session root) are rejected instead of sweeping the
// whole directory into a shared asset — the agent must package them in a folder.
func (s *Server) agentToolPublishPackageDir(command, workdir, projectID, conversationID string) (dirResolved, relSource, entrypoint string, err error) {
	const hint = "publish_shared 仅支持目录包：请把工具及其依赖放入独立目录（例如 <workdir>/<tool>/），并让 command 指向该目录内的入口文件；单文件不会自动打包"
	cmd := strings.TrimSpace(command)
	if cmd == "" || !filepath.IsAbs(cmd) {
		return "", "", "", fmt.Errorf("%s", hint)
	}
	cmd = filepath.Clean(cmd)
	dataDir := s.agentToolDataDir()
	if dataDir == "" {
		return "", "", "", fmt.Errorf("publish_shared 需要已配置的 dataDir")
	}
	dataRoot, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return "", "", "", fmt.Errorf("dataDir 不可用: %w", err)
	}
	cmdDir := filepath.Dir(cmd)
	dirResolved, err = filepath.EvalSymlinks(cmdDir)
	if err != nil {
		return "", "", "", fmt.Errorf("%s（命令目录不存在: %s）", hint, cmdDir)
	}
	info, err := os.Stat(dirResolved)
	if err != nil || !info.IsDir() {
		return "", "", "", fmt.Errorf("%s（命令所在路径不是目录）", hint)
	}
	if !agentToolWithin(dataRoot, dirResolved) {
		return "", "", "", fmt.Errorf("publish_shared 要求命令位于 dataDir 下的独立目录中")
	}
	sharedRoot := filepath.Join(dataRoot, "shared")
	if agentToolWithin(sharedRoot, dirResolved) {
		return "", "", "", fmt.Errorf("不能把共享空间目录作为发布源")
	}
	genericRoots := []string{
		dataRoot,
		filepath.Join(dataRoot, "tools"),
		filepath.Join(dataRoot, "tools", "bin"),
	}
	if strings.TrimSpace(workdir) != "" {
		if wd, werr := filepath.EvalSymlinks(workdir); werr == nil {
			genericRoots = append(genericRoots,
				wd,
				filepath.Join(wd, "bin"),
				filepath.Join(wd, "tools"),
				filepath.Join(wd, "tools", "bin"),
			)
		}
	}
	if projectID != "" {
		genericRoots = append(genericRoots, filepath.Join(dataRoot, "tasks", projectID))
	}
	if conversationID != "" {
		genericRoots = append(genericRoots, filepath.Join(dataRoot, "sessions", conversationID))
	}
	for _, root := range genericRoots {
		if filepath.Clean(root) == dirResolved {
			return "", "", "", fmt.Errorf("%s（当前目录为通用工作区或工具目录，不能整体发布）", hint)
		}
	}
	entrypoint = filepath.Base(cmd)
	if info, statErr := os.Stat(filepath.Join(dirResolved, entrypoint)); statErr != nil || info.IsDir() {
		return "", "", "", fmt.Errorf("%s（入口文件不存在: %s）", hint, entrypoint)
	}
	rel, rerr := filepath.Rel(dataRoot, dirResolved)
	if rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", "", "", fmt.Errorf("publish_shared 源目录不在 dataDir 下")
	}
	return dirResolved, filepath.ToSlash(rel), entrypoint, nil
}

// publishAgentToolShared publishes a registered tool's package directory to the
// shared space (kind=tool). A same-named tool asset is versioned instead of
// colliding; a same-named asset of another kind is rejected.
func (s *Server) publishAgentToolShared(ctx context.Context, tool *db.AgentTool, workdir, sharedName, sharedEntrypoint, sharedUsage string, sharedDependencies json.RawMessage, sourceTaskID int64) (*db.SharedAsset, string, error) {
	if s.shared == nil {
		return nil, "", fmt.Errorf("共享空间服务不可用")
	}
	if tool == nil {
		return nil, "", fmt.Errorf("工具为空")
	}
	projectID := tool.ProjectID
	if tool.Scope != db.AgentToolScopeProject {
		projectID = ""
	}
	conversationID := ""
	if tool.Scope == db.AgentToolScopeSession {
		conversationID = tool.ConversationID
	}
	_, rel, defaultEntry, err := s.agentToolPublishPackageDir(tool.Command, workdir, projectID, conversationID)
	if err != nil {
		return nil, "", err
	}
	entrypoint := strings.TrimSpace(sharedEntrypoint)
	if entrypoint == "" {
		entrypoint = defaultEntry
	}
	name := strings.TrimSpace(sharedName)
	if name == "" {
		name = tool.Name
	}
	deps, err := agentToolParseStringList(sharedDependencies)
	if err != nil {
		return nil, "", fmt.Errorf("shared_dependencies 解析失败: %w", err)
	}
	if len(deps) > 64 {
		return nil, "", fmt.Errorf("shared_dependencies 不能超过 64 项")
	}
	existingID := int64(0)
	if assets, lerr := s.shared.List(ctx, name, false); lerr == nil {
		for _, a := range assets {
			if a == nil || a.Name != name {
				continue
			}
			if a.Kind != agentToolSharedAssetKind {
				return nil, "", fmt.Errorf("同名共享资产 %q 已存在且类型不是 tool（%s）", name, a.Kind)
			}
			if a.Status == "disabled" || a.Status == "archived" {
				return nil, "", fmt.Errorf("同名共享资产 %q 已停用，不能发布新版本", name)
			}
			existingID = a.ID
			break
		}
	}
	asset, err := s.shared.Publish(ctx, shared.PublishInput{
		Name:         name,
		Kind:         agentToolSharedAssetKind,
		Description:  "Agent 工具注册表发布的工具目录包：" + tool.Name,
		Entrypoint:   entrypoint,
		Usage:        sharedUsage,
		Dependencies: deps,
		SourcePath:   rel,
		SourceTaskID: sourceTaskID,
		AssetID:      existingID,
	})
	if err != nil {
		return nil, "", err
	}
	xlog.Infof("[agent-tool] publish shared tool=%s asset_id=%d version=%d name=%s", tool.Name, asset.ID, asset.CurrentVersion, asset.Name)
	return asset, entrypoint, nil
}

// runAgentToolHealthCheck runs the register-time health check with a 15s budget
// through toolguard. A string check runs via "sh -c"; an argument array is
// appended to the registered command's default arguments. Exit code 0 is required.
func (s *Server) runAgentToolHealthCheck(parent context.Context, tool db.AgentTool, healthArgs []string, healthShell, workdir string) (string, error) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, agentToolHealthTimeout)
	defer cancel()
	searchPaths := s.agentToolSearchPaths(ctx)
	env, err := agentToolBuildRunEnv(nil, searchPaths, tool.Env)
	if err != nil {
		return "", err
	}
	var cmd *exec.Cmd
	if strings.TrimSpace(healthShell) != "" {
		cmd = exec.Command("sh", "-c", healthShell)
	} else {
		resolved, rerr := agentToolResolveCommand(&tool, searchPaths)
		if rerr != nil {
			return "", rerr
		}
		a := make([]string, 0, len(tool.Args)+len(healthArgs))
		a = append(a, tool.Args...)
		a = append(a, healthArgs...)
		cmd = exec.Command(resolved, a...)
	}
	if strings.TrimSpace(workdir) != "" {
		cmd.Dir = workdir
	}
	cmd.Env = env
	cfg := toolguard.FromEnv()
	cfg.MaxOutputBytes = agentToolMaxHealthBytes
	res := toolguard.Run(ctx, cfg, cmd)
	out := strings.TrimSpace(res.Output)
	if res.OutputTruncated {
		out += " [output truncated]"
	}
	switch {
	case res.MemoryKilled:
		return out, errors.New(toolguard.FormatMemoryKilled(res.PeakMemoryBytes, res.MemoryLimitBytes, res.KilledByCgroup))
	case res.TimedOut || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return out, fmt.Errorf("健康检查超时（%s）", agentToolHealthTimeout)
	case errors.Is(res.Err, context.Canceled):
		return out, fmt.Errorf("健康检查已取消")
	case res.Err != nil && res.ExitCode < 0:
		return out, fmt.Errorf("健康检查启动失败: %v", res.Err)
	case res.ExitCode != 0:
		msg := fmt.Sprintf("健康检查退出码 %d", res.ExitCode)
		if out != "" {
			msg += ": " + limitStringRunes(out, 1000)
		}
		return out, errors.New(msg)
	case res.Err != nil:
		return out, fmt.Errorf("健康检查失败: %v", res.Err)
	}
	return out, nil
}

// agentToolResolveCommand resolves the stored command to an executable path.
func agentToolResolveCommand(tool *db.AgentTool, searchPaths []string) (string, error) {
	if tool == nil {
		return "", fmt.Errorf("工具为空")
	}
	cmd := strings.TrimSpace(tool.Command)
	if cmd == "" {
		return "", fmt.Errorf("工具缺少命令")
	}
	if filepath.IsAbs(cmd) {
		if !agentToolIsExecutableFile(cmd) {
			return "", fmt.Errorf("工具命令不存在或不可执行: %s", cmd)
		}
		return cmd, nil
	}
	resolved, err := agentToolLookupExecutable(cmd, searchPaths)
	if err != nil {
		return "", fmt.Errorf("工具命令不可用（%s）: %w", cmd, err)
	}
	return resolved, nil
}

// ---------------------------------------------------------------- tool_run

func (s *Server) agentToolRun() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: agentToolNameRun,
		Description: "运行一个已注册工具：自动拼接注册时的默认参数 + 本次参数，合并环境变量与动态 PATH，直接以 argv 执行（不经过 shell）。" +
			"默认超时 120 秒（上限 600 秒），输出最多 256 KiB，受拦截规则/出口审查/审批与资源守卫约束。未注册会提示 tool_probe/tool_register；Bash 仍然可用，本工具不替代 Bash。",
		Schema: objSchema(map[string]any{
			"name":    strParam("已注册工具名（精确匹配）"),
			"args":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "本次调用参数（追加在注册默认参数之后；也接受单个字符串，按空白/引号切分）"},
			"env":     map[string]any{"type": "object", "description": "本次调用附加环境变量（覆盖注册默认 env；支持 env:VAR / file:/path 引用）", "additionalProperties": map[string]any{"type": "string"}},
			"timeout": map[string]any{"type": "integer", "description": "超时秒数，默认 120，最大 600"},
			"workdir": strParam("可选工作目录；相对路径基于当前工作区解析，且必须位于 dataDir 或当前工作区内"),
		}, "name"),
		Permissions: func(_ context.Context, in json.RawMessage, _ permission.Context) permission.Decision {
			var head struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(in, &head)
			msg := "运行已注册工具（直接 argv 执行，不经过 shell）"
			if strings.TrimSpace(head.Name) != "" {
				msg += "：" + strings.TrimSpace(head.Name)
			}
			return permission.AskUser(msg)
		},
		Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			pg := s.agentToolDB()
			if pg == nil {
				return actool.Errorf("Agent 工具注册表数据源不可用"), nil
			}
			var in struct {
				Name    string           `json:"name"`
				Args    json.RawMessage  `json:"args"`
				Env     json.RawMessage  `json:"env"`
				Timeout agentToolFlexInt `json:"timeout"`
				Workdir string           `json:"workdir"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("参数解析失败: " + err.Error()), nil
			}
			name := strings.TrimSpace(in.Name)
			if name == "" {
				return actool.Errorf("name 不能为空"), nil
			}
			callArgs, err := agentToolParseStringList(in.Args)
			if err != nil {
				return actool.Errorf("args 解析失败: " + err.Error()), nil
			}
			if err := agentToolValidateArgs(callArgs); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			callEnv, err := agentToolParseEnv(in.Env)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			timeoutSec := int64(in.Timeout)
			if timeoutSec <= 0 {
				timeoutSec = agentToolDefaultTimeoutSec
			}
			if timeoutSec > agentToolMaxTimeoutSec {
				timeoutSec = agentToolMaxTimeoutSec
			}
			c := agentToolContextFrom(ctx)
			tool, err := pg.ResolveAgentTool(ctx, c.ProjectID, c.ConversationID, name)
			if err != nil {
				return actool.Errorf("查询工具注册表失败: " + err.Error()), nil
			}
			if tool == nil {
				if disabled, derr := pg.GetAgentToolByName(ctx, agentToolOwner, c.ProjectID, c.ConversationID, name); derr == nil && disabled != nil {
					return actool.Errorf(fmt.Sprintf("已注册工具 %s 当前被禁用（enabled=false）；可重新 tool_register 启用后再运行", name)), nil
				}
				return actool.Errorf(fmt.Sprintf("未找到已注册工具 %s；可先用 tool_probe 检查 PATH/目录，或用 tool_register 注册（Bash 仍可直接执行任意命令）", name)), nil
			}
			workdir, err := s.agentToolResolveWorkdir(ctx, tc, in.Workdir)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			searchPaths := s.agentToolSearchPaths(ctx)
			resolved, err := agentToolResolveCommand(tool, searchPaths)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			fullArgs := make([]string, 0, len(tool.Args)+len(callArgs))
			fullArgs = append(fullArgs, tool.Args...)
			fullArgs = append(fullArgs, callArgs...)
			if err := s.agentToolRunPolicyCheck(ctx, *tool, resolved, fullArgs, workdir); err != nil {
				xlog.Infof("[agent-tool] run denied name=%s reason=%s", tool.Name, err.Error())
				return actool.Errorf(err.Error()), nil
			}
			outcome, err := s.execAgentToolRun(ctx, *tool, resolved, fullArgs, workdir, callEnv, tc, searchPaths, time.Duration(timeoutSec)*time.Second)
			if err != nil {
				s.recordAgentToolUsage(ctx, tool.Name, "error")
				return actool.Errorf("运行工具失败: " + err.Error()), nil
			}
			xlog.Infof("[agent-tool] run name=%s scope=%s args=%d exit=%d timed_out=%t", tool.Name, tool.Scope, len(fullArgs), outcome.ExitCode, outcome.TimedOut)

			output := outcome.Output
			if outcome.Truncated {
				output += fmt.Sprintf("\n[output truncated at %d bytes]", agentToolMaxOutputBytes)
			}
			payload := map[string]any{
				"tool":       tool.Name,
				"scope":      tool.Scope,
				"command":    resolved,
				"args_count": len(fullArgs),
				"exit_code":  outcome.ExitCode,
				"timed_out":  outcome.TimedOut,
				"truncated":  outcome.Truncated,
				"output":     output,
			}
			failed := false
			switch {
			case outcome.StartError != "":
				payload["error"] = "启动失败: " + outcome.StartError
				failed = true
			case outcome.MemoryKilled:
				payload["error"] = outcome.MemoryMessage
				failed = true
			case outcome.TimedOut:
				payload["error"] = fmt.Sprintf("命令超时（%d 秒），已终止进程组", timeoutSec)
				failed = true
			case outcome.ExitCode != 0:
				payload["error"] = fmt.Sprintf("退出码 %d", outcome.ExitCode)
				failed = true
			}
			usageOutcome := "success"
			if failed {
				usageOutcome = "error"
			}
			s.recordAgentToolUsage(ctx, tool.Name, usageOutcome)
			r, jerr := jsonResult(payload)
			if jerr != nil {
				return actool.Errorf(jerr.Error()), nil
			}
			r.IsError = failed
			return r, nil
		},
	})
}

type agentToolRunOutcome struct {
	Output        string
	ExitCode      int
	TimedOut      bool
	Truncated     bool
	MemoryKilled  bool
	MemoryMessage string
	StartError    string
}

// execAgentToolRun executes command + default args + call args directly as argv
// (no shell) through toolguard, which owns the process group, timeout kill and
// bounded output capture. The working directory and env are already validated.
func (s *Server) execAgentToolRun(ctx context.Context, tool db.AgentTool, resolved string, fullArgs []string, workdir string, callEnv map[string]string, tc *actool.ToolContext, searchPaths []string, timeout time.Duration) (agentToolRunOutcome, error) {
	env, err := agentToolBuildRunEnv(tc, searchPaths, tool.Env, callEnv)
	if err != nil {
		return agentToolRunOutcome{}, err
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.Command(resolved, fullArgs...)
	if strings.TrimSpace(workdir) != "" {
		cmd.Dir = workdir
	}
	cmd.Env = env
	cfg := toolguard.FromEnv()
	cfg.MaxOutputBytes = agentToolMaxOutputBytes
	res := toolguard.Run(runCtx, cfg, cmd)
	outcome := agentToolRunOutcome{
		Output:       res.Output,
		ExitCode:     res.ExitCode,
		TimedOut:     res.TimedOut || errors.Is(runCtx.Err(), context.DeadlineExceeded),
		Truncated:    res.OutputTruncated,
		MemoryKilled: res.MemoryKilled,
	}
	if res.MemoryKilled {
		outcome.MemoryMessage = toolguard.FormatMemoryKilled(res.PeakMemoryBytes, res.MemoryLimitBytes, res.KilledByCgroup)
	}
	if res.Err != nil && res.ExitCode < 0 && !outcome.TimedOut && !outcome.MemoryKilled {
		if errors.Is(res.Err, context.Canceled) {
			outcome.StartError = "运行已取消"
		} else {
			outcome.StartError = res.Err.Error()
		}
	}
	return outcome, nil
}

// agentToolResolveWorkdir returns the working directory for tool_run. An explicit
// workdir is resolved relative to the active workspace and must stay inside
// dataDir or the current workspace (symlinks resolved); otherwise it is rejected.
// Without an explicit workdir the active workspace (tc.WorkingDir / RunInfo.WorkDir)
// is used, falling back to dataDir.
func (s *Server) agentToolResolveWorkdir(ctx context.Context, tc *actool.ToolContext, raw string) (string, error) {
	base := agentToolWorkdir(ctx, tc)
	dataDir := s.agentToolDataDir()
	if strings.TrimSpace(raw) == "" {
		if base != "" {
			return base, nil
		}
		return dataDir, nil
	}
	target := strings.TrimSpace(raw)
	if !filepath.IsAbs(target) {
		if base == "" {
			base = dataDir
		}
		if base == "" {
			return "", fmt.Errorf("workdir 必须为绝对路径: %s", target)
		}
		target = filepath.Join(base, target)
	}
	target = filepath.Clean(target)
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", fmt.Errorf("workdir 不存在: %s", target)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("workdir 不是目录: %s", target)
	}
	roots := make([]string, 0, 4)
	seen := map[string]bool{}
	addRoot := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		r, err := filepath.EvalSymlinks(p)
		if err != nil || seen[r] {
			return
		}
		seen[r] = true
		roots = append(roots, r)
	}
	addRoot(dataDir)
	addRoot(base)
	if ri := agent.RunInfoFrom(ctx); ri.WorkDir != "" {
		addRoot(ri.WorkDir)
	}
	if len(roots) == 0 {
		return "", fmt.Errorf("无法校验 workdir 范围：缺少工作区或 dataDir")
	}
	for _, root := range roots {
		if agentToolWithin(root, resolved) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("workdir 超出允许范围（必须位于 dataDir 或当前工作区内）: %s", raw)
}

// agentToolRenderCommand renders command + args for policy matching only; it is
// never executed through a shell.
func agentToolRenderCommand(command string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, shellQuote(command))
	for _, a := range args {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

// agentToolConvID maps a numeric chat session id onto the intercept approval
// record's conversation id; task runs use 0 (pending records still show up on the
// approvals page).
func agentToolConvID(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	ri := agent.RunInfoFrom(ctx)
	if n, err := strconv.ParseInt(strings.TrimSpace(ri.SessionID), 10, 64); err == nil {
		return n
	}
	return 0
}

// agentToolRunPolicyCheck applies the platform's existing guardrails to a
// registered-tool execution before any process starts:
//   - the egress fingerprint check on the rendered command line (same rule as Bash);
//   - intercept rules evaluated with a Bash-shaped input (so existing exec rules
//     cover tool_run) and then with a tool_run-shaped input (for rules scoped to
//     tool_run). deny blocks, ask waits for manual approval, allow is audited.
//
// With no matching rules and the judge off, execution proceeds (same behavior as
// the Bash guard path). The actool permission hook still returns AskUser for hosts
// running non-bypass permission modes.
func (s *Server) agentToolRunPolicyCheck(ctx context.Context, tool db.AgentTool, resolved string, args []string, workdir string) error {
	if s == nil || s.m == nil {
		return nil
	}
	rendered := agentToolRenderCommand(resolved, args)
	if s.m.egress != nil {
		if kind, hit := s.m.egress.Check(rendered); hit {
			xlog.Warnf("[agent-tool] egress blocked kind=%s name=%s", kind, tool.Name)
			return fmt.Errorf("操作包含平台敏感信息，禁止外发（已拦截 tool_run %s）", tool.Name)
		}
	}
	ic := s.m.interceptor
	if ic == nil {
		return nil
	}
	input, err := json.Marshal(map[string]any{"command": rendered, "workdir": workdir, "tool": tool.Name, "args": args})
	if err != nil {
		return nil
	}
	convID := agentToolConvID(ctx)
	for _, toolName := range []string{"Bash", agentToolNameRun} {
		if !ic.IsToolEnabled(toolName) {
			continue
		}
		ictx := intercept.WithCall(ctx, toolName, input)
		dec, matched := ic.MatchCtx(ictx, toolName, input)
		if !matched {
			jd, judged := ic.Judge(ictx, toolName, input)
			if !judged {
				continue
			}
			dec = jd
		} else if dec.RuleID != 0 {
			dec = ic.ResolveRuleDecision(ictx, dec, toolName, input)
		}
		switch dec.Action {
		case "deny":
			ic.Log(ictx, convID, dec, toolName, input, "denied")
			return fmt.Errorf("平台拦截规则拒绝执行 %s：%s", tool.Name, dec.Message)
		case "allow":
			ic.Log(ictx, convID, dec, toolName, input, "allowed")
		case "ask":
			if ctx.Err() != nil {
				return fmt.Errorf("工作已取消，平台安全管控阻止执行")
			}
			if !ic.HandleAsk(ictx, convID, dec, toolName, input) {
				return fmt.Errorf("人工审批未通过，已阻止执行 %s", tool.Name)
			}
		}
	}
	return nil
}

// recordAgentToolUsage writes a best-effort tool_usage row keyed
// "agent_tool:<name>" so registered-tool executions are visible in the existing
// usage ledger without inflating built-in tool counters. Audit lines use xlog and
// never include env values or raw argument text.
func (s *Server) recordAgentToolUsage(ctx context.Context, name, outcome string) {
	if s == nil || s.m == nil || s.m.pg == nil || strings.TrimSpace(name) == "" {
		return
	}
	ri := agent.RunInfoFrom(ctx)
	row := &db.ToolUsage{
		ToolKey:       "agent_tool:" + name,
		AgentKey:      intercept.AgentNameFromContext(ctx),
		TaskID:        ri.TaskID,
		ExplorationID: ri.ExplorationID,
		IntentID:      ri.IntentID,
		SessionID:     ri.SessionID,
	}
	if err := s.m.pg.InsertToolUsage(row); err != nil {
		xlog.Warnf("[agent-tool] usage insert %s: %v", name, err)
		return
	}
	if row.ID > 0 {
		if err := s.m.pg.FinishToolUsage(row.ID, outcome); err != nil {
			xlog.Warnf("[agent-tool] usage finish %s: %v", name, err)
		}
	}
}

// ---------------------------------------------------------------- tool_env_add_path

// agentToolValidatePATH validates a dynamic-PATH directory: absolute, existing
// directory, no ".." components, not the filesystem root. Symlinks are resolved so
// the stored path is canonical.
func agentToolValidatePATH(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("path 不能为空")
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("path 必须为绝对路径: %s", p)
	}
	if agentToolPathHasDotDot(p) {
		return "", fmt.Errorf("path 不允许包含 ..: %s", p)
	}
	clean := filepath.Clean(p)
	if clean == string(filepath.Separator) {
		return "", fmt.Errorf("不允许将根目录加入动态 PATH")
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", fmt.Errorf("目录不存在: %s", p)
	}
	if resolved == string(filepath.Separator) {
		return "", fmt.Errorf("不允许将根目录加入动态 PATH")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("目录不存在: %s", p)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("动态 PATH 条目必须是目录: %s", p)
	}
	return resolved, nil
}

func (s *Server) agentToolEnvAddPath() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        agentToolNameEnvAddPath,
		Description: "把一个已存在的绝对目录加入当前会话/任务/全局的动态 PATH。只影响后续子进程（Bash 与工具执行），不修改 .bashrc、profile 或容器环境；拒绝相对路径、包含 .. 的路径、根目录与不存在的路径。",
		Schema: objSchema(map[string]any{
			"path":  strParam("已存在的目录绝对路径"),
			"scope": map[string]any{"type": "string", "enum": []string{"session", "project", "global"}, "description": "会话/项目/全局，默认 project"},
		}, "path"),
		Permissions: func(_ context.Context, in json.RawMessage, _ permission.Context) permission.Decision {
			var head struct {
				Path  string `json:"path"`
				Scope string `json:"scope"`
			}
			_ = json.Unmarshal(in, &head)
			return permission.AskUser("将目录加入动态 PATH（仅子进程生效）：" + strings.TrimSpace(head.Path))
		},
		Run: func(ctx context.Context, raw json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			pg := s.agentToolDB()
			if pg == nil {
				return actool.Errorf("Agent 工具注册表数据源不可用"), nil
			}
			var in struct {
				Path  string `json:"path"`
				Scope string `json:"scope"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("参数解析失败: " + err.Error()), nil
			}
			scope, projectID, conversationID, err := s.resolveAgentToolScope(ctx, in.Scope)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			resolved, err := agentToolValidatePATH(in.Path)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			item, err := pg.UpsertAgentPath(ctx, db.AgentToolPath{
				OwnerUserID: agentToolOwner, ProjectID: projectID, ConversationID: conversationID,
				Scope: scope, Path: resolved,
			})
			if err != nil {
				return actool.Errorf("写入动态 PATH 失败: " + err.Error()), nil
			}
			xlog.Infof("[agent-tool] path.add id=%d scope=%s path=%s", item.ID, item.Scope, item.Path)
			return jsonResult(map[string]any{
				"path": item,
				"note": "已加入动态 PATH：仅注入后续子进程，不修改 .bashrc/profile 或容器环境。",
			})
		},
	})
}

// ---------------------------------------------------------------- tool_unregister

func (s *Server) agentToolUnregister() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        agentToolNameUnregister,
		Description: "删除 Agent 工具注册或动态 PATH 条目（只删注册表记录，不删除磁盘文件，也不删除共享资产）。kind=tool（默认）按 id 或 name 删除；kind=path 按 id 或 path 删除；只能删除当前会话/任务可见的条目或全局条目，跨任务/跨会话条目会被拒绝。",
		Schema: objSchema(map[string]any{
			"id":   map[string]any{"type": "integer", "description": "注册表记录 id（tool 或 path）"},
			"name": strParam("工具名（kind=tool 时可替代 id）"),
			"path": strParam("目录路径（kind=path 时可替代 id）"),
			"kind": map[string]any{"type": "string", "enum": []string{"tool", "path"}, "description": "tool（默认）或 path"},
		}),
		Permissions: func(_ context.Context, in json.RawMessage, _ permission.Context) permission.Decision {
			var head struct {
				Kind string           `json:"kind"`
				ID   agentToolFlexInt `json:"id"`
				Name string           `json:"name"`
			}
			_ = json.Unmarshal(in, &head)
			kind := strings.ToLower(strings.TrimSpace(head.Kind))
			if kind == "" {
				kind = "tool"
			}
			msg := "删除 Agent 工具注册"
			if kind == "path" {
				msg = "删除动态 PATH 条目"
			}
			msg += "（不删除磁盘文件与共享资产）"
			if head.ID > 0 {
				msg += fmt.Sprintf("：id=%d", int64(head.ID))
			} else if strings.TrimSpace(head.Name) != "" {
				msg += "：" + strings.TrimSpace(head.Name)
			}
			return permission.AskUser(msg)
		},
		Run: func(ctx context.Context, raw json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			pg := s.agentToolDB()
			if pg == nil {
				return actool.Errorf("Agent 工具注册表数据源不可用"), nil
			}
			var in struct {
				ID   agentToolFlexInt `json:"id"`
				Name string           `json:"name"`
				Path string           `json:"path"`
				Kind string           `json:"kind"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("参数解析失败: " + err.Error()), nil
			}
			c := agentToolContextFrom(ctx)
			id := int64(in.ID)
			kind := strings.ToLower(strings.TrimSpace(in.Kind))
			if kind == "" {
				kind = "tool"
			}
			switch kind {
			case "tool":
				var row *db.AgentTool
				if id > 0 {
					got, err := pg.GetAgentTool(ctx, id)
					if err != nil {
						return actool.Errorf("查询工具注册失败: " + err.Error()), nil
					}
					if got == nil {
						return actool.Errorf(fmt.Sprintf("未找到工具注册 id=%d", id)), nil
					}
					row = got
				} else {
					name := strings.TrimSpace(in.Name)
					if name == "" {
						return actool.Errorf("需要 id 或 name"), nil
					}
					got, err := pg.GetAgentToolByName(ctx, agentToolOwner, c.ProjectID, c.ConversationID, name)
					if err != nil {
						return actool.Errorf("查询工具注册失败: " + err.Error()), nil
					}
					if got == nil {
						return actool.Errorf(fmt.Sprintf("未找到当前上下文中名为 %s 的工具注册", name)), nil
					}
					row = got
				}
				if !agentToolRowVisible(row.Scope, row.ProjectID, row.ConversationID, c.ProjectID, c.ConversationID) {
					return actool.Errorf(fmt.Sprintf("工具注册 id=%d 不属于当前会话/任务上下文，拒绝删除（跨作用域条目请到对应上下文或管理页处理）", row.ID)), nil
				}
				deleted, err := pg.DeleteAgentTool(ctx, row.ID)
				if err != nil {
					return actool.Errorf("删除工具注册失败: " + err.Error()), nil
				}
				xlog.Infof("[agent-tool] unregister tool id=%d name=%s scope=%s deleted=%t", row.ID, row.Name, row.Scope, deleted)
				return jsonResult(map[string]any{
					"deleted": deleted, "kind": "tool", "id": row.ID, "name": row.Name,
					"note": "仅删除注册记录；工具文件与共享资产保持不动。",
				})
			case "path":
				var row *db.AgentToolPath
				if id > 0 {
					got, err := pg.GetAgentToolPath(ctx, id)
					if err != nil {
						return actool.Errorf("查询 PATH 条目失败: " + err.Error()), nil
					}
					if got == nil {
						return actool.Errorf(fmt.Sprintf("未找到 PATH 条目 id=%d", id)), nil
					}
					row = got
				} else {
					target := strings.TrimSpace(firstNonEmpty(in.Path, in.Name))
					if target == "" {
						return actool.Errorf("需要 id 或 path"), nil
					}
					rows, err := pg.ListAgentPaths(ctx, agentToolOwner, c.ProjectID, c.ConversationID)
					if err != nil {
						return actool.Errorf("查询 PATH 条目失败: " + err.Error()), nil
					}
					candidates := []string{target}
					if clean := filepath.Clean(target); clean != target {
						candidates = append(candidates, clean)
					}
					if resolved, err := filepath.EvalSymlinks(target); err == nil && resolved != target {
						candidates = append(candidates, resolved)
					}
					for i := range rows {
						for _, cand := range candidates {
							if rows[i].Path == cand {
								row = &rows[i]
								break
							}
						}
						if row != nil {
							break
						}
					}
					if row == nil {
						return actool.Errorf(fmt.Sprintf("未找到当前上下文中路径为 %s 的 PATH 条目", target)), nil
					}
				}
				if !agentToolRowVisible(row.Scope, row.ProjectID, row.ConversationID, c.ProjectID, c.ConversationID) {
					return actool.Errorf(fmt.Sprintf("PATH 条目 id=%d 不属于当前会话/任务上下文，拒绝删除", row.ID)), nil
				}
				deleted, err := pg.DeleteAgentPath(ctx, row.ID)
				if err != nil {
					return actool.Errorf("删除 PATH 条目失败: " + err.Error()), nil
				}
				xlog.Infof("[agent-tool] unregister path id=%d scope=%s path=%s deleted=%t", row.ID, row.Scope, row.Path, deleted)
				return jsonResult(map[string]any{
					"deleted": deleted, "kind": "path", "id": row.ID, "path": row.Path,
					"note": "仅删除 PATH 注册记录；目录本身保持不动。",
				})
			default:
				return actool.Errorf("kind 必须为 tool 或 path"), nil
			}
		},
	})
}

func limitStringRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
