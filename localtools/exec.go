package localtools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Autumn-27/artex/internal/toolguard"
)

const (
	// DefaultTimeout is the executor-wide upper bound used when Executor.Timeout
	// is unset. Definition-level timeout_seconds may only tighten it.
	DefaultTimeout = 900 * time.Second
	// DefaultMaxOutputBytes caps captured combined stdout+stderr.
	DefaultMaxOutputBytes = 256 * 1024
	// maxCommandPreviewRunes bounds the command preview stored in Result.Command.
	maxCommandPreviewRunes = 500
)

// Result is the outcome of one tool execution.
type Result struct {
	Command   string // bounded preview of the argv that ran
	ExitCode  int
	Output    string // combined stdout+stderr (bounded; includes a truncation note)
	TimedOut  bool
	Truncated bool
	NoMatch   bool // grep/rg exit 1 treated as a successful no-match
}

// Executor runs a YAML tool definition with a guarded subprocess: workspace
// pinned cwd, whitelisted environment, bounded output, process-group cleanup,
// and a timeout that the definition can only tighten.
type Executor struct {
	Timeout        time.Duration // global upper bound; <=0 means DefaultTimeout
	MaxOutputBytes int           // <=0 means DefaultMaxOutputBytes
	WorkspaceRoot  string        // when set, WorkDir must resolve inside it

	// WorkDir is the requested working directory for this call. Empty uses
	// WorkspaceRoot (or errors when both are empty).
	WorkDir string
	// Env holds extra KEY=VALUE pairs (session/runtime env) merged over the
	// whitelisted host environment. Definition environment wins over Env.
	Env []string
	// PathExtra holds directories prepended to PATH for both executable lookup
	// and the child environment. Invalid/relative entries are ignored.
	PathExtra []string
}

// Run maps input to argv and executes the tool. A nil error means the command
// exited with an allowed code (or grep/rg exit 1 no-match). On failure the
// returned Result is still populated when the process was started.
func (e *Executor) Run(ctx context.Context, tool Definition, input map[string]any) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if input == nil {
		input = map[string]any{}
	}
	built, err := BuildArgs(tool, input)
	if err != nil {
		return nil, err
	}
	command := strings.TrimSpace(tool.Command)
	if command == "" {
		return nil, fmt.Errorf("工具 %s 未配置命令", tool.Name)
	}
	if tool.Name == ExecToolName {
		shell, err := resolveExecShell(tool, input)
		if err != nil {
			return nil, err
		}
		command = shell
		// Re-check the catastrophic-command floor here so a direct Call that
		// bypasses the permission pipeline still cannot run a blocked command.
		if raw, ok := input["command"].(string); ok {
			if msg, blocked := ExecSafetyCheck(raw); blocked {
				return nil, fmt.Errorf("命令被安全策略拒绝: %s", msg)
			}
		}
	}
	baseArgs := tool.Args
	if tool.Name == "nmap" {
		if raw, ok := input["scan_type"]; ok && raw != nil {
			if s, isStr := raw.(string); isStr && strings.TrimSpace(s) != "" {
				baseArgs = nil // scan_type replaces the definition defaults
			}
		}
	}
	full := make([]string, 0, len(baseArgs)+len(built))
	full = append(full, baseArgs...)
	full = append(full, built...)
	preview := commandPreview(command, full)

	workDir, err := e.resolveWorkDir()
	if err != nil {
		return nil, err
	}
	env, err := e.buildEnv(workDir, tool)
	if err != nil {
		return nil, err
	}
	resolved, err := resolveExecutable(command, env, workDir)
	if err != nil {
		return nil, fmt.Errorf("执行 %s 失败: %w", command, err)
	}

	timeout := e.resolveTimeout(tool)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command(resolved, full...)
	cmd.Args[0] = command
	cmd.Dir = workDir
	cmd.Env = env

	cfg := toolguard.FromEnv()
	cfg.MaxOutputBytes = e.maxOutputBytes()
	raw := toolguard.Run(runCtx, cfg, cmd)

	output := raw.Output
	truncated := raw.OutputTruncated
	if truncated {
		output += fmt.Sprintf("\n...(输出超过 %d 字节，已截断)", cfg.MaxOutputBytes)
	}
	result := &Result{
		Command:   preview,
		ExitCode:  raw.ExitCode,
		Output:    output,
		Truncated: truncated,
	}

	switch {
	case raw.TimedOut || errors.Is(runCtx.Err(), context.DeadlineExceeded):
		result.TimedOut = true
		result.ExitCode = -1
		return result, fmt.Errorf("工具执行超时（%s）", timeout)
	case raw.MemoryKilled:
		result.ExitCode = -1
		return result, fmt.Errorf("工具进程被资源保护终止: %s", toolguard.FormatMemoryKilled(raw.PeakMemoryBytes, raw.MemoryLimitBytes, raw.KilledByCgroup))
	case ctx.Err() != nil:
		result.ExitCode = -1
		return result, fmt.Errorf("工具执行已取消: %w", ctx.Err())
	case raw.Err == nil:
		return result, nil
	case raw.ExitCode >= 0:
		result.ExitCode = raw.ExitCode
		if isNoMatchExit(tool, input, raw.ExitCode, raw.Output) {
			result.NoMatch = true
			return result, nil
		}
		if allowedExitCode(tool, raw.ExitCode) {
			return result, nil
		}
		return result, fmt.Errorf("命令退出码 %d", raw.ExitCode)
	default:
		result.ExitCode = -1
		return result, fmt.Errorf("执行 %s 失败: %w", command, raw.Err)
	}
}

// resolveTimeout computes the effective timeout: the global bound, tightened by
// the definition timeout_seconds when that is shorter.
func (e *Executor) resolveTimeout(tool Definition) time.Duration {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if tool.TimeoutSeconds > 0 {
		if toolTimeout := time.Duration(tool.TimeoutSeconds) * time.Second; toolTimeout < timeout {
			timeout = toolTimeout
		}
	}
	return timeout
}

func (e *Executor) maxOutputBytes() int {
	if e.MaxOutputBytes > 0 {
		return e.MaxOutputBytes
	}
	return DefaultMaxOutputBytes
}

// resolveWorkDir resolves the child cwd and enforces the WorkspaceRoot boundary
// both lexically and after symlink resolution. A requested directory that is
// outside the workspace (including via symlink) is rejected.
func (e *Executor) resolveWorkDir() (string, error) {
	root := strings.TrimSpace(e.WorkspaceRoot)
	req := strings.TrimSpace(e.WorkDir)
	if root == "" {
		if req == "" {
			return "", fmt.Errorf("未配置工作目录")
		}
		abs, err := filepath.Abs(req)
		if err != nil {
			return "", fmt.Errorf("解析工作目录失败: %w", err)
		}
		if err := os.MkdirAll(abs, 0o700); err != nil {
			return "", fmt.Errorf("创建工作目录失败: %w", err)
		}
		return abs, nil
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("解析工作区根目录失败: %w", err)
	}
	var abs string
	switch {
	case req == "":
		abs = rootAbs
	case filepath.IsAbs(req):
		abs = filepath.Clean(req)
	default:
		abs = filepath.Join(rootAbs, req)
	}
	if err := os.MkdirAll(rootAbs, 0o700); err != nil {
		return "", fmt.Errorf("创建工作区根目录失败: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", fmt.Errorf("读取工作区根目录失败: %w", err)
	}
	if err := ensureWithin(rootAbs, abs); err != nil {
		// The request may name the canonical path of a directory inside a
		// symlinked root; accept it only when the real paths agree.
		if realAbs, e2 := filepath.EvalSymlinks(abs); e2 == nil && ensureWithin(realRoot, realAbs) == nil {
			return realAbs, nil
		}
		return "", err
	}
	// Refuse to create directories through a symlink that escapes the root:
	// resolve the nearest existing ancestor before MkdirAll.
	existing := abs
	for {
		if _, statErr := os.Lstat(existing); statErr == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		existing = parent
	}
	realExisting, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", fmt.Errorf("读取工作目录失败: %w", err)
	}
	if err := ensureWithin(realRoot, realExisting); err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("创建工作目录失败: %w", err)
	}
	realAbs, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("读取工作目录失败: %w", err)
	}
	if err := ensureWithin(realRoot, realAbs); err != nil {
		return "", err
	}
	return realAbs, nil
}

func ensureWithin(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("工作目录超出允许范围: %s", target)
	}
	return nil
}

// inheritedEnvKeys is the whitelist of host variables passed through to YAML
// tool subprocesses. Session/runtime values arrive explicitly through
// Executor.Env; everything else from the host environment is dropped.
var inheritedEnvKeys = []string{
	"PATH", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TERM",
	"USER", "LOGNAME", "SHELL", "SSL_CERT_FILE", "SSL_CERT_DIR",
}

func whitelistEnv() []string {
	out := make([]string, 0, len(inheritedEnvKeys))
	for _, key := range inheritedEnvKeys {
		if v, ok := os.LookupEnv(key); ok && v != "" {
			out = append(out, key+"="+v)
		}
	}
	return out
}

// buildEnv composes the child environment: whitelisted host env -> workspace
// defaults -> Executor.Env -> definition environment -> prepended PATH entries.
func (e *Executor) buildEnv(workDir string, tool Definition) ([]string, error) {
	tmpDir := filepath.Join(workDir, ".tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建临时目录失败: %w", err)
	}
	env := whitelistEnv()
	workspace := []string{
		"HOME=" + workDir,
		"GHOUL_WORKSPACE=" + workDir,
		"TMPDIR=" + tmpDir,
		"TMP=" + tmpDir,
		"TEMP=" + tmpDir,
		"XDG_CACHE_HOME=" + filepath.Join(workDir, ".cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(workDir, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(workDir, ".local", "share"),
	}
	env = toolguard.MergeEnv(env, workspace)
	env = toolguard.MergeEnv(env, e.Env)
	if len(tool.Environment) > 0 {
		keys := make([]string, 0, len(tool.Environment))
		for key := range tool.Environment {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		pairs := make([]string, 0, len(keys))
		for _, key := range keys {
			pairs = append(pairs, key+"="+tool.Environment[key])
		}
		env = toolguard.MergeEnv(env, pairs)
	}
	if dirs := ValidExtraPaths(e.PathExtra); len(dirs) > 0 {
		env = prependPath(env, dirs)
	}
	return env, nil
}

// ValidExtraPaths sanitizes candidate PATH directories: absolute, no ".."
// segments, existing directory, and deduplicated in order.
func ValidExtraPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" || !filepath.IsAbs(p) || hasParentSegment(p) {
			continue
		}
		clean := filepath.Clean(p)
		if clean == string(filepath.Separator) {
			continue
		}
		info, err := os.Stat(clean)
		if err != nil || !info.IsDir() {
			continue
		}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func hasParentSegment(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func prependPath(env []string, dirs []string) []string {
	sep := string(os.PathListSeparator)
	current := envValue(env, "PATH")
	parts := make([]string, 0, len(dirs)+1)
	parts = append(parts, dirs...)
	if current != "" {
		parts = append(parts, strings.Split(current, sep)...)
	}
	return toolguard.MergeEnv(env, []string{"PATH=" + strings.Join(parts, sep)})
}

// envValue returns the last value for key in a KEY=VALUE slice.
func envValue(env []string, key string) string {
	prefix := key + "="
	value := ""
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			value = strings.TrimPrefix(item, prefix)
		}
	}
	return value
}

// resolveExecutable resolves command against the child PATH (so dynamic tool
// directories injected via Executor.Env/PathExtra are honoured) instead of the
// server process PATH that exec.Command would otherwise use.
func resolveExecutable(command string, env []string, workDir string) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", fmt.Errorf("命令为空")
	}
	if filepath.IsAbs(command) {
		if isExecutableFile(command) {
			return command, nil
		}
		return "", fmt.Errorf("可执行文件不存在或不可执行: %s", command)
	}
	if strings.ContainsRune(command, os.PathSeparator) || strings.Contains(command, "/") {
		if hasParentSegment(command) {
			return "", fmt.Errorf("可执行文件路径不允许包含 ..: %s", command)
		}
		candidate := filepath.Join(workDir, command)
		if isExecutableFile(candidate) {
			return candidate, nil
		}
		return "", fmt.Errorf("可执行文件不存在或不可执行: %s", command)
	}
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			dir = workDir
		}
		candidate := filepath.Join(dir, command)
		if isExecutableFile(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("可执行文件 %s 未找到（PATH 中没有匹配项）", command)
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}

func allowedExitCode(tool Definition, code int) bool {
	if code == 0 {
		return true
	}
	for _, allowed := range tool.AllowedExitCodes {
		if allowed == code {
			return true
		}
	}
	return false
}

// isNoMatchExit reports whether exit code 1 is a grep/rg no-match rather than a
// failure. For the exec tool the shell command is inspected and known failure
// markers in the output veto the no-match classification.
func isNoMatchExit(tool Definition, input map[string]any, exitCode int, rawOutput string) bool {
	if exitCode != 1 {
		return false
	}
	base := filepath.Base(strings.TrimSpace(tool.Command))
	if base == "grep" || base == "rg" {
		return true
	}
	if tool.Name != ExecToolName {
		return false
	}
	raw, _ := input["command"].(string)
	if !noMatchCommandPattern.MatchString(raw) {
		return false
	}
	lower := strings.ToLower(rawOutput)
	for _, marker := range []string{
		"permission denied", "no such file", "command not found",
		"syntax error", "traceback", "cannot open", "is a directory",
	} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}

// commandPreview builds a bounded, single-line display form of the argv.
func commandPreview(command string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, command)
	for _, arg := range args {
		if len(arg) > 120 || strings.ContainsAny(arg, "\n\r") {
			parts = append(parts, fmt.Sprintf("<arg:%d bytes>", len(arg)))
			continue
		}
		if arg == "" || strings.ContainsAny(arg, " \t\"'\\$`;|&<>()*?[]{}!") {
			parts = append(parts, fmt.Sprintf("%q", arg))
			continue
		}
		parts = append(parts, arg)
	}
	return truncateRunes(strings.Join(parts, " "), maxCommandPreviewRunes)
}
