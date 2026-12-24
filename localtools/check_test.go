package localtools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func findCheck(checks []CheckResult, name string) (CheckResult, bool) {
	for _, c := range checks {
		if c.Name == name {
			return c, true
		}
	}
	return CheckResult{}, false
}

func TestCheckDependencies(t *testing.T) {
	def := Definition{
		Name:                 "dep-probe",
		Command:              "sh",
		Args:                 []string{"/nonexistent/ghoul-script-xyz.py"},
		RequiresBinaries:     []string{"sh", "ghoul-missing-bin-xyz"},
		RequiresPython:       []string{"json", "ghoul_missing_module_xyz"},
		RequiresCapabilities: []string{"cap_net_raw", "cap_not_real"},
	}
	checks := Check(def)
	if c, ok := findCheck(checks, "sh"); !ok || !c.OK {
		t.Fatalf("sh check = %+v (ok=%t), want ok", c, ok)
	}
	if c, ok := findCheck(checks, "ghoul-missing-bin-xyz"); !ok || c.OK || !strings.Contains(c.Detail, "缺少外部命令") {
		t.Fatalf("missing binary check = %+v (ok=%t)", c, ok)
	}
	if c, ok := findCheck(checks, "/nonexistent/ghoul-script-xyz.py"); !ok || c.OK || !strings.Contains(c.Detail, "脚本不存在") {
		t.Fatalf("script check = %+v (ok=%t)", c, ok)
	}
	pyCheck, hasPython := findCheck(checks, "python")
	if !hasPython {
		t.Fatal("python interpreter check missing")
	}
	if pyCheck.OK {
		if c, ok := findCheck(checks, "json"); !ok || !c.OK {
			t.Fatalf("stdlib module check = %+v (ok=%t), want ok", c, ok)
		}
		if c, ok := findCheck(checks, "ghoul_missing_module_xyz"); !ok || c.OK || !strings.Contains(c.Detail, "缺少 Python 模块") {
			t.Fatalf("missing module check = %+v (ok=%t)", c, ok)
		}
	}
	if c, ok := findCheck(checks, "cap_net_raw"); !ok {
		t.Fatalf("cap_net_raw check missing: %+v", c)
	}
	if c, ok := findCheck(checks, "cap_not_real"); !ok || c.OK || !strings.Contains(c.Detail, "未知 capability") {
		t.Fatalf("unknown capability check = %+v (ok=%t)", c, ok)
	}
}

func TestCheckMissingPython(t *testing.T) {
	t.Setenv("GHOUL_PYTHON", "")
	t.Setenv("GHOUL_SYSTEM_PYTHON", "")
	t.Setenv("PATH", "")
	def := Definition{Name: "py", Command: "sh", RequiresPython: []string{"json"}}
	checks := CheckWithPath(def, nil)
	if c, ok := findCheck(checks, "python"); !ok || c.OK || !strings.Contains(c.Detail, "未找到 Python 解释器") {
		t.Fatalf("missing python check = %+v (ok=%t)", c, ok)
	}
}

func TestCheckPythonEnvOverride(t *testing.T) {
	dir := t.TempDir()
	fakePython := filepath.Join(dir, "fake-python")
	writeExecutable(t, dir, "fake-python", "#!/bin/sh\necho '[\"json\"]'\n")
	t.Setenv("GHOUL_PYTHON", fakePython)
	def := Definition{Name: "py", Command: "sh", RequiresPython: []string{"json", "yaml"}}
	checks := Check(def)
	if c, ok := findCheck(checks, "python"); !ok || !c.OK || !strings.Contains(c.Detail, fakePython) {
		t.Fatalf("python check = %+v (ok=%t)", c, ok)
	}
	if c, ok := findCheck(checks, "json"); !ok || c.OK {
		t.Fatalf("json check = %+v (ok=%t), want missing", c, ok)
	}
	if c, ok := findCheck(checks, "yaml"); !ok || !c.OK {
		t.Fatalf("yaml check = %+v (ok=%t), want ok", c, ok)
	}
}

func TestCheckScriptPathAndDefinitionDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "run.py"), []byte("print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	def := Definition{
		Name:    "scripted",
		Command: "sh",
		Args:    []string{"./scripts/run.py", "./scripts/missing.py", "inline script with .py suffix"},
		Source:  filepath.Join(dir, "tool.yaml"),
	}
	checks := Check(def)
	if c, ok := findCheck(checks, "./scripts/run.py"); !ok || !c.OK {
		t.Fatalf("existing script check = %+v (ok=%t)", c, ok)
	}
	if c, ok := findCheck(checks, "./scripts/missing.py"); !ok || c.OK {
		t.Fatalf("missing script check = %+v (ok=%t)", c, ok)
	}
	if len(checks) != 3 {
		t.Fatalf("checks = %+v, want command + 2 script checks", checks)
	}
}

func TestCheckCommandResolutionAndExtraPaths(t *testing.T) {
	base := t.TempDir()
	binDir := filepath.Join(base, "bin")
	writeExecutable(t, binDir, "yaml-only-here", "#!/bin/sh\necho hi\n")
	def := Definition{Name: "extra", Command: "yaml-only-here"}
	if c, ok := findCheck(Check(def), "yaml-only-here"); !ok || c.OK {
		t.Fatalf("without extra path = %+v (ok=%t), want missing", c, ok)
	}
	if c, ok := findCheck(CheckWithPath(def, []string{binDir}), "yaml-only-here"); !ok || !c.OK || !strings.Contains(c.Detail, binDir) {
		t.Fatalf("with extra path = %+v (ok=%t), want found in %s", c, ok, binDir)
	}

	abs := filepath.Join(base, "abs-tool")
	writeExecutable(t, base, "abs-tool", "#!/bin/sh\necho hi\n")
	absDef := Definition{Name: "abs", Command: abs}
	if c, ok := findCheck(Check(absDef), abs); !ok || !c.OK {
		t.Fatalf("absolute command check = %+v (ok=%t)", c, ok)
	}
	missingDef := Definition{Name: "missing", Command: "ghoul-missing-command-xyz"}
	if c, ok := findCheck(Check(missingDef), "ghoul-missing-command-xyz"); !ok || c.OK || !strings.Contains(c.Detail, "未找到可执行文件") {
		t.Fatalf("missing command check = %+v (ok=%t)", c, ok)
	}
}

func TestCheckCapabilityNames(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("capability checks are Linux-only")
	}
	def := Definition{Name: "caps", Command: "sh"}
	checks := CheckWithPath(Definition{Name: "caps", Command: "sh", RequiresCapabilities: []string{"net_raw"}}, nil)
	if c, ok := findCheck(checks, "cap_net_raw"); !ok {
		t.Fatalf("normalized capability check missing: %+v", checks)
	} else if c.OK && !strings.Contains(c.Detail, "cap_net_raw") {
		t.Fatalf("capability detail = %q", c.Detail)
	}
	_ = def
	if _, ok := processCapabilityMask(); !ok {
		t.Skip("cannot read /proc/self/status CapEff")
	}
}

func TestCheckAllDefinitions(t *testing.T) {
	defs := mustDefs(t)
	for _, def := range defs {
		checks := Check(def)
		if len(checks) == 0 {
			t.Fatalf("definition %s produced no checks", def.Name)
		}
		if checks[0].Name != def.Command {
			t.Fatalf("definition %s first check = %q, want command %q", def.Name, checks[0].Name, def.Command)
		}
		for _, c := range checks {
			if strings.TrimSpace(c.Name) == "" {
				t.Fatalf("definition %s has a check with empty name: %+v", def.Name, c)
			}
		}
	}
	for _, name := range []string{"exec", "execute-python-script", "install-python-package"} {
		for _, c := range Check(defs[name]) {
			if !c.OK {
				t.Fatalf("execution definition %s has failing check: %+v", name, c)
			}
		}
	}
}
