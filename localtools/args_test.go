package localtools

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mustDefs(t *testing.T) map[string]Definition {
	t.Helper()
	defs, err := LoadDir(filepath.Join("..", "tools", "definitions"))
	if err != nil {
		t.Fatalf("LoadDir definitions: %v", err)
	}
	out := make(map[string]Definition, len(defs))
	for _, d := range defs {
		out[d.Name] = d
	}
	return out
}

func TestBuildArgsFormats(t *testing.T) {
	pos0, pos1, pos2 := 0, 1, 2
	flagDef := Definition{Name: "f", Command: "tool", Parameters: []Parameter{
		{Name: "target", Type: "string", Flag: "-u", Format: "flag", Required: true},
	}}
	combinedDef := Definition{Name: "c", Command: "tool", Parameters: []Parameter{
		{Name: "level", Type: "int", Flag: "--level", Format: "combined"},
	}}
	positionalDef := Definition{Name: "p", Command: "tool", Parameters: []Parameter{
		{Name: "first", Type: "string", Position: &pos0, Format: "positional"},
		{Name: "middle", Type: "string", Flag: "-m", Format: "flag"},
		{Name: "last", Type: "string", Position: &pos2, Format: "positional"},
		{Name: "second", Type: "string", Position: &pos1, Format: "positional"},
	}}
	templateDef := Definition{Name: "t", Command: "tool", Parameters: []Parameter{
		{Name: "timing", Type: "string", Format: "template", Template: "-T{value}"},
		{Name: "header", Type: "string", Flag: "-H", Format: "template", Template: "{flag} {value}"},
		{Name: "pair", Type: "string", Flag: "-p", Format: "template", Template: "{flag}={value}"},
		{Name: "nameonly", Type: "string", Flag: "-x", Format: "template", Template: "{flag}-{name}"},
	}}
	emptyFlagDef := Definition{Name: "e", Command: "tool", Parameters: []Parameter{
		{Name: "value", Type: "string", Format: "flag"},
	}}
	cases := []struct {
		name  string
		def   Definition
		input map[string]any
		want  []string
	}{
		{name: "flag", def: flagDef, input: map[string]any{"target": "https://x"}, want: []string{"-u", "https://x"}},
		{name: "combined", def: combinedDef, input: map[string]any{"level": float64(3)}, want: []string{"--level=3"}},
		{name: "combined int", def: combinedDef, input: map[string]any{"level": 3}, want: []string{"--level=3"}},
		{name: "positional ordering", def: positionalDef, input: map[string]any{"first": "one", "second": "two", "last": "three", "middle": "mid"}, want: []string{"one", "-m", "mid", "two", "three"}},
		{name: "template glued", def: templateDef, input: map[string]any{"timing": "4"}, want: []string{"-T4"}},
		{name: "template spaced value kept whole", def: templateDef, input: map[string]any{"header": "X-Test: a b"}, want: []string{"-H", "X-Test: a b"}},
		{name: "template equals", def: templateDef, input: map[string]any{"pair": "80"}, want: []string{"-p=80"}},
		{name: "template name placeholder", def: templateDef, input: map[string]any{"nameonly": "v"}, want: []string{"-x-nameonly"}},
		{name: "flag empty renders value", def: emptyFlagDef, input: map[string]any{"value": "solo"}, want: []string{"solo"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildArgs(tc.def, tc.input)
			if err != nil {
				t.Fatalf("BuildArgs: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("argv = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestAdditionalArgsAllowlist(t *testing.T) {
	pos := 0
	allowed := Definition{Name: "scan", Command: "tool", Parameters: []Parameter{
		{Name: "target", Type: "string", Required: true, Position: &pos, Format: "positional"},
		{Name: "additional_args", Type: "string", Format: "positional"},
	}}
	got, err := BuildArgs(allowed, map[string]any{
		"target":          "10.0.0.1",
		"additional_args": `--header "X-Test: a b" 'single q' plain '$(echo hi)' ; touch /tmp/never`,
	})
	if err != nil {
		t.Fatalf("BuildArgs: %v", err)
	}
	want := []string{"10.0.0.1", "--header", "X-Test: a b", "single q", "plain", "$(echo hi)", ";", "touch", "/tmp/never"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("argv = %#v, want %#v", got, want)
	}

	// The tool has no additional_args declaration: a non-empty attempt is rejected.
	denied := Definition{Name: "closed", Command: "tool", Parameters: []Parameter{
		{Name: "target", Type: "string", Required: true, Position: &pos, Format: "positional"},
	}}
	if _, err := BuildArgs(denied, map[string]any{"target": "x", "additional_args": "--evil"}); err == nil || !strings.Contains(err.Error(), "additional_args") {
		t.Fatalf("unlisted additional_args error = %v", err)
	}
	got, err = BuildArgs(denied, map[string]any{"target": "x", "additional_args": "  "})
	if err != nil || !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("empty additional_args = %#v, err=%v", got, err)
	}
	if _, err := BuildArgs(allowed, map[string]any{"target": "x", "additional_args": `"unclosed`}); err == nil {
		t.Fatal("unclosed quote in additional_args should error")
	}
	if _, err := BuildArgs(allowed, map[string]any{"target": "x", "additional_args": float64(1)}); err == nil {
		t.Fatal("non-string additional_args should error")
	}
}

func TestExecDefinitionArgs(t *testing.T) {
	execDef := mustDefs(t)["exec"]
	got, err := BuildArgs(execDef, map[string]any{"command": "printf hi"})
	if err != nil || !reflect.DeepEqual(got, []string{"printf hi"}) {
		t.Fatalf("exec argv = %#v, err=%v", got, err)
	}
	got, err = BuildArgs(execDef, map[string]any{"command": "printf hi", "shell": "bash", "workdir": "/etc"})
	if err != nil || !reflect.DeepEqual(got, []string{"printf hi"}) {
		t.Fatalf("exec bash argv = %#v, err=%v", got, err)
	}
	if _, err := BuildArgs(execDef, map[string]any{"command": "id", "shell": "zsh"}); err == nil || !strings.Contains(err.Error(), "允许范围") {
		t.Fatalf("invalid shell error = %v", err)
	}
	if _, err := BuildArgs(execDef, map[string]any{"command": "id", "workdir": 123}); err == nil {
		t.Fatal("non-string workdir should error")
	}
	if _, err := BuildArgs(execDef, map[string]any{"command": "id", "additional_args": "-x"}); err == nil {
		t.Fatal("exec must reject additional_args")
	}
	if _, err := BuildArgs(execDef, map[string]any{}); err == nil || !strings.Contains(err.Error(), "缺少必需参数: command") {
		t.Fatalf("missing command error = %v", err)
	}
}

func TestNmapArgsAndScanType(t *testing.T) {
	nmapDef := mustDefs(t)["nmap"]
	got, err := BuildArgs(nmapDef, map[string]any{
		"target":          "10.0.0.1",
		"ports":           "80, 443",
		"timing":          "4",
		"nse_scripts":     "vuln",
		"os_detection":    true,
		"skip_ping":       true,
		"additional_args": "--max-retries 2 -v",
	})
	if err != nil {
		t.Fatalf("BuildArgs nmap: %v", err)
	}
	want := []string{"-p", "80,443", "-T4", "--script", "vuln", "-O", "-Pn", "10.0.0.1", "--max-retries", "2", "-v"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nmap argv = %#v, want %#v", got, want)
	}

	// scan_type is tokenized and prepended so the executor can drop the defaults.
	got, err = BuildArgs(nmapDef, map[string]any{
		"target":    "10.0.0.1",
		"ports":     "80",
		"scan_type": "-sU -Pn",
	})
	if err != nil {
		t.Fatalf("BuildArgs nmap scan_type: %v", err)
	}
	want = []string{"-sU", "-Pn", "-p", "80", "10.0.0.1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nmap scan_type argv = %#v, want %#v", got, want)
	}
	if _, err := BuildArgs(nmapDef, map[string]any{"target": "x", "scan_type": `"-unclosed`}); err == nil {
		t.Fatal("unclosed scan_type quote should error")
	}

	// scan_type has special meaning for nmap only. On another tool that declares
	// it as a normal parameter, it is rendered literally as one flag value.
	pos := 0
	other := Definition{Name: "other", Command: "tool", Parameters: []Parameter{
		{Name: "target", Type: "string", Position: &pos, Format: "positional"},
		{Name: "scan_type", Type: "string", Flag: "--st", Format: "flag"},
	}}
	got, err = BuildArgs(other, map[string]any{"target": "t", "scan_type": "-sU -Pn"})
	if err != nil {
		t.Fatalf("BuildArgs other: %v", err)
	}
	want = []string{"t", "--st", "-sU -Pn"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("other scan_type argv = %#v, want %#v", got, want)
	}
}

func TestSchemaAndBuildArgsAgree(t *testing.T) {
	def := mustDefs(t)["nmap"]
	raw, _ := json.Marshal(map[string]any{"target": "10.0.0.1", "ports": "80", "timing": "4", "os_detection": true})
	var input map[string]any
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, err := BuildArgs(def, input); err != nil {
		t.Fatalf("BuildArgs rejected schema-valid input: %v", err)
	}
}

func TestSplitArgsSafety(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{name: "empty", input: "   ", want: nil},
		{name: "simple", input: "-v --max-retries 3", want: []string{"-v", "--max-retries", "3"}},
		{name: "double quotes", input: `--header "X-Test: a b"`, want: []string{"--header", "X-Test: a b"}},
		{name: "single quotes", input: `--name 'hello world'`, want: []string{"--name", "hello world"}},
		{name: "adjacent quoting", input: `foo"bar baz"qux`, want: []string{"foobar bazqux"}},
		{name: "escapes outside quotes", input: `a\ b c`, want: []string{"a b", "c"}},
		{name: "escaped double quote", input: `"a\"b"`, want: []string{`a"b`}},
		{name: "double quote keeps unknown escapes", input: `"a\d+"`, want: []string{`a\d+`}},
		{name: "double quote escaped backslash", input: `"a\\b"`, want: []string{`a\b`}},
		{name: "backslash literal in single quotes", input: `'a\b'`, want: []string{`a\b`}},
		{name: "trailing backslash literal", input: `abc\`, want: []string{`abc\`}},
		{name: "empty quoted token", input: `""`, want: []string{""}},
		{name: "quoted command substitution is one data token", input: `'$(touch /tmp/pwned)'`, want: []string{"$(touch /tmp/pwned)"}},
		{name: "unquoted command substitution only splits on whitespace", input: "$(touch /tmp/pwned)", want: []string{"$(touch", "/tmp/pwned)"}},
		{name: "backtick is data", input: "`id`", want: []string{"`id`"}},
		{name: "semicolon and pipe are data", input: `; id | cat && echo x`, want: []string{";", "id", "|", "cat", "&&", "echo", "x"}},
		{name: "variables are data", input: `$HOME ${PATH}`, want: []string{"$HOME", "${PATH}"}},
		{name: "unclosed double quote", input: `--x "oops`, wantErr: true},
		{name: "unclosed single quote", input: `--x 'oops`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SplitArgs(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("SplitArgs(%q) = %#v, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("SplitArgs(%q): %v", tc.input, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SplitArgs(%q) = %#v, want %#v", tc.input, got, tc.want)
			}
		})
	}
}

func TestBuildArgsDefaultsBooleansOptions(t *testing.T) {
	def := Definition{Name: "opts", Command: "tool", Parameters: []Parameter{
		{Name: "level", Type: "int", Flag: "--level", Format: "flag", Default: 3},
		{Name: "verbose", Type: "bool", Flag: "-v", Format: "flag", Default: false},
		{Name: "quiet", Type: "bool", Flag: "-q", Format: "flag", Default: true},
		{Name: "mode", Type: "string", Flag: "--mode", Format: "flag", Options: []string{"fast", "slow"}},
		{Name: "ports", Type: "string", Flag: "-p", Format: "flag"},
	}}
	got, err := BuildArgs(def, map[string]any{})
	if err != nil {
		t.Fatalf("BuildArgs defaults: %v", err)
	}
	want := []string{"--level", "3", "-q"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("defaults argv = %#v, want %#v", got, want)
	}

	got, err = BuildArgs(def, map[string]any{
		"level": float64(5), "verbose": true, "quiet": false, "mode": "fast", "ports": "80, 443",
	})
	if err != nil {
		t.Fatalf("BuildArgs overrides: %v", err)
	}
	want = []string{"--level", "5", "-v", "--mode", "fast", "-p", "80,443"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overrides argv = %#v, want %#v", got, want)
	}

	if _, err := BuildArgs(def, map[string]any{"mode": "turbo"}); err == nil || !strings.Contains(err.Error(), "允许范围") {
		t.Fatalf("enum mismatch error = %v", err)
	}
}

func TestBuildArgsRequiredAndTypes(t *testing.T) {
	pos := 0
	def := Definition{Name: "typed", Command: "tool", Parameters: []Parameter{
		{Name: "target", Type: "string", Required: true, Position: &pos, Format: "positional"},
		{Name: "count", Type: "int", Flag: "-c", Format: "flag"},
		{Name: "ratio", Type: "number", Flag: "-r", Format: "flag"},
		{Name: "enabled", Type: "bool", Flag: "-e", Format: "flag"},
		{Name: "items", Type: "array", Flag: "-i", Format: "flag"},
		{Name: "meta", Type: "object", Flag: "-m", Format: "flag"},
	}}
	tests := []struct {
		name    string
		input   map[string]any
		want    []string
		wantErr string
	}{
		{name: "valid all types", input: map[string]any{
			"target": "host", "count": float64(4), "ratio": 0.5, "enabled": true,
			"items": []any{"a", float64(2), true}, "meta": map[string]any{"k": "v"},
		}, want: []string{"host", "-c", "4", "-r", "0.5", "-e", "-i", "a,2,true", "-m", `{"k":"v"}`}},
		{name: "object json string passthrough", input: map[string]any{"target": "host", "meta": `{"a":1}`}, want: []string{"host", "-m", `{"a":1}`}},
		{name: "missing required", input: map[string]any{"count": float64(1)}, wantErr: "缺少必需参数: target"},
		{name: "empty required", input: map[string]any{"target": "   "}, wantErr: "缺少必需参数: target"},
		{name: "int rejects fraction", input: map[string]any{"target": "h", "count": 1.5}, wantErr: "整数"},
		{name: "int rejects string", input: map[string]any{"target": "h", "count": "3"}, wantErr: "整数"},
		{name: "number rejects string", input: map[string]any{"target": "h", "ratio": "0.5"}, wantErr: "数值"},
		{name: "bool rejects string", input: map[string]any{"target": "h", "enabled": "true"}, wantErr: "bool"},
		{name: "array rejects scalar", input: map[string]any{"target": "h", "items": "a,b"}, wantErr: "数组"},
		{name: "array rejects nested", input: map[string]any{"target": "h", "items": []any{[]any{"x"}}}, wantErr: "标量"},
		{name: "object rejects invalid json string", input: map[string]any{"target": "h", "meta": "{oops"}, wantErr: "JSON 对象"},
		{name: "string rejects number", input: map[string]any{"target": float64(5)}, wantErr: "string"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildArgs(def, tc.input)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildArgs: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("argv = %#v, want %#v", got, tc.want)
			}
		})
	}
}
