package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/artex/localtools"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// YAML local tools (Sophon absorption B2): native CoreTool adapters over the
// declarative definitions in localtools. YAML tools are ordinary host tools
// injected through hostTools() and filtered per agent by the tools table, so
// seedYAMLTools must run before agents execute and must not overwrite an
// existing builtin/custom row with the same key.

// yamlToolPathProvider returns extra PATH directories for YAML tool subprocess
// executable lookup and child environments. Assembly wires it to the dynamic
// tool-path sources (session/project/global registry directories, <dataDir>/tools,
// tools_path_extra). nil leaves the inherited PATH untouched.
var yamlToolPathProvider func(context.Context) []string

// yamlDefaultAgents is the default agent binding for YAML tools. Operators can
// still narrow or widen it per row in the tools table.
var yamlDefaultAgents = []string{"mainagent", "worker", "planner", "auto"}

// yamlToolBindingOverrides lists the reviewed default bindings per first-batch
// definition. Definitions not listed fall back to yamlDefaultAgents.
var yamlToolBindingOverrides = map[string][]string{
	localtools.ExecToolName:           {"mainagent", "worker", "planner", "auto"},
	localtools.PythonScriptToolName:   {"mainagent", "worker", "planner", "auto"},
	localtools.InstallPackageToolName: {"mainagent", "worker", "planner", "auto"},
	"nmap":                            {"mainagent", "worker", "planner", "auto"},
	"httpx":                           {"mainagent", "worker", "planner", "auto"},
	"nuclei":                          {"mainagent", "worker", "planner", "auto"},
	"naabu":                           {"mainagent", "worker", "planner", "auto"},
	"katana":                          {"mainagent", "worker", "planner", "auto"},
	"sqlmap":                          {"mainagent", "worker", "planner", "auto"},
	"ffuf":                            {"mainagent", "worker", "planner", "auto"},
	"dirsearch":                       {"mainagent", "worker", "planner", "auto"},
	"wafw00f":                         {"mainagent", "worker", "planner", "auto"},
	"jadx":                            {"mainagent", "worker", "planner", "auto"},
}

// yamlToolBindings returns the default agent bindings keyed by tool name. The
// returned map is a fresh copy; callers may mutate it.
func (s *Server) yamlToolBindings() map[string][]string {
	out := make(map[string][]string, len(yamlToolBindingOverrides))
	for name, agents := range yamlToolBindingOverrides {
		copyAgents := make([]string, len(agents))
		copy(copyAgents, agents)
		out[name] = copyAgents
	}
	return out
}

func yamlBindingsFor(bindings map[string][]string, name string) []string {
	if agents := bindings[name]; len(agents) > 0 {
		return agents
	}
	return yamlDefaultAgents
}

// yamlWorkspaceRoot returns the data directory that bounds YAML tool working
// directories. s.dataDir wins; s.m.dir covers test managers built without it.
func (s *Server) yamlWorkspaceRoot() string {
	if s == nil {
		return ""
	}
	if dir := strings.TrimSpace(s.dataDir); dir != "" {
		return dir
	}
	if s.m != nil {
		return strings.TrimSpace(s.m.dir)
	}
	return ""
}

// yamlToolPaths resolves the current dynamic extra PATH directories through the
// assembly hook, dropping relative, escaping, duplicate, or missing entries.
func yamlToolPaths(ctx context.Context) []string {
	if yamlToolPathProvider == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return localtools.ValidExtraPaths(yamlToolPathProvider(ctx))
}

// yamlTools builds one CoreTool per enabled, non-conflicting YAML definition.
// It returns nil when the feature is off, the directory is empty, or loading
// fails (the failure is logged and surfaced by yamlToolsView instead).
func (s *Server) yamlTools() []actool.CoreTool {
	if s == nil || !s.yamlToolsEnabled() {
		return nil
	}
	dir := strings.TrimSpace(s.yamlToolsDir())
	if dir == "" {
		return nil
	}
	defs, err := localtools.LoadDir(dir)
	if err != nil {
		log.Printf("[yaml-tools] 加载工具定义失败 (%s): %v", dir, err)
		return nil
	}
	rows := s.yamlToolRows()
	seen := make(map[string]bool, len(defs))
	out := make([]actool.CoreTool, 0, len(defs))
	for _, def := range defs {
		if !def.Enabled || seen[def.Name] {
			continue
		}
		seen[def.Name] = true
		if row, ok := rows[def.Name]; ok && row.Kind != "yaml" {
			log.Printf("[yaml-tools] 跳过冲突定义 %q: 已有工具行 kind=%s system=%t", def.Name, row.Kind, row.System)
			continue
		}
		out = append(out, s.buildYAMLTool(def))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// yamlToolRows loads tools rows by key, or nil when the DB is unavailable.
func (s *Server) yamlToolRows() map[string]*db.Tool {
	pg := s.pgOrNil()
	if pg == nil {
		return nil
	}
	list, err := pg.ListTools()
	if err != nil {
		log.Printf("[yaml-tools] 读取工具行失败: %v", err)
		return nil
	}
	rows := make(map[string]*db.Tool, len(list))
	for _, row := range list {
		rows[row.Key] = row
	}
	return rows
}

// buildYAMLTool adapts one definition into a norma CoreTool. Execution-class
// tools override CheckPermissions to AskUser (or Deny on the command safety
// floor); other YAML tools keep the fail-closed Build default (AskUser).
func (s *Server) buildYAMLTool(def localtools.Definition) actool.CoreTool {
	tool := def
	spec := actool.Spec{
		Name:        tool.Name,
		Description: tool.Summary(),
		Schema:      tool.InputSchema(),
		Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			return s.runYAMLTool(ctx, tool, raw, tc)
		},
	}
	if localtools.IsExecutionTool(tool.Name) {
		spec.Permissions = func(_ context.Context, raw json.RawMessage, _ permission.Context) permission.Decision {
			return yamlExecutionPermission(tool, raw)
		}
	}
	return actool.Build(spec)
}

// yamlExecutionPermission is the fail-closed permission self-check for the
// execution-class YAML tools. Invalid or empty arguments are denied; valid ones
// ask the user; the exec tool additionally applies the Bash safety floor.
func yamlExecutionPermission(def localtools.Definition, raw json.RawMessage) permission.Decision {
	input := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &input); err != nil {
			return permission.Denied("execution tool arguments are not valid JSON")
		}
	}
	if input == nil {
		return permission.Denied("execution tool arguments must be a JSON object")
	}
	switch def.Name {
	case localtools.ExecToolName:
		command, _ := input["command"].(string)
		if strings.TrimSpace(command) == "" {
			return permission.Denied("exec requires a non-empty command")
		}
		if msg, blocked := localtools.ExecSafetyCheck(command); blocked {
			return permission.Denied(msg)
		}
		return permission.AskUser("run shell command via exec: " + command)
	case localtools.PythonScriptToolName:
		script, _ := input["script"].(string)
		if strings.TrimSpace(script) == "" {
			return permission.Denied("execute-python-script requires non-empty script content")
		}
		envName := "default"
		if v, ok := input["env_name"].(string); ok && strings.TrimSpace(v) != "" {
			envName = strings.TrimSpace(v)
		}
		return permission.AskUser("run Python script via execute-python-script (env: " + envName + ")")
	case localtools.InstallPackageToolName:
		pkg, _ := input["package"].(string)
		if strings.TrimSpace(pkg) == "" {
			return permission.Denied("install-python-package requires a package spec")
		}
		return permission.AskUser("install Python package via install-python-package: " + pkg)
	default:
		return permission.AskUser("run " + def.Name)
	}
}

// runYAMLTool executes one YAML tool call through the guarded executor and
// renders the result as a model-facing CoreTool result.
func (s *Server) runYAMLTool(ctx context.Context, def localtools.Definition, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	input := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &input); err != nil {
			return actool.Errorf("参数解析失败: " + err.Error()), nil
		}
	}
	if input == nil {
		input = map[string]any{}
	}
	// Direct Call bypasses the permission pipeline, so the exec safety floor is
	// enforced again before anything can start.
	if def.Name == localtools.ExecToolName {
		command, _ := input["command"].(string)
		if msg, blocked := localtools.ExecSafetyCheck(command); blocked {
			return actool.Errorf("命令被安全策略拒绝: " + msg), nil
		}
	}
	root := s.yamlWorkspaceRoot()
	workDir := ""
	if tc != nil {
		workDir = strings.TrimSpace(tc.WorkingDir)
	}
	if root == "" {
		// No data dir configured (tests or an unusual embedding): use the call
		// working directory as root, or the system temp dir as a last resort.
		if workDir == "" {
			workDir = os.TempDir()
		}
		root = workDir
	}
	if workDir == "" {
		workDir = root
	}
	ex := &localtools.Executor{
		Timeout:        0, // localtools.DefaultTimeout (900s); definition timeout only tightens
		MaxOutputBytes: localtools.DefaultMaxOutputBytes,
		WorkspaceRoot:  root,
		WorkDir:        workDir,
		Env:            s.yamlRuntimeEnv(tc),
		PathExtra:      yamlToolPaths(ctx),
	}
	res, err := ex.Run(ctx, def, input)
	return renderYAMLToolResult(tc, res, err), nil
}

// yamlRuntimeEnv merges the shared runtime env with the per-call session env and
// guarantees GHOUL_PYTHON points at a usable interpreter for the Python tools.
func (s *Server) yamlRuntimeEnv(tc *actool.ToolContext) []string {
	var base []string
	if s != nil && s.shared != nil {
		base = append(base, s.shared.Env()...)
	}
	var session []string
	if tc != nil {
		session = tc.Env
	}
	env := toolguard.MergeEnv(base, session)
	if yamlEnvValue(env, "GHOUL_PYTHON") == "" {
		python := ""
		if s != nil && s.shared != nil {
			if info, err := os.Stat(s.shared.Python()); err == nil && !info.IsDir() {
				python = s.shared.Python()
			}
		}
		if python == "" {
			python = detectPython()
		}
		if python != "" {
			env = toolguard.MergeEnv(env, []string{"GHOUL_PYTHON=" + python})
		}
	}
	return env
}

func yamlEnvValue(env []string, key string) string {
	prefix := key + "="
	value := ""
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			value = strings.TrimPrefix(item, prefix)
		}
	}
	return value
}

// renderYAMLToolResult turns an executor outcome into a CoreTool result. Errors
// are returned as model-readable error results (nil Go error), matching Bash and
// custom command tools.
func renderYAMLToolResult(tc *actool.ToolContext, res *localtools.Result, err error) actool.Result {
	var out string
	if res != nil {
		out = res.Output
	}
	if err != nil {
		switch {
		case res != nil && res.TimedOut:
			if strings.TrimSpace(out) == "" {
				out = "(no output)"
			}
			return actool.Errorf(actool.Capture(tc, out+"\n\n["+err.Error()+"]"))
		case res != nil && res.ExitCode >= 0:
			if strings.TrimSpace(out) == "" {
				out = "(no output)"
			}
			return actool.Errorf(actool.Capture(tc, fmt.Sprintf("%s\n\n[exit code %d]", out, res.ExitCode)))
		default:
			if strings.TrimSpace(out) == "" {
				return actool.Errorf(actool.Capture(tc, err.Error()))
			}
			return actool.Errorf(actool.Capture(tc, out+"\n\n[failed to run: "+err.Error()+"]"))
		}
	}
	if res == nil {
		return actool.Text("(no output)")
	}
	if res.NoMatch {
		if strings.TrimSpace(out) == "" {
			out = "(no matching lines)"
		}
		return actool.Text(actool.Capture(tc, out+"\n\n[exit code 1: no match (not an error)]"))
	}
	if strings.TrimSpace(out) == "" {
		out = "(command produced no output)"
	}
	return actool.Text(actool.Capture(tc, out))
}

// seedYAMLTools inserts tools rows (kind=yaml, system=true) for enabled YAML
// definitions and ensures their default agent bindings. Existing rows are never
// overwritten: a row owned by a builtin/custom tool is skipped and logged as a
// conflict (yamlToolsView reports it), and an existing yaml row keeps its
// operator-edited description/schema/enabled flag while defaults are re-bound.
func (s *Server) seedYAMLTools(ctx context.Context) error {
	if s == nil || !s.yamlToolsEnabled() {
		return nil
	}
	dir := strings.TrimSpace(s.yamlToolsDir())
	if dir == "" {
		return nil
	}
	pg := s.pgOrNil()
	if pg == nil {
		return fmt.Errorf("yaml-tools: 数据库未就绪")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	defs, err := localtools.LoadDir(dir)
	if err != nil {
		return fmt.Errorf("yaml-tools: 加载工具定义失败: %w", err)
	}
	bindings := s.yamlToolBindings()
	seen := make(map[string]bool, len(defs))
	var errs []error
	for _, def := range defs {
		if !def.Enabled || seen[def.Name] {
			continue
		}
		seen[def.Name] = true
		agents := yamlBindingsFor(bindings, def.Name)
		existing, err := pg.GetTool(def.Name)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: 读取工具行失败: %w", def.Name, err))
			continue
		}
		if existing != nil {
			if existing.Kind != "yaml" {
				log.Printf("[yaml-tools] 跳过冲突: 工具 key %q 已被占用 (kind=%s, system=%t)，不覆盖", def.Name, existing.Kind, existing.System)
				continue
			}
			for _, agentKey := range agents {
				if err := pg.AddAgentToToolBinding(agentKey, []string{def.Name}); err != nil {
					errs = append(errs, fmt.Errorf("%s: 绑定 %s 失败: %w", def.Name, agentKey, err))
				}
			}
			continue
		}
		schemaJSON, err := json.Marshal(def.InputSchema())
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: 序列化 schema 失败: %w", def.Name, err))
			continue
		}
		agentsJSON, err := json.Marshal(agents)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: 序列化绑定失败: %w", def.Name, err))
			continue
		}
		if _, err := pg.ExecContext(ctx, `
INSERT INTO tools(key, system, description, schema, agents, enabled, kind)
VALUES ($1, true, $2, $3::jsonb, $4::jsonb, true, 'yaml')
ON CONFLICT (key) DO NOTHING`, def.Name, def.Summary(), string(schemaJSON), string(agentsJSON)); err != nil {
			errs = append(errs, fmt.Errorf("%s: 写入 tools 行失败: %w", def.Name, err))
			continue
		}
		// Re-read so a concurrent non-yaml insert is never mutated into a binding.
		row, err := pg.GetTool(def.Name)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: 复核工具行失败: %w", def.Name, err))
			continue
		}
		if row == nil || row.Kind != "yaml" {
			if row != nil {
				log.Printf("[yaml-tools] 跳过冲突: 工具 key %q 已被占用 (kind=%s, system=%t)，不覆盖", def.Name, row.Kind, row.System)
			}
			continue
		}
		for _, agentKey := range agents {
			if err := pg.AddAgentToToolBinding(agentKey, []string{def.Name}); err != nil {
				errs = append(errs, fmt.Errorf("%s: 绑定 %s 失败: %w", def.Name, agentKey, err))
			}
		}
	}
	return errors.Join(errs...)
}

// yamlToolsView returns the read-only inventory used by GET /api/tools/yaml.
// Each item carries name, description (Summary), enabled, checks and an optional
// error for load/duplicate/conflict problems.
func (s *Server) yamlToolsView(ctx context.Context) []map[string]any {
	items, _ := s.yamlToolsSnapshot(ctx)
	return items
}

// yamlToolsSnapshot is yamlToolsView plus the directory-level load error that
// yamlToolsAPI surfaces at the top level. The synthetic item on load failure
// keeps the error visible to clients that only render items[].
func (s *Server) yamlToolsSnapshot(ctx context.Context) ([]map[string]any, string) {
	if s == nil || !s.yamlToolsEnabled() {
		return []map[string]any{}, ""
	}
	dir := strings.TrimSpace(s.yamlToolsDir())
	if dir == "" {
		return []map[string]any{}, ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	defs, err := localtools.LoadDir(dir)
	if err != nil {
		msg := err.Error()
		return []map[string]any{{
			"name":        "（工具定义目录）",
			"description": "",
			"enabled":     false,
			"checks":      []localtools.CheckResult{},
			"error":       msg,
		}}, msg
	}
	extraPaths := yamlToolPaths(ctx)
	rows := s.yamlToolRows()
	counts := make(map[string]int, len(defs))
	for _, def := range defs {
		counts[def.Name]++
	}
	items := make([]map[string]any, 0, len(defs))
	for _, def := range defs {
		enabled := def.Enabled
		var itemErr string
		row, hasRow := rows[def.Name]
		if hasRow && row.Kind == "yaml" {
			enabled = def.Enabled && row.Enabled
		}
		if counts[def.Name] > 1 {
			itemErr = "存在重复的工具定义名，仅首个生效"
		}
		if hasRow && row.Kind != "yaml" {
			itemErr = fmt.Sprintf("工具 key 与已有工具冲突（kind=%s, system=%t），未覆盖", row.Kind, row.System)
		}
		item := map[string]any{
			"name":        def.Name,
			"description": def.Summary(),
			"enabled":     enabled,
			"checks":      localtools.CheckWithPath(def, extraPaths),
		}
		if itemErr != "" {
			item["error"] = itemErr
		}
		if hasRow && row.Kind == "yaml" {
			item["agents"] = row.Agents
		}
		items = append(items, item)
	}
	return items, ""
}

// yamlToolsAPI serves GET /api/tools/yaml. The lead registers the route; auth
// middleware is applied by the surrounding mux like other /api/tools handlers.
func (s *Server) yamlToolsAPI(w http.ResponseWriter, r *http.Request) {
	items, loadErr := s.yamlToolsSnapshot(r.Context())
	resp := map[string]any{
		"items":   items,
		"enabled": s.yamlToolsEnabled(),
		"dir":     s.yamlToolsDir(),
	}
	if loadErr != "" {
		resp["error"] = loadErr
	}
	writeJSON(w, http.StatusOK, resp)
}
