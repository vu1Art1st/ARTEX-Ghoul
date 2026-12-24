package localtools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// CheckResult is one dependency self-check result. It is warning-only: a failed
// check never blocks startup or execution, it only tells the operator what is
// missing.
type CheckResult struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Check reports external dependency availability for a definition using the
// server process PATH. It never executes the tool itself.
func Check(tool Definition) []CheckResult {
	return CheckWithPath(tool, nil)
}

// CheckWithPath is Check with additional dynamic PATH directories searched
// before the process PATH (the same directories YAML tool subprocesses get).
func CheckWithPath(tool Definition, extraPath []string) []CheckResult {
	checks := make([]CheckResult, 0, 4)
	checks = append(checks, checkCommand(tool, extraPath))
	for _, binary := range tool.RequiresBinaries {
		checks = append(checks, checkBinary(binary, extraPath))
	}
	for _, script := range scriptPathArgs(tool) {
		checks = append(checks, checkScriptFile(tool, script))
	}
	if len(tool.RequiresPython) > 0 {
		checks = append(checks, checkPythonModules(tool.RequiresPython, extraPath)...)
	}
	for _, capability := range tool.RequiresCapabilities {
		checks = append(checks, checkCapability(capability, tool, extraPath))
	}
	return checks
}

func checkCommand(tool Definition, extraPath []string) CheckResult {
	command := strings.TrimSpace(tool.Command)
	if command == "" {
		return CheckResult{Name: "command", OK: false, Detail: "未配置命令"}
	}
	if path, ok := resolveCommand(tool, extraPath); ok {
		return CheckResult{Name: command, OK: true, Detail: "可执行文件可用: " + path}
	}
	return CheckResult{Name: command, OK: false, Detail: "未找到可执行文件: " + command}
}

func checkBinary(name string, extraPath []string) CheckResult {
	name = strings.TrimSpace(name)
	if name == "" {
		return CheckResult{Name: "binary", OK: true}
	}
	if path, ok := resolveBinary(name, extraPath); ok {
		return CheckResult{Name: name, OK: true, Detail: "可执行文件可用: " + path}
	}
	return CheckResult{Name: name, OK: false, Detail: "缺少外部命令: " + name}
}

func checkScriptFile(tool Definition, script string) CheckResult {
	ref := strings.TrimSpace(script)
	path := ref
	if !filepath.IsAbs(path) {
		if strings.TrimSpace(tool.Source) != "" {
			path = filepath.Join(filepath.Dir(tool.Source), path)
		} else {
			path = filepath.Clean(path)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return CheckResult{Name: ref, OK: false, Detail: "脚本不存在: " + path}
	}
	return CheckResult{Name: ref, OK: true, Detail: "脚本可用: " + path}
}

// scriptPathArgs reports fixed args that look like script files (a path with a
// known script suffix and no whitespace); inline script bodies are skipped.
func scriptPathArgs(tool Definition) []string {
	var out []string
	for _, arg := range tool.Args {
		if looksLikeScriptPath(arg) {
			out = append(out, strings.TrimSpace(arg))
		}
	}
	return out
}

func looksLikeScriptPath(arg string) bool {
	s := strings.TrimSpace(arg)
	if s == "" || len(s) > 512 || strings.HasPrefix(s, "-") || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	lower := strings.ToLower(s)
	for _, ext := range []string{".py", ".sh", ".bash", ".js", ".mjs", ".rb", ".pl", ".ps1"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// resolveCommand resolves a definition command. A relative path with a
// separator is tried next to the definition file when possible.
func resolveCommand(tool Definition, extraPath []string) (string, bool) {
	command := strings.TrimSpace(tool.Command)
	if command == "" {
		return "", false
	}
	if !filepath.IsAbs(command) && strings.ContainsRune(command, os.PathSeparator) {
		if strings.TrimSpace(tool.Source) != "" {
			candidate := filepath.Join(filepath.Dir(tool.Source), command)
			if isExecutableFile(candidate) {
				return candidate, true
			}
		}
		return "", false
	}
	return resolveBinary(command, extraPath)
}

// resolveBinary finds an executable by name, honouring the managed Python/uv
// environment variables and dynamic extra PATH directories before PATH.
func resolveBinary(name string, extraPath []string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	if filepath.IsAbs(name) || strings.ContainsRune(name, os.PathSeparator) || strings.Contains(name, "/") {
		if isExecutableFile(name) {
			return name, true
		}
		return "", false
	}
	switch name {
	case "python3", "python":
		if p := pythonInterpreter(extraPath); p != "" {
			return p, true
		}
		return "", false
	case "uv":
		if p := findUv(extraPath); p != "" {
			return p, true
		}
		return "", false
	}
	for _, dir := range searchDirs(extraPath) {
		candidate := filepath.Join(dir, name)
		if isExecutableFile(candidate) {
			return candidate, true
		}
	}
	return "", false
}

func searchDirs(extraPath []string) []string {
	dirs := make([]string, 0, len(extraPath)+8)
	dirs = append(dirs, ValidExtraPaths(extraPath)...)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

// pythonInterpreter resolves the interpreter used for dependency checks:
// GHOUL_PYTHON, GHOUL_SYSTEM_PYTHON, then python3/python on the search path.
func pythonInterpreter(extraPath []string) string {
	for _, key := range []string{"GHOUL_PYTHON", "GHOUL_SYSTEM_PYTHON"} {
		if p := strings.TrimSpace(os.Getenv(key)); p != "" && isExecutableFile(p) {
			return p
		}
	}
	for _, dir := range searchDirs(extraPath) {
		for _, name := range []string{"python3", "python"} {
			candidate := filepath.Join(dir, name)
			if isExecutableFile(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func findUv(extraPath []string) string {
	if p := strings.TrimSpace(os.Getenv("GHOUL_UV")); p != "" && isExecutableFile(p) {
		return p
	}
	for _, dir := range searchDirs(extraPath) {
		candidate := filepath.Join(dir, "uv")
		if isExecutableFile(candidate) {
			return candidate
		}
	}
	return ""
}

// pythonModuleProbe checks importability of modules in a subprocess.
const pythonModuleProbe = "import importlib.util, json, sys\n" +
	"mods = json.loads(sys.argv[1])\n" +
	"missing = []\n" +
	"for m in mods:\n" +
	"    try:\n" +
	"        if importlib.util.find_spec(m) is None:\n" +
	"            missing.append(m)\n" +
	"    except Exception:\n" +
	"        missing.append(m)\n" +
	"print(json.dumps(missing))\n"

func checkPythonModules(modules []string, extraPath []string) []CheckResult {
	python := pythonInterpreter(extraPath)
	if python == "" {
		return []CheckResult{{Name: "python", OK: false, Detail: "未找到 Python 解释器"}}
	}
	checks := make([]CheckResult, 0, len(modules)+1)
	checks = append(checks, CheckResult{Name: "python", OK: true, Detail: "Python 解释器可用: " + python})
	payload, err := json.Marshal(modules)
	if err != nil {
		for _, m := range modules {
			checks = append(checks, CheckResult{Name: m, OK: false, Detail: "Python 模块检查失败: " + err.Error()})
		}
		return checks
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-c", pythonModuleProbe, string(payload))
	if gpp := strings.TrimSpace(os.Getenv("GHOUL_PYTHONPATH")); gpp != "" {
		cmd.Env = append(os.Environ(), "PYTHONPATH="+gpp)
	}
	out, runErr := cmd.Output()
	if runErr != nil {
		detail := "Python 模块检查失败: " + runErr.Error()
		for _, m := range modules {
			checks = append(checks, CheckResult{Name: m, OK: false, Detail: detail})
		}
		return checks
	}
	var missing []string
	_ = json.Unmarshal(out, &missing)
	missingSet := make(map[string]bool, len(missing))
	for _, m := range missing {
		missingSet[m] = true
	}
	for _, m := range modules {
		if missingSet[m] {
			checks = append(checks, CheckResult{Name: m, OK: false, Detail: "缺少 Python 模块: " + m})
			continue
		}
		checks = append(checks, CheckResult{Name: m, OK: true, Detail: "Python 模块可用"})
	}
	return checks
}

// linuxCapabilityBits maps Linux capability names to their bit positions in
// the process CapEff mask.
var linuxCapabilityBits = map[string]uint{
	"cap_chown": 0, "cap_dac_override": 1, "cap_dac_read_search": 2,
	"cap_fowner": 3, "cap_fsetid": 4, "cap_kill": 5, "cap_setgid": 6,
	"cap_setuid": 7, "cap_setpcap": 8, "cap_linux_immutable": 9,
	"cap_net_bind_service": 10, "cap_net_broadcast": 11, "cap_net_admin": 12,
	"cap_net_raw": 13, "cap_ipc_lock": 14, "cap_ipc_owner": 15,
	"cap_sys_module": 16, "cap_sys_rawio": 17, "cap_sys_chroot": 18,
	"cap_sys_ptrace": 19, "cap_sys_pacct": 20, "cap_sys_admin": 21,
	"cap_sys_boot": 22, "cap_sys_nice": 23, "cap_sys_resource": 24,
	"cap_sys_time": 25, "cap_sys_tty_config": 26, "cap_mknod": 27,
	"cap_lease": 28, "cap_audit_write": 29, "cap_audit_control": 30,
	"cap_setfcap": 31, "cap_mac_override": 32, "cap_mac_admin": 33,
	"cap_syslog": 34, "cap_wake_alarm": 35, "cap_block_suspend": 36,
	"cap_audit_read": 37, "cap_perfmon": 38, "cap_bpf": 39,
	"cap_checkpoint_restore": 40,
}

func normalizeCapabilityName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		return ""
	}
	if !strings.HasPrefix(name, "cap_") {
		name = "cap_" + name
	}
	return name
}

func checkCapability(raw string, tool Definition, extraPath []string) CheckResult {
	name := normalizeCapabilityName(raw)
	bit, known := linuxCapabilityBits[name]
	if !known {
		return CheckResult{Name: strings.TrimSpace(raw), OK: false, Detail: "未知 capability: " + strings.TrimSpace(raw)}
	}
	mask, ok := processCapabilityMask()
	if !ok {
		return CheckResult{Name: name, OK: false, Detail: "当前环境无法读取进程 capability"}
	}
	if mask&(uint64(1)<<bit) != 0 {
		return CheckResult{Name: name, OK: true, Detail: "进程已具备 capability: " + name}
	}
	if getcap, err := exec.LookPath("getcap"); err == nil {
		if path, found := resolveCommand(tool, extraPath); found && binaryHasCapability(getcap, path, name) {
			return CheckResult{Name: name, OK: true, Detail: "可执行文件具备 capability: " + path}
		}
	}
	return CheckResult{Name: name, OK: false, Detail: "缺少 capability: " + name}
}

func processCapabilityMask() (uint64, bool) {
	if runtime.GOOS != "linux" {
		return 0, false
	}
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "CapEff:") {
			continue
		}
		mask, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "CapEff:")), 16, 64)
		if err != nil {
			return 0, false
		}
		return mask, true
	}
	return 0, false
}

// binaryHasCapability asks getcap whether path carries an effective capability.
func binaryHasCapability(getcapPath, filePath, capability string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, getcapPath, filePath).Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		lower := strings.ToLower(line)
		index := strings.Index(lower, capability+"=")
		if index < 0 {
			continue
		}
		flags := lower[index+len(capability)+1:]
		if end := strings.IndexAny(flags, ", \t\r\n"); end >= 0 {
			flags = flags[:end]
		}
		if strings.Contains(flags, "e") {
			return true
		}
	}
	return false
}
