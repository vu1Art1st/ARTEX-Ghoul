// 本仓为 P13（运行期临时目录隔离）补充的用例（非源文件直搬）：
// 覆盖 agent 侧 isolateRunTools 的目录切换与关闭路径。
package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

// Covers the P13 wiring ported from RuoJi6/ARTEX@c556195 (isolated TMPDIR and
// file tools confined to the run root).
func TestIsolateRunTools(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "i3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "i3", "note.txt"), []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	tools, tmpDir, bashEnv := isolateRunTools([]actool.CoreTool{actool.NewRead()}, root, "i3", []string{"A=1"})
	if tmpDir != filepath.Join(root, ".tmp") {
		t.Fatalf("tmpDir = %q", tmpDir)
	}
	if _, err := os.Stat(tmpDir); err != nil {
		t.Fatalf("tmp dir not created: %v", err)
	}
	joined := strings.Join(bashEnv, "\n")
	for _, want := range []string{"A=1", "TMPDIR=" + tmpDir, "TMP=" + tmpDir} {
		if !strings.Contains(joined, want) {
			t.Errorf("bashEnv missing %q: %v", want, bashEnv)
		}
	}

	read := tools[0]
	res, err := read.Call(t.Context(), mustJSON(t, map[string]string{"file_path": "note.txt"}), &actool.ToolContext{})
	if err != nil {
		t.Fatal(err)
	}
	if text := resultText(res); !strings.Contains(text, "inside") {
		t.Fatalf("relative read did not resolve into the intent dir: %q", text)
	}
	res, _ = read.Call(t.Context(), mustJSON(t, map[string]string{"file_path": outside}), &actool.ToolContext{})
	if text := resultText(res); !strings.Contains(text, "outside task workspace") {
		t.Fatalf("read outside the run root must be refused, got %q", text)
	}
}

func TestIsolateRunToolsDisabled(t *testing.T) {
	t.Setenv("GHOUL_TASK_TMP", "off")
	root := t.TempDir()
	tools, tmpDir, bashEnv := isolateRunTools([]actool.CoreTool{actool.NewRead()}, root, "", []string{"A=1"})
	if tmpDir != "" {
		t.Fatalf("tmpDir should be empty when disabled, got %q", tmpDir)
	}
	if len(bashEnv) != 1 || bashEnv[0] != "A=1" {
		t.Fatalf("bashEnv should be untouched, got %v", bashEnv)
	}
	if tools[0].Name() != "Read" {
		t.Fatalf("tool should be unwrapped, got %q", tools[0].Name())
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func resultText(res actool.Result) string {
	var sb strings.Builder
	for _, c := range res.Content {
		sb.WriteString(c.Text)
	}
	return sb.String()
}
