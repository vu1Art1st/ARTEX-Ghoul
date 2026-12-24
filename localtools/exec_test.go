package localtools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeExecutable(t *testing.T, dir, name, content string) string {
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

func posParam(name string, pos int) Parameter {
	return Parameter{Name: name, Type: "string", Position: &pos, Format: "positional"}
}

func TestExecutorBasicCwd(t *testing.T) {
	root := t.TempDir()
	pwd := exec.Command("pwd")
	_ = pwd
	def := Definition{Name: "where", Command: "pwd"}
	ex := &Executor{WorkspaceRoot: root, WorkDir: filepath.Join("tasks", "7")}
	res, err := ex.Run(context.Background(), def, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut || res.Truncated || res.NoMatch {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantDir, err := filepath.EvalSymlinks(filepath.Join(root, "tasks", "7"))
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}
	if got := strings.TrimSpace(res.Output); got != wantDir {
		t.Fatalf("cwd = %q, want %q", got, wantDir)
	}
	if !strings.Contains(res.Command, "pwd") {
		t.Fatalf("command preview = %q", res.Command)
	}
}

func TestExecutorWorkspaceBoundary(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	def := Definition{Name: "where", Command: "pwd"}

	t.Run("outside absolute path", func(t *testing.T) {
		ex := &Executor{WorkspaceRoot: root, WorkDir: outside}
		if _, err := ex.Run(context.Background(), def, nil); err == nil || !strings.Contains(err.Error(), "超出") {
			t.Fatalf("error = %v, want workspace boundary rejection", err)
		}
	})
	t.Run("dotdot traversal", func(t *testing.T) {
		ex := &Executor{WorkspaceRoot: root, WorkDir: filepath.Join(root, "..", filepath.Base(outside))}
		if _, err := ex.Run(context.Background(), def, nil); err == nil || !strings.Contains(err.Error(), "超出") {
			t.Fatalf("error = %v, want workspace boundary rejection", err)
		}
	})
	t.Run("symlink escape", func(t *testing.T) {
		link := filepath.Join(root, "escape-link")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		ex := &Executor{WorkspaceRoot: root, WorkDir: "escape-link"}
		if _, err := ex.Run(context.Background(), def, nil); err == nil || !strings.Contains(err.Error(), "超出") {
			t.Fatalf("error = %v, want symlink escape rejection", err)
		}
	})
	t.Run("symlink inside root allowed", func(t *testing.T) {
		target := filepath.Join(root, "real")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "alias")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		ex := &Executor{WorkspaceRoot: root, WorkDir: "alias"}
		res, err := ex.Run(context.Background(), def, nil)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if strings.TrimSpace(res.Output) != target {
			t.Fatalf("cwd = %q, want %q", strings.TrimSpace(res.Output), target)
		}
	})
	t.Run("both empty errors", func(t *testing.T) {
		ex := &Executor{}
		if _, err := ex.Run(context.Background(), def, nil); err == nil || !strings.Contains(err.Error(), "工作目录") {
			t.Fatalf("error = %v, want missing workdir error", err)
		}
	})
}

func TestExecutorDoesNotInterpretShellMetacharacters(t *testing.T) {
	if _, err := exec.LookPath("printf"); err != nil {
		t.Skip("printf binary unavailable")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(work, "pwned")
	def := Definition{
		Name:    "probe",
		Command: "printf",
		Args:    []string{"%s\n"},
		Parameters: []Parameter{
			posParam("target", 0),
			{Name: "additional_args", Type: "string", Format: "positional"},
		},
	}
	payload := "$(touch " + marker + ") ; touch " + marker + " `id` | cat > " + marker
	additional := "\"two words\" \"quoted arg\" \"$(touch " + marker + ")\" ; touch " + marker + " `id` ,"
	ex := &Executor{WorkspaceRoot: root, WorkDir: work}
	res, err := ex.Run(context.Background(), def, map[string]any{
		"target":          payload,
		"additional_args": additional,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("marker exists after run (stat=%v); shell metacharacters were interpreted", statErr)
	}
	lines := strings.Split(strings.TrimRight(res.Output, "\n"), "\n")
	want := []string{payload, "two words", "quoted arg", "$(touch " + marker + ")", ";", "touch", marker, "`id`", ","}
	if len(lines) != len(want) {
		t.Fatalf("output lines = %#v, want %#v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("line %d = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestExecutorEnvWhitelistAndPathExtra(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(t.TempDir(), "bin")
	script := strings.Join([]string{
		"#!/bin/sh",
		`printf 'HOME=%s\nTMPDIR=%s\nTOOL=%s\nRUN=%s\nSECRET=%s\n' "$HOME" "$TMPDIR" "$YAML_TOOL_ENV" "$YAML_RUN_ENV" "$GHOUL_YAML_TEST_SECRET"`,
	}, "\n") + "\n"
	writeExecutable(t, binDir, "yaml-env-probe", script)

	t.Setenv("GHOUL_YAML_TEST_SECRET", "host-secret-must-not-leak")
	def := Definition{
		Name:        "envprobe",
		Command:     "yaml-env-probe",
		Environment: map[string]string{"YAML_TOOL_ENV": "from-tool"},
	}
	ex := &Executor{
		WorkspaceRoot: root,
		WorkDir:       work,
		Env:           []string{"YAML_RUN_ENV=from-run", "YAML_TOOL_ENV=from-run-shadowed"},
		PathExtra:     []string{binDir, "../relative", filepath.Join(binDir, "missing")},
	}
	res, err := ex.Run(context.Background(), def, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, want := range []string{
		"HOME=" + work,
		"TMPDIR=" + filepath.Join(work, ".tmp"),
		"TOOL=from-tool",
		"RUN=from-run",
		"SECRET=\n",
	} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output missing %q:\n%s", want, res.Output)
		}
	}
	if strings.Contains(res.Output, "host-secret-must-not-leak") {
		t.Fatalf("host environment leaked into child: %s", res.Output)
	}
	if info, err := os.Stat(filepath.Join(work, ".tmp")); err != nil || !info.IsDir() {
		t.Fatalf("workspace .tmp dir missing: %v", err)
	}
}

func TestExecutorTimeout(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("sleep binary unavailable")
	}
	root := t.TempDir()
	def := Definition{Name: "slow", Command: "sleep", Args: []string{"5"}, TimeoutSeconds: 1}
	ex := &Executor{Timeout: 10 * time.Second, WorkspaceRoot: root}
	start := time.Now()
	res, err := ex.Run(context.Background(), def, nil)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("error = %v, want timeout", err)
	}
	if res == nil || !res.TimedOut || res.ExitCode != -1 {
		t.Fatalf("result = %+v, want TimedOut with exit -1", res)
	}
	if elapsed < 800*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("elapsed = %s, want about 1s (definition timeout)", elapsed)
	}

	// The executor-wide Timeout can tighten a longer definition timeout.
	defLong := Definition{Name: "slow2", Command: "sleep", Args: []string{"5"}, TimeoutSeconds: 5}
	exShort := &Executor{Timeout: 300 * time.Millisecond, WorkspaceRoot: root}
	start = time.Now()
	res, err = exShort.Run(context.Background(), defLong, nil)
	elapsed = time.Since(start)
	if err == nil || res == nil || !res.TimedOut {
		t.Fatalf("short timeout result = %+v, err = %v", res, err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("elapsed = %s, want executor timeout to tighten to 300ms", elapsed)
	}
}

func TestExecutorOutputCapAndExitCodes(t *testing.T) {
	root := t.TempDir()
	bigOut := Definition{
		Name:    "bigout",
		Command: "sh",
		Args:    []string{"-c", "i=0; while [ $i -lt 100 ]; do printf '0123456789'; i=$((i+1)); done"},
	}
	ex := &Executor{WorkspaceRoot: root, MaxOutputBytes: 64}
	res, err := ex.Run(context.Background(), bigOut, nil)
	if err != nil {
		t.Fatalf("Run big output: %v", err)
	}
	if !res.Truncated {
		t.Fatalf("expected truncated result: %+v", res)
	}
	if !strings.HasPrefix(res.Output, strings.Repeat("0123456789", 6)+"0123") {
		t.Fatalf("truncated output prefix = %q", res.Output)
	}
	if !strings.Contains(res.Output, "已截断") {
		t.Fatalf("truncation note missing: %q", res.Output)
	}

	exit3 := Definition{Name: "exit3", Command: "sh", Args: []string{"-c", "printf oops; exit 3"}}
	res, err = ex.Run(context.Background(), exit3, nil)
	if err == nil || res == nil || res.ExitCode != 3 {
		t.Fatalf("disallowed exit: res=%+v err=%v", res, err)
	}
	if res.Output != "oops" {
		t.Fatalf("output = %q, want oops", res.Output)
	}
	if !strings.Contains(err.Error(), "退出码 3") {
		t.Fatalf("error = %v, want exit code mention", err)
	}

	exit3Allowed := exit3
	exit3Allowed.AllowedExitCodes = []int{0, 3}
	res, err = ex.Run(context.Background(), exit3Allowed, nil)
	if err != nil {
		t.Fatalf("allowed exit code error = %v", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("exit code = %d, want 3", res.ExitCode)
	}

	missing := Definition{Name: "missing", Command: "ghoul-no-such-binary-xyz"}
	if res, err := ex.Run(context.Background(), missing, nil); err == nil || res != nil {
		t.Fatalf("missing binary: res=%+v err=%v, want start error", res, err)
	} else if !strings.Contains(err.Error(), "未找到") && !strings.Contains(err.Error(), "失败") {
		t.Fatalf("missing binary error = %v", err)
	}
}

func TestExecutorGrepNoMatch(t *testing.T) {
	if _, err := exec.LookPath("grep"); err != nil {
		t.Skip("grep binary unavailable")
	}
	root := t.TempDir()
	data := filepath.Join(root, "data.txt")
	if err := os.WriteFile(data, []byte("nothing here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := &Executor{WorkspaceRoot: root}
	grepDef := Definition{Name: "grep-like", Command: "grep", Args: []string{"needle", "data.txt"}}
	res, err := ex.Run(context.Background(), grepDef, nil)
	if err != nil {
		t.Fatalf("grep no-match should not error: %v", err)
	}
	if !res.NoMatch || res.ExitCode != 1 {
		t.Fatalf("grep no-match result = %+v", res)
	}

	if err := os.WriteFile(data, []byte("a needle here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = ex.Run(context.Background(), grepDef, nil)
	if err != nil {
		t.Fatalf("grep match: %v", err)
	}
	if res.NoMatch || res.ExitCode != 0 || !strings.Contains(res.Output, "a needle here") {
		t.Fatalf("grep match result = %+v", res)
	}

	if _, err := exec.LookPath("rg"); err == nil {
		if err := os.WriteFile(data, []byte("nothing here\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rgDef := Definition{Name: "rg-like", Command: "rg", Args: []string{"needle", "data.txt"}}
		res, err := ex.Run(context.Background(), rgDef, nil)
		if err != nil || res == nil || !res.NoMatch {
			t.Fatalf("rg no-match: res=%+v err=%v", res, err)
		}
	}

	// exec: grep/rg exit 1 is a no-match for a shell command, but other exit 1
	// failures and grep errors stay errors.
	execDef := mustDefs(t)["exec"]
	if err := os.WriteFile(data, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = ex.Run(context.Background(), execDef, map[string]any{"command": "grep missing data.txt"})
	if err != nil || res == nil || !res.NoMatch || res.ExitCode != 1 {
		t.Fatalf("exec grep no-match: res=%+v err=%v", res, err)
	}
	res, err = ex.Run(context.Background(), execDef, map[string]any{"command": "false"})
	if err == nil || res == nil || res.NoMatch || res.ExitCode != 1 {
		t.Fatalf("exec false: res=%+v err=%v, want plain exit 1 error", res, err)
	}
	res, err = ex.Run(context.Background(), execDef, map[string]any{"command": "grep missing no-such-file-xyz"})
	if err == nil || res == nil || res.NoMatch || res.ExitCode != 2 {
		t.Fatalf("exec grep error: res=%+v err=%v, want exit 2 error", res, err)
	}
}

func TestExecutorNmapScanTypeReplacesDefaults(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(t.TempDir(), "bin")
	writeExecutable(t, binDir, "nmap", "#!/bin/sh\nprintf '%s\\n' \"$@\"\n")
	ex := &Executor{WorkspaceRoot: root, PathExtra: []string{binDir}}
	nmapDef := mustDefs(t)["nmap"]
	res, err := ex.Run(context.Background(), nmapDef, map[string]any{"target": "10.0.0.1", "scan_type": "-sU -Pn"})
	if err != nil {
		t.Fatalf("Run nmap scan_type: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(res.Output), "\n")
	want := []string{"-sU", "-Pn", "10.0.0.1"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("scan_type argv = %v, want %v", lines, want)
	}
	res, err = ex.Run(context.Background(), nmapDef, map[string]any{"target": "10.0.0.1"})
	if err != nil {
		t.Fatalf("Run nmap defaults: %v", err)
	}
	lines = strings.Split(strings.TrimSpace(res.Output), "\n")
	want = []string{"-sT", "-sV", "-sC", "10.0.0.1"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("default argv = %v, want %v", lines, want)
	}
}

func TestExecutorExecShellAndSafetyFloor(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	execDef := mustDefs(t)["exec"]
	ex := &Executor{WorkspaceRoot: root, WorkDir: work}

	res, err := ex.Run(context.Background(), execDef, map[string]any{"command": `printf '0=%s\n' "$0"`})
	if err != nil {
		t.Fatalf("exec sh: %v", err)
	}
	if strings.TrimSpace(res.Output) != "0=sh" {
		t.Fatalf("sh output = %q", res.Output)
	}
	if _, err := exec.LookPath("bash"); err == nil {
		res, err = ex.Run(context.Background(), execDef, map[string]any{"command": `printf '0=%s\n' "$0"`, "shell": "bash"})
		if err != nil {
			t.Fatalf("exec bash: %v", err)
		}
		if strings.TrimSpace(res.Output) != "0=bash" {
			t.Fatalf("bash output = %q", res.Output)
		}
	}
	// workdir is forced to the session workspace even when the input supplies one.
	res, err = ex.Run(context.Background(), execDef, map[string]any{"command": "pwd", "workdir": "/etc"})
	if err != nil {
		t.Fatalf("exec pwd: %v", err)
	}
	if got := strings.TrimSpace(res.Output); got != work {
		t.Fatalf("exec cwd = %q, want %q (workdir must be forced)", got, work)
	}
	if _, err := ex.Run(context.Background(), execDef, map[string]any{"command": "id", "shell": "zsh"}); err == nil || !strings.Contains(err.Error(), "允许范围") {
		t.Fatalf("invalid shell error = %v", err)
	}

	// The catastrophic floor is enforced inside the executor too. A fake rm on
	// PATH proves the command never starts.
	binDir := filepath.Join(t.TempDir(), "bin")
	fakeRan := filepath.Join(root, "fake-rm-ran")
	writeExecutable(t, binDir, "rm", "#!/bin/sh\ntouch "+fakeRan+"\necho FAKE_RM_RAN\n")
	exSafe := &Executor{WorkspaceRoot: root, WorkDir: work, PathExtra: []string{binDir}}
	res, err = exSafe.Run(context.Background(), execDef, map[string]any{"command": "rm -rf /"})
	if err == nil || res != nil {
		t.Fatalf("catastrophic command: res=%+v err=%v, want rejection before start", res, err)
	}
	if _, statErr := os.Stat(fakeRan); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("fake rm ran despite safety floor (stat=%v)", statErr)
	}
}

func TestValidExtraPaths(t *testing.T) {
	base := t.TempDir()
	a := filepath.Join(base, "a")
	b := filepath.Join(base, "b")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := ValidExtraPaths([]string{a, a, b, "../relative", "relative", filepath.Join(base, "missing"), "/"})
	if len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("ValidExtraPaths = %v, want [%s %s]", got, a, b)
	}
}
