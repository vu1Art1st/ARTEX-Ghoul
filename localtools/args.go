package localtools

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Execution tool names. These wrap arbitrary code execution and are given
// explicit approval semantics plus the same command safety floor as Bash.
const (
	ExecToolName           = "exec"
	PythonScriptToolName   = "execute-python-script"
	InstallPackageToolName = "install-python-package"
)

// IsExecutionTool reports whether name is one of the execution-class YAML
// tools that require explicit approval and the shared command guard.
func IsExecutionTool(name string) bool {
	switch name {
	case ExecToolName, PythonScriptToolName, InstallPackageToolName:
		return true
	}
	return false
}

// BuildArgs maps structured model input onto an argv slice for the command.
// It never invokes a shell: every returned element is one literal argv entry.
// Flag/positional/combined/template formats, enum options, defaults, booleans
// (false omitted), the allowlisted additional_args tokenizer, and nmap
// scan_type override semantics are applied here.
func BuildArgs(tool Definition, input map[string]any) ([]string, error) {
	if input == nil {
		input = map[string]any{}
	}

	// exec-only switches: validated here, consumed by Executor (shell choice
	// and workspace-pinned cwd), never rendered as ordinary arguments.
	if tool.Name == ExecToolName {
		if _, err := resolveExecShell(tool, input); err != nil {
			return nil, err
		}
		if raw, ok := input["workdir"]; ok && raw != nil {
			if _, isStr := raw.(string); !isStr {
				return nil, fmt.Errorf("参数 workdir 需要 string 类型")
			}
		}
	}

	var flags []string
	positional := map[int]string{}
	maxPosition := -1
	for _, p := range tool.Parameters {
		if p.Name == "" || specialSkipped(tool, p.Name) {
			continue
		}
		raw, present := input[p.Name]
		if !present || raw == nil || isEmptyStringValue(raw) {
			if p.Default != nil {
				raw, present = p.Default, true
			} else {
				present = false
			}
		}
		if !present {
			if p.Required {
				return nil, fmt.Errorf("缺少必需参数: %s", p.Name)
			}
			continue
		}
		norm, err := validateParamValue(p, raw)
		if err != nil {
			return nil, err
		}
		if isBoolType(p.Type) && p.Position == nil {
			// Booleans without a position are switches: true adds the flag,
			// false adds nothing at all.
			if truthy(norm) && p.Flag != "" {
				flags = append(flags, p.Flag)
			}
			continue
		}
		formatted, err := formatParamValue(p, norm)
		if err != nil {
			return nil, err
		}
		if formatted == "" {
			continue
		}
		if p.Position != nil {
			pos := *p.Position
			if pos < 0 {
				return nil, fmt.Errorf("参数 %s 的 position 不能为负数", p.Name)
			}
			positional[pos] = formatted
			if pos > maxPosition {
				maxPosition = pos
			}
			continue
		}
		tokens, err := renderFlag(p, formatted)
		if err != nil {
			return nil, err
		}
		flags = append(flags, tokens...)
	}

	// Ordering: position 0 first, then flags, then positions 1..N. This lets a
	// required target sit at position 1 while option flags still precede it.
	out := make([]string, 0, len(flags)+maxPosition+2)
	if value, ok := positional[0]; ok {
		out = append(out, value)
	}
	out = append(out, flags...)
	for pos := 1; pos <= maxPosition; pos++ {
		if value, ok := positional[pos]; ok {
			out = append(out, value)
		}
	}

	additional, err := buildAdditionalArgs(tool, input)
	if err != nil {
		return nil, err
	}
	out = append(out, additional...)

	if tool.Name == "nmap" {
		scanArgs, err := buildNmapScanType(input)
		if err != nil {
			return nil, err
		}
		out = append(scanArgs, out...)
	}
	return out, nil
}

// specialSkipped reports whether the regular parameter renderer must skip the
// named parameter because a dedicated path validates and renders it.
func specialSkipped(tool Definition, name string) bool {
	switch name {
	case "additional_args":
		return true
	case "scan_type":
		return tool.Name == "nmap"
	case "shell", "workdir":
		return tool.Name == ExecToolName
	}
	return false
}

// buildAdditionalArgs tokenizes the free-form additional_args input. Only tools
// whose definition declares an additional_args parameter (the allowlist) may
// use it; unlisted tools reject a non-empty attempt.
func buildAdditionalArgs(tool Definition, input map[string]any) ([]string, error) {
	raw, present := input["additional_args"]
	if !present || raw == nil || isEmptyStringValue(raw) {
		if p, declared := tool.Parameter("additional_args"); declared && p.Required {
			return nil, fmt.Errorf("缺少必需参数: additional_args")
		}
		return nil, nil
	}
	p, declared := tool.Parameter("additional_args")
	if !declared {
		return nil, fmt.Errorf("工具 %s 未开放 additional_args 参数", tool.Name)
	}
	if !isStringType(p.Type) {
		return nil, fmt.Errorf("参数 additional_args 需要 string 类型")
	}
	text, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("参数 additional_args 需要 string 类型")
	}
	tokens, err := SplitArgs(text)
	if err != nil {
		return nil, fmt.Errorf("additional_args 无效: %w", err)
	}
	return tokens, nil
}

// buildNmapScanType tokenizes nmap scan_type; when present the executor drops
// the definition's default args so this list fully replaces them.
func buildNmapScanType(input map[string]any) ([]string, error) {
	raw, present := input["scan_type"]
	if !present || raw == nil || isEmptyStringValue(raw) {
		return nil, nil
	}
	text, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("参数 scan_type 需要 string 类型")
	}
	tokens, err := SplitArgs(text)
	if err != nil {
		return nil, fmt.Errorf("scan_type 无效: %w", err)
	}
	return tokens, nil
}

// resolveExecShell resolves and validates the exec tool's shell switch. Only
// sh and bash are accepted; the enum is enforced even if a definition omits
// its options list.
func resolveExecShell(tool Definition, input map[string]any) (string, error) {
	shell := "sh"
	if p, ok := tool.Parameter("shell"); ok {
		if s, isStr := p.Default.(string); isStr && strings.TrimSpace(s) != "" {
			shell = strings.TrimSpace(s)
		}
		if raw, present := input["shell"]; present && raw != nil && !isEmptyStringValue(raw) {
			s, isStr := raw.(string)
			if !isStr {
				return "", fmt.Errorf("参数 shell 需要 string 类型")
			}
			shell = strings.TrimSpace(s)
		}
		if len(p.Options) > 0 && !optionAllowed(p.Options, shell) {
			return "", fmt.Errorf("参数 shell 的值 %q 不在允许范围 %v 内", shell, p.Options)
		}
	}
	switch shell {
	case "sh", "bash":
		return shell, nil
	default:
		return "", fmt.Errorf("不支持的 shell %q：仅允许 sh、bash", shell)
	}
}

// validateParamValue enforces the declared type and enum options, returning a
// normalized Go value for formatting.
func validateParamValue(p Parameter, raw any) (any, error) {
	var norm any
	switch strings.ToLower(strings.TrimSpace(p.Type)) {
	case "bool", "boolean":
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("参数 %s 需要 bool 类型", p.Name)
		}
		norm = b
	case "int", "integer":
		n, ok := toInt64(raw)
		if !ok {
			return nil, fmt.Errorf("参数 %s 需要整数类型", p.Name)
		}
		norm = n
	case "float", "number":
		f, ok := toFloat64(raw)
		if !ok {
			return nil, fmt.Errorf("参数 %s 需要数值类型", p.Name)
		}
		norm = f
	case "array":
		switch items := raw.(type) {
		case []any:
			for _, item := range items {
				if !isScalar(item) {
					return nil, fmt.Errorf("参数 %s 的数组元素需要标量", p.Name)
				}
			}
			norm = items
		case []string:
			norm = items
		default:
			return nil, fmt.Errorf("参数 %s 需要数组类型", p.Name)
		}
	case "object":
		switch v := raw.(type) {
		case map[string]any:
			norm = v
		case string:
			trimmed := strings.TrimSpace(v)
			if !json.Valid([]byte(trimmed)) {
				return nil, fmt.Errorf("参数 %s 需要合法 JSON 对象", p.Name)
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
				return nil, fmt.Errorf("参数 %s 需要合法 JSON 对象", p.Name)
			}
			norm = obj
		default:
			return nil, fmt.Errorf("参数 %s 需要对象类型", p.Name)
		}
	default:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("参数 %s 需要 string 类型", p.Name)
		}
		norm = s
	}
	if len(p.Options) > 0 {
		text := enumText(norm)
		if !optionAllowed(p.Options, text) {
			return nil, fmt.Errorf("参数 %s 的值 %q 不在允许范围 %v 内", p.Name, text, p.Options)
		}
	}
	return norm, nil
}

func enumText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return scalarText(x)
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			parts = append(parts, scalarText(item))
		}
		return strings.Join(parts, ",")
	case []string:
		return strings.Join(x, ",")
	default:
		return scalarText(v)
	}
}

func optionAllowed(options []string, value string) bool {
	for _, o := range options {
		if o == value {
			return true
		}
	}
	return false
}

func formatParamValue(p Parameter, value any) (string, error) {
	switch strings.ToLower(strings.TrimSpace(p.Type)) {
	case "array":
		switch items := value.(type) {
		case []any:
			parts := make([]string, 0, len(items))
			for _, item := range items {
				parts = append(parts, scalarText(item))
			}
			return cleanPorts(p.Name, strings.Join(parts, ",")), nil
		case []string:
			return cleanPorts(p.Name, strings.Join(items, ",")), nil
		}
	case "object":
		if obj, ok := value.(map[string]any); ok {
			raw, err := json.Marshal(obj)
			if err != nil {
				return "", fmt.Errorf("参数 %s 无法序列化为 JSON: %w", p.Name, err)
			}
			return string(raw), nil
		}
		if text, ok := value.(string); ok {
			return text, nil
		}
	case "int", "integer":
		if n, ok := toInt64(value); ok {
			return cleanPorts(p.Name, strconv.FormatInt(n, 10)), nil
		}
	case "float", "number":
		if f, ok := toFloat64(value); ok {
			return cleanPorts(p.Name, scalarText(f)), nil
		}
	}
	return cleanPorts(p.Name, scalarText(value)), nil
}

// cleanPorts strips spaces from port lists so values like "80, 443" become
// "80,443" without making the model guess the exact nmap syntax.
func cleanPorts(name, value string) string {
	if name == "ports" {
		return strings.ReplaceAll(value, " ", "")
	}
	return value
}

// renderFlag renders a non-positional parameter using its format.
func renderFlag(p Parameter, value string) ([]string, error) {
	format := strings.ToLower(strings.TrimSpace(p.Format))
	switch format {
	case "combined":
		if p.Flag == "" {
			return []string{value}, nil
		}
		return []string{p.Flag + "=" + value}, nil
	case "template":
		if strings.TrimSpace(p.Template) == "" {
			if p.Flag == "" {
				return []string{value}, nil
			}
			return []string{p.Flag, value}, nil
		}
		return expandTemplate(p, value), nil
	case "positional":
		return []string{value}, nil
	case "", "flag":
		if p.Flag == "" {
			return []string{value}, nil
		}
		return []string{p.Flag, value}, nil
	default:
		// Unknown formats fall back to plain flag semantics, matching the
		// documented baseline behavior instead of silently dropping a value.
		if p.Flag == "" {
			return []string{value}, nil
		}
		return []string{p.Flag, value}, nil
	}
}

// expandTemplate expands {flag}, {value}, and {name} placeholders and splits
// the template on whitespace OUTSIDE placeholders. A substituted value keeps
// spaces intact as one argv token.
func expandTemplate(p Parameter, value string) []string {
	const (
		sentinelFlag  = "\x00flag\x00"
		sentinelValue = "\x00value\x00"
		sentinelName  = "\x00name\x00"
	)
	expanded := strings.NewReplacer(
		"{flag}", sentinelFlag,
		"{value}", sentinelValue,
		"{name}", sentinelName,
	).Replace(p.Template)
	fields := strings.Fields(expanded)
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		token := strings.NewReplacer(
			sentinelFlag, p.Flag,
			sentinelValue, value,
			sentinelName, p.Name,
		).Replace(field)
		if token == "" {
			continue
		}
		out = append(out, token)
	}
	return out
}

// SplitArgs tokenizes free-form additional arguments into argv entries. It
// understands single quotes, double quotes, and backslash escapes, but performs
// no variable expansion, command substitution, globbing, or operator parsing:
// every character is data. The tokens are passed straight to exec, never to a
// shell.
func SplitArgs(input string) ([]string, error) {
	if strings.TrimSpace(input) == "" {
		return nil, nil
	}
	var (
		tokens  []string
		current strings.Builder
		inToken bool
		quote   rune
		escaped bool
	)
	flush := func() {
		if inToken {
			tokens = append(tokens, current.String())
			current.Reset()
			inToken = false
		}
	}
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if escaped {
			current.WriteRune(r)
			inToken = true
			escaped = false
			continue
		}
		if quote != 0 {
			if r == '\\' && quote == '"' {
				// Inside double quotes a backslash only escapes a quote or
				// another backslash; other sequences stay literal (so regexes
				// such as "\d+" survive).
				if i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
					escaped = true
					inToken = true
					continue
				}
				current.WriteRune('\\')
				inToken = true
				continue
			}
			if r == quote {
				quote = 0
				inToken = true
				continue
			}
			current.WriteRune(r)
			inToken = true
			continue
		}
		switch r {
		case '\\':
			escaped = true
			inToken = true
		case '\'', '"':
			quote = r
			inToken = true
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			current.WriteRune(r)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("引号未闭合")
	}
	if escaped {
		current.WriteRune('\\')
		inToken = true
	}
	flush()
	return tokens, nil
}

func isEmptyStringValue(v any) bool {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func isStringType(typ string) bool {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "", "string":
		return true
	}
	return false
}

func isBoolType(typ string) bool {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "bool", "boolean":
		return true
	}
	return false
}

func toInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x != math.Trunc(x) {
			return 0, false
		}
		return int64(x), true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
			return 0, false
		}
		return int64(f), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	}
	return 0, false
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case float32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes", "on":
			return true
		}
	}
	return false
}

func isScalar(v any) bool {
	switch v.(type) {
	case nil, string, bool, int, int32, int64, float32, float64, json.Number:
		return true
	}
	return false
}

func scalarText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case float32:
		return scalarText(float64(x))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case json.Number:
		return x.String()
	default:
		return fmt.Sprintf("%v", v)
	}
}

// noMatchCommandPattern recognises shell commands whose exit code 1 commonly
// means "no match" rather than failure.
var noMatchCommandPattern = regexp.MustCompile(`(?i)(^|[\s;&|()])(grep|rg)([\s;&|()]|$)`)
