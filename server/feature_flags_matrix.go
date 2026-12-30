package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/envcompat"
	"github.com/Autumn-27/artex/internal/httpidentity"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/artex/traffic"
)

// G1.1 configuration matrix: one registry for existing and newly-defined
// feature flags. It drives the effective-value payload, PUT /api/settings
// updates for the new keys, and the append-only audit trail.
type featureFlagState struct {
	Enabled bool
	Source  string
	Err     error
}

type featureFlagDef struct {
	Key          string
	JSONKey      string
	SettingKey   string
	EnvKey       string
	LegacyEnvKey string
	Default      bool
	Protective   bool
	Stage        string
	Roles        []string
	Resolve      func(*Server) featureFlagState
}

func parseFlagText(raw string) (bool, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return false, false
	}
	if b, err := strconv.ParseBool(v); err == nil {
		return b, true
	}
	switch strings.ToLower(v) {
	case "on", "yes":
		return true, true
	case "off", "no":
		return false, true
	default:
		return false, false
	}
}

func parseSophonFlagText(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "on", "yes", "enabled", "reviewed":
		return true, true
	case "0", "false", "off", "no", "disabled":
		return false, true
	default:
		return false, false
	}
}

func (s *Server) flagLookup() agent.FeatureFlagSettingLookupFunc {
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil
	}
	pg := s.m.pg
	return func(key string) (string, bool, error) { return pg.GetSetting(key) }
}

func (s *Server) agentFlagState(key string, actual func() bool) featureFlagState {
	spec, _ := agent.FeatureFlagSpecByKey(key)
	raw, envSrc := envcompat.Lookup("GHOUL_"+key, "ARTEX_"+key)
	if envSrc != "" {
		if _, ok := parseFlagText(raw); !ok {
			return featureFlagState{actual(), "invalid_env", nil}
		}
		return featureFlagState{actual(), "env:" + envSrc, nil}
	}
	if s != nil && s.m != nil && s.m.pg != nil {
		sk := spec.SettingKey
		if sk == "" {
			sk = agent.FeatureFlagSettingKey(key)
		}
		_, found, err := s.m.pg.GetSetting(sk)
		if err != nil {
			return featureFlagState{actual(), "db_error", err}
		}
		if found {
			return featureFlagState{actual(), "db:" + sk, nil}
		}
	}
	return featureFlagState{actual(), "default", nil}
}

func (s *Server) newAgentFlagState(key string) featureFlagState {
	res := agent.ResolveFeatureFlagWithLookup(key, s.flagLookup())
	return featureFlagState{Enabled: res.Enabled, Source: res.Source, Err: res.Err}
}

func (s *Server) dbBoolFlagState(setting string, def bool) featureFlagState {
	if s == nil || s.m == nil || s.m.pg == nil {
		return featureFlagState{def, "default", nil}
	}
	raw, found, err := s.m.pg.GetSetting(setting)
	if err != nil {
		return featureFlagState{def, "db_error", err}
	}
	if !found {
		return featureFlagState{def, "default", nil}
	}
	return featureFlagState{raw == "true" || raw == "1", "db:" + setting, nil}
}

func (s *Server) envOnlyFlagState(env, legacy string, actual bool) featureFlagState {
	raw, src := envcompat.Lookup(env, legacy)
	if src == "" {
		return featureFlagState{actual, "default", nil}
	}
	if _, ok := parseFlagText(raw); !ok {
		return featureFlagState{actual, "invalid_env", nil}
	}
	return featureFlagState{actual, "env:" + src, nil}
}

func (s *Server) envThenDBFlagState(env, legacy string, setting string, def bool, actual bool) featureFlagState {
	raw, src := envcompat.Lookup(env, legacy)
	if src != "" {
		if _, ok := parseFlagText(raw); !ok {
			return featureFlagState{actual, "invalid_env", nil}
		}
		return featureFlagState{actual, "env:" + src, nil}
	}
	st := s.dbBoolFlagState(setting, def)
	st.Enabled = actual
	return st
}

func (s *Server) sophonFlagState(env, legacy, setting string, actual bool) featureFlagState {
	raw, src := envcompat.Lookup(env, legacy)
	if src != "" {
		if _, ok := parseSophonFlagText(raw); !ok {
			return featureFlagState{actual, "invalid_env", nil}
		}
		return featureFlagState{actual, "env:" + src, nil}
	}
	if s == nil || s.m == nil || s.m.pg == nil {
		return featureFlagState{actual, "default", nil}
	}
	_, found, err := s.m.pg.GetSetting(setting)
	if err != nil {
		return featureFlagState{actual, "db_error", err}
	}
	if found {
		return featureFlagState{actual, "db:" + setting, nil}
	}
	return featureFlagState{actual, "default", nil}
}

func buildFeatureFlagDefs() []featureFlagDef {
	actualExisting := map[string]func() bool{
		agent.FlagTaskArtifacts:     agent.TaskArtifactsEnabled,
		agent.FlagVision:            agent.VisionEnabled,
		agent.FlagCoverageLedger:    agent.CoverageLedgerEnabled,
		agent.FlagUntrustedBoundary: agent.UntrustedBoundaryEnabled,
		agent.FlagAntipoll:          agent.AntipollEnabled,
	}
	defs := make([]featureFlagDef, 0, 64)
	for _, spec := range agent.FeatureFlagSpecs() {
		spec := spec
		def := featureFlagDef{
			Key: spec.Key, JSONKey: spec.SettingKey, SettingKey: spec.SettingKey,
			EnvKey: "GHOUL_" + spec.Key, LegacyEnvKey: "ARTEX_" + spec.Key,
			Default: spec.Default, Protective: spec.Protective, Stage: spec.Stage, Roles: spec.Roles,
		}
		if spec.Stage == "existing" {
			actual := actualExisting[spec.Key]
			def.Resolve = func(s *Server) featureFlagState {
				return s.agentFlagState(spec.Key, actual)
			}
		} else {
			def.Resolve = func(s *Server) featureFlagState {
				return s.newAgentFlagState(spec.Key)
			}
		}
		defs = append(defs, def)
	}
	dbFlag := func(key, jsonKey, setting string, def bool, roles ...string) featureFlagDef {
		return featureFlagDef{
			Key: key, JSONKey: jsonKey, SettingKey: setting, Default: def,
			Stage: "existing", Roles: roles,
			Resolve: func(s *Server) featureFlagState { return s.dbBoolFlagState(setting, def) },
		}
	}
	defs = append(defs,
		featureFlagDef{
			Key: "ARTIFACT_PREVIEW", JSONKey: settingArtifactPreviewEnabled, SettingKey: settingArtifactPreviewEnabled,
			EnvKey: "GHOUL_ARTIFACT_PREVIEW", LegacyEnvKey: "ARTEX_ARTIFACT_PREVIEW",
			Default: false, Stage: "existing", Roles: []string{"reporter", "api"},
			Resolve: func(s *Server) featureFlagState {
				actual := s.artifactPreviewSettingEnabled()
				return s.envThenDBFlagState("GHOUL_ARTIFACT_PREVIEW", "ARTEX_ARTIFACT_PREVIEW", settingArtifactPreviewEnabled, false, actual)
			},
		},
		featureFlagDef{
			Key: "COVERAGE_MATRIX", JSONKey: settingCoverageMatrixEnabled, SettingKey: settingCoverageMatrixEnabled,
			EnvKey: "GHOUL_COVERAGE_MATRIX", LegacyEnvKey: "ARTEX_COVERAGE_MATRIX",
			Default: false, Stage: "existing", Roles: []string{"reporter", "api"},
			Resolve: func(s *Server) featureFlagState {
				actual := s.coverageMatrixEnabled()
				return s.envThenDBFlagState("GHOUL_COVERAGE_MATRIX", "ARTEX_COVERAGE_MATRIX", settingCoverageMatrixEnabled, false, actual)
			},
		},
		dbFlag("NOISE_GOVERNOR", settingNoiseGovernorEnabled, settingNoiseGovernorEnabled, false, "egress"),
		dbFlag("TRAFFIC_REWRITE", settingTrafficRewriteEnabled, settingTrafficRewriteEnabled, false, "traffic"),
		dbFlag("AGENT_TRAFFIC_BINDING", settingAgentTrafficBinding, settingAgentTrafficBinding, false, "worker", "planner"),
		dbFlag("FINDING_AUTO_MERGE", settingFindingAutoMergeEnabled, settingFindingAutoMergeEnabled, false, "finding-merger"),
		dbFlag("LLM_RECORD", settingLLMRecord, settingLLMRecord, false, "llmrec"),
		dbFlag("TRAFFIC_CAPTURE", settingTrafficCapture, settingTrafficCapture, false, "traffic"),
		dbFlag("WEB_SEARCH", settingWebSearchOn, settingWebSearchOn, false, "planner", "worker", "mainagent"),
		dbFlag("TASK_CONCURRENCY", settingConcurrencyOn, settingConcurrencyOn, false, "scheduler"),
		dbFlag("LLM_POOL", settingLLMPoolOn, settingLLMPoolOn, false, "llm"),
		dbFlag("LLM_POOL_BIND_FALLBACK", settingLLMPoolBindFallback, settingLLMPoolBindFallback, false, "llm"),
		dbFlag("CONSTRAINTS_INJECT_PLANNER", settingConstraintsInjectPlanner, settingConstraintsInjectPlanner, true, "planner"),
		dbFlag("CONSTRAINTS_INJECT_WORKER", settingConstraintsInjectWorker, settingConstraintsInjectWorker, true, "worker"),
		dbFlag("NOA_COMPACTION", settingNoaCompaction, settingNoaCompaction, false, "planner", "worker", "mainagent", "chat"),
		dbFlag("INTENT_BUDGET", settingIntentBudgetEnabled, settingIntentBudgetEnabled, true, "planner", "worker"),
		dbFlag("PLANNER_HANDOFF_SAVE", db.PlannerHandoffSaveSetting, db.PlannerHandoffSaveSetting, true, "planner"),
		dbFlag("PLANNER_HANDOFF_RESTORE", db.PlannerHandoffRestoreSetting, db.PlannerHandoffRestoreSetting, true, "planner"),
		featureFlagDef{
			Key: "RUNTIME_HTTP_IDENTITY", JSONKey: "http_identity_enabled", SettingKey: settingRuntimeHTTPIdentity,
			EnvKey: "GHOUL_HTTP_IDENTITY", LegacyEnvKey: "ARTEX_HTTP_IDENTITY",
			Default: true, Stage: "existing", Roles: []string{"egress", "http"},
			Resolve: func(s *Server) featureFlagState {
				actual := httpidentity.Enabled()
				return s.envThenDBFlagState("GHOUL_HTTP_IDENTITY", "ARTEX_HTTP_IDENTITY", settingRuntimeHTTPIdentity, true, actual)
			},
		},
		featureFlagDef{
			Key: "RUNTIME_TOOL_GUARD", JSONKey: "tool_guard_enabled", SettingKey: settingRuntimeToolGuard,
			EnvKey: "GHOUL_TOOL_GUARD", LegacyEnvKey: "ARTEX_TOOL_GUARD",
			Default: true, Stage: "existing", Roles: []string{"bash", "worker", "planner"},
			Resolve: func(s *Server) featureFlagState {
				actual := toolguard.Enabled()
				return s.envThenDBFlagState("GHOUL_TOOL_GUARD", "ARTEX_TOOL_GUARD", settingRuntimeToolGuard, true, actual)
			},
		},
		dbFlag("LLM_JUDGE_PRE_ASK", "llm_judge_pre_ask_enabled", "llm_judge_pre_ask_enabled", false, "intercept-reviewer"),
		dbFlag("NOTIFY_ENABLED", settingNotifyEnabled, settingNotifyEnabled, true, "notifier"),
		featureFlagDef{
			Key: "COMPLETION_REVIEW", JSONKey: "", SettingKey: "",
			EnvKey: "GHOUL_COMPLETION_REVIEW", LegacyEnvKey: "ARTEX_COMPLETION_REVIEW",
			Default: true, Stage: "existing", Roles: []string{"planner", "worker"},
			Resolve: func(s *Server) featureFlagState {
				return s.envOnlyFlagState("GHOUL_COMPLETION_REVIEW", "ARTEX_COMPLETION_REVIEW", completionReviewEnabled())
			},
		},
		featureFlagDef{
			Key: "DELIVERY_REPORT_V2", JSONKey: "", SettingKey: "",
			EnvKey: "GHOUL_DELIVERY_REPORT_V2", LegacyEnvKey: "ARTEX_DELIVERY_REPORT_V2",
			Default: true, Stage: "existing", Roles: []string{"reporter"},
			Resolve: func(s *Server) featureFlagState {
				return s.envOnlyFlagState("GHOUL_DELIVERY_REPORT_V2", "ARTEX_DELIVERY_REPORT_V2", deliveryReportV2Enabled())
			},
		},
		featureFlagDef{
			Key: "REPORT_EVAL", JSONKey: "", SettingKey: "",
			EnvKey: "GHOUL_REPORT_EVAL_ENABLED", LegacyEnvKey: "ARTEX_REPORT_EVAL_ENABLED",
			Default: false, Stage: "existing", Roles: []string{"reporter", "eval"},
			Resolve: func(s *Server) featureFlagState {
				return s.envOnlyFlagState("GHOUL_REPORT_EVAL_ENABLED", "ARTEX_REPORT_EVAL_ENABLED", reportEvalEnabled())
			},
		},
		featureFlagDef{
			Key: "RESTORE", JSONKey: "", SettingKey: "",
			EnvKey: "GHOUL_RESTORE", LegacyEnvKey: "ARTEX_RESTORE",
			Default: false, Stage: "existing", Roles: []string{"backup-restore"},
			Resolve: func(s *Server) featureFlagState {
				return s.envOnlyFlagState("GHOUL_RESTORE", "ARTEX_RESTORE", restoreEnabled())
			},
		},
		featureFlagDef{
			Key: "TAMPER_HOOKS", JSONKey: "", SettingKey: "",
			EnvKey: traffic.TamperHooksEnabledEnv, LegacyEnvKey: "ARTEX_TAMPER_HOOKS_ENABLED",
			Default: false, Stage: "existing", Roles: []string{"traffic"},
			Resolve: func(s *Server) featureFlagState {
				return s.envOnlyFlagState(traffic.TamperHooksEnabledEnv, "ARTEX_TAMPER_HOOKS_ENABLED", traffic.TamperHooksEnabledFromEnv())
			},
		},
		featureFlagDef{
			Key: "HONEYPOT_BUDGET", JSONKey: "", SettingKey: settingHoneypotBudgetEnabled,
			Default: false, Stage: "existing", Roles: []string{"scheduler", "planner"},
			Resolve: func(s *Server) featureFlagState { return s.dbBoolFlagState(settingHoneypotBudgetEnabled, false) },
		},
		featureFlagDef{
			Key: "MCP_SERVER", JSONKey: "", SettingKey: db.SettingMCPServerEnabled,
			Default: false, Stage: "existing", Roles: []string{"mcp"},
			Resolve: func(s *Server) featureFlagState { return s.dbBoolFlagState(db.SettingMCPServerEnabled, false) },
		},
		featureFlagDef{
			Key: "VULNINTEL_ENABLED", JSONKey: "", SettingKey: settingVulnIntelOn,
			Default: true, Stage: "existing", Roles: []string{"vulnintel"},
			Resolve: func(s *Server) featureFlagState { return s.dbBoolFlagState(settingVulnIntelOn, true) },
		},
		featureFlagDef{
			Key: "VULNINTEL_POC", JSONKey: "", SettingKey: settingVulnIntelPoc,
			Default: false, Stage: "existing", Roles: []string{"vulnintel"},
			Resolve: func(s *Server) featureFlagState { return s.dbBoolFlagState(settingVulnIntelPoc, false) },
		},
		featureFlagDef{
			Key: "EGRESS_BLACKLIST_SYNC", JSONKey: "", SettingKey: settingEgressBlacklistSync,
			Default: false, Stage: "existing", Roles: []string{"egress"},
			Resolve: func(s *Server) featureFlagState { return s.dbBoolFlagState(settingEgressBlacklistSync, false) },
		},
		featureFlagDef{
			Key: "YAML_TOOLS", JSONKey: settingYAMLToolsEnabled, SettingKey: settingYAMLToolsEnabled,
			EnvKey: "GHOUL_YAML_TOOLS", LegacyEnvKey: "ARTEX_YAML_TOOLS",
			Default: false, Stage: "existing", Roles: []string{"worker", "planner", "mainagent"},
			Resolve: func(s *Server) featureFlagState {
				actual := s.yamlToolsMode() != "off"
				if _, src := envcompat.Lookup("GHOUL_YAML_TOOLS", "ARTEX_YAML_TOOLS"); src != "" {
					return featureFlagState{actual, "env:" + src, nil}
				}
				if s.pgOrNil() != nil {
					_, found, err := s.pgOrNil().GetSetting(settingYAMLToolsEnabled)
					if err != nil {
						return featureFlagState{actual, "db_error", err}
					}
					if found {
						return featureFlagState{actual, "db:" + settingYAMLToolsEnabled, nil}
					}
				}
				return featureFlagState{actual, "default", nil}
			},
		},
		featureFlagDef{
			Key: "AGENT_TOOL_REGISTRY", JSONKey: settingAgentToolRegistryEnabled, SettingKey: settingAgentToolRegistryEnabled,
			EnvKey: "GHOUL_AGENT_TOOL_REGISTRY", LegacyEnvKey: "ARTEX_AGENT_TOOL_REGISTRY",
			Default: false, Stage: "existing", Roles: []string{"planner", "worker", "mainagent"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_AGENT_TOOL_REGISTRY", "ARTEX_AGENT_TOOL_REGISTRY", settingAgentToolRegistryEnabled, s.agentToolRegistryEnabled())
			},
		},
		featureFlagDef{
			Key: "TOOL_CATALOG", JSONKey: settingToolCatalogEnabled, SettingKey: settingToolCatalogEnabled,
			EnvKey: "GHOUL_TOOL_CATALOG", LegacyEnvKey: "ARTEX_TOOL_CATALOG",
			Default: true, Stage: "existing", Roles: []string{"planner", "worker", "mainagent"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_TOOL_CATALOG", "ARTEX_TOOL_CATALOG", settingToolCatalogEnabled, s.toolCatalogEnabled())
			},
		},
		featureFlagDef{
			Key: "TOOL_CATALOG_SOURCE_BUILD", JSONKey: settingToolCatalogSourceBuildEnabled, SettingKey: settingToolCatalogSourceBuildEnabled,
			EnvKey: "GHOUL_TOOL_CATALOG_SOURCE_BUILD", LegacyEnvKey: "ARTEX_TOOL_CATALOG_SOURCE_BUILD",
			Default: false, Stage: "existing", Roles: []string{"tool-catalog"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_TOOL_CATALOG_SOURCE_BUILD", "ARTEX_TOOL_CATALOG_SOURCE_BUILD", settingToolCatalogSourceBuildEnabled, s.toolCatalogSourceBuildEnabled())
			},
		},
		featureFlagDef{
			Key: "TOOL_CATALOG_AGENT_INSTALL", JSONKey: settingToolCatalogAgentInstallEnabled, SettingKey: settingToolCatalogAgentInstallEnabled,
			EnvKey: "GHOUL_TOOL_CATALOG_AGENT_INSTALL", LegacyEnvKey: "ARTEX_TOOL_CATALOG_AGENT_INSTALL",
			Default: false, Stage: "existing", Roles: []string{"tool-catalog"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_TOOL_CATALOG_AGENT_INSTALL", "ARTEX_TOOL_CATALOG_AGENT_INSTALL", settingToolCatalogAgentInstallEnabled, s.toolCatalogAgentInstallEnabled())
			},
		},
		featureFlagDef{
			Key: "MCP_STRUCTURED_CONTENT", JSONKey: settingMCPStructuredContentEnabled, SettingKey: settingMCPStructuredContentEnabled,
			EnvKey: "GHOUL_MCP_STRUCTURED_CONTENT", LegacyEnvKey: "ARTEX_MCP_STRUCTURED_CONTENT",
			Default: false, Stage: "existing", Roles: []string{"mcp"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_MCP_STRUCTURED_CONTENT", "ARTEX_MCP_STRUCTURED_CONTENT", settingMCPStructuredContentEnabled, s.mcpStructuredContentEnabled())
			},
		},
		featureFlagDef{
			Key: "WEBSHELL_ENABLED", JSONKey: settingWebShellEnabled, SettingKey: settingWebShellEnabled,
			EnvKey: "GHOUL_WEBSHELL_ENABLED", LegacyEnvKey: "ARTEX_WEBSHELL_ENABLED",
			Default: false, Stage: "existing", Roles: []string{"worker", "planner", "tools"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_WEBSHELL_ENABLED", "ARTEX_WEBSHELL_ENABLED", settingWebShellEnabled, s.webShellEnabled())
			},
		},
		featureFlagDef{
			Key: "GODZILLA_ENABLED", JSONKey: settingGodzillaEnabled, SettingKey: settingGodzillaEnabled,
			EnvKey: "GHOUL_WEBSHELL_GODZILLA", LegacyEnvKey: "ARTEX_WEBSHELL_GODZILLA",
			Default: false, Stage: "existing", Roles: []string{"worker", "planner", "tools"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_WEBSHELL_GODZILLA", "ARTEX_WEBSHELL_GODZILLA", settingGodzillaEnabled, s.godzillaEnabled())
			},
		},
		featureFlagDef{
			Key: "GODZILLA_TLS_VERIFY", JSONKey: settingGodzillaTLSVerify, SettingKey: settingGodzillaTLSVerify,
			EnvKey: "GHOUL_GODZILLA_TLS_VERIFY", LegacyEnvKey: "ARTEX_GODZILLA_TLS_VERIFY",
			Default: true, Stage: "existing", Roles: []string{"tools"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_GODZILLA_TLS_VERIFY", "ARTEX_GODZILLA_TLS_VERIFY", settingGodzillaTLSVerify, s.godzillaTLSVerify())
			},
		},
		featureFlagDef{
			Key: "PAYLOAD_FACTORY", JSONKey: settingPayloadFactoryEnabled, SettingKey: settingPayloadFactoryEnabled,
			EnvKey: "GHOUL_WEBSHELL_PAYLOAD_FACTORY", LegacyEnvKey: "ARTEX_WEBSHELL_PAYLOAD_FACTORY",
			Default: false, Stage: "existing", Roles: []string{"worker", "planner", "tools"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_WEBSHELL_PAYLOAD_FACTORY", "ARTEX_WEBSHELL_PAYLOAD_FACTORY", settingPayloadFactoryEnabled, s.payloadFactoryEnabled())
			},
		},
		featureFlagDef{
			Key: "PAYLOAD_PLAINTEXT_SECRETS", JSONKey: settingPayloadPlaintextSecrets, SettingKey: settingPayloadPlaintextSecrets,
			EnvKey: "GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT", LegacyEnvKey: "ARTEX_WEBSHELL_PAYLOAD_PLAINTEXT",
			Default: false, Stage: "existing", Roles: []string{"tools", "audit"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT", "ARTEX_WEBSHELL_PAYLOAD_PLAINTEXT", settingPayloadPlaintextSecrets, s.payloadPlaintextSecrets())
			},
		},
		featureFlagDef{
			Key: "TUNNEL_ALLOW_PROXY", JSONKey: settingTunnelAllowProxy, SettingKey: settingTunnelAllowProxy,
			EnvKey: "GHOUL_TUNNEL_ALLOW_PROXY", LegacyEnvKey: "ARTEX_TUNNEL_ALLOW_PROXY",
			Default: false, Stage: "existing", Roles: []string{"tunnel"},
			Resolve: func(s *Server) featureFlagState {
				return s.sophonFlagState("GHOUL_TUNNEL_ALLOW_PROXY", "ARTEX_TUNNEL_ALLOW_PROXY", settingTunnelAllowProxy, s.tunnelAllowProxy())
			},
		},
	)
	return defs
}

var featureFlagDefs = buildFeatureFlagDefs()

var featureFlagByKey = func() map[string]featureFlagDef {
	m := make(map[string]featureFlagDef, len(featureFlagDefs))
	for _, d := range featureFlagDefs {
		m[d.Key] = d
	}
	return m
}()

var featureFlagByJSONKey = func() map[string]featureFlagDef {
	m := make(map[string]featureFlagDef, len(featureFlagDefs))
	for _, d := range featureFlagDefs {
		if d.JSONKey != "" {
			m[d.JSONKey] = d
		}
	}
	return m
}()

func (s *Server) featureFlagsPayload() map[string]any {
	out := make(map[string]any, len(featureFlagDefs))
	for _, d := range featureFlagDefs {
		st := d.Resolve(s)
		item := map[string]any{
			"enabled":     st.Enabled,
			"source":      st.Source,
			"default":     d.Default,
			"setting_key": d.SettingKey,
			"env":         d.EnvKey,
			"legacy_env":  d.LegacyEnvKey,
			"protective":  d.Protective,
			"stage":       d.Stage,
			"roles":       d.Roles,
		}
		if st.Err != nil {
			item["settings_read_error"] = true
		}
		out[d.Key] = item
	}
	return out
}

// applyNewFeatureFlagSettings persists the I3-I8 flag keys accepted by
// PUT /api/settings. Existing switches keep their historical handlers.
func (s *Server) applyNewFeatureFlagSettings(body []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil // putSettings reports the malformed JSON in its own path
	}
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil
	}
	for key, val := range raw {
		d, ok := featureFlagByJSONKey[key]
		if !ok || d.Stage == "" || d.Stage == "existing" {
			continue
		}
		if strings.TrimSpace(string(val)) == "null" {
			return fmt.Errorf("%s 必须是布尔值", key)
		}
		var on bool
		if err := json.Unmarshal(val, &on); err != nil {
			return fmt.Errorf("%s 必须是布尔值", key)
		}
		if err := s.m.pg.SetBool(d.SettingKey, on); err != nil {
			return err
		}
	}
	return nil
}

func requestActor(r *http.Request) string {
	if r == nil {
		return "system"
	}
	if extractToken(r) == "" {
		return "anonymous"
	}
	return "ARTEX"
}

func (s *Server) writeFlagAudit(a db.FeatureFlagAudit) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	if _, err := s.m.pg.RecordFeatureFlagAudit(a); err != nil {
		log.Printf("[feature-flags] audit write failed flag=%s action=%s: %v", a.FlagKey, a.Action, err)
	}
}

// auditResolvedFeatureFlags records a startup snapshot so the effective value
// and source visible at runtime can be compared with the audit history across
// restarts.
func (s *Server) auditResolvedFeatureFlags() {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	for _, d := range featureFlagDefs {
		st := d.Resolve(s)
		s.writeFlagAudit(db.FeatureFlagAudit{
			FlagKey: d.Key, SettingKey: d.SettingKey, Action: "resolve", Source: st.Source,
			EffectiveValue: st.Enabled, Actor: "system:startup", Reason: "startup effective value",
		})
	}
}

func (s *Server) rawSettingValue(setting string) string {
	if setting == "" || s == nil || s.m == nil || s.m.pg == nil {
		return ""
	}
	v, _, _ := s.m.pg.GetSetting(setting)
	return v
}

func parseSettingsFlags(body []byte) ([]featureFlagDef, map[string]json.RawMessage, bool) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, nil, false
	}
	seen := map[string]bool{}
	defs := make([]featureFlagDef, 0, len(raw))
	for key := range raw {
		d, ok := featureFlagByJSONKey[key]
		if !ok || seen[d.Key] {
			continue
		}
		seen[d.Key] = true
		defs = append(defs, d)
	}
	return defs, raw, true
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.status = http.StatusOK
		w.wrote = true
	}
	return w.ResponseWriter.Write(p)
}

// putSettingsWithAudit captures the response status, then appends one audit row
// per recognized feature flag key in the request. The underlying handler and
// its validation stay unchanged.
func (s *Server) putSettingsWithAudit(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	defs, raw, _ := parseSettingsFlags(body)
	previous := make(map[string]string, len(defs))
	for _, d := range defs {
		previous[d.Key] = s.rawSettingValue(d.SettingKey)
	}
	rec := &statusCaptureWriter{ResponseWriter: w, status: http.StatusOK}
	s.putSettings(rec, r)
	for _, d := range defs {
		requested := ""
		if v, ok := raw[d.JSONKey]; ok {
			requested = strings.TrimSpace(string(v))
		}
		st := d.Resolve(s)
		action := "update"
		reason := "PUT /api/settings"
		if rec.status != http.StatusOK {
			action = "denied"
			reason = fmt.Sprintf("PUT /api/settings rejected status=%d", rec.status)
		}
		s.writeFlagAudit(db.FeatureFlagAudit{
			FlagKey: d.Key, SettingKey: d.SettingKey, Action: action, Source: st.Source,
			EffectiveValue: st.Enabled, PreviousValue: previous[d.Key], NewValue: requested,
			Actor: requestActor(r), RemoteAddr: r.RemoteAddr, Reason: reason,
		})
	}
}

// auditSettingsDenied is called before requireAuth rejects a configuration
// write. It records the denied attempt without changing any setting.
func (s *Server) auditSettingsDenied(r *http.Request, actor, reason string) {
	log.Printf("[feature-flags] denied settings write actor=%s remote=%s reason=%s", actor, r.RemoteAddr, reason)
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	defs, raw, _ := parseSettingsFlags(body)
	if len(defs) == 0 {
		s.writeFlagAudit(db.FeatureFlagAudit{
			FlagKey: "*", Action: "denied", Source: "auth", Actor: actor,
			RemoteAddr: r.RemoteAddr, Reason: reason,
		})
		return
	}
	for _, d := range defs {
		requested := ""
		if v, ok := raw[d.JSONKey]; ok {
			requested = strings.TrimSpace(string(v))
		}
		st := d.Resolve(s)
		s.writeFlagAudit(db.FeatureFlagAudit{
			FlagKey: d.Key, SettingKey: d.SettingKey, Action: "denied", Source: st.Source,
			EffectiveValue: st.Enabled, NewValue: requested, Actor: actor,
			RemoteAddr: r.RemoteAddr, Reason: reason,
		})
	}
}

func isSettingsWriteRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodPut, http.MethodPost, http.MethodPatch:
	default:
		return false
	}
	p := r.URL.Path
	return p == "/api/settings" || strings.HasPrefix(p, "/api/settings/") || p == "/api/mcp-server/settings"
}
