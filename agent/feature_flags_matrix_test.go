package agent

import (
	"errors"
	"testing"
)

var newFeatureFlagAccessors = map[string]func() bool{
	FlagExplorationHypothesisV2: ExplorationHypothesisV2Enabled,
	FlagExplorationFrontierGoal: ExplorationFrontierGoalEnabled,
	FlagExplorationBudgetView:   ExplorationBudgetViewEnabled,
	FlagOrgScoutRouting:         OrgScoutRoutingEnabled,
	FlagOrgBoundedBranch:        OrgBoundedBranchEnabled,
	FlagOrgShadowSolo:           OrgShadowSoloEnabled,
	FlagOrgReviewerTick:         OrgReviewerTickEnabled,
	FlagCtxAppendMicro:          CtxAppendMicroEnabled,
	FlagCtxHistoryRefTool:       CtxHistoryRefToolEnabled,
	FlagCtxEpisodeHandoff:       CtxEpisodeHandoffEnabled,
	FlagCtxEventDrivenBg:        CtxEventDrivenBgEnabled,
	FlagHoneyBehaviorGuard:      HoneyBehaviorGuardEnabled,
	FlagAttackHypothesisCards:   AttackHypothesisCardsEnabled,
	FlagAttackChainTemplates:    AttackChainTemplatesEnabled,
	FlagAttackFootholdLedger:    AttackFootholdLedgerEnabled,
	FlagSkillOndemandIndex:      SkillOndemandIndexEnabled,
	FlagSkillToolTiering:        SkillToolTieringEnabled,
	FlagSchedPortfolioTimeslice: SchedPortfolioTimesliceEnabled,
	FlagFootholdAutoRecover:     FootholdAutoRecoverEnabled,
}

func clearFlagEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv("GHOUL_"+key, "")
	t.Setenv("ARTEX_"+key, "")
}

func setFlagLookup(t *testing.T, fn FeatureFlagSettingLookupFunc) {
	t.Helper()
	old := FeatureFlagSettingLookup
	FeatureFlagSettingLookup = fn
	t.Cleanup(func() { FeatureFlagSettingLookup = old })
}

func TestNewFeatureFlagMatrix(t *testing.T) {
	if len(newFeatureFlagAccessors) != 19 {
		t.Fatalf("new flag accessor count=%d, want 19", len(newFeatureFlagAccessors))
	}
	for key, accessor := range newFeatureFlagAccessors {
		key, accessor := key, accessor
		t.Run(key, func(t *testing.T) {
			clearFlagEnv(t, key)
			settingKey := FeatureFlagSettingKey(key)
			dbValue := ""
			dbFound := false
			var dbErr error
			setFlagLookup(t, func(k string) (string, bool, error) {
				if k != settingKey {
					t.Fatalf("lookup key=%q, want %q", k, settingKey)
				}
				return dbValue, dbFound, dbErr
			})

			// Missing env + missing DB -> documented default false.
			if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "default" || got.Default {
				t.Fatalf("default resolution=%+v, want disabled default", got)
			}
			if accessor() {
				t.Fatal("accessor enabled by default")
			}

			// Explicit GHOUL true/false.
			t.Setenv("GHOUL_"+key, "true")
			if got := ResolveFeatureFlag(key); !got.Enabled || got.Source != "env:GHOUL_"+key {
				t.Fatalf("GHOUL true resolution=%+v", got)
			}
			t.Setenv("GHOUL_"+key, "off")
			if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "env:GHOUL_"+key {
				t.Fatalf("GHOUL off resolution=%+v", got)
			}

			// Legacy ARTEX remains readable when GHOUL is unset.
			t.Setenv("GHOUL_"+key, "")
			t.Setenv("ARTEX_"+key, "yes")
			if got := ResolveFeatureFlag(key); !got.Enabled || got.Source != "env:ARTEX_"+key {
				t.Fatalf("ARTEX fallback resolution=%+v", got)
			}

			// Conflict: GHOUL always wins, in both directions.
			t.Setenv("GHOUL_"+key, "false")
			t.Setenv("ARTEX_"+key, "true")
			if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "env:GHOUL_"+key {
				t.Fatalf("GHOUL=false/ARTEX=true resolution=%+v", got)
			}
			t.Setenv("GHOUL_"+key, "true")
			t.Setenv("ARTEX_"+key, "false")
			if got := ResolveFeatureFlag(key); !got.Enabled || got.Source != "env:GHOUL_"+key {
				t.Fatalf("GHOUL=true/ARTEX=false resolution=%+v", got)
			}

			// Invalid env falls back to false for normal flags even if DB says true.
			t.Setenv("GHOUL_"+key, "")
			t.Setenv("ARTEX_"+key, "")
			dbValue, dbFound = "true", true
			if got := ResolveFeatureFlag(key); !got.Enabled || got.Source != "db:"+settingKey {
				t.Fatalf("DB true resolution=%+v", got)
			}
			dbValue = "false"
			if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "db:"+settingKey {
				t.Fatalf("DB false resolution=%+v", got)
			}
			t.Setenv("GHOUL_"+key, "maybe")
			if key == FlagHoneyBehaviorGuard {
				if got := ResolveFeatureFlag(key); got.Enabled || !got.InvalidEnv {
					t.Fatalf("protective invalid env with DB false=%+v", got)
				}
				// Security gate: invalid env while DB enabled must keep the guard on.
				dbValue = "true"
				if got := ResolveFeatureFlag(key); !got.Enabled || !got.InvalidEnv || got.Source != "db:"+settingKey {
					t.Fatalf("protective invalid env with DB true=%+v", got)
				}
				// DB read failure must fail closed for the protective guard.
				dbErr = errors.New("settings unavailable")
				if got := ResolveFeatureFlag(key); !got.Enabled || got.Source != "fail_closed" || got.Err == nil {
					t.Fatalf("protective invalid env with DB error=%+v", got)
				}
				t.Setenv("GHOUL_"+key, "off")
				if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "env:GHOUL_"+key {
					t.Fatalf("explicit off must still disable the guard: %+v", got)
				}
				t.Setenv("GHOUL_"+key, "")
				dbErr = nil
				dbValue, dbFound = "true", true
				t.Setenv("ARTEX_"+key, "on")
				if got := ResolveFeatureFlag(key); !got.Enabled || got.Source != "env:ARTEX_"+key {
					t.Fatalf("legacy on resolution=%+v", got)
				}
				t.Setenv("ARTEX_"+key, "")
			} else {
				if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "invalid_env" {
					t.Fatalf("invalid env resolution=%+v, want disabled invalid_env", got)
				}
				t.Setenv("GHOUL_"+key, "")
				dbErr = errors.New("settings unavailable")
				if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "db_error" || got.Err == nil {
					t.Fatalf("DB error resolution=%+v, want disabled db_error", got)
				}
				dbErr = nil
				dbValue, dbFound = "not-a-bool", true
				if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "invalid_db" {
					t.Fatalf("invalid DB resolution=%+v", got)
				}
			}
			// Env precedence over DB when both are present.
			dbErr = nil
			dbValue, dbFound = "true", true
			t.Setenv("GHOUL_"+key, "false")
			if got := ResolveFeatureFlag(key); got.Enabled || got.Source != "env:GHOUL_"+key {
				t.Fatalf("env must win over DB: %+v", got)
			}
		})
	}
}

func TestHoneyBehaviorGuardProtectiveFailClosed(t *testing.T) {
	clearFlagEnv(t, FlagHoneyBehaviorGuard)
	setting := FeatureFlagSettingKey(FlagHoneyBehaviorGuard)

	setFlagLookup(t, func(string) (string, bool, error) { return "", false, nil })
	if HoneyBehaviorGuardEnabled() {
		t.Fatal("default must be off")
	}
	t.Setenv("GHOUL_"+FlagHoneyBehaviorGuard, "garbage")
	if got := ResolveFeatureFlag(FlagHoneyBehaviorGuard); got.Enabled || got.Source != "default" || !got.InvalidEnv {
		t.Fatalf("invalid env with no enabled setting=%+v", got)
	}
	t.Setenv("GHOUL_"+FlagHoneyBehaviorGuard, "")

	setFlagLookup(t, func(key string) (string, bool, error) {
		if key != setting {
			t.Fatalf("lookup key=%q, want %q", key, setting)
		}
		return "true", true, nil
	})
	if !HoneyBehaviorGuardEnabled() {
		t.Fatal("DB-enabled guard must resolve on")
	}
	t.Setenv("GHOUL_"+FlagHoneyBehaviorGuard, "invalid")
	if got := ResolveFeatureFlag(FlagHoneyBehaviorGuard); !got.Enabled || !got.InvalidEnv || got.Source != "db:"+setting {
		t.Fatalf("invalid env must not turn off DB-enabled guard: %+v", got)
	}

	setFlagLookup(t, func(string) (string, bool, error) { return "", false, errors.New("read failed") })
	if got := ResolveFeatureFlag(FlagHoneyBehaviorGuard); !got.Enabled || got.Source != "fail_closed" {
		t.Fatalf("DB error must fail closed for guard: %+v", got)
	}
}

func TestAllNewFlagsOffByDefaultWithoutSideEffects(t *testing.T) {
	oldLookup := FeatureFlagSettingLookup
	FeatureFlagSettingLookup = func(string) (string, bool, error) { return "", false, nil }
	t.Cleanup(func() { FeatureFlagSettingLookup = oldLookup })
	for _, spec := range FeatureFlagSpecs() {
		clearFlagEnv(t, spec.Key)
		if spec.Stage == "existing" {
			continue
		}
		res := ResolveFeatureFlag(spec.Key)
		if res.Enabled {
			t.Fatalf("%s enabled while all flags off", spec.Key)
		}
		if spec.SettingKey != FeatureFlagSettingKey(spec.Key) {
			t.Fatalf("%s setting key=%q, want %q", spec.Key, spec.SettingKey, FeatureFlagSettingKey(spec.Key))
		}
		if got := newFeatureFlagAccessors[spec.Key](); got {
			t.Fatalf("%s accessor enabled while all flags off", spec.Key)
		}
	}
}
