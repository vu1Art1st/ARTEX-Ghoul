package server

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// Sophon absorption feature switches (V3).
//
// Convention: explicit environment variables (GHOUL_* preferred, ARTEX_* legacy
// fallback) win; otherwise the value stored by the settings page (DB key) is
// used; otherwise the documented default applies. Empty env = unset.
const (
	settingYAMLToolsEnabled               = "yaml_tools_enabled"
	settingYAMLToolsDir                   = "yaml_tools_dir"
	settingToolsPathExtra                 = "tools_path_extra"
	settingAgentToolRegistryEnabled       = "agent_tool_registry_enabled"
	settingToolCatalogEnabled             = "tool_catalog_enabled"
	settingToolCatalogSourceBuildEnabled  = "tool_catalog_source_build_enabled"
	settingToolCatalogAgentInstallEnabled = "tool_catalog_agent_install_enabled"
	settingMCPMaxConcurrentPerServer      = "mcp_max_concurrent_per_server"
	settingMCPMaxConcurrentTotal          = "mcp_max_concurrent_total"
	settingMCPStructuredContentEnabled    = "mcp_structured_content_enabled"
	settingWebShellEnabled                = "webshell_enabled"
	settingGodzillaEnabled                = "godzilla_enabled"
	settingGodzillaJar                    = "godzilla_jar"
	settingGodzillaTLSVerify              = "godzilla_tls_verify"
	settingGodzillaTimeout                = "godzilla_timeout"
	settingJDK17Dir                       = "jdk17_dir"
	settingPayloadFactoryEnabled          = "payload_factory_enabled"
	settingPayloadPlaintextSecrets        = "payload_plaintext_secrets"
	settingTunnelAllowProxy               = "tunnel_allow_proxy"
	settingSuo5Path                       = "suo5_path"
	settingSuo5PayloadsDir                = "suo5_payloads_dir"
)

func sophonEnvRaw(env, legacy string) (string, bool) {
	if v := strings.TrimSpace(os.Getenv(env)); v != "" {
		return v, true
	}
	if legacy != "" {
		if v := strings.TrimSpace(os.Getenv(legacy)); v != "" {
			return v, true
		}
	}
	return "", false
}

func sophonParseBool(v string, def bool) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return def
	}
	switch v {
	case "1", "true", "on", "yes", "enabled", "reviewed":
		return true
	case "0", "false", "off", "no", "disabled":
		return false
	default:
		return def
	}
}

func sophonBool(pg *db.DB, env, legacy, setting string, def bool) bool {
	if v, ok := sophonEnvRaw(env, legacy); ok {
		return sophonParseBool(v, def)
	}
	if pg != nil {
		return pg.GetBool(setting, def)
	}
	return def
}

func sophonString(pg *db.DB, env, legacy, setting, def string) string {
	if v, ok := sophonEnvRaw(env, legacy); ok {
		return v
	}
	if pg != nil {
		if v, ok, _ := pg.GetSetting(setting); ok {
			return strings.TrimSpace(v)
		}
	}
	return def
}

func sophonInt(pg *db.DB, env, legacy, setting string, def int) int {
	if v, ok := sophonEnvRaw(env, legacy); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	if pg != nil {
		if v, ok, _ := pg.GetSetting(setting); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
	}
	return def
}

func (s *Server) pgOrNil() *db.DB {
	if s == nil || s.m == nil {
		return nil
	}
	return s.m.pg
}

// yamlToolsMode returns "off" | "on" | "reviewed".
func (s *Server) yamlToolsMode() string {
	raw := ""
	explicit := false
	if v, ok := sophonEnvRaw("GHOUL_YAML_TOOLS", "ARTEX_YAML_TOOLS"); ok {
		raw, explicit = v, true
	} else if pg := s.pgOrNil(); pg != nil {
		if v, ok, _ := pg.GetSetting(settingYAMLToolsEnabled); ok {
			raw, explicit = strings.TrimSpace(v), true
		}
	}
	if !explicit {
		return "off"
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "reviewed":
		return "reviewed"
	case "1", "true", "on", "yes", "enabled":
		return "on"
	default:
		return "off"
	}
}

func (s *Server) yamlToolsEnabled() bool { return s.yamlToolsMode() != "off" }
func (s *Server) yamlToolsDir() string {
	return sophonString(s.pgOrNil(), "GHOUL_TOOLS_DIR", "ARTEX_TOOLS_DIR", settingYAMLToolsDir, "")
}
func (s *Server) toolsPathExtra() string {
	return sophonString(s.pgOrNil(), "GHOUL_TOOLS_PATH_EXTRA", "ARTEX_TOOLS_PATH_EXTRA", settingToolsPathExtra, "")
}
func (s *Server) agentToolRegistryEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_AGENT_TOOL_REGISTRY", "ARTEX_AGENT_TOOL_REGISTRY", settingAgentToolRegistryEnabled, false)
}
func (s *Server) toolCatalogEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_TOOL_CATALOG", "ARTEX_TOOL_CATALOG", settingToolCatalogEnabled, true)
}
func (s *Server) toolCatalogSourceBuildEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_TOOL_CATALOG_SOURCE_BUILD", "ARTEX_TOOL_CATALOG_SOURCE_BUILD", settingToolCatalogSourceBuildEnabled, false)
}
func (s *Server) toolCatalogAgentInstallEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_TOOL_CATALOG_AGENT_INSTALL", "ARTEX_TOOL_CATALOG_AGENT_INSTALL", settingToolCatalogAgentInstallEnabled, false)
}
func (s *Server) mcpMaxConcurrentPerServer() int {
	return sophonInt(s.pgOrNil(), "GHOUL_MCP_MAX_CONCURRENT_PER_SERVER", "ARTEX_MCP_MAX_CONCURRENT_PER_SERVER", settingMCPMaxConcurrentPerServer, 0)
}
func (s *Server) mcpMaxConcurrentTotal() int {
	return sophonInt(s.pgOrNil(), "GHOUL_MCP_MAX_CONCURRENT_TOTAL", "ARTEX_MCP_MAX_CONCURRENT_TOTAL", settingMCPMaxConcurrentTotal, 0)
}
func (s *Server) mcpStructuredContentEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_MCP_STRUCTURED_CONTENT", "ARTEX_MCP_STRUCTURED_CONTENT", settingMCPStructuredContentEnabled, false)
}
func (s *Server) webShellEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_WEBSHELL_ENABLED", "ARTEX_WEBSHELL_ENABLED", settingWebShellEnabled, false)
}
func (s *Server) godzillaEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_WEBSHELL_GODZILLA", "ARTEX_WEBSHELL_GODZILLA", settingGodzillaEnabled, false)
}
func (s *Server) godzillaJarPath() string {
	return sophonString(s.pgOrNil(), "GHOUL_GODZILLA_JAR", "ARTEX_GODZILLA_JAR", settingGodzillaJar, "")
}
func (s *Server) godzillaTLSVerify() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_GODZILLA_TLS_VERIFY", "ARTEX_GODZILLA_TLS_VERIFY", settingGodzillaTLSVerify, true)
}
func (s *Server) godzillaTimeoutSeconds() int {
	n := sophonInt(s.pgOrNil(), "GHOUL_GODZILLA_TIMEOUT", "ARTEX_GODZILLA_TIMEOUT", settingGodzillaTimeout, 10)
	if n < 1 {
		n = 10
	}
	if n > 120 {
		n = 120
	}
	return n
}
func (s *Server) jdk17Dir() string {
	return sophonString(s.pgOrNil(), "GHOUL_JDK17_DIR", "ARTEX_JDK17_DIR", settingJDK17Dir, "")
}
func (s *Server) payloadFactoryEnabled() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_WEBSHELL_PAYLOAD_FACTORY", "ARTEX_WEBSHELL_PAYLOAD_FACTORY", settingPayloadFactoryEnabled, false)
}
func (s *Server) payloadPlaintextSecrets() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT", "ARTEX_WEBSHELL_PAYLOAD_PLAINTEXT", settingPayloadPlaintextSecrets, false)
}
func (s *Server) tunnelAllowProxy() bool {
	return sophonBool(s.pgOrNil(), "GHOUL_TUNNEL_ALLOW_PROXY", "ARTEX_TUNNEL_ALLOW_PROXY", settingTunnelAllowProxy, false)
}
func (s *Server) suo5Path() string {
	return sophonString(s.pgOrNil(), "GHOUL_SUO5_PATH", "ARTEX_SUO5_PATH", settingSuo5Path, "")
}
func (s *Server) suo5PayloadsDir() string {
	return sophonString(s.pgOrNil(), "GHOUL_SUO5_PAYLOADS_DIR", "ARTEX_SUO5_PAYLOADS_DIR", settingSuo5PayloadsDir, "")
}
func (s *Server) payloadMaxBytes() int64 {
	const def = 10 * 1024 * 1024
	if v, ok := sophonEnvRaw("GHOUL_WEBSHELL_PAYLOAD_MAX_BYTES", "ARTEX_WEBSHELL_PAYLOAD_MAX_BYTES"); ok {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// sophonEnvOverrides reports which UI settings are currently pinned by an
// explicit environment variable, so the settings page can lock those controls.
func sophonEnvOverrides() map[string]bool {
	pairs := map[string][2]string{
		settingYAMLToolsEnabled:               {"GHOUL_YAML_TOOLS", "ARTEX_YAML_TOOLS"},
		settingYAMLToolsDir:                   {"GHOUL_TOOLS_DIR", "ARTEX_TOOLS_DIR"},
		settingToolsPathExtra:                 {"GHOUL_TOOLS_PATH_EXTRA", "ARTEX_TOOLS_PATH_EXTRA"},
		settingAgentToolRegistryEnabled:       {"GHOUL_AGENT_TOOL_REGISTRY", "ARTEX_AGENT_TOOL_REGISTRY"},
		settingToolCatalogEnabled:             {"GHOUL_TOOL_CATALOG", "ARTEX_TOOL_CATALOG"},
		settingToolCatalogSourceBuildEnabled:  {"GHOUL_TOOL_CATALOG_SOURCE_BUILD", "ARTEX_TOOL_CATALOG_SOURCE_BUILD"},
		settingToolCatalogAgentInstallEnabled: {"GHOUL_TOOL_CATALOG_AGENT_INSTALL", "ARTEX_TOOL_CATALOG_AGENT_INSTALL"},
		settingMCPMaxConcurrentPerServer:      {"GHOUL_MCP_MAX_CONCURRENT_PER_SERVER", "ARTEX_MCP_MAX_CONCURRENT_PER_SERVER"},
		settingMCPMaxConcurrentTotal:          {"GHOUL_MCP_MAX_CONCURRENT_TOTAL", "ARTEX_MCP_MAX_CONCURRENT_TOTAL"},
		settingMCPStructuredContentEnabled:    {"GHOUL_MCP_STRUCTURED_CONTENT", "ARTEX_MCP_STRUCTURED_CONTENT"},
		settingWebShellEnabled:                {"GHOUL_WEBSHELL_ENABLED", "ARTEX_WEBSHELL_ENABLED"},
		settingGodzillaEnabled:                {"GHOUL_WEBSHELL_GODZILLA", "ARTEX_WEBSHELL_GODZILLA"},
		settingGodzillaJar:                    {"GHOUL_GODZILLA_JAR", "ARTEX_GODZILLA_JAR"},
		settingGodzillaTLSVerify:              {"GHOUL_GODZILLA_TLS_VERIFY", "ARTEX_GODZILLA_TLS_VERIFY"},
		settingGodzillaTimeout:                {"GHOUL_GODZILLA_TIMEOUT", "ARTEX_GODZILLA_TIMEOUT"},
		settingJDK17Dir:                       {"GHOUL_JDK17_DIR", "ARTEX_JDK17_DIR"},
		settingPayloadFactoryEnabled:          {"GHOUL_WEBSHELL_PAYLOAD_FACTORY", "ARTEX_WEBSHELL_PAYLOAD_FACTORY"},
		settingPayloadPlaintextSecrets:        {"GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT", "ARTEX_WEBSHELL_PAYLOAD_PLAINTEXT"},
		settingTunnelAllowProxy:               {"GHOUL_TUNNEL_ALLOW_PROXY", "ARTEX_TUNNEL_ALLOW_PROXY"},
		settingSuo5Path:                       {"GHOUL_SUO5_PATH", "ARTEX_SUO5_PATH"},
		settingSuo5PayloadsDir:                {"GHOUL_SUO5_PAYLOADS_DIR", "ARTEX_SUO5_PAYLOADS_DIR"},
	}
	out := make(map[string]bool, len(pairs))
	for key, pair := range pairs {
		if _, ok := sophonEnvRaw(pair[0], pair[1]); ok {
			out[key] = true
		}
	}
	return out
}

// sophonSettingsPayload is merged into GET /api/settings.
func (s *Server) sophonSettingsPayload() map[string]any {
	return map[string]any{
		"yaml_tools_enabled":                 s.yamlToolsMode(),
		"yaml_tools_dir":                     s.yamlToolsDir(),
		"tools_path_extra":                   s.toolsPathExtra(),
		"agent_tool_registry_enabled":        s.agentToolRegistryEnabled(),
		"tool_catalog_enabled":               s.toolCatalogEnabled(),
		"tool_catalog_source_build_enabled":  s.toolCatalogSourceBuildEnabled(),
		"tool_catalog_agent_install_enabled": s.toolCatalogAgentInstallEnabled(),
		"mcp_max_concurrent_per_server":      s.mcpMaxConcurrentPerServer(),
		"mcp_max_concurrent_total":           s.mcpMaxConcurrentTotal(),
		"mcp_structured_content_enabled":     s.mcpStructuredContentEnabled(),
		"webshell_enabled":                   s.webShellEnabled(),
		"godzilla_enabled":                   s.godzillaEnabled(),
		"godzilla_jar":                       s.godzillaJarPath(),
		"godzilla_tls_verify":                s.godzillaTLSVerify(),
		"godzilla_timeout":                   s.godzillaTimeoutSeconds(),
		"jdk17_dir":                          s.jdk17Dir(),
		"payload_factory_enabled":            s.payloadFactoryEnabled(),
		"payload_plaintext_secrets":          s.payloadPlaintextSecrets(),
		"tunnel_allow_proxy":                 s.tunnelAllowProxy(),
		"suo5_path":                          s.suo5Path(),
		"suo5_payloads_dir":                  s.suo5PayloadsDir(),
		"sophon_env_overrides":               sophonEnvOverrides(),
	}
}

// sophonSettingsPatch is the subset of PUT /api/settings owned by the Sophon
// absorption switches. Pointer fields let a partial PUT leave other values
// untouched, matching the rest of putSettings.
type sophonSettingsPatch struct {
	YAMLToolsEnabled               *string `json:"yaml_tools_enabled"`
	YAMLToolsDir                   *string `json:"yaml_tools_dir"`
	ToolsPathExtra                 *string `json:"tools_path_extra"`
	AgentToolRegistryEnabled       *bool   `json:"agent_tool_registry_enabled"`
	ToolCatalogEnabled             *bool   `json:"tool_catalog_enabled"`
	ToolCatalogSourceBuildEnabled  *bool   `json:"tool_catalog_source_build_enabled"`
	ToolCatalogAgentInstallEnabled *bool   `json:"tool_catalog_agent_install_enabled"`
	MCPMaxConcurrentPerServer      *int    `json:"mcp_max_concurrent_per_server"`
	MCPMaxConcurrentTotal          *int    `json:"mcp_max_concurrent_total"`
	MCPStructuredContentEnabled    *bool   `json:"mcp_structured_content_enabled"`
	WebShellEnabled                *bool   `json:"webshell_enabled"`
	GodzillaEnabled                *bool   `json:"godzilla_enabled"`
	GodzillaJar                    *string `json:"godzilla_jar"`
	GodzillaTLSVerify              *bool   `json:"godzilla_tls_verify"`
	GodzillaTimeout                *int    `json:"godzilla_timeout"`
	JDK17Dir                       *string `json:"jdk17_dir"`
	PayloadFactoryEnabled          *bool   `json:"payload_factory_enabled"`
	PayloadPlaintextSecrets        *bool   `json:"payload_plaintext_secrets"`
	TunnelAllowProxy               *bool   `json:"tunnel_allow_proxy"`
	Suo5Path                       *string `json:"suo5_path"`
	Suo5PayloadsDir                *string `json:"suo5_payloads_dir"`
}

func (s *Server) applySophonSettings(p sophonSettingsPatch) error {
	pg := s.pgOrNil()
	if pg == nil {
		return fmt.Errorf("数据库未就绪")
	}
	saveStr := func(key string, v *string, limit int) error {
		if v == nil {
			return nil
		}
		val := strings.TrimSpace(*v)
		if limit > 0 && len(val) > limit {
			return fmt.Errorf("%s 长度不能超过 %d", key, limit)
		}
		if strings.ContainsAny(val, "\x00\n\r") {
			return fmt.Errorf("%s 含非法换行/空字符", key)
		}
		return pg.SetSetting(key, val)
	}
	saveBool := func(key string, v *bool) error {
		if v == nil {
			return nil
		}
		return pg.SetBool(key, *v)
	}
	if p.YAMLToolsEnabled != nil {
		v := strings.ToLower(strings.TrimSpace(*p.YAMLToolsEnabled))
		switch v {
		case "off", "on", "reviewed":
		default:
			return fmt.Errorf("yaml_tools_enabled 只能是 off/on/reviewed")
		}
		if err := pg.SetSetting(settingYAMLToolsEnabled, v); err != nil {
			return err
		}
		if v != "off" {
			s.ensureYAMLInterceptTools()
		}
	}
	for _, item := range []struct {
		key   string
		v     *string
		limit int
	}{
		{settingYAMLToolsDir, p.YAMLToolsDir, 1024},
		{settingToolsPathExtra, p.ToolsPathExtra, 4096},
		{settingGodzillaJar, p.GodzillaJar, 1024},
		{settingJDK17Dir, p.JDK17Dir, 1024},
		{settingSuo5Path, p.Suo5Path, 1024},
		{settingSuo5PayloadsDir, p.Suo5PayloadsDir, 1024},
	} {
		if err := saveStr(item.key, item.v, item.limit); err != nil {
			return err
		}
	}
	for _, item := range []struct {
		key string
		v   *bool
	}{
		{settingAgentToolRegistryEnabled, p.AgentToolRegistryEnabled},
		{settingToolCatalogEnabled, p.ToolCatalogEnabled},
		{settingToolCatalogSourceBuildEnabled, p.ToolCatalogSourceBuildEnabled},
		{settingToolCatalogAgentInstallEnabled, p.ToolCatalogAgentInstallEnabled},
		{settingMCPStructuredContentEnabled, p.MCPStructuredContentEnabled},
		{settingWebShellEnabled, p.WebShellEnabled},
		{settingGodzillaEnabled, p.GodzillaEnabled},
		{settingGodzillaTLSVerify, p.GodzillaTLSVerify},
		{settingPayloadFactoryEnabled, p.PayloadFactoryEnabled},
		{settingPayloadPlaintextSecrets, p.PayloadPlaintextSecrets},
		{settingTunnelAllowProxy, p.TunnelAllowProxy},
	} {
		if err := saveBool(item.key, item.v); err != nil {
			return err
		}
	}
	for _, item := range []struct {
		key string
		v   *int
		min int
		max int
	}{
		{settingMCPMaxConcurrentPerServer, p.MCPMaxConcurrentPerServer, 0, 10000},
		{settingMCPMaxConcurrentTotal, p.MCPMaxConcurrentTotal, 0, 10000},
		{settingGodzillaTimeout, p.GodzillaTimeout, 1, 120},
	} {
		if item.v == nil {
			continue
		}
		if *item.v < item.min || *item.v > item.max {
			return fmt.Errorf("%s 必须在 %d-%d 之间", item.key, item.min, item.max)
		}
		if err := pg.SetSetting(item.key, strconv.Itoa(*item.v)); err != nil {
			return err
		}
	}
	s.afterSophonSettings(p)
	return nil
}

// afterSophonSettings re-seeds the affected tools when a page toggle changes at
// runtime, so enabling a feature in Settings makes its tools visible without a
// restart. Turning features off never needs cleanup: hostTools()/sessionTools()
// gate on the same live getters.
func (s *Server) afterSophonSettings(p sophonSettingsPatch) {
	ctx := context.Background()
	if p.YAMLToolsEnabled != nil {
		if err := s.seedYAMLTools(ctx); err != nil {
			log.Printf("[yaml-tools] 开关后 seed 失败: %v", err)
		}
		s.ensureYAMLInterceptTools()
	}
	if p.AgentToolRegistryEnabled != nil {
		s.seedAgentToolTools(ctx)
	}
	if p.ToolCatalogEnabled != nil {
		if err := s.seedToolCatalogTools(ctx); err != nil {
			log.Printf("[tool-catalog] 开关后 seed 失败: %v", err)
		}
	}
	if p.PayloadFactoryEnabled != nil || p.WebShellEnabled != nil || p.GodzillaEnabled != nil {
		s.seedPayloadTools(ctx)
		s.seedSessionTools()
	}
}
