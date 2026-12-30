package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
)

func newFeatureFlagTestServer(t *testing.T) *Server {
	t.Helper()
	if _, err := testdb.ConfiguredDSN(); errors.Is(err, testdb.ErrNotConfigured) {
		t.Skip("GHOUL_TEST_PG_DSN is required for server integration tests")
	} else if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	s.archiveWG.Wait()
	if s.side != nil {
		<-s.side.done
	}
	return s
}

func featureFlagRequest(s *Server, token, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestFeatureFlagSettingsAuditAndRestart(t *testing.T) {
	s := newFeatureFlagTestServer(t)
	pg := s.m.pg
	for _, spec := range agent.FeatureFlagSpecs() {
		t.Setenv("GHOUL_"+spec.Key, "")
		t.Setenv("ARTEX_"+spec.Key, "")
	}
	newKeys := []string{
		agent.FeatureFlagSettingKey(agent.FlagExplorationHypothesisV2),
		agent.FeatureFlagSettingKey(agent.FlagHoneyBehaviorGuard),
		agent.FeatureFlagSettingKey(agent.FlagOrgScoutRouting),
	}
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM settings WHERE key = ANY($1)`, newKeys)
	})
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}

	// New flag key via PUT /api/settings, effective state and update audit.
	w := featureFlagRequest(s, token, http.MethodPut, "/api/settings", `{"exploration_hypothesis_v2_enabled":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("enable new flag status=%d body=%s", w.Code, w.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["exploration_hypothesis_v2_enabled"] != true {
		t.Fatalf("flat new flag payload=%v", payload["exploration_hypothesis_v2_enabled"])
	}
	flags, _ := payload["feature_flags"].(map[string]any)
	entry, _ := flags[agent.FlagExplorationHypothesisV2].(map[string]any)
	if entry == nil || entry["enabled"] != true || entry["source"] != "db:"+newKeys[0] || entry["protective"] != false {
		t.Fatalf("feature_flags entry=%+v", entry)
	}
	if !agent.ResolveFeatureFlagWithLookup(agent.FlagExplorationHypothesisV2, s.flagLookup()).Enabled {
		t.Fatal("effective new flag not enabled after PUT")
	}
	audit, err := pg.LatestFeatureFlagAudit(agent.FlagExplorationHypothesisV2)
	if err != nil || audit == nil {
		t.Fatalf("latest audit: %v %+v", err, audit)
	}
	if audit.Action != "update" || !audit.EffectiveValue || audit.Source != "db:"+newKeys[0] || audit.NewValue != "true" || audit.Actor != "ARTEX" {
		t.Fatalf("update audit=%+v", audit)
	}

	// Invalid type is rejected and audited without changing the value.
	w = featureFlagRequest(s, token, http.MethodPut, "/api/settings", `{"exploration_hypothesis_v2_enabled":"yes"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid new flag status=%d body=%s", w.Code, w.Body.String())
	}
	audit, err = pg.LatestFeatureFlagAudit(agent.FlagExplorationHypothesisV2)
	if err != nil || audit == nil {
		t.Fatal(err)
	}
	if audit.Action != "denied" || !audit.EffectiveValue || !strings.Contains(audit.Reason, "rejected") {
		t.Fatalf("denied audit=%+v", audit)
	}
	if got := pg.GetBool(newKeys[0], false); !got {
		t.Fatal("rejected update changed the persisted setting")
	}

	// Protective honey guard: enabled in DB, invalid env must not disable it.
	w = featureFlagRequest(s, token, http.MethodPut, "/api/settings", `{"honey_behavior_guard_enabled":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("enable honey guard status=%d body=%s", w.Code, w.Body.String())
	}
	t.Setenv("GHOUL_"+agent.FlagHoneyBehaviorGuard, "not-a-bool")
	if !agent.HoneyBehaviorGuardEnabled() {
		t.Fatal("invalid env disabled DB-enabled honey guard")
	}
	w = featureFlagRequest(s, token, http.MethodGet, "/api/settings", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET settings status=%d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	flags, _ = payload["feature_flags"].(map[string]any)
	entry, _ = flags[agent.FlagHoneyBehaviorGuard].(map[string]any)
	if entry == nil || entry["enabled"] != true || entry["source"] != "db:"+newKeys[1] {
		t.Fatalf("honey guard effective payload=%+v", entry)
	}

	// Restart: a fresh Server on the same settings DB resolves the same values,
	// and the startup resolve audit rows agree with the effective values.
	t.Setenv("GHOUL_"+agent.FlagOrgScoutRouting, "on") // env wins over default after restart
	s2 := newFeatureFlagTestServer(t)
	for _, tc := range []struct {
		key     string
		enabled bool
		source  string
	}{
		{agent.FlagExplorationHypothesisV2, true, "db:" + newKeys[0]},
		{agent.FlagHoneyBehaviorGuard, true, "db:" + newKeys[1]},
		{agent.FlagOrgScoutRouting, true, "env:GHOUL_" + agent.FlagOrgScoutRouting},
	} {
		res := agent.ResolveFeatureFlagWithLookup(tc.key, s2.flagLookup())
		if res.Enabled != tc.enabled || res.Source != tc.source {
			t.Fatalf("%s after restart=%+v, want enabled=%v source=%q", tc.key, res, tc.enabled, tc.source)
		}
		latest, err := s2.m.pg.LatestFeatureFlagAudit(tc.key)
		if err != nil || latest == nil {
			t.Fatalf("%s latest audit: %v %+v", tc.key, err, latest)
		}
		if latest.Action != "resolve" || latest.EffectiveValue != res.Enabled || latest.Source != res.Source {
			t.Fatalf("%s audit/effective mismatch: audit=%+v effective=%+v", tc.key, latest, res)
		}
	}

	// Non-admin writes are rejected by the real single-operator JWT model and audited.
	before, _ := pg.LatestFeatureFlagAudit(agent.FlagHoneyBehaviorGuard)
	w = featureFlagRequest(s2, "", http.MethodPut, "/api/settings", `{"honey_behavior_guard_enabled":false}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous write status=%d", w.Code)
	}
	audit, _ = pg.LatestFeatureFlagAudit(agent.FlagHoneyBehaviorGuard)
	if audit == nil || audit.ID <= before.ID || audit.Action != "denied" || audit.Actor != "anonymous" || audit.Reason != "missing_token" {
		t.Fatalf("anonymous denial audit=%+v", audit)
	}
	if got := pg.GetBool(newKeys[1], false); !got {
		t.Fatal("anonymous write changed honey guard setting")
	}

	badKey := []byte("wrong-signing-key-0123456789abcdef")
	badToken, _ := signJWT(badKey)
	w = featureFlagRequest(s2, badToken, http.MethodPut, "/api/settings", `{"honey_behavior_guard_enabled":false}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token write status=%d", w.Code)
	}
	audit, _ = pg.LatestFeatureFlagAudit(agent.FlagHoneyBehaviorGuard)
	if audit == nil || audit.Action != "denied" || audit.Actor != "invalid-token" || audit.Reason != "invalid_token" {
		t.Fatalf("invalid token denial audit=%+v", audit)
	}
	if got := pg.GetBool(newKeys[1], false); !got {
		t.Fatal("invalid token write changed honey guard setting")
	}

	// MCP API tokens are scoped to task tools and are not admin settings JWTs.
	tok, plaintext, err := pg.CreateAPIToken(db.APITokenInput{
		Name:   "g11-denied-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		Scopes: []string{db.APIScopeRead},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteAPIToken(tok.ID) })
	w = featureFlagRequest(s2, plaintext, http.MethodPut, "/api/settings", `{"honey_behavior_guard_enabled":false}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("MCP token write status=%d", w.Code)
	}
	audit, _ = pg.LatestFeatureFlagAudit(agent.FlagHoneyBehaviorGuard)
	if audit == nil || audit.Action != "denied" || audit.Actor != "invalid-token" {
		t.Fatalf("MCP token denial audit=%+v", audit)
	}
	if got := pg.GetBool(newKeys[1], false); !got {
		t.Fatal("MCP token write changed honey guard setting")
	}
}

func TestFeatureFlagMatrixRegistryCoversNewKeys(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range featureFlagDefs {
		seen[d.Key] = true
		if d.Resolve == nil {
			t.Fatalf("%s has nil resolver", d.Key)
		}
	}
	for key := range newFeatureFlagAccessorsForTest() {
		if !seen[key] {
			t.Fatalf("server registry missing new flag %s", key)
		}
		d := featureFlagByKey[key]
		if d.Default || d.SettingKey == "" || d.JSONKey == "" || len(d.Roles) == 0 {
			t.Fatalf("new flag metadata incomplete: %+v", d)
		}
		if d.Protective != (key == agent.FlagHoneyBehaviorGuard) {
			t.Fatalf("%s protective=%v", key, d.Protective)
		}
	}
}

func newFeatureFlagAccessorsForTest() map[string]func() bool {
	return map[string]func() bool{
		agent.FlagExplorationHypothesisV2: agent.ExplorationHypothesisV2Enabled,
		agent.FlagExplorationFrontierGoal: agent.ExplorationFrontierGoalEnabled,
		agent.FlagExplorationBudgetView:   agent.ExplorationBudgetViewEnabled,
		agent.FlagOrgScoutRouting:         agent.OrgScoutRoutingEnabled,
		agent.FlagOrgBoundedBranch:        agent.OrgBoundedBranchEnabled,
		agent.FlagOrgShadowSolo:           agent.OrgShadowSoloEnabled,
		agent.FlagOrgReviewerTick:         agent.OrgReviewerTickEnabled,
		agent.FlagCtxAppendMicro:          agent.CtxAppendMicroEnabled,
		agent.FlagCtxHistoryRefTool:       agent.CtxHistoryRefToolEnabled,
		agent.FlagCtxEpisodeHandoff:       agent.CtxEpisodeHandoffEnabled,
		agent.FlagCtxEventDrivenBg:        agent.CtxEventDrivenBgEnabled,
		agent.FlagHoneyBehaviorGuard:      agent.HoneyBehaviorGuardEnabled,
		agent.FlagAttackHypothesisCards:   agent.AttackHypothesisCardsEnabled,
		agent.FlagAttackChainTemplates:    agent.AttackChainTemplatesEnabled,
		agent.FlagAttackFootholdLedger:    agent.AttackFootholdLedgerEnabled,
		agent.FlagSkillOndemandIndex:      agent.SkillOndemandIndexEnabled,
		agent.FlagSkillToolTiering:        agent.SkillToolTieringEnabled,
		agent.FlagSchedPortfolioTimeslice: agent.SchedPortfolioTimesliceEnabled,
		agent.FlagFootholdAutoRecover:     agent.FootholdAutoRecoverEnabled,
	}
}
