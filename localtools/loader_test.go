package localtools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func writeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func TestLoadDirSortsSkipsAndNormalizes(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "z_alpha.yaml", `
name: "alpha"
command: " alpha-bin "
enabled: true
short_description: "short alpha"
description: |
  First line of alpha.
  Second line.
args: ["--flag"]
timeout_seconds: 99999
environment:
  GOOD_KEY: "value"
  _PRIVATE: "v2"
  lower_key: "ignored"
  "BAD KEY": "ignored"
  EMPTY_VALUE: ""
requires_binaries: ["bin-a", " bin-a ", "", "bin-b"]
requires_python: ["json", "json", "yaml"]
requires_capabilities: ["cap_net_raw", "net_raw"]
allowed_exit_codes: [0, 1, 1, 2]
parameters:
  - name: "target"
    type: "string"
    required: true
    position: 1
    format: "positional"
  - name: "level"
    type: "integer"
    flag: "--level"
    format: "combined"
    default: 3
`)
	writeTestFile(t, dir, "a_beta.yaml", `
name: "beta"
command: "beta-bin"
enabled: false
description: |
  Beta first line.
  Beta second line.
`)
	writeTestFile(t, dir, "middle.yaml", `
name: "gamma"
command: "gamma-bin"
`)
	writeTestFile(t, dir, "missing_name.yaml", "command: \"x\"\n")
	writeTestFile(t, dir, "missing_command.yaml", "name: \"x\"\n")
	writeTestFile(t, dir, "ignored.yml", "name: \"yml-tool\"\ncommand: \"x\"\n")
	writeTestFile(t, dir, "note.txt", "not a tool")

	defs, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	if len(defs) != 3 {
		t.Fatalf("got %d definitions, want 3: %+v", len(defs), defs)
	}
	names := []string{defs[0].Name, defs[1].Name, defs[2].Name}
	if strings.Join(names, ",") != "alpha,beta,gamma" {
		t.Fatalf("order = %v, want [alpha beta gamma]", names)
	}

	alpha := defs[0]
	if alpha.Command != "alpha-bin" {
		t.Fatalf("command not trimmed: %q", alpha.Command)
	}
	if alpha.TimeoutSeconds != MaxTimeoutSeconds {
		t.Fatalf("timeout = %d, want cap %d", alpha.TimeoutSeconds, MaxTimeoutSeconds)
	}
	if len(alpha.Environment) != 2 || alpha.Environment["GOOD_KEY"] != "value" || alpha.Environment["_PRIVATE"] != "v2" {
		t.Fatalf("normalized env = %#v", alpha.Environment)
	}
	if strings.Join(alpha.RequiresBinaries, ",") != "bin-a,bin-b" {
		t.Fatalf("requires_binaries = %v", alpha.RequiresBinaries)
	}
	if strings.Join(alpha.RequiresPython, ",") != "json,yaml" {
		t.Fatalf("requires_python = %v", alpha.RequiresPython)
	}
	if strings.Join(alpha.RequiresCapabilities, ",") != "cap_net_raw,net_raw" {
		t.Fatalf("requires_capabilities = %v", alpha.RequiresCapabilities)
	}
	if got := alpha.AllowedExitCodes; len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("allowed_exit_codes = %v", got)
	}
	if alpha.Source != filepath.Join(dir, "z_alpha.yaml") {
		t.Fatalf("source = %q", alpha.Source)
	}
	if len(alpha.Args) != 1 || alpha.Args[0] != "--flag" {
		t.Fatalf("args = %v", alpha.Args)
	}
	if defs[1].Enabled {
		t.Fatal("beta should stay disabled")
	}
	if !defs[2].Enabled {
		t.Fatal("gamma omits enabled and should default to enabled")
	}
	if defs[1].TimeoutSeconds != 0 {
		t.Fatalf("beta timeout = %d, want 0 (inherit)", defs[1].TimeoutSeconds)
	}
}

func TestLoadDirNormalizesNegativeTimeoutAndDuplicates(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "neg.yaml", `
name: "neg"
command: "x"
enabled: true
timeout_seconds: -5
parameters:
  - name: "  "
    type: "string"
  - name: " dup "
    type: "string"
  - name: "dup"
    type: "int"
`)
	defs, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	if len(defs) != 1 || defs[0].TimeoutSeconds != 0 {
		t.Fatalf("defs = %+v", defs)
	}
	if len(defs[0].Parameters) != 1 || defs[0].Parameters[0].Name != "dup" || defs[0].Parameters[0].Type != "string" {
		t.Fatalf("parameters = %+v", defs[0].Parameters)
	}
}

func TestLoadDirErrors(t *testing.T) {
	if _, err := LoadDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing dir should error")
	}
	if _, err := LoadDir("   "); err == nil {
		t.Fatal("empty dir should error")
	}
	dir := t.TempDir()
	writeTestFile(t, dir, "broken.yaml", "name: [unclosed\ncommand: x")
	if _, err := LoadDir(dir); err == nil || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("malformed yaml error = %v", err)
	}
}

func TestSummary(t *testing.T) {
	longLine := strings.Repeat("a", 250)
	longCJK := strings.Repeat("测", 250)
	cases := []struct {
		name string
		def  Definition
		want string
	}{
		{name: "short description wins", def: Definition{ShortDescription: "  brief  ", Description: "full text"}, want: "brief"},
		{name: "first non-empty line", def: Definition{Description: "\n\n  first line  \nsecond line"}, want: "first line"},
		{name: "long ascii truncated to 200", def: Definition{Description: longLine + "\nmore"}, want: strings.Repeat("a", 197) + "..."},
		{name: "long cjk truncated by rune count", def: Definition{Description: longCJK}, want: strings.Repeat("测", 197) + "..."},
		{name: "empty", def: Definition{}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.def.Summary()
			if got != tc.want {
				t.Fatalf("Summary() = %q, want %q", got, tc.want)
			}
			if len([]rune(got)) > maxSummaryRunes {
				t.Fatalf("Summary() has %d runes, want <= %d", len([]rune(got)), maxSummaryRunes)
			}
		})
	}
}

func TestInputSchema(t *testing.T) {
	pos := 0
	def := Definition{
		Name:    "schema-tool",
		Command: "x",
		Parameters: []Parameter{
			{Name: "target", Type: "string", Description: "  target host  ", Required: true, Position: &pos, Format: "positional"},
			{Name: "level", Type: "int", Flag: "--level", Format: "combined", Default: 3},
			{Name: "verbose", Type: "bool", Flag: "-v", Default: false},
			{Name: "ratio", Type: "number"},
			{Name: "ports", Type: "array"},
			{Name: "extra", Type: "object"},
			{Name: "mode", Type: "string", Options: []string{"fast", "slow"}},
			{Name: "unknown", Type: "weird"},
		},
	}
	schema := def.InputSchema()
	if schema["type"] != "object" {
		t.Fatalf("schema type = %v", schema["type"])
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok || len(props) != 8 {
		t.Fatalf("properties = %#v", schema["properties"])
	}
	wantTypes := map[string]string{
		"target": "string", "level": "integer", "verbose": "boolean", "ratio": "number",
		"ports": "array", "extra": "object", "mode": "string", "unknown": "string",
	}
	for name, want := range wantTypes {
		prop, ok := props[name].(map[string]any)
		if !ok || prop["type"] != want {
			t.Fatalf("property %s = %#v, want type %s", name, props[name], want)
		}
	}
	targetProp := props["target"].(map[string]any)
	if targetProp["description"] != "target host" {
		t.Fatalf("description not trimmed: %#v", targetProp["description"])
	}
	if _, exists := targetProp["default"]; exists {
		t.Fatalf("target should have no default: %#v", targetProp)
	}
	if props["level"].(map[string]any)["default"] != 3 {
		t.Fatalf("level default = %#v", props["level"])
	}
	if got := props["mode"].(map[string]any)["enum"]; len(got.([]any)) != 2 {
		t.Fatalf("mode enum = %#v", got)
	}
	// The norma harness helper only recognises []any for required.
	required, ok := schema["required"].([]any)
	if !ok || len(required) != 1 || required[0] != "target" {
		t.Fatalf("required = %#v (%T)", schema["required"], schema["required"])
	}
	// Missing required must be rejected by the harness schema gate.
	if err := actool.ValidateInput(schema, json.RawMessage(`{"level":2}`)); err == nil {
		t.Fatal("ValidateInput accepted input missing required target")
	}
	// Type mismatch must be rejected; unknown properties are tolerated.
	if err := actool.ValidateInput(schema, json.RawMessage(`{"target":"x","level":"3"}`)); err == nil {
		t.Fatal("ValidateInput accepted string for integer level")
	}
	if err := actool.ValidateInput(schema, json.RawMessage(`{"target":"x","level":2,"unexpected":true}`)); err != nil {
		t.Fatalf("ValidateInput rejected valid input: %v", err)
	}
}

func TestDefinitionsDir(t *testing.T) {
	dir := filepath.Join("..", "tools", "definitions")
	defs, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir(%s): %v", dir, err)
	}
	want := []string{
		"dirsearch", "exec", "execute-python-script", "ffuf", "httpx", "install-python-package",
		"jadx", "katana", "naabu", "nmap", "nuclei", "sqlmap", "wafw00f",
	}
	got := make([]string, 0, len(defs))
	byName := map[string]Definition{}
	for _, def := range defs {
		got = append(got, def.Name)
		byName[def.Name] = def
		if !def.Enabled {
			t.Fatalf("definition %s must be enabled", def.Name)
		}
		if def.Summary() == "" {
			t.Fatalf("definition %s has empty summary", def.Name)
		}
		if def.TimeoutSeconds < 0 || def.TimeoutSeconds > MaxTimeoutSeconds {
			t.Fatalf("definition %s timeout out of range: %d", def.Name, def.TimeoutSeconds)
		}
	}
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("definitions = %v, want %v", got, want)
	}

	execDef := byName["exec"]
	if execDef.Command != "sh" || len(execDef.Args) != 1 || execDef.Args[0] != "-c" || execDef.TimeoutSeconds != 180 {
		t.Fatalf("exec definition = %+v", execDef)
	}
	shellParam, ok := execDef.Parameter("shell")
	if !ok || strings.Join(shellParam.Options, ",") != "sh,bash" || shellParam.Default != "sh" {
		t.Fatalf("exec shell param = %+v (ok=%t)", shellParam, ok)
	}
	if _, ok := execDef.Parameter("workdir"); !ok {
		t.Fatal("exec should declare workdir compatibility parameter")
	}
	if _, ok := execDef.Parameter("additional_args"); ok {
		t.Fatal("exec must not be open for additional_args")
	}

	pyDef := byName["execute-python-script"]
	if pyDef.TimeoutSeconds != 900 {
		t.Fatalf("execute-python-script timeout = %d", pyDef.TimeoutSeconds)
	}
	if p, ok := pyDef.Parameter("script"); !ok || !p.Required || p.Position == nil || *p.Position != 0 {
		t.Fatalf("execute-python-script script param = %+v (ok=%t)", p, ok)
	}
	if p, ok := pyDef.Parameter("env_name"); !ok || p.Default != "default" {
		t.Fatalf("execute-python-script env_name param = %+v (ok=%t)", p, ok)
	}

	pipDef := byName["install-python-package"]
	if pipDef.TimeoutSeconds != 600 {
		t.Fatalf("install-python-package timeout = %d", pipDef.TimeoutSeconds)
	}
	if p, ok := pipDef.Parameter("package"); !ok || !p.Required {
		t.Fatalf("install-python-package package param = %+v (ok=%t)", p, ok)
	}

	nmapDef := byName["nmap"]
	if strings.Join(nmapDef.Args, " ") != "-sT -sV -sC" {
		t.Fatalf("nmap default args = %v", nmapDef.Args)
	}
	if _, ok := nmapDef.Parameter("scan_type"); !ok {
		t.Fatalf("nmap scan_type param missing (ok=%t)", ok)
	}
	for _, name := range []string{"nmap", "httpx", "nuclei", "naabu", "katana", "sqlmap", "ffuf", "dirsearch", "wafw00f", "jadx"} {
		def := byName[name]
		if _, ok := def.Parameter("additional_args"); !ok {
			t.Fatalf("scanner %s must declare additional_args", name)
		}
	}
	if _, ok := byName["jadx"].Parameter("input"); !ok {
		t.Fatal("jadx must declare input parameter")
	}
	if len(byName["jadx"].RequiresBinaries) == 0 || byName["jadx"].RequiresBinaries[0] != "java" {
		t.Fatalf("jadx requires_binaries = %v", byName["jadx"].RequiresBinaries)
	}
}

// TestDefinitionsAreOriginal guards the clean-room requirement: the bundled
// definitions must not carry third-party brand names or copied markers.
func TestDefinitionsAreOriginal(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "tools", "definitions", "*.yaml"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(files) != 13 {
		t.Fatalf("got %d definition files, want 13", len(files))
	}
	forbidden := []string{"Ported from", "port from", "~/.sophon"}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		lower := strings.ToLower(string(raw))
		for _, word := range forbidden {
			if strings.Contains(lower, strings.ToLower(word)) {
				t.Fatalf("%s contains forbidden copied marker %q", path, word)
			}
		}
	}
}
