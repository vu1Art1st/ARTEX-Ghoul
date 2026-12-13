// Ported from RuoJi6/ARTEX@c556195 internal/toolguard/bash.go
// Function-level port. The container-sandbox branch runs with the sandbox itself
// (P26 / batch B7); this file keeps the local guarded execution path unchanged.
package toolguard

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/internal/envcompat"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// enabledProvider backs the UI switch: nil means "not wired", and the default
// (on) applies. The environment variable always wins so a deployment can pin it.
var enabledProvider atomic.Pointer[func() bool]

// SetEnabledProvider installs a runtime switch (usually a DB-backed setting).
func SetEnabledProvider(fn func() bool) {
	if fn == nil {
		enabledProvider.Store(nil)
		return
	}
	enabledProvider.Store(&fn)
}

// Enabled reports whether the resource guard is active. GHOUL_TOOL_GUARD=off,
// or the settings switch turned off, restores the previous behavior (the plain
// SDK Bash tool, no per-command limits).
func Enabled() bool {
	if v := strings.TrimSpace(envcompat.Get("GHOUL_TOOL_GUARD", "ARTEX_TOOL_GUARD")); v != "" {
		switch strings.ToLower(v) {
		case "off", "0", "false", "no", "disabled":
			return false
		}
		return true
	}
	if fn := enabledProvider.Load(); fn != nil {
		return (*fn)()
	}
	return true
}

// NewBash keeps the SDK permission floor but runs commands through ARTEX's guard.
func NewBash() actool.CoreTool {
	base := actool.NewBash()
	if !Enabled() {
		return base
	}
	schema := maps.Clone(base.InputSchema())
	props := maps.Clone(schema["properties"].(map[string]any))
	if _, ok := props["run_in_background"]; ok {
		props["run_in_background"] = map[string]any{"type": "boolean", "description": "Run asynchronously; read output with TaskOutput and stop it with TaskStop. The same memory and time limits apply."}
	}
	props["timeout_ms"] = map[string]any{"type": "integer", "description": "Command timeout in milliseconds (operator-configured default, normally 120000)."}
	schema["properties"] = props
	return actool.Build(actool.Spec{
		Name:        base.Name(),
		Description: base.Description(),
		Prompt:      strings.Replace(base.Prompt(), "A timeout (default 120s, max 600s) applies.", "Commands are terminated at their timeout instead of moving to the background.", 1),
		Schema:      schema,
		ReadOnly:    base.IsReadOnly,
		Concurrent:  base.IsConcurrencySafe,
		Permissions: base.CheckPermissions,
		Run:         runGuardedBash,
	})
}

func runGuardedBash(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var in struct {
		Command         string `json:"command"`
		TimeoutMS       int    `json:"timeout_ms"`
		RunInBackground bool   `json:"run_in_background"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	if strings.TrimSpace(in.Command) == "" {
		return actool.Errorf("Error: command is required"), nil
	}

	// Custom command tools can invoke this handler directly, outside norma's
	// permission pipeline. Always enforce the same catastrophic-command floor.
	if dec := actool.NewBash().CheckPermissions(ctx, input, permission.Context{}); dec.Behavior == permission.Deny {
		return actool.Errorf(dec.Message), nil
	}
	cfg := FromEnv()
	timeout := cfg.ResolveTimeout(in.TimeoutMS)
	// P26（RuoJi6/ARTEX@c556195 internal/toolguard/bash.go）：沙箱开启时命令在容器里
	// 执行，宿主只负责转发与截断；local 模式继续走下面的本机路径。
	if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
		return runGuardedBashSandbox(ctx, mgr, tc, cfg, in.Command, timeout, in.RunInBackground)
	}
	if in.RunInBackground && tc != nil && tc.Tasks != nil && !actool.BackgroundTasksDisabled() {
		return runGuardedBashBackground(tc, cfg, in.Command, timeout)
	}

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	shell, flags := platformShellCmd()
	cmd := exec.Command(shell, append(flags, in.Command)...)
	if tc != nil {
		cmd.Dir = tc.WorkingDir
		extra := EnsureTempEnv(tc.WorkingDir, tc.Env)
		if env := mergedEnv(extra); env != nil {
			cmd.Env = env
		}
	}

	res := Run(cctx, cfg, cmd)
	out := actool.Capture(tc, res.Output)
	if res.OutputTruncated {
		out += outputLimitNote
	}
	if res.MemoryKilled {
		if strings.TrimSpace(out) == "" {
			out = "(no output)"
		}
		return actool.Errorf(out + "\n\n" + FormatMemoryKilled(res.PeakMemoryBytes, res.MemoryLimitBytes, res.KilledByCgroup)), nil
	}
	if res.TimedOut {
		return actool.Errorf(out + timeoutNote(timeout)), nil
	}
	if ctx.Err() != nil {
		return actool.Errorf("Error: " + ctx.Err().Error()), nil
	}
	if res.Err != nil {
		if res.ExitCode >= 0 {
			if strings.TrimSpace(out) == "" {
				out = "(no output)"
			}
			return actool.Errorf(fmt.Sprintf("%s\n\n[exit code %d]", out, res.ExitCode)), nil
		}
		return actool.Errorf(fmt.Sprintf("%s\n\n[failed to run: %v]", out, res.Err)), nil
	}
	if strings.TrimSpace(out) == "" {
		out = "(command produced no output)"
	}
	return actool.Text(out), nil
}

func platformShellCmd() (string, []string) {
	if runtime.GOOS == "windows" {
		return "powershell", []string{"-NoProfile", "-NonInteractive", "-Command"}
	}
	return "bash", []string{"-c"}
}

func mergedEnv(extra []string) []string {
	if len(extra) == 0 {
		return nil
	}
	return MergeEnv(os.Environ(), extra)
}

func timeoutNote(limit time.Duration) string {
	return fmt.Sprintf("\n\n[command timed out (configured limit %s)]", limit)
}

func runGuardedBashSandbox(ctx context.Context, mgr *sandbox.Manager, tc *actool.ToolContext, cfg Config, command string, timeout time.Duration, background bool) (actool.Result, error) {
	target, ok := sandbox.TargetFrom(ctx)
	ephemeral := false
	if !ok {
		target = sandbox.Target{Scope: sandbox.ScopeEphemeral, OwnerID: fmt.Sprintf("bash-%d", time.Now().UnixNano())}
		ephemeral = true
		defer func() {
			rctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = mgr.Remove(rctx, target)
		}()
	}
	containerWorkDir := sandbox.ContainerWorkDir
	if tc != nil && tc.WorkingDir != "" {
		containerWorkDir = sandbox.HostToContainerPath(mgr.Config().LocalRootFor(target), tc.WorkingDir)
	}
	if background && !ephemeral && tc != nil && tc.Tasks != nil && !actool.BackgroundTasksDisabled() {
		return runGuardedBashBackgroundSandbox(tc, mgr, target, containerWorkDir, cfg, command, timeout)
	}
	var extraEnv []string
	if tc != nil && len(tc.Env) > 0 {
		extraEnv = append(extraEnv, tc.Env...)
	}
	res := mgr.Exec(ctx, target, sandbox.ExecSpec{
		Cmd:         []string{"bash", "-c", command},
		WorkDir:     containerWorkDir,
		Env:         extraEnv,
		Timeout:     timeout,
		MaxOutput:   cfg.MaxOutputBytes,
		KillOnAbort: true,
	})
	out := actool.Capture(tc, res.Output)
	if res.OutputTruncated {
		out += outputLimitNote
	}
	if res.TimedOut {
		return actool.Errorf(out + timeoutNote(timeout)), nil
	}
	if ctx.Err() != nil {
		return actool.Errorf("Error: " + ctx.Err().Error()), nil
	}
	if res.Err != nil {
		if res.ExitCode >= 0 {
			if strings.TrimSpace(out) == "" {
				out = "(no output)"
			}
			return actool.Errorf(fmt.Sprintf("%s\n\n[exit code %d]", out, res.ExitCode)), nil
		}
		return actool.Errorf(fmt.Sprintf("%s\n\n[failed to run in sandbox: %v]", out, res.Err)), nil
	}
	if strings.TrimSpace(out) == "" {
		out = "(command produced no output)"
	}
	return actool.Text(out), nil
}
