package mcphttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestStructuredContentPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fixture", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "echo", "description": "echo", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "hello"}}, "structuredContent": map[string]any{"answer": 42}}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer srv.Close()
	cl, err := New(context.Background(), "srv", srv.URL, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	tools, err := cl.Tools(context.Background())
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools=%v err=%v", tools, err)
	}
	call := func() string {
		res, err := tools[0].Call(context.Background(), json.RawMessage(`{}`), &actool.ToolContext{WorkingDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		return res.Flatten()
	}
	old := StructuredContentHook
	defer func() { StructuredContentHook = old }()
	StructuredContentHook = nil
	plain := call()
	if plain != "hello" {
		t.Fatalf("plain output changed: %q", plain)
	}
	StructuredContentHook = func() bool { return true }
	enriched := call()
	if !strings.Contains(enriched, "hello") || !strings.Contains(enriched, "[structured_content]") || !strings.Contains(enriched, `"answer":42`) {
		t.Fatalf("structured output = %q", enriched)
	}
}
