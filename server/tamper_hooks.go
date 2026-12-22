package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/traffic"
	"github.com/Autumn-27/artex/traffic/rewrite"
)

func (s *Server) tamperListHooks(w http.ResponseWriter, r *http.Request) {
	list, err := s.m.pg.ListTrafficTamperHooks()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"hooks": list, "enabled": s.m.pg.GetBool(settingTrafficRewriteEnabled, false), "enabled_by_env": traffic.TamperHooksEnabledFromEnv()})
}

func decodeTamperHook(r *http.Request) (db.TrafficTamperHook, error) {
	var h db.TrafficTamperHook
	if err := decode(r, &h); err != nil {
		return h, err
	}
	if strings.TrimSpace(h.Name) == "" {
		return h, errTamperName
	}
	if h.Phase == "" {
		h.Phase = "request"
	}
	if h.Phase != "request" && h.Phase != "response" {
		return h, errTamperPhase
	}
	return h, nil
}

var (
	errTamperName  = tamperErr("name required")
	errTamperPhase = tamperErr("phase must be request or response")
)

type tamperErr string

func (e tamperErr) Error() string { return string(e) }

func (s *Server) tamperCreateHook(w http.ResponseWriter, r *http.Request) {
	h, err := decodeTamperHook(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	h.ID = 0
	out, err := s.m.pg.CreateTrafficTamperHook(h)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.reloadRewriteRules()
	writeJSON(w, 200, out)
}

func (s *Server) tamperUpdateHook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad hook id")
		return
	}
	h, err := decodeTamperHook(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	h.ID = id
	out, err := s.m.pg.UpdateTrafficTamperHook(h)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	s.reloadRewriteRules()
	writeJSON(w, 200, out)
}

func (s *Server) tamperDeleteHook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad hook id")
		return
	}
	if err := s.m.pg.DeleteTrafficTamperHook(id); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	s.reloadRewriteRules()
	writeJSON(w, 200, map[string]any{"deleted": true})
}

func (s *Server) tamperToggleHook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad hook id")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.m.pg.ToggleTrafficTamperHook(id, req.Enabled); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.reloadRewriteRules()
	writeJSON(w, 200, map[string]any{"id": id, "enabled": req.Enabled})
}

func (s *Server) tamperDryRunHook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string            `json:"name"`
		Phase    string            `json:"phase"`
		Priority int               `json:"priority"`
		Actions  []rewrite.Action  `json:"actions"`
		Matchers rewrite.Matchers  `json:"matchers"`
		Source   string            `json:"source"`
		Method   string            `json:"method"`
		URL      string            `json:"url"`
		Headers  map[string]string `json:"headers"`
		Body     string            `json:"body"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	phase := rewrite.Phase(req.Phase)
	if phase == "" {
		phase = rewrite.PhaseRequest
	}
	method := req.Method
	if method == "" {
		method = "GET"
	}
	u, err := parseRequestURL(req.URL)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	h := http.Header{}
	for k, v := range req.Headers {
		h.Set(k, v)
	}
	in := rewrite.Input{Request: rewrite.Request{Method: method, URL: u, Header: h, Body: []byte(req.Body)}, Response: rewrite.Response{Status: 200, Header: http.Header{}, Body: nil}}
	if strings.TrimSpace(req.Source) != "" {
		def := traffic.HookDef{Name: req.Name, Enabled: true, Phase: phase, Priority: req.Priority, Matchers: req.Matchers, Source: req.Source}
		if def.Name == "" {
			def.Name = "dry-run"
		}
		if err := traffic.ValidateHookDef(def); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "errors": map[string]string{"0": err.Error()}})
			return
		}
		res, err := traffic.DryRunHook(def, in, nil)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "errors": map[string]string{"0": err.Error()}})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "changed": res.Changed, "lines": res.Lines})
		return
	}
	rules := []rewrite.Rule{{ID: 1, Name: "dry-run", Enabled: true, Phase: phase, Actions: req.Actions}}
	set := rewrite.Compile(rules, rewrite.Options{})
	if errs := set.LoadErrors(); len(errs) > 0 {
		writeJSON(w, 200, map[string]any{"ok": false, "errors": errs})
		return
	}
	res := set.Apply(phase, in)
	writeJSON(w, 200, map[string]any{"ok": true, "changed": res.Changed, "lines": res.Lines})
}

func parseRequestURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		raw = "http://example.invalid/"
	}
	return url.Parse(raw)
}

func (s *Server) tamperListHookVersions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad hook id")
		return
	}
	if _, err := s.m.pg.GetTrafficTamperHook(id); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	list, err := s.m.pg.ListTrafficTamperHookVersions(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"versions": list})
}

func (s *Server) tamperRollbackHook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad hook id")
		return
	}
	var req struct {
		Version int `json:"version"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	out, err := s.m.pg.RollbackTrafficTamperHook(id, req.Version)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	s.reloadRewriteRules()
	writeJSON(w, 200, out)
}
