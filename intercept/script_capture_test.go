// Ported from RuoJi6/ARTEX@c556195 intercept/review_context_test.go（P17 脚本快照用例）
package intercept

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewInputCapturesCompleteScript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cleanup.py")
	content := "import os\nos.remove('/srv/production/orders.csv')\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := BuildReviewInput(WithReviewWorkingDirectory(t.Context(), dir), "Bash", json.RawMessage(`{"command":"python3 ./cleanup.py"}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.Version != 5 || in.ScriptCaptureStatus != "complete" || len(in.Scripts) != 1 || in.Scripts[0].Path != path || in.Scripts[0].Source != "file" || in.Scripts[0].Content != content || in.Scripts[0].SHA256 == "" || in.Scripts[0].Truncated {
		t.Fatalf("script snapshot missing: %+v", in)
	}
}

func TestReviewInputDoesNotTreatShellTestAsScript(t *testing.T) {
	command := `echo "PWD=$(pwd)"; ls -la /app/data/sessions/conv-473 2>&1 | head -50; if [ -n "${TOKEN:-}" ]; then echo "TOKEN is set"; else echo "TOKEN not set"; fi; env | grep -iE 'token|proxy|traffic|target|10\\.211' | sed 's/=.*/=<redacted>/'`
	args, _ := json.Marshal(map[string]string{"command": command})
	in, err := BuildReviewInput(WithReviewWorkingDirectory(t.Context(), "/tmp"), "Bash", args)
	if err != nil {
		t.Fatal(err)
	}
	if in.ScriptCaptureStatus != "not_applicable" || len(in.Scripts) != 0 {
		t.Fatalf("plain shell command was misclassified as script: status=%q scripts=%+v", in.ScriptCaptureStatus, in.Scripts)
	}
}

func TestReviewInputShellCommandCombinations(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "check.py"), []byte("print('ok')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, command, status string
	}{
		{name: "plain", command: "pwd", status: "not_applicable"},
		{name: "pipeline", command: "env | grep TOKEN | sed 's/=.*/redacted/'", status: "not_applicable"},
		{name: "substitution", command: "echo $(pwd)", status: "not_applicable"},
		{name: "conditional", command: `if [ -n "${TOKEN:-}" ]; then echo set; fi`, status: "not_applicable"},
		{name: "shell_inline", command: `bash -c 'echo safe; printf ok'`, status: "not_applicable"},
		{name: "python_inline", command: `python3 -c 'print(1)'`, status: "not_applicable"},
		{name: "stdin_script", command: "python3 -", status: "incomplete"},
		{name: "source_missing", command: ". ./missing.sh", status: "incomplete"},
		{name: "wrapped_script", command: "timeout 5 env MODE=test bash ./missing.sh", status: "incomplete"},
		{name: "dynamic_entry", command: `${RUNNER} ./check.py`, status: "incomplete"},
		{name: "redirect", command: "echo safe > output.txt", status: "not_applicable"},
		{name: "script", command: "python3 ./check.py", status: "complete"},
		{name: "missing_script", command: "bash ./missing.sh", status: "incomplete"},
		{name: "dynamic_script", command: `python3 "$SCRIPT_PATH"`, status: "incomplete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args, _ := json.Marshal(map[string]string{"command": tc.command})
			in, err := BuildReviewInput(WithReviewWorkingDirectory(t.Context(), dir), "Bash", args)
			if err != nil {
				t.Fatal(err)
			}
			if in.ScriptCaptureStatus != tc.status {
				t.Fatalf("status=%q want %q scripts=%+v", in.ScriptCaptureStatus, tc.status, in.Scripts)
			}
		})
	}
}

func TestIncompleteScriptPolicy(t *testing.T) {
	// 本仓策略固定为「不完整快照强制转人工」，没有可配置的 model 放行档：
	// 只看到半截脚本时 allow 一律升格为 ask，deny/ask 原样保留。
	incomplete := ReviewInput{ScriptCaptureStatus: "incomplete"}
	for _, tc := range []struct {
		name, status, action, wantAction string
	}{
		{name: "incomplete allow escalates", status: "incomplete", action: "allow", wantAction: "ask"},
		{name: "incomplete deny remains deny", status: "incomplete", action: "deny", wantAction: "deny"},
		{name: "incomplete ask remains ask", status: "incomplete", action: "ask", wantAction: "ask"},
		{name: "complete allow remains allow", status: "complete", action: "allow", wantAction: "allow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := incomplete
			input.ScriptCaptureStatus = tc.status
			got := applyIncompleteScriptPolicy(input, Decision{Action: tc.action})
			if got.Action != tc.wantAction {
				t.Fatalf("action=%q want %q", got.Action, tc.wantAction)
			}
			if tc.wantAction == "ask" && tc.action == "allow" && got.Message == "" {
				t.Fatal("escalated decision must carry an explanation")
			}
		})
	}
}

func TestReviewInputResolvesCdAndSourceScript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "login.sh")
	if err := os.WriteFile(path, []byte("TOKEN=$(curl https://example.test/login)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	command := "cd " + dir + " && source login.sh"
	args, _ := json.Marshal(map[string]string{"command": command})
	in, err := BuildReviewInput(WithReviewWorkingDirectory(t.Context(), "/tmp/other"), "Bash", args)
	if err != nil {
		t.Fatal(err)
	}
	if in.ScriptCaptureStatus != "complete" || len(in.Scripts) != 1 || in.Scripts[0].Path != path || !strings.Contains(in.Scripts[0].Content, "TOKEN") {
		t.Fatalf("cd/source script was not captured: %+v", in)
	}
}

func TestReviewInputMarksMissingScriptIncomplete(t *testing.T) {
	dir := t.TempDir()
	in, err := BuildReviewInput(WithReviewWorkingDirectory(t.Context(), dir), "Bash", json.RawMessage(`{"command":"bash ./missing.sh"}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.ScriptCaptureStatus != "incomplete" || len(in.Scripts) != 1 || in.Scripts[0].ReadError == "" {
		t.Fatalf("missing script not recorded: %+v", in)
	}
}

func TestReviewInputMarksDynamicScriptPathIncomplete(t *testing.T) {
	in, err := BuildReviewInput(WithReviewWorkingDirectory(t.Context(), t.TempDir()), "Bash", json.RawMessage(`{"command":"python3 \"$SCRIPT_PATH\""}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.ScriptCaptureStatus != "incomplete" || len(in.Scripts) != 1 || in.Scripts[0].ReadError == "" {
		t.Fatalf("dynamic script path was treated as safe: %+v", in)
	}
}

func TestReviewInputMarksOversizedScriptIncomplete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "large.sh")
	if err := os.WriteFile(path, []byte(strings.Repeat("echo x\n", maxReviewScriptBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := BuildReviewInput(WithReviewWorkingDirectory(t.Context(), dir), "Bash", json.RawMessage(`{"command":"./large.sh"}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.ScriptCaptureStatus != "incomplete" || len(in.Scripts) != 1 || !in.Scripts[0].Truncated || in.Scripts[0].Content != "" {
		t.Fatalf("oversized script not bounded: %+v", in.Scripts)
	}
}
