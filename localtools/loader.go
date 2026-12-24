// Package localtools implements the native YAML local-tool runtime: loading
// declarative tool definitions, mapping structured model input to argv without
// a shell, running commands under the shared toolguard resource limits, and
// self-checking external dependencies.
//
// This is an independent implementation written for Ghoul. The YAML field
// model and mapping semantics follow the behavior specification recorded in
// docs/plans/sophon-absorption.md (B2); no third-party source, comments, or YAML
// text was copied.
package localtools

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// MaxTimeoutSeconds bounds a definition-level timeout_seconds value.
	MaxTimeoutSeconds = 3600
	// maxSummaryRunes bounds the model-facing fallback summary.
	maxSummaryRunes = 200
)

// Parameter describes one model-supplied input of a YAML tool and how it maps
// onto the command line.
type Parameter struct {
	Name        string   `yaml:"name" json:"name"`
	Type        string   `yaml:"type" json:"type"`
	Description string   `yaml:"description" json:"description"`
	Required    bool     `yaml:"required" json:"required,omitempty"`
	Flag        string   `yaml:"flag" json:"flag,omitempty"`
	Format      string   `yaml:"format" json:"format,omitempty"`
	Options     []string `yaml:"options" json:"options,omitempty"`
	Default     any      `yaml:"default" json:"default,omitempty"`
	Position    *int     `yaml:"position" json:"position,omitempty"`
	Template    string   `yaml:"template" json:"template,omitempty"`
}

// Definition is one YAML tool definition. The YAML keys mirror the declarative
// field model documented in docs/plans/sophon-absorption.md (B2).
type Definition struct {
	Name                 string            `yaml:"name" json:"name"`
	Command              string            `yaml:"command" json:"command"`
	Args                 []string          `yaml:"args" json:"args,omitempty"`
	Enabled              bool              `yaml:"enabled" json:"enabled"`
	ShortDescription     string            `yaml:"short_description" json:"short_description,omitempty"`
	Description          string            `yaml:"description" json:"description,omitempty"`
	Parameters           []Parameter       `yaml:"parameters" json:"parameters,omitempty"`
	Environment          map[string]string `yaml:"environment" json:"environment,omitempty"`
	TimeoutSeconds       int               `yaml:"timeout_seconds" json:"timeout_seconds,omitempty"`
	AllowedExitCodes     []int             `yaml:"allowed_exit_codes" json:"allowed_exit_codes,omitempty"`
	RequiresBinaries     []string          `yaml:"requires_binaries" json:"requires_binaries,omitempty"`
	RequiresPython       []string          `yaml:"requires_python" json:"requires_python,omitempty"`
	RequiresCapabilities []string          `yaml:"requires_capabilities" json:"requires_capabilities,omitempty"`

	// Source is the file path the definition was loaded from. It is runtime
	// metadata used by dependency checks and is never read from YAML.
	Source string `yaml:"-" json:"-"`
}

// LoadDir reads every *.yaml file in dir, skips definitions missing a name or
// command, normalizes environment/timeout/requirement fields, and returns the
// definitions sorted by name (then source path for stable ties). A definition
// that omits the enabled key is treated as enabled; an explicit enabled: false
// is preserved and keeps the definition out of registration/seeding.
func LoadDir(dir string) ([]Definition, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, fmt.Errorf("工具定义目录为空")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取工具定义目录 %s: %w", dir, err)
	}
	defs := make([]Definition, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".yaml") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取工具定义 %s: %w", path, err)
		}
		def, err := parseDefinition(raw)
		if err != nil {
			return nil, fmt.Errorf("解析工具定义 %s: %w", path, err)
		}
		def.Name = strings.TrimSpace(def.Name)
		def.Command = strings.TrimSpace(def.Command)
		if def.Name == "" || def.Command == "" {
			continue
		}
		def.Source = path
		def.TimeoutSeconds = normalizeTimeoutSeconds(def.TimeoutSeconds)
		def.Environment = normalizeEnvironment(def.Environment)
		def.RequiresBinaries = normalizeList(def.RequiresBinaries)
		def.RequiresPython = normalizeList(def.RequiresPython)
		def.RequiresCapabilities = normalizeList(def.RequiresCapabilities)
		def.AllowedExitCodes = normalizeExitCodes(def.AllowedExitCodes)
		def.Parameters = normalizeParameters(def.Parameters)
		def.Args = normalizeArgs(def.Args)
		defs = append(defs, def)
	}
	sort.SliceStable(defs, func(i, j int) bool {
		if defs[i].Name != defs[j].Name {
			return defs[i].Name < defs[j].Name
		}
		return defs[i].Source < defs[j].Source
	})
	return defs, nil
}

func parseDefinition(raw []byte) (Definition, error) {
	var def Definition
	if err := yaml.Unmarshal(raw, &def); err != nil {
		return def, err
	}
	// Distinguish "enabled omitted" from an explicit false: omitted defaults to
	// true, while explicit enabled: false disables the definition.
	var probe struct {
		Enabled *bool `yaml:"enabled"`
	}
	if err := yaml.Unmarshal(raw, &probe); err != nil {
		return def, err
	}
	if probe.Enabled == nil {
		def.Enabled = true
	}
	return def, nil
}

// Parameter returns the named parameter declaration, if any.
func (d Definition) Parameter(name string) (Parameter, bool) {
	for _, p := range d.Parameters {
		if p.Name == name {
			return p, true
		}
	}
	return Parameter{}, false
}

// Summary returns the short model-facing description. It prefers
// short_description; otherwise it falls back to the first non-empty line of
// description, bounded to at most 200 runes (including the ellipsis).
func (d Definition) Summary() string {
	if short := strings.TrimSpace(d.ShortDescription); short != "" {
		return short
	}
	for _, line := range strings.Split(d.Description, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		return truncateRunes(line, maxSummaryRunes)
	}
	return ""
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return string(runes[:max-3]) + "..."
}

// InputSchema renders the definition parameters as a JSON Schema object. The
// required list uses []any so the norma harness schema gate recognises it.
func (d Definition) InputSchema() map[string]any {
	properties := make(map[string]any, len(d.Parameters))
	required := make([]any, 0, len(d.Parameters))
	for _, p := range d.Parameters {
		if p.Name == "" {
			continue
		}
		prop := map[string]any{
			"type":        jsonType(p.Type),
			"description": strings.TrimSpace(p.Description),
		}
		if enum := schemaEnum(p); len(enum) > 0 {
			prop["enum"] = enum
		}
		if p.Default != nil {
			prop["default"] = p.Default
		}
		properties[p.Name] = prop
		if p.Required {
			required = append(required, p.Name)
		}
	}
	schema := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func jsonType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "bool", "boolean":
		return "boolean"
	case "int", "integer":
		return "integer"
	case "float", "number":
		return "number"
	case "array":
		return "array"
	case "object":
		return "object"
	default:
		return "string"
	}
}

// schemaEnum keeps the JSON Schema enum type consistent with the declared type.
// String options pass through; integer/number/boolean options are parsed so the
// emitted schema stays valid. Non-parsable options are left to BuildArgs.
func schemaEnum(p Parameter) []any {
	if len(p.Options) == 0 {
		return nil
	}
	switch jsonType(p.Type) {
	case "string":
		out := make([]any, 0, len(p.Options))
		for _, o := range p.Options {
			out = append(out, o)
		}
		return out
	case "boolean":
		out := make([]any, 0, len(p.Options))
		for _, o := range p.Options {
			switch strings.ToLower(strings.TrimSpace(o)) {
			case "true":
				out = append(out, true)
			case "false":
				out = append(out, false)
			default:
				return nil
			}
		}
		return out
	}
	return nil
}

func normalizeParameters(params []Parameter) []Parameter {
	if len(params) == 0 {
		return nil
	}
	out := make([]Parameter, 0, len(params))
	seen := make(map[string]bool, len(params))
	for _, p := range params {
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" || seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		p.Type = strings.ToLower(strings.TrimSpace(p.Type))
		p.Flag = strings.TrimSpace(p.Flag)
		if len(p.Options) > 0 {
			opts := make([]string, 0, len(p.Options))
			for _, o := range p.Options {
				o = strings.TrimSpace(o)
				if o != "" {
					opts = append(opts, o)
				}
			}
			p.Options = opts
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	copy(out, args)
	return out
}

func normalizeTimeoutSeconds(value int) int {
	if value < 0 {
		return 0
	}
	if value > MaxTimeoutSeconds {
		return MaxTimeoutSeconds
	}
	return value
}

func normalizeExitCodes(values []int) []int {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(values))
	out := make([]int, 0, len(values))
	for _, v := range values {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeList(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeEnvironment keeps only well-formed uppercase environment variable
// names with non-empty, NUL-free values.
func normalizeEnvironment(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	normalized := make(map[string]string, len(values))
	for key, value := range values {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" || strings.ContainsRune(value, 0) {
			continue
		}
		valid := true
		for i, r := range key {
			upper := r >= 'A' && r <= 'Z'
			digit := i > 0 && r >= '0' && r <= '9'
			if !upper && r != '_' && !digit {
				valid = false
				break
			}
		}
		if valid {
			normalized[key] = value
		}
	}
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}
