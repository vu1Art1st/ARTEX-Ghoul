package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/traffic"
	"github.com/Autumn-27/artex/traffic/rewrite"
)

const settingTrafficRewriteRules = "traffic_rewrite_rules"

func (s *Server) reloadRewriteRules() {
	if s.m == nil || s.m.traffic == nil {
		return
	}
	if !s.m.pg.GetBool(settingTrafficRewriteEnabled, false) {
		s.m.traffic.SetRewriteRules(nil)
		s.m.traffic.SetTamperHooks(nil)
		return
	}
	var rules []rewrite.Rule
	if raw, ok, err := s.m.pg.GetSetting(settingTrafficRewriteRules); err == nil && ok && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &rules)
	}
	var hookDefs []traffic.HookDef
	if hooks, herr := s.m.pg.ListTrafficTamperHooks(); herr == nil {
		for _, h := range hooks {
			if !h.Enabled {
				continue
			}
			var ms rewrite.Matchers
			_ = json.Unmarshal(h.Matchers, &ms)
			phase := rewrite.Phase(h.Phase)
			if phase == "" {
				phase = rewrite.PhaseRequest
			}
			if strings.TrimSpace(h.Source) != "" {
				if traffic.TamperHooksEnabledFromEnv() {
					hookDefs = append(hookDefs, traffic.HookDef{ID: h.ID, Name: h.Name, Enabled: h.Enabled, Phase: phase, Priority: h.Priority, Matchers: ms, Source: h.Source, SourceSHA256: h.SourceSHA256, Version: h.Version, Note: h.Note})
				}
				continue
			}
			var acts []rewrite.Action
			_ = json.Unmarshal(h.Actions, &acts)
			if len(acts) == 0 {
				continue
			}
			rules = append(rules, rewrite.Rule{ID: h.ID, Name: h.Name, Enabled: true, Phase: phase, Matchers: ms, Actions: acts})
		}
	}
	s.m.traffic.SetRewriteRules(rewrite.Compile(rules, rewrite.Options{}))
	if len(hookDefs) > 0 {
		hs, loadErrs := traffic.CompileHooks(hookDefs, nil)
		for id, msg := range loadErrs {
			log.Printf("[traffic-hooks] hook %d compile failed: %s", id, msg)
		}
		s.m.traffic.SetTamperHooks(hs)
	} else {
		s.m.traffic.SetTamperHooks(nil)
	}
}

func (s *Server) rewriteListRules(w http.ResponseWriter, r *http.Request) {
	raw, ok, err := s.m.pg.GetSetting(settingTrafficRewriteRules)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !ok || strings.TrimSpace(raw) == "" {
		raw = "[]"
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(raw))
}

func (s *Server) rewriteSaveRules(w http.ResponseWriter, r *http.Request) {
	var rules []rewrite.Rule
	if err := decode(r, &rules); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	for _, rule := range rules {
		if err := rewrite.Validate(rule); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	raw, _ := json.Marshal(rules)
	if err := s.m.pg.SetSetting(settingTrafficRewriteRules, string(raw)); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.reloadRewriteRules()
	writeJSON(w, 200, map[string]any{"rules": rules})
}
