package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestB4B5CoverageHooksAndRewrite(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM coverage_ledger`)
		_, _ = pg.Exec(`DELETE FROM traffic_tamper_hooks WHERE name LIKE 't-b4b5-%'`)
		for _, k := range []string{"coverage_ledger_enabled", "traffic_rewrite_enabled", "traffic_rewrite_rules"} {
			_, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, k)
		}
	})
	if w := request(http.MethodPut, "/api/settings", `{"coverage_ledger_enabled":true,"traffic_rewrite_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable flags: %d %s", w.Code, w.Body.String())
	}
	if err := pg.RecordCoverage(1, "sqli", "no_issue_found", "checked", "test"); err != nil {
		t.Fatal(err)
	}
	w := request(http.MethodGet, "/api/tasks/1/coverage-ledger", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"risk_class":"sqli"`) {
		t.Fatalf("coverage ledger: %d %s", w.Code, w.Body.String())
	}
	// tamper hook CRUD + dry-run
	body := `{"name":"t-b4b5-hook","phase":"request","enabled":false,"actions":[{"type":"set_header","name":"X-T","value":"1"}]}`
	w = request(http.MethodPost, "/api/traffic/hooks", body)
	if w.Code != 200 {
		t.Fatalf("create hook: %d %s", w.Code, w.Body.String())
	}
	var hook struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &hook); err != nil || hook.ID == 0 {
		t.Fatalf("hook decode: %v %s", err, w.Body.String())
	}
	w = request(http.MethodPost, "/api/traffic/hooks/"+b4itoa(hook.ID)+"/toggle", `{"enabled":true}`)
	if w.Code != 200 {
		t.Fatalf("toggle hook: %d %s", w.Code, w.Body.String())
	}
	w = request(http.MethodPost, "/api/traffic/hooks/dry-run", `{"phase":"request","actions":[{"type":"set_header","name":"X-T","value":"1"}],"method":"GET","url":"http://example.test/"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("dry-run: %d %s", w.Code, w.Body.String())
	}
	if w := request(http.MethodDelete, "/api/traffic/hooks/"+b4itoa(hook.ID), ""); w.Code != 200 {
		t.Fatalf("delete hook: %d %s", w.Code, w.Body.String())
	}
}

func b4itoa(v int64) string { return strconv.FormatInt(v, 10) }

func TestCoverageFrontierAndHookVersions(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM coverage_frontier`)
		_, _ = pg.Exec(`DELETE FROM coverage_ledger`)
		_, _ = pg.Exec(`DELETE FROM traffic_tamper_hooks WHERE name LIKE 't-b4b5-%'`)
		_, _ = pg.Exec(`DELETE FROM settings WHERE key IN ('coverage_ledger_enabled','traffic_rewrite_enabled')`)
	})
	if w := request(http.MethodPut, "/api/settings", `{"coverage_ledger_enabled":true}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(http.MethodPost, "/api/tasks/1/coverage-frontier", `{"surface":"http://127.0.0.1/","risk_area":"sql_injection","state":"untested"}`); w.Code != 200 {
		t.Fatalf("frontier: %d %s", w.Code, w.Body.String())
	}
	if err := pg.RecordCoverage(1, "sql_injection", "no_issue_found", "checked", "test"); err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		RiskClass string `json:"risk_class"`
	}
	w := request(http.MethodGet, "/api/tasks/1/coverage-ledger", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"risk_class":"sqli"`) || !strings.Contains(w.Body.String(), `"frontier":[`) {
		t.Fatalf("coverage: %d %s", w.Code, w.Body.String())
	}
	_ = entries
	// tamper hook version/rollback
	body := `{"name":"t-b4b5-ver","phase":"request","enabled":false,"actions":[{"type":"set_header","name":"X-V","value":"1"}]}`
	w = request(http.MethodPost, "/api/traffic/hooks", body)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var hk struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &hk)
	if w := request(http.MethodPut, "/api/traffic/hooks/"+b4itoa(hk.ID), `{"name":"t-b4b5-ver2","phase":"request","enabled":true,"actions":[{"type":"set_header","name":"X-V","value":"2"}]}`); w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	w = request(http.MethodGet, "/api/traffic/hooks/"+b4itoa(hk.ID)+"/versions", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"version":2`) || !strings.Contains(w.Body.String(), `"version":1`) {
		t.Fatalf("versions: %d %s", w.Code, w.Body.String())
	}
	w = request(http.MethodPost, "/api/traffic/hooks/"+b4itoa(hk.ID)+"/rollback", `{"version":1}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"t-b4b5-ver"`) {
		t.Fatalf("rollback: %d %s", w.Code, w.Body.String())
	}
}
