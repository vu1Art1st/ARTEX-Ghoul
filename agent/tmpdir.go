// Ported from RuoJi6/ARTEX@c556195 agent/worker.go (ensureTmpDir) and
// agent/{chat,mainagent,planner,worker}.go local-mode wiring.
package agent

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/internal/envcompat"
	"github.com/Autumn-27/artex/internal/toolguard"
	actool "github.com/Autumn-27/norma/tool"
)

// taskTmpEnabled reports whether per-run TMPDIR isolation is on. On by default;
// GHOUL_TASK_TMP=off restores the previous behavior (no private TMPDIR, no
// file-tool confinement), for operators who relied on shared paths.
func taskTmpEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(envcompat.Get("GHOUL_TASK_TMP", "ARTEX_TASK_TMP"))) {
	case "off", "0", "false", "no", "disabled":
		return false
	}
	return true
}

// ensureTmpDir builds and creates a per-task or per-session private temporary
// directory (<root>/.tmp) so local-mode tools never share the host /tmp.
func ensureTmpDir(root string) string {
	dir := filepath.Join(root, ".tmp")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// isolateRunTools applies P13 isolation to one run: it creates <root>/.tmp,
// points TMPDIR/TEMP/TMP/GOTMPDIR at it, and confines the built-in filesystem
// tools to <root> (relative paths default into subdir) so one task cannot read
// another task's files. Returns the possibly wrapped tool list plus the tmp dir
// and the extended bash environment.
func isolateRunTools(base []actool.CoreTool, root, subdir string, bashEnv []string) ([]actool.CoreTool, string, []string) {
	if !taskTmpEnabled() {
		return base, "", bashEnv
	}
	tmpDir := ensureTmpDir(root)
	base = wrapLocalFileTools(base, root, subdir)
	bashEnv = append(bashEnv, toolguard.TempEnvForDir(tmpDir)...)
	return base, tmpDir, bashEnv
}
