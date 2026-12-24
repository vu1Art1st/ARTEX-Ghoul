package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/toolcatalog"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// Agent-facing Tool Catalog tools (B3).
//
//	tool_catalog_status  read-only: list entries or inspect one
//	tool_catalog_verify  read-only: hash + health-check an installed entry
//	tool_catalog_install install one pinned entry (confirm=true + agent-install
//	                     switch + AskUser approval)
//	tool_catalog_ensure  fast provisioning: PATH/registry -> catalog -> install;
//	                     never a whitelist, Bash self-download stays available
//
// Catalog installs are gated three ways: the desktop/env switch
// toolCatalogAgentInstallEnabled, an explicit confirm=true argument, and the
// tool permission callback returning AskUser so the host can prompt/approve.
//
// toolCatalogPathLookup is the optional seam for the Agent tool registry (B4).
// When non-nil it is consulted before the process PATH; wire it to the
// registry's registered-tool resolver so ensure/tool_probe agree on where a
// tool lives. Signature: func(ctx, name) (path, found).
var toolCatalogPathLookup func(ctx context.Context, name string) (string, bool)

// toolCatalogAgentBindings are the default agents that receive the four
// catalog tools when seeding the tools table.
func toolCatalogAgentBindings() []string {
	return []string{"worker", "planner", "mainagent", "auto"}
}

// agentToolCatalogTools returns the four catalog CoreTools. It returns nil when
// the Tool Catalog switch is off so hostTools and the seeded tool list stay
// byte-for-byte unchanged in the closed state.
func (s *Server) agentToolCatalogTools() []actool.CoreTool {
	if !s.toolCatalogEnabled() {
		return nil
	}
	return []actool.CoreTool{
		s.toolCatalogStatusTool(),
		s.toolCatalogInstallTool(),
		s.toolCatalogVerifyTool(),
		s.toolCatalogEnsureTool(),
	}
}

// seedToolCatalogTools idempotently seeds the four catalog tools and binds them
// to worker/planner/mainagent/auto. It is a no-op when the catalog is disabled
// or no database is configured; existing rows are never overwritten.
func (s *Server) seedToolCatalogTools(ctx context.Context) error {
	_ = ctx
	if !s.toolCatalogEnabled() {
		return nil
	}
	pg := s.pgOrNil()
	if pg == nil {
		return nil
	}
	bindings := toolCatalogAgentBindings()
	agentsJSON, err := json.Marshal(bindings)
	if err != nil {
		return err
	}
	for _, tool := range s.agentToolCatalogTools() {
		schema, err := json.Marshal(tool.InputSchema())
		if err != nil {
			return fmt.Errorf("tool_catalog seed %s schema: %w", tool.Name(), err)
		}
		if err := pg.SeedTool(tool.Name(), tool.Description(), schema, agentsJSON); err != nil {
			return fmt.Errorf("tool_catalog seed %s: %w", tool.Name(), err)
		}
		for _, agentKey := range bindings {
			if err := pg.AddAgentToToolBinding(agentKey, []string{tool.Name()}); err != nil {
				return fmt.Errorf("tool_catalog bind %s -> %s: %w", tool.Name(), agentKey, err)
			}
		}
	}
	return nil
}

// toolCatalogProbeStatus is a ready-made hook for B4's tool_probe: name == ""
// returns the list summary, otherwise a compact status map for one tool.
func (s *Server) toolCatalogProbeStatus(ctx context.Context, name string) (map[string]any, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		summary, err := s.toolCatalogSummary(ctx)
		if err != nil {
			return nil, false
		}
		return summary, true
	}
	st, err := s.toolCatalog().Status(ctx, name)
	if err != nil {
		return nil, false
	}
	return map[string]any{
		"name":             st.Name,
		"version":          st.Version,
		"license":          st.License,
		"architecture":     st.Architecture,
		"source":           st.Source,
		"installable":      st.Installable,
		"installed":        st.Installed,
		"installedVersion": st.InstalledVersion,
		"executable":       st.Executable,
		"state":            st.State,
		"detail":           st.Detail,
	}, true
}

// toolCatalogLookupPath resolves name in the same places an agent would look:
// the optional registry hook, the process PATH, tools_path_extra and the
// platform tool directories (<dataDir>/tools, <dataDir>/tools/bin).
func (s *Server) toolCatalogLookupPath(ctx context.Context, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return "", false
	}
	if toolCatalogPathLookup != nil {
		if path, ok := toolCatalogPathLookup(ctx, name); ok && strings.TrimSpace(path) != "" {
			return path, true
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path, true
	}
	var dirs []string
	if extra := strings.TrimSpace(s.toolsPathExtra()); extra != "" {
		for _, dir := range filepath.SplitList(extra) {
			if dir = strings.TrimSpace(dir); dir != "" {
				dirs = append(dirs, dir)
			}
		}
	}
	if opts := s.toolCatalogOptions(); opts.InstallRoot != "" {
		dirs = append(dirs, opts.InstallRoot, filepath.Join(opts.InstallRoot, "bin"))
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		if abs, err := filepath.Abs(candidate); err == nil {
			return abs, true
		}
		return candidate, true
	}
	return "", false
}

func (s *Server) toolCatalogStatusTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "tool_catalog_status",
		Description: "查询 Tool Catalog 中已审核工具的版本、来源、许可、可安装性与安装/校验状态；不传 name 返回全部条目。只读，不会下载或安装。Catalog 不是白名单：未收录的工具仍可用 Bash 自行下载或构建。",
		Schema: objSchema(map[string]any{
			"name": strParam("可选：工具名称，例如 nuclei；留空返回全部"),
		}),
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, raw json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &in)
			name := strings.TrimSpace(in.Name)
			if name == "" {
				summary, err := s.toolCatalogSummary(ctx)
				if err != nil {
					return actool.Errorf("读取 Tool Catalog 失败: " + err.Error()), nil
				}
				return jsonResult(summary)
			}
			st, err := s.toolCatalog().Status(ctx, name)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(st)
		},
	})
}

func (s *Server) toolCatalogInstallTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "tool_catalog_install",
		Description: "从平台 Tool Catalog 安装已审核工具的固定 Release 产物（无可用产物且已开启源码构建兜底时才构建）。必须由用户明确同意后传 confirm=true；仅接受 name/confirm/force，禁止传 URL、命令或目标路径。Agent 安装受 GHOUL_TOOL_CATALOG_AGENT_INSTALL 开关约束并需要审批。Catalog 不是白名单：未收录的工具仍可用 Bash 自行下载/构建后 tool_register。",
		Schema: objSchema(map[string]any{
			"name":    strParam("Tool Catalog 中的工具名称，例如 suo5"),
			"confirm": map[string]any{"type": "boolean", "description": "仅在用户明确同意安装后传 true"},
			"force":   map[string]any{"type": "boolean", "description": "已安装时是否强制重装/重建，默认 false"},
		}, "name", "confirm"),
		Permissions: func(_ context.Context, raw json.RawMessage, _ permission.Context) permission.Decision {
			var in struct {
				Name    string `json:"name"`
				Confirm bool   `json:"confirm"`
			}
			_ = json.Unmarshal(raw, &in)
			name := strings.TrimSpace(in.Name)
			if !s.toolCatalogEnabled() {
				return permission.Denied("Tool Catalog 未启用")
			}
			if name == "" {
				return permission.Denied("缺少工具名称 name")
			}
			if !in.Confirm {
				return permission.Denied("安装 Tool Catalog 工具前需要用户明确确认（confirm=true）")
			}
			if !s.toolCatalogAgentInstallEnabled() {
				return permission.Denied("Agent 触发 Tool Catalog 安装未启用（GHOUL_TOOL_CATALOG_AGENT_INSTALL=off）；可请用户在宿主环境页安装，或用 Bash 自行下载/构建后 tool_register")
			}
			return permission.AskUser("通过 Tool Catalog 安装工具 " + name + "？")
		},
		Run: func(ctx context.Context, raw json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				Name    string `json:"name"`
				Confirm bool   `json:"confirm"`
				Force   bool   `json:"force"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("参数格式错误: " + err.Error()), nil
			}
			name := strings.TrimSpace(in.Name)
			if name == "" {
				return actool.Errorf("name 为必填"), nil
			}
			if !in.Confirm {
				return actool.Errorf("安装 Tool Catalog 工具前需要用户明确确认（confirm=true）"), nil
			}
			if !s.toolCatalogEnabled() {
				return actool.Errorf("Tool Catalog 未启用"), nil
			}
			if !s.toolCatalogAgentInstallEnabled() {
				return actool.Errorf("Agent 触发 Tool Catalog 安装未启用（GHOUL_TOOL_CATALOG_AGENT_INSTALL=off）"), nil
			}
			st, err := s.toolCatalog().Install(ctx, name, in.Force)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(st)
		},
	})
}

func (s *Server) toolCatalogVerifyTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "tool_catalog_verify",
		Description: "校验 Tool Catalog 条目的已安装内容：比对安装记录的 SHA256（篡改检测）、检查入口可执行权限，并运行清单声明的健康检查命令。只读，不会下载或安装。",
		Schema: objSchema(map[string]any{
			"name": strParam("Tool Catalog 中的工具名称，例如 nuclei"),
		}, "name"),
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, raw json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &in)
			name := strings.TrimSpace(in.Name)
			if name == "" {
				return actool.Errorf("name 为必填"), nil
			}
			st, err := s.toolCatalog().Verify(ctx, name)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(st)
		},
	})
}

// toolCatalogEnsurePermission allows read-only ensure calls (tool already
// available, not installable, or agent install disabled -> Run reports a
// structured action without mutating) and asks the user only when an install
// would actually happen.
func (s *Server) toolCatalogEnsurePermission(ctx context.Context, raw json.RawMessage) permission.Decision {
	var in struct {
		Name  string `json:"name"`
		Force bool   `json:"force"`
	}
	_ = json.Unmarshal(raw, &in)
	name := strings.TrimSpace(in.Name)
	if !s.toolCatalogEnabled() {
		return permission.Denied("Tool Catalog 未启用")
	}
	if name == "" {
		return permission.Denied("缺少工具名称 name")
	}
	if !in.Force {
		if _, ok := s.toolCatalogLookupPath(ctx, name); ok {
			return permission.Allowed()
		}
	}
	st, err := s.toolCatalog().Status(ctx, name)
	if err != nil {
		// Unknown/broken catalog entry: Run returns a structured error or
		// not_installable without touching the filesystem.
		return permission.Allowed()
	}
	if st.Installed && !in.Force {
		return permission.Allowed()
	}
	if !st.Installable || !s.toolCatalogAgentInstallEnabled() {
		return permission.Allowed()
	}
	return permission.AskUser("通过 Tool Catalog 安装工具 " + name + "？")
}

func (s *Server) toolCatalogEnsureTool() actool.CoreTool {
	nextHint := "Catalog 未收录或当前不可安装；可继续用 Bash 自行下载/构建，完成后用 tool_register 注册（或用 tool_env_add_path 把所在目录加入 PATH）。Catalog 不是白名单。"
	return actool.Build(actool.Spec{
		Name:        "tool_catalog_ensure",
		Description: "Agent 发现工具缺失后的快速补齐：先查 PATH 与已注册工具，再查 Tool Catalog；已可用返回 already_available；不可安装返回 not_installable 并提示用 Bash 自行下载/构建后 tool_register；Agent 安装未启用返回 not_allowed；可安装且已启用时安装并校验。Catalog 不是白名单，不限制 Agent 自行下载或构建。",
		Schema: objSchema(map[string]any{
			"name":  strParam("工具名称，例如 nuclei"),
			"force": map[string]any{"type": "boolean", "description": "强制重新安装/重建，默认 false"},
		}, "name"),
		Permissions: func(ctx context.Context, raw json.RawMessage, _ permission.Context) permission.Decision {
			return s.toolCatalogEnsurePermission(ctx, raw)
		},
		Run: func(ctx context.Context, raw json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				Name  string `json:"name"`
				Force bool   `json:"force"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("参数格式错误: " + err.Error()), nil
			}
			name := strings.TrimSpace(in.Name)
			if name == "" {
				return actool.Errorf("name 为必填"), nil
			}
			if !s.toolCatalogEnabled() {
				return actool.Errorf("Tool Catalog 未启用"), nil
			}
			// 1) Already available through PATH/registry/platform tool dirs,
			// unless force asks for a catalog reinstall/rebuild.
			if !in.Force {
				if path, ok := s.toolCatalogLookupPath(ctx, name); ok {
					payload := map[string]any{"action": "already_available", "name": name, "path": path}
					if st, err := s.toolCatalog().Status(ctx, name); err == nil {
						payload["status"] = st
					}
					return jsonResult(payload)
				}
			}
			// 2) Catalog lookup.
			st, err := s.toolCatalog().Status(ctx, name)
			if err != nil {
				if errors.Is(err, toolcatalog.ErrNotFound) {
					return jsonResult(map[string]any{
						"action": "not_installable",
						"name":   name,
						"detail": err.Error(),
						"hint":   nextHint,
						"next":   nextHint,
					})
				}
				return actool.Errorf("读取 Tool Catalog 失败: " + err.Error()), nil
			}
			if st.Installed && !in.Force {
				payload := map[string]any{"action": "already_available", "name": name, "status": st}
				if st.Executable != "" {
					payload["path"] = st.Executable
				}
				return jsonResult(payload)
			}
			if !st.Installable {
				return jsonResult(map[string]any{
					"action": "not_installable",
					"name":   name,
					"status": st,
					"hint":   nextHint,
					"next":   nextHint,
				})
			}
			if !s.toolCatalogAgentInstallEnabled() {
				return jsonResult(map[string]any{
					"action": "not_allowed",
					"name":   name,
					"status": st,
					"hint":   "Agent 触发 Tool Catalog 安装未启用（GHOUL_TOOL_CATALOG_AGENT_INSTALL=off）；可请用户在宿主环境页安装，或继续用 Bash 自行下载/构建 + tool_register。",
					"next":   "bash_or_user_install",
				})
			}
			// 3) Install + verify. Permission was requested through AskUser
			// before this Run (see toolCatalogEnsurePermission).
			installed, err := s.toolCatalog().Install(ctx, name, in.Force)
			if err != nil {
				return actool.Errorf("安装失败: " + err.Error()), nil
			}
			verified, verifyErr := s.toolCatalog().Verify(ctx, name)
			result := map[string]any{
				"action":       "installed",
				"name":         name,
				"status":       installed,
				"verified":     verifyErr == nil && verified.Installed && verified.State == toolcatalog.StateInstalled,
				"verification": verified,
			}
			if verifyErr != nil {
				result["error"] = verifyErr.Error()
			} else if verified.State != toolcatalog.StateInstalled {
				result["error"] = verified.Detail
			}
			return jsonResult(result)
		},
	})
}
