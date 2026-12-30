package agent

import (
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/internal/envcompat"
)

// Host-injected resolvers for runtime feature toggles stored in settings.
// Env vars GHOUL_* (legacy ARTEX_*) always win when explicitly set.
var (
	TaskArtifactsEnabledFn     func() bool
	VisionEnabledFn            func() bool
	CoverageLedgerEnabledFn    func() bool
	UntrustedBoundaryEnabledFn func() bool
	AntipollEnabledFn          func() bool
)

// Feature flag keys. The existing flags keep their historical GHOUL_/ARTEX_
// names; the I3-I8 keys are defined up front so later cards only add behavior
// behind a stable, audited resolution path.
const (
	FlagTaskArtifacts     = "TASK_ARTIFACTS"
	FlagVision            = "VISION"
	FlagCoverageLedger    = "COVERAGE_LEDGER"
	FlagUntrustedBoundary = "UNTRUSTED_BOUNDARY"
	FlagAntipoll          = "ANTIPOLL"

	FlagExplorationHypothesisV2 = "EXPLORATION_HYPOTHESIS_V2"
	FlagExplorationFrontierGoal = "EXPLORATION_FRONTIER_GOAL"
	FlagExplorationBudgetView   = "EXPLORATION_BUDGET_VIEW"
	FlagOrgScoutRouting         = "ORG_SCOUT_ROUTING"
	FlagOrgBoundedBranch        = "ORG_BOUNDED_BRANCH"
	FlagOrgShadowSolo           = "ORG_SHADOW_SOLO"
	FlagOrgReviewerTick         = "ORG_REVIEWER_TICK"
	FlagCtxAppendMicro          = "CTX_APPEND_MICRO"
	FlagCtxHistoryRefTool       = "CTX_HISTORY_REF_TOOL"
	FlagCtxEpisodeHandoff       = "CTX_EPISODE_HANDOFF"
	FlagCtxEventDrivenBg        = "CTX_EVENT_DRIVEN_BG"
	FlagHoneyBehaviorGuard      = "HONEY_BEHAVIOR_GUARD"
	FlagAttackHypothesisCards   = "ATTACK_HYPOTHESIS_CARDS"
	FlagAttackChainTemplates    = "ATTACK_CHAIN_TEMPLATES"
	FlagAttackFootholdLedger    = "ATTACK_FOOTHOLD_LEDGER"
	FlagSkillOndemandIndex      = "SKILL_ONDEMAND_INDEX"
	FlagSkillToolTiering        = "SKILL_TOOL_TIERING"
	FlagSchedPortfolioTimeslice = "SCHED_PORTFOLIO_TIMESLICE"
	FlagFootholdAutoRecover     = "FOOTHOLD_AUTO_RECOVER"
)

// FeatureFlagSpec is the static contract for one feature flag. Resolution is
// always: explicit GHOUL_* env > legacy ARTEX_* env > host settings DB lookup >
// Default. The host injects the DB lookup through FeatureFlagSettingLookup.
type FeatureFlagSpec struct {
	Key        string
	SettingKey string
	Default    bool
	// Protective flags are safety gates: an invalid env/DB value or a DB read
	// failure must fail closed instead of turning an enabled protection off.
	Protective bool
	Stage      string
	Roles      []string
}

// FeatureFlagSettingLookup reads a raw settings value. The bool reports whether
// the key exists; a non-nil error means the settings store could not be read.
type FeatureFlagSettingLookupFunc func(key string) (value string, found bool, err error)

// FeatureFlagSettingLookup is injected by the host (server assembly) so this
// package can resolve DB-backed flags without importing the database package.
var FeatureFlagSettingLookup FeatureFlagSettingLookupFunc

// FeatureFlagSettingKey is the canonical settings key for a flag key.
func FeatureFlagSettingKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name)) + "_enabled"
}

var featureFlagSpecs = []FeatureFlagSpec{
	{Key: FlagTaskArtifacts, SettingKey: "task_artifacts_enabled", Default: false, Stage: "existing", Roles: []string{"worker", "reporter"}},
	{Key: FlagVision, SettingKey: "vision_enabled", Default: false, Stage: "existing", Roles: []string{"worker", "planner", "mainagent", "chat"}},
	{Key: FlagCoverageLedger, SettingKey: "coverage_ledger_enabled", Default: false, Stage: "existing", Roles: []string{"worker", "planner", "reporter"}},
	{Key: FlagUntrustedBoundary, SettingKey: "untrusted_boundary_enabled", Default: false, Stage: "existing", Roles: []string{"planner", "worker", "mainagent", "chat"}},
	{Key: FlagAntipoll, SettingKey: "antipoll_enabled", Default: false, Stage: "existing", Roles: []string{"planner", "worker", "mainagent", "chat"}},

	{Key: FlagExplorationHypothesisV2, SettingKey: "exploration_hypothesis_v2_enabled", Default: false, Stage: "I3", Roles: []string{"worker", "planner"}},
	{Key: FlagExplorationFrontierGoal, SettingKey: "exploration_frontier_goal_enabled", Default: false, Stage: "I3", Roles: []string{"planner"}},
	{Key: FlagExplorationBudgetView, SettingKey: "exploration_budget_view_enabled", Default: false, Stage: "I3", Roles: []string{"planner"}},
	{Key: FlagOrgScoutRouting, SettingKey: "org_scout_routing_enabled", Default: false, Stage: "I4", Roles: []string{"planner", "worker"}},
	{Key: FlagOrgBoundedBranch, SettingKey: "org_bounded_branch_enabled", Default: false, Stage: "I4", Roles: []string{"planner", "worker"}},
	{Key: FlagOrgShadowSolo, SettingKey: "org_shadow_solo_enabled", Default: false, Stage: "I4", Roles: []string{"planner", "worker"}},
	{Key: FlagOrgReviewerTick, SettingKey: "org_reviewer_tick_enabled", Default: false, Stage: "I4", Roles: []string{"reviewer", "planner"}},
	{Key: FlagCtxAppendMicro, SettingKey: "ctx_append_micro_enabled", Default: false, Stage: "I5", Roles: []string{"planner", "worker", "mainagent", "chat"}},
	{Key: FlagCtxHistoryRefTool, SettingKey: "ctx_history_ref_tool_enabled", Default: false, Stage: "I5", Roles: []string{"planner", "worker"}},
	{Key: FlagCtxEpisodeHandoff, SettingKey: "ctx_episode_handoff_enabled", Default: false, Stage: "I5", Roles: []string{"planner", "worker"}},
	{Key: FlagCtxEventDrivenBg, SettingKey: "ctx_event_driven_bg_enabled", Default: false, Stage: "I5", Roles: []string{"planner", "worker", "scheduler"}},
	{Key: FlagHoneyBehaviorGuard, SettingKey: "honey_behavior_guard_enabled", Default: false, Protective: true, Stage: "I5", Roles: []string{"planner", "worker"}},
	{Key: FlagAttackHypothesisCards, SettingKey: "attack_hypothesis_cards_enabled", Default: false, Stage: "I6", Roles: []string{"planner"}},
	{Key: FlagAttackChainTemplates, SettingKey: "attack_chain_templates_enabled", Default: false, Stage: "I6", Roles: []string{"planner", "worker"}},
	{Key: FlagAttackFootholdLedger, SettingKey: "attack_foothold_ledger_enabled", Default: false, Stage: "I6", Roles: []string{"planner", "worker"}},
	{Key: FlagSkillOndemandIndex, SettingKey: "skill_ondemand_index_enabled", Default: false, Stage: "I7", Roles: []string{"mainagent", "planner", "worker"}},
	{Key: FlagSkillToolTiering, SettingKey: "skill_tool_tiering_enabled", Default: false, Stage: "I7", Roles: []string{"mainagent", "planner", "worker"}},
	{Key: FlagSchedPortfolioTimeslice, SettingKey: "sched_portfolio_timeslice_enabled", Default: false, Stage: "I8", Roles: []string{"scheduler", "planner"}},
	{Key: FlagFootholdAutoRecover, SettingKey: "foothold_auto_recover_enabled", Default: false, Stage: "I8", Roles: []string{"worker", "planner", "engine"}},
}

var featureFlagSpecByKey = func() map[string]FeatureFlagSpec {
	m := make(map[string]FeatureFlagSpec, len(featureFlagSpecs))
	for _, s := range featureFlagSpecs {
		m[s.Key] = s
	}
	return m
}()

// FeatureFlagSpecs returns a copy of the static flag contract, in declaration
// order, for docs validation, settings payloads and matrix tests.
func FeatureFlagSpecs() []FeatureFlagSpec {
	out := make([]FeatureFlagSpec, len(featureFlagSpecs))
	for i, s := range featureFlagSpecs {
		s.Roles = append([]string(nil), s.Roles...)
		out[i] = s
	}
	return out
}

// FeatureFlagSpecByKey returns the registered spec and whether the key is known.
func FeatureFlagSpecByKey(name string) (FeatureFlagSpec, bool) {
	s, ok := featureFlagSpecByKey[strings.ToUpper(strings.TrimSpace(name))]
	if !ok {
		return FeatureFlagSpec{}, false
	}
	s.Roles = append([]string(nil), s.Roles...)
	return s, true
}

// FeatureFlagResolution is the effective value plus its source and any failure.
// Source is one of: default, env:<VAR>, db:<key>, invalid_env, invalid_db,
// db_error, fail_closed.
type FeatureFlagResolution struct {
	Key        string
	Enabled    bool
	Source     string
	Default    bool
	Protective bool
	InvalidEnv bool
	Err        error
}

func parseFlagBool(raw string) (bool, bool) {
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

// flagFromEnv preserves the historical contract: empty env is unset; an
// invalid explicit value is treated as an explicit false.
func flagFromEnv(name string) (bool, bool) {
	raw, src := envcompat.Lookup("GHOUL_"+name, "ARTEX_"+name)
	if src == "" {
		return false, false
	}
	if b, ok := parseFlagBool(raw); ok {
		return b, true
	}
	return false, true
}

func featureFlag(name string, fn func() bool) bool {
	if b, ok := flagFromEnv(name); ok {
		return b
	}
	if fn != nil {
		return fn()
	}
	return false
}

func resolveFeatureFlagDB(spec FeatureFlagSpec, res FeatureFlagResolution, lookup FeatureFlagSettingLookupFunc) FeatureFlagResolution {
	if lookup == nil {
		res.Enabled = spec.Default
		res.Source = "default"
		return res
	}
	raw, found, err := lookup(spec.SettingKey)
	if err != nil {
		res.Err = err
		if spec.Protective {
			res.Enabled = true
			res.Source = "fail_closed"
		} else {
			res.Enabled = spec.Default
			res.Source = "db_error"
		}
		return res
	}
	if !found || strings.TrimSpace(raw) == "" {
		res.Enabled = spec.Default
		res.Source = "default"
		return res
	}
	if b, ok := parseFlagBool(raw); ok {
		res.Enabled = b
		res.Source = "db:" + spec.SettingKey
		return res
	}
	if spec.Protective {
		res.Enabled = true
		res.Source = "fail_closed"
	} else {
		res.Enabled = false
		res.Source = "invalid_db"
	}
	return res
}

// ResolveFeatureFlag resolves a flag with env GHOUL_* > legacy ARTEX_* >
// settings DB callback > documented default. Explicit valid env values always
// win. Invalid values fall back to false, except for Protective flags where an
// invalid value or DB read failure cannot turn an enabled red line off.
func ResolveFeatureFlag(name string) FeatureFlagResolution {
	return ResolveFeatureFlagWithLookup(name, FeatureFlagSettingLookup)
}

// ResolveFeatureFlagWithLookup is ResolveFeatureFlag with an explicit settings
// reader, used by the host request path and tests to avoid shared globals.
func ResolveFeatureFlagWithLookup(name string, lookup FeatureFlagSettingLookupFunc) FeatureFlagResolution {
	key := strings.ToUpper(strings.TrimSpace(name))
	spec, ok := featureFlagSpecByKey[key]
	if !ok {
		spec = FeatureFlagSpec{Key: key, SettingKey: FeatureFlagSettingKey(key)}
	}
	res := FeatureFlagResolution{Key: spec.Key, Default: spec.Default, Protective: spec.Protective}

	raw, src := envcompat.Lookup("GHOUL_"+spec.Key, "ARTEX_"+spec.Key)
	if src != "" {
		if b, valid := parseFlagBool(raw); valid {
			res.Enabled = b
			res.Source = "env:" + src
			return res
		}
		res.InvalidEnv = true
		if !spec.Protective {
			res.Enabled = false
			res.Source = "invalid_env"
			return res
		}
		// Protective flag: an invalid env value must not disable the guard.
		// Fall through to the persisted setting (and fail closed on read error).
		return resolveFeatureFlagDB(spec, res, lookup)
	}
	return resolveFeatureFlagDB(spec, res, lookup)
}

// FeatureFlagEnabled is the generic resolver entry point.
func FeatureFlagEnabled(name string) bool {
	return ResolveFeatureFlag(name).Enabled
}

func VisionEnabled() bool         { return featureFlag(FlagVision, VisionEnabledFn) }
func CoverageLedgerEnabled() bool { return featureFlag(FlagCoverageLedger, CoverageLedgerEnabledFn) }
func UntrustedBoundaryEnabled() bool {
	return featureFlag(FlagUntrustedBoundary, UntrustedBoundaryEnabledFn)
}
func AntipollEnabled() bool          { return featureFlag(FlagAntipoll, AntipollEnabledFn) }
func untrustedBoundaryEnabled() bool { return UntrustedBoundaryEnabled() }

// New I3-I8 feature flag accessors. They all resolve through ResolveFeatureFlag
// and default to false, so leaving them unset preserves existing behavior.
func ExplorationHypothesisV2Enabled() bool { return FeatureFlagEnabled(FlagExplorationHypothesisV2) }
func ExplorationFrontierGoalEnabled() bool { return FeatureFlagEnabled(FlagExplorationFrontierGoal) }
func ExplorationBudgetViewEnabled() bool   { return FeatureFlagEnabled(FlagExplorationBudgetView) }
func OrgScoutRoutingEnabled() bool         { return FeatureFlagEnabled(FlagOrgScoutRouting) }
func OrgBoundedBranchEnabled() bool        { return FeatureFlagEnabled(FlagOrgBoundedBranch) }
func OrgShadowSoloEnabled() bool           { return FeatureFlagEnabled(FlagOrgShadowSolo) }
func OrgReviewerTickEnabled() bool         { return FeatureFlagEnabled(FlagOrgReviewerTick) }
func CtxAppendMicroEnabled() bool          { return FeatureFlagEnabled(FlagCtxAppendMicro) }
func CtxHistoryRefToolEnabled() bool       { return FeatureFlagEnabled(FlagCtxHistoryRefTool) }
func CtxEpisodeHandoffEnabled() bool       { return FeatureFlagEnabled(FlagCtxEpisodeHandoff) }
func CtxEventDrivenBgEnabled() bool        { return FeatureFlagEnabled(FlagCtxEventDrivenBg) }
func HoneyBehaviorGuardEnabled() bool      { return FeatureFlagEnabled(FlagHoneyBehaviorGuard) }
func AttackHypothesisCardsEnabled() bool   { return FeatureFlagEnabled(FlagAttackHypothesisCards) }
func AttackChainTemplatesEnabled() bool    { return FeatureFlagEnabled(FlagAttackChainTemplates) }
func AttackFootholdLedgerEnabled() bool    { return FeatureFlagEnabled(FlagAttackFootholdLedger) }
func SkillOndemandIndexEnabled() bool      { return FeatureFlagEnabled(FlagSkillOndemandIndex) }
func SkillToolTieringEnabled() bool        { return FeatureFlagEnabled(FlagSkillToolTiering) }
func SchedPortfolioTimesliceEnabled() bool { return FeatureFlagEnabled(FlagSchedPortfolioTimeslice) }
func FootholdAutoRecoverEnabled() bool     { return FeatureFlagEnabled(FlagFootholdAutoRecover) }
