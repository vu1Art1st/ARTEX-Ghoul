package server

import (
	"log"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
)

type profileModelKey struct {
	profileID int64
	model     string
}

// roleModelOverrideFor returns the configured model for a role/agent key.
// reviewer/review are treated as aliases so either config key works.
func roleModelOverrideFor(overrides map[string]string, role string) string {
	if len(overrides) == 0 {
		return ""
	}
	role = strings.ToLower(strings.TrimSpace(role))
	keys := []string{role}
	switch role {
	case "review":
		keys = append(keys, "reviewer")
	case "reviewer":
		keys = append(keys, "review")
	case "worker":
		keys = append(keys, "scout")
	}
	for _, key := range keys {
		if v := strings.TrimSpace(overrides[key]); v != "" {
			return v
		}
	}
	for k, v := range overrides {
		if strings.ToLower(strings.TrimSpace(k)) == role {
			if model := strings.TrimSpace(v); model != "" {
				return model
			}
		}
	}
	return ""
}

// providerForRole resolves a profile provider with an optional role model override.
// The overridden provider shares the profile's endpoint/key/rate policy, is cached
// by (profileID, model), and records llm_usage with the effective model and profile id.
func (s *Server) providerForRole(profileID int64, role string) (llm.Provider, agent.Config, bool) {
	if s == nil || s.m == nil || s.m.pg == nil || profileID <= 0 {
		return nil, agent.Config{}, false
	}
	p, err := s.m.pg.ProfileByID(profileID)
	if err != nil || p == nil {
		return s.providerForProfile(profileID)
	}
	model := roleModelOverrideFor(p.RoleModelOverrides, role)
	if model == "" || model == p.Model {
		return s.providerForProfile(profileID)
	}
	s.provCacheMu.Lock()
	if s.provByRoleModel == nil {
		s.provByRoleModel = map[profileModelKey]*provEntry{}
	}
	key := profileModelKey{profileID: profileID, model: model}
	if e := s.provByRoleModel[key]; e != nil {
		s.provCacheMu.Unlock()
		return e.prov, e.cfg, true
	}
	generation := s.provCacheGen
	s.provCacheMu.Unlock()
	cfg, ok := s.loadProfileConfig(profileID)
	if !ok {
		return nil, agent.Config{}, false
	}
	cfg.Model = model
	prov, err := cfg.NewProvider()
	if err != nil {
		log.Printf("[engine] build role provider for profile %d role=%s model=%s failed: %v", profileID, role, model, err)
		return nil, agent.Config{}, false
	}
	prov = llmrec.WrapWithProfileID(prov, s.m.PG(), profileID, cfg.Model, p.Name, cfg.ThinkingType, cfg.ReasoningEffort, s.m.LLMRecordEnabled)
	prov = bindSideProvider(prov, cfg, profileID, p.Name)
	s.provCacheMu.Lock()
	if generation != s.provCacheGen {
		s.provCacheMu.Unlock()
		return s.providerForRole(profileID, role)
	}
	if e := s.provByRoleModel[key]; e != nil {
		prov, cfg = e.prov, e.cfg
	} else {
		s.provByRoleModel[key] = &provEntry{prov: prov, cfg: cfg}
		log.Printf("[engine] built role provider for LLM profile %d (role=%s / %s)", profileID, role, cfg.Model)
	}
	s.provCacheMu.Unlock()
	return prov, cfg, true
}
