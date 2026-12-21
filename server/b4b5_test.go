package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestExperimentalFeatureSwitchesAndRoutes(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	t.Cleanup(func() {
		for _, k := range []string{"task_artifacts_enabled", "artifact_preview_enabled", "vision_enabled", "coverage_ledger_enabled", "noise_governor_enabled", "untrusted_boundary_enabled", "antipoll_enabled", "traffic_rewrite_enabled", "traffic_rewrite_rules"} {
			_, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, k)
		}
	})
	before := request(http.MethodGet, "/api/tasks/1/artifacts", "")
	if before.Code != http.StatusNotFound {
		t.Fatalf("default-off artifacts status=%d, want 404", before.Code)
	}
	flags := `{"task_artifacts_enabled":true,"artifact_preview_enabled":true,"vision_enabled":true,"coverage_ledger_enabled":true,"noise_governor_enabled":true,"untrusted_boundary_enabled":true,"antipoll_enabled":true,"traffic_rewrite_enabled":true}`
	if w := request(http.MethodPut, "/api/settings", flags); w.Code != http.StatusOK {
		t.Fatalf("PUT flags status=%d body=%s", w.Code, w.Body.String())
	}
	var settings map[string]any
	if err := json.Unmarshal(request(http.MethodGet, "/api/settings", "").Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"task_artifacts_enabled", "artifact_preview_enabled", "vision_enabled", "coverage_ledger_enabled", "noise_governor_enabled", "untrusted_boundary_enabled", "antipoll_enabled", "traffic_rewrite_enabled"} {
		if settings[k] != true {
			t.Fatalf("settings[%s]=%v want true", k, settings[k])
		}
	}
	if w := request(http.MethodGet, "/api/tasks/1/artifacts", ""); w.Code != http.StatusOK {
		t.Fatalf("enabled artifacts status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(http.MethodGet, "/api/tasks/1/coverage-ledger", ""); w.Code != http.StatusOK {
		t.Fatalf("coverage ledger status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(http.MethodPut, "/api/traffic/rewrite-rules", `[{"id":1,"name":"x","enabled":true,"phase":"request","actions":[{"type":"set_method","value":"POST"}]}]`); w.Code != http.StatusBadRequest && w.Code != http.StatusOK {
		t.Fatalf("rewrite rules invalid status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(http.MethodPut, "/api/traffic/rewrite-rules", `[]`); w.Code != http.StatusOK {
		t.Fatalf("rewrite rules empty status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(http.MethodGet, "/api/traffic/rewrite-rules", ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("rewrite rules list=%d %s", w.Code, w.Body.String())
	}
}
