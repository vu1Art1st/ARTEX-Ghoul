package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/traffic/rewrite"
)

const settingTrafficRewriteRules = "traffic_rewrite_rules"

func (s *Server) reloadRewriteRules() {
	if s.m == nil || s.m.traffic == nil {
		return
	}
	if !s.m.pg.GetBool(settingTrafficRewriteEnabled, false) {
		s.m.traffic.SetRewriteRules(nil)
		return
	}
	raw, ok, err := s.m.pg.GetSetting(settingTrafficRewriteRules)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		s.m.traffic.SetRewriteRules(nil)
		return
	}
	var rules []rewrite.Rule
	if json.Unmarshal([]byte(raw), &rules) != nil {
		s.m.traffic.SetRewriteRules(nil)
		return
	}
	s.m.traffic.SetRewriteRules(rewrite.Compile(rules, rewrite.Options{}))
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
