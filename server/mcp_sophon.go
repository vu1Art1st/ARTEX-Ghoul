package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// mcpTestConnection tests one configured MCP server, persists its runtime state
// (status/last_error/tool_count) and refreshes the cached tool list on success.
// Connection failures return 200 with ok=false so the UI can show the reason
// inline without treating it as a browser/API error.
func (s *Server) mcpTestConnection(w http.ResponseWriter, r *http.Request) {
	pg := s.m.pg
	if pg == nil {
		writeErr(w, 503, "数据库未就绪")
		return
	}
	id, _ := pathInt(r, "id")
	all, err := pg.ListMCP()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var target *db.MCPServer
	for _, m := range all {
		if m.ID == id {
			target = m
			break
		}
	}
	if target == nil {
		writeErr(w, 404, "MCP 不存在")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	cl, err := connectMCP(ctx, target)
	if err != nil {
		_ = pg.UpdateMCPStatus(ctx, target.ID, "error", err.Error(), 0)
		writeJSON(w, 200, map[string]any{"ok": false, "status": "error", "last_error": err.Error(), "tool_count": 0})
		return
	}
	defer cl.Close()
	ts, err := cl.Tools(ctx)
	if err != nil {
		_ = pg.UpdateMCPStatus(ctx, target.ID, "error", err.Error(), 0)
		writeJSON(w, 200, map[string]any{"ok": false, "status": "error", "last_error": err.Error(), "tool_count": 0})
		return
	}
	tools := make([]db.MCPTool, 0, len(ts))
	for _, t := range ts {
		item := db.MCPTool{Name: t.Name(), Description: t.Description()}
		if schema := t.InputSchema(); len(schema) > 0 {
			if raw, mErr := json.Marshal(schema); mErr == nil {
				item.Schema = raw
			}
		}
		tools = append(tools, item)
	}
	if err := pg.SaveMCPTools(target.ID, tools); err != nil {
		writeErr(w, 500, "工具缓存写入失败: "+err.Error())
		return
	}
	if err := pg.UpdateMCPStatus(ctx, target.ID, "connected", "", len(tools)); err != nil {
		writeErr(w, 500, "状态写入失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "status": "connected", "last_error": "", "tool_count": len(tools), "tools": tools})
}

func (s *Server) pgMCPToolSettings(w http.ResponseWriter, r *http.Request) {
	pg := s.m.pg
	if pg == nil {
		writeErr(w, 503, "数据库未就绪")
		return
	}
	items, err := pg.ListMCPToolSettings(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if items == nil {
		items = []db.MCPToolSetting{}
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) pgSaveMCPToolSettings(w http.ResponseWriter, r *http.Request) {
	pg := s.m.pg
	if pg == nil {
		writeErr(w, 503, "数据库未就绪")
		return
	}
	var req struct {
		Items []db.MCPToolSetting `json:"items"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if len(req.Items) == 0 || len(req.Items) > 500 {
		writeErr(w, 400, "一次需提交 1-500 个工具开关")
		return
	}
	clean := make([]db.MCPToolSetting, 0, len(req.Items))
	for _, it := range req.Items {
		it.ServerName = strings.TrimSpace(it.ServerName)
		it.ToolName = strings.TrimSpace(it.ToolName)
		if it.ServerName == "" || it.ToolName == "" || len(it.ServerName) > 200 || len(it.ToolName) > 300 {
			writeErr(w, 400, "server_name/tool_name 不能为空且不能过长")
			return
		}
		clean = append(clean, it)
	}
	if err := pg.UpsertMCPToolSettings(r.Context(), clean); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "updated": len(clean)})
}

// mcpToolInventory is a read-only unified inventory: built-in tools, host tools
// (traffic/orchestration/platform/custom/YAML/catalog/registry/session/tunnel),
// and cached external MCP tools.
func (s *Server) mcpToolInventory(w http.ResponseWriter, r *http.Request) {
	pg := s.m.pg
	type item struct {
		Name        string `json:"name"`
		Source      string `json:"source"`
		Server      string `json:"server,omitempty"`
		Description string `json:"description,omitempty"`
		Deferred    bool   `json:"deferred,omitempty"`
		Enabled     bool   `json:"enabled"`
	}
	seen := map[string]bool{}
	out := []item{}
	add := func(it item) {
		if it.Name == "" || seen[it.Name] {
			return
		}
		seen[it.Name] = true
		out = append(out, it)
	}
	for _, seed := range agent.BuiltinToolSeeds() {
		add(item{Name: seed.Key, Source: "builtin", Description: seed.Desc, Enabled: true})
	}
	{
		if ht, deferred := s.hostTools(); len(ht) > 0 {
			deferredNames := map[string]bool{}
			if s.m != nil && pg != nil {
				if rows, err := pg.ListCustomTools(); err == nil {
					for _, t := range rows {
						if t.Deferred {
							deferredNames[t.Key] = true
						}
					}
				}
			}
			for _, t := range ht {
				add(item{Name: t.Name(), Source: "host", Description: t.Description(), Deferred: deferredNames[t.Name()] || deferred[t.Name()] != nil, Enabled: true})
			}
		}
	}
	servers := []map[string]any{}
	if pg != nil {
		if all, err := pg.ListMCP(); err == nil {
			for _, m := range all {
				servers = append(servers, map[string]any{"name": m.Name, "status": m.Status, "tool_count": m.ToolCount, "last_error": m.LastError, "enabled": m.Enabled})
				disabled, _ := pg.MCPDisabledToolSet(r.Context(), m.Name)
				tools, _ := pg.MCPToolsDetailed(m.ID)
				for _, t := range tools {
					full := "mcp__" + m.Name + "__" + t.Name
					add(item{Name: full, Source: "mcp", Server: m.Name, Description: t.Description, Enabled: !disabled[t.Name]})
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{"tools": out, "servers": servers})
}
