package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/traffic"
)

// B2 deviation fix: company host filter on GET /api/traffic and HAR export.
func TestTrafficCompanyFilterAndIngest(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	var companyID int64
	if err := pg.QueryRow(`INSERT INTO companies(name,nkey) VALUES ('t-b3-co','t-b3-co') RETURNING id`).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM assets WHERE company_id=$1`, companyID)
		_, _ = pg.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
		_, _ = s.m.Traffic().DB().Exec(`DELETE FROM exchanges WHERE host IN ('co-a.example','co-b.example','ingest-b3.example')`)
	})
	if _, err := pg.Exec(`INSERT INTO assets(type,company_id,domain) VALUES ('root_domain',$1,'co-a.example')`, companyID); err != nil {
		t.Fatal(err)
	}
	if hosts, err := s.companyHosts(companyID); err != nil || len(hosts) != 1 {
		t.Fatalf("companyHosts=%v err=%v", hosts, err)
	}
	harIn := traffic.HAR{Log: &traffic.HARLog{Version: "1.2", Creator: traffic.HARCreator{Name: "Test", Version: "1"}, Entries: []traffic.HAREntry{
		{StartedDateTime: "2026-06-01T08:00:00Z", Request: traffic.HARRequest{Method: "GET", URL: "http://co-a.example/a"}, Response: traffic.HARResponse{Status: 200, Content: traffic.HARContent{MimeType: "text/plain", Text: "a"}}},
		{StartedDateTime: "2026-06-01T08:00:01Z", Request: traffic.HARRequest{Method: "GET", URL: "http://co-b.example/b"}, Response: traffic.HARResponse{Status: 200, Content: traffic.HARContent{MimeType: "text/plain", Text: "b"}}},
	}}}
	raw, _ := json.Marshal(harIn)
	if w := request(http.MethodPost, "/api/traffic/import/har", string(raw)); w.Code != 200 {
		t.Fatalf("import status=%d body=%s", w.Code, w.Body.String())
	}
	for _, endpoint := range []string{"/api/traffic", "/api/traffic/export/har"} {
		w := request(http.MethodGet, endpoint+"?company="+strconv.FormatInt(companyID, 10), "")
		if w.Code != 200 {
			t.Fatalf("%s company filter status=%d body=%s", endpoint, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "co-b.example") || !strings.Contains(w.Body.String(), "co-a.example") {
			t.Fatalf("%s company filter body=%s", endpoint, w.Body.String())
		}
	}
	// Company with no assets yields an empty page/HAR.
	var emptyID int64
	if err := pg.QueryRow(`INSERT INTO companies(name,nkey) VALUES ('t-b3-empty','t-b3-empty') RETURNING id`).Scan(&emptyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM companies WHERE id=$1`, emptyID) })
	wEmpty := request(http.MethodGet, "/api/traffic?company="+strconv.FormatInt(emptyID, 10), "")
	var emptyList struct {
		Total int `json:"total"`
	}
	if wEmpty.Code != 200 || json.Unmarshal(wEmpty.Body.Bytes(), &emptyList) != nil || emptyList.Total != 0 {
		t.Fatalf("empty company traffic = %d %s", wEmpty.Code, wEmpty.Body.String())
	}
	// External browser-extension ingest (B2 deviation fix).
	ingest := `{"exchanges":[{"method":"GET","url":"http://ingest-b3.example/x","status":200,"requestHeaders":{},"requestBody":"","responseHeaders":{"Content-Type":"text/plain"},"responseBody":"ok"}]}`
	wIngest := request(http.MethodPost, "/api/traffic/ingest", ingest)
	if wIngest.Code != 200 || !strings.Contains(wIngest.Body.String(), `"ingested":1`) {
		t.Fatalf("ingest status=%d body=%s", wIngest.Code, wIngest.Body.String())
	}
	wList := request(http.MethodGet, "/api/traffic?host=ingest-b3.example", "")
	if wList.Code != 200 || !strings.Contains(wList.Body.String(), "ingest-b3.example") {
		t.Fatalf("ingested traffic missing: %d %s", wList.Code, wList.Body.String())
	}
}
