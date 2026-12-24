package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

// mcpRuntimeHook is installed by the server at startup; it returns the live
// MCP concurrency limits and the structuredContent passthrough switch. Keeping
// it as a package-level hook lets the package-level wireAgentAugment closure
// read settings without receiving a *Server.
var mcpRuntimeHook func() (perServer, total int, structured bool)

func currentMCPRuntime() (int, int, bool) {
	if mcpRuntimeHook == nil {
		return 0, 0, false
	}
	return mcpRuntimeHook()
}

// mcpGate bounds concurrent MCP tool calls per server and globally. A limit of 0
// means unlimited. Semaphores are rebuilt lazily when limits change while idle.
type mcpGate struct {
	mu         sync.Mutex
	perLimit   int
	totalLimit int
	per        map[string]chan struct{}
	total      chan struct{}
	active     int
}

var globalMCPGate = &mcpGate{per: map[string]chan struct{}{}}

func (g *mcpGate) acquire(ctx context.Context, server string) (func(), error) {
	perLimit, totalLimit, _ := currentMCPRuntime()
	for {
		g.mu.Lock()
		if perLimit != g.perLimit || totalLimit != g.totalLimit {
			if g.active == 0 {
				g.resetLocked(perLimit, totalLimit)
			} else {
				g.mu.Unlock()
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(10 * time.Millisecond):
				}
				perLimit, totalLimit, _ = currentMCPRuntime()
				continue
			}
		}
		if g.perLimit <= 0 && g.totalLimit <= 0 {
			g.mu.Unlock()
			return func() {}, nil
		}
		perCh := g.per[server]
		if g.perLimit > 0 && perCh == nil {
			perCh = make(chan struct{}, g.perLimit)
			g.per[server] = perCh
		}
		totalCh := g.total
		if g.totalLimit > 0 && totalCh == nil {
			totalCh = make(chan struct{}, g.totalLimit)
			g.total = totalCh
		}
		g.active++
		g.mu.Unlock()

		release := func() {
			g.mu.Lock()
			if g.active > 0 {
				g.active--
			}
			g.mu.Unlock()
		}
		if totalCh != nil {
			select {
			case totalCh <- struct{}{}:
			case <-ctx.Done():
				release()
				return nil, ctx.Err()
			}
		}
		if perCh != nil {
			select {
			case perCh <- struct{}{}:
			case <-ctx.Done():
				if totalCh != nil {
					<-totalCh
				}
				release()
				return nil, ctx.Err()
			}
		}
		return func() {
			if perCh != nil {
				<-perCh
			}
			if totalCh != nil {
				<-totalCh
			}
			release()
		}, nil
	}
}

func (g *mcpGate) resetLocked(perLimit, totalLimit int) {
	g.perLimit = perLimit
	g.totalLimit = totalLimit
	g.per = map[string]chan struct{}{}
	g.total = nil
	if totalLimit > 0 {
		g.total = make(chan struct{}, totalLimit)
	}
}

// limitedCoreTool wraps a CoreTool with the MCP concurrency gate.
type limitedCoreTool struct {
	actool.CoreTool
	server string
}

func (t *limitedCoreTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	release, err := globalMCPGate.acquire(ctx, t.server)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("MCP 并发上限等待超时（%s）：%v", t.server, err)), nil
	}
	defer release()
	return t.CoreTool.Call(ctx, in, tc)
}

// filterMCPToolsBySettings drops tools explicitly disabled in mcp_tool_settings.
func filterMCPToolsBySettings(ctx context.Context, pg *db.DB, serverName string, tools []actool.CoreTool) []actool.CoreTool {
	if pg == nil || len(tools) == 0 {
		return tools
	}
	disabled, err := pg.MCPDisabledToolSet(ctx, serverName)
	if err != nil || len(disabled) == 0 {
		return tools
	}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, t := range tools {
		name := t.Name()
		raw := strings.TrimPrefix(name, "mcp__"+serverName+"__")
		if disabled[name] || disabled[raw] {
			continue
		}
		out = append(out, t)
	}
	return out
}

func wrapMCPToolsWithLimit(serverName string, tools []actool.CoreTool) []actool.CoreTool {
	per, total, _ := currentMCPRuntime()
	if per <= 0 && total <= 0 {
		return tools
	}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, t := range tools {
		out = append(out, &limitedCoreTool{CoreTool: t, server: serverName})
	}
	return out
}
