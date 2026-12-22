package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/traffic/rewrite"
)

func TestB4B5CoverageHooksAndRewrite(t *testing.T) {
	s, recorded, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	f, _ := pg.GetFinding(recorded.FindingID)
	if f == nil || f.TaskID == nil {
		t.Fatal("finding task missing")
	}
	taskID := *f.TaskID
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM coverage_ledger WHERE task_id=$1`, taskID)
		_, _ = pg.Exec(`DELETE FROM coverage_ledger_history WHERE task_id=$1`, taskID)
		_, _ = pg.Exec(`DELETE FROM traffic_tamper_hooks WHERE name LIKE 't-b4b5-%'`)
		for _, k := range []string{"coverage_ledger_enabled", "traffic_rewrite_enabled", "traffic_rewrite_rules"} {
			_, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, k)
		}
	})
	if w := request(http.MethodPut, "/api/settings", `{"coverage_ledger_enabled":true,"traffic_rewrite_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable flags: %d %s", w.Code, w.Body.String())
	}
	if err := s.m.Assets().RecordCoverage(taskID, db.CoverageEntry{Surface: "http://127.0.0.1/", RiskArea: "sql_injection", Outcome: db.OutcomeNoIssueFound, Evidence: "checked", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	ledger, err := s.m.Assets().CoverageLedger(taskID)
	if err != nil || ledger == nil || len(ledger.Entries) == 0 || ledger.Entries[0].RiskArea != "sql_injection" {
		t.Fatalf("coverage ledger=%+v err=%v", ledger, err)
	}
	w := request(http.MethodGet, "/api/tasks/"+strconv.FormatInt(taskID, 10)+"/coverage", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"coverage_ledger"`) || !strings.Contains(w.Body.String(), `"risk_area":"sql_injection"`) {
		t.Fatalf("coverage API: %d %s", w.Code, w.Body.String())
	}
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
	if w := request(http.MethodPost, "/api/traffic/hooks/"+b4itoa(hook.ID)+"/toggle", `{"enabled":true}`); w.Code != 200 {
		t.Fatalf("toggle hook: %d %s", w.Code, w.Body.String())
	}
	if w := request(http.MethodPost, "/api/traffic/hooks/dry-run", `{"phase":"request","actions":[{"type":"set_header","name":"X-T","value":"1"}],"method":"GET","url":"http://example.test/"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("dry-run: %d %s", w.Code, w.Body.String())
	}
	if w := request(http.MethodDelete, "/api/traffic/hooks/"+b4itoa(hook.ID), ""); w.Code != 200 {
		t.Fatalf("delete hook: %d %s", w.Code, w.Body.String())
	}
}

func b4itoa(v int64) string { return strconv.FormatInt(v, 10) }

func TestCoverageFrontierAndHookVersions(t *testing.T) {
	s, recorded, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	f, _ := pg.GetFinding(recorded.FindingID)
	if f == nil || f.TaskID == nil {
		t.Fatal("finding task missing")
	}
	taskID := *f.TaskID
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM coverage_ledger WHERE task_id=$1`, taskID)
		_, _ = pg.Exec(`DELETE FROM traffic_tamper_hooks WHERE name LIKE 't-b4b5-%'`)
		_, _ = pg.Exec(`DELETE FROM settings WHERE key IN ('coverage_ledger_enabled','traffic_rewrite_enabled')`)
	})
	if w := request(http.MethodPut, "/api/settings", `{"coverage_ledger_enabled":true}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := s.m.Assets().RecordCoverage(taskID, db.CoverageEntry{Surface: "http://127.0.0.1/", RiskArea: "sql_injection", Outcome: db.OutcomeNoIssueFound, Evidence: "checked", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	if w := request(http.MethodGet, "/api/tasks/"+strconv.FormatInt(taskID, 10)+"/coverage/frontier", ""); w.Code != 200 {
		t.Fatalf("frontier API: %d %s", w.Code, w.Body.String())
	}
	body := `{"name":"t-b4b5-ver","phase":"request","enabled":false,"actions":[{"type":"set_header","name":"X-V","value":"1"}]}`
	w := request(http.MethodPost, "/api/traffic/hooks", body)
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

func TestNoiseProfileSettingsAPI(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, settingNoiseProfile) })
	if w := request(http.MethodPut, "/api/settings", `{"noise_profile":"balanced"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"noise_profile":"balanced"`) {
		t.Fatalf("PUT noise: %d %s", w.Code, w.Body.String())
	}
	if w := request(http.MethodGet, "/api/settings", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"noise_profile":"balanced"`) {
		t.Fatalf("GET settings: %d %s", w.Code, w.Body.String())
	}
	if w := request(http.MethodGet, "/api/settings/noise", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"profile":"balanced"`) {
		t.Fatalf("GET noise: %d %s", w.Code, w.Body.String())
	}
	if w := request(http.MethodPut, "/api/settings", `{"noise_profile":"loud"}`); w.Code != 400 {
		t.Fatalf("invalid noise status=%d", w.Code)
	}
	if w := request(http.MethodPut, "/api/settings", `{"noise_profile":"off"}`); w.Code != 200 {
		t.Fatalf("reset noise: %d %s", w.Code, w.Body.String())
	}
}

func TestTamperHookSourceVMReloadAndDryRun(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM traffic_tamper_hooks WHERE name LIKE 't-src-%'`)
		_, _ = pg.Exec(`DELETE FROM settings WHERE key IN ('traffic_rewrite_enabled','traffic_rewrite_rules')`)
	})
	t.Setenv("GHOUL_TAMPER_HOOKS_ENABLED", "on")
	if w := request(http.MethodPut, "/api/settings", `{"traffic_rewrite_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body.String())
	}
	src := "package hook\nfunc OnRequest(req *Request) error { req.SetHeader(\"X-Src\", \"1\"); return nil }"
	body, _ := json.Marshal(map[string]any{"name": "t-src-hook", "phase": "request", "enabled": true, "source": src})
	w := request(http.MethodPost, "/api/traffic/hooks", string(body))
	if w.Code != 200 {
		t.Fatalf("create source hook: %d %s", w.Code, w.Body.String())
	}
	if hs := s.m.traffic.TamperHooks(); hs == nil || hs.Len(rewrite.PhaseRequest) != 1 {
		t.Fatalf("hook set not compiled: %v", hs)
	}
	dry, _ := json.Marshal(map[string]any{"name": "dry", "phase": "request", "source": src, "url": "http://example.test/"})
	w = request(http.MethodPost, "/api/traffic/hooks/dry-run", string(dry))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":true`) {
		t.Fatalf("source dry-run: %d %s", w.Code, w.Body.String())
	}
}
