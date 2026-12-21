package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/traffic"
)

// Ported from BaaRai/ARTEX@95c5cea server/traffic_har_test.go (adapted to this
// repository's traffic fixture and without removed rewrite/ingest features).
func TestTrafficHAREndpointsRoundTripFilterAndErrors(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)

	binPayload := []byte{0x00, 0x01, 0x89, 0x50, 0xfe, 0xff}
	harIn := traffic.HAR{
		Log: &traffic.HARLog{
			Version: "1.2",
			Creator: traffic.HARCreator{Name: "TestSuite", Version: "1.0"},
			Entries: []traffic.HAREntry{
				{
					StartedDateTime: "2026-06-01T08:00:00Z",
					Request: traffic.HARRequest{
						Method:  "POST",
						URL:     "https://har-a.example/api/login",
						Headers: []traffic.HARHeader{{Name: "Content-Type", Value: "application/json"}},
						PostData: &traffic.HARPostData{
							MimeType: "application/json",
							Text:     `{"user":"alice"}`,
						},
					},
					Response: traffic.HARResponse{
						Status:  200,
						Headers: []traffic.HARHeader{{Name: "Content-Type", Value: "application/json"}},
						Content: traffic.HARContent{
							MimeType: "application/json",
							Text:     `{"ok":true}`,
						},
					},
				},
				{
					StartedDateTime: "2026-06-01T08:00:10Z",
					Request: traffic.HARRequest{
						Method:  "GET",
						URL:     "https://har-b.example/blob.bin",
						Headers: []traffic.HARHeader{},
					},
					Response: traffic.HARResponse{
						Status:  200,
						Headers: []traffic.HARHeader{{Name: "Content-Type", Value: "application/octet-stream"}},
						Content: traffic.HARContent{
							MimeType: "application/octet-stream",
							Text:     base64.StdEncoding.EncodeToString(binPayload),
							Encoding: "base64",
						},
					},
				},
			},
		},
	}
	rawIn, err := json.Marshal(harIn)
	if err != nil {
		t.Fatal(err)
	}

	w := request(http.MethodPost, "/api/traffic/import/har", string(rawIn))
	if w.Code != http.StatusOK {
		t.Fatalf("import status=%d body=%s", w.Code, w.Body.String())
	}
	var importRes traffic.HARImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &importRes); err != nil || importRes.Imported != 2 || importRes.Skipped != 0 || importRes.Failed != 0 {
		t.Fatalf("importRes = %+v err=%v", importRes, err)
	}
	w2 := request(http.MethodPost, "/api/traffic/import/har", string(rawIn))
	var importRes2 traffic.HARImportResult
	if w2.Code != http.StatusOK || json.Unmarshal(w2.Body.Bytes(), &importRes2) != nil || importRes2.Imported != 0 || importRes2.Skipped != 2 {
		t.Fatalf("reimport status=%d body=%s", w2.Code, w2.Body.String())
	}

	wList := request(http.MethodGet, "/api/traffic?host=har-", "")
	var listResp struct {
		Total     int                  `json:"total"`
		Exchanges []TrafficExchangeDTO `json:"exchanges"`
	}
	if wList.Code != http.StatusOK || json.Unmarshal(wList.Body.Bytes(), &listResp) != nil || listResp.Total != 2 || len(listResp.Exchanges) != 2 {
		t.Fatalf("list status=%d body=%s", wList.Code, wList.Body.String())
	}

	wExp := request(http.MethodGet, "/api/traffic/export/har?host=har-b.example", "")
	if wExp.Code != http.StatusOK || !strings.HasPrefix(wExp.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("export status=%d headers=%v", wExp.Code, wExp.Header())
	}
	if wExp.Header().Get("X-ARTEX-HAR-Truncated") != "false" || wExp.Header().Get("X-ARTEX-HAR-Exported") != "1" || wExp.Header().Get("X-ARTEX-HAR-Matched") != "1" {
		t.Fatalf("unexpected export headers: %+v", wExp.Header())
	}
	var exported traffic.HAR
	if err := json.Unmarshal(wExp.Body.Bytes(), &exported); err != nil || exported.Log == nil || len(exported.Log.Entries) != 1 {
		t.Fatalf("filtered export = %+v err=%v", exported.Log, err)
	}
	entry := exported.Log.Entries[0]
	if entry.Request.URL != "https://har-b.example/blob.bin" || entry.Response.Content.Encoding != "base64" {
		t.Fatalf("exported binary entry = %+v", entry)
	}
	decoded, err := base64.StdEncoding.DecodeString(entry.Response.Content.Text)
	if err != nil || !bytes.Equal(decoded, binPayload) {
		t.Fatalf("exported binary bytes mismatch: got=%x err=%v", decoded, err)
	}

	// Re-importing the exported HAR via HTTP is idempotent.
	wReimp := request(http.MethodPost, "/api/traffic/import/har", wExp.Body.String())
	if wReimp.Code != http.StatusOK || !strings.Contains(wReimp.Body.String(), `"imported":0`) || !strings.Contains(wReimp.Body.String(), `"skipped":1`) {
		t.Fatalf("re-import exported HAR status=%d body=%s", wReimp.Code, wReimp.Body.String())
	}

	// Both endpoints share since/until bounds and reject malformed timestamps.
	bounds := url.Values{"since": {"2026-06-01T10:00:05+02:00"}, "until": {"2026-06-01T03:00:10-05:00"}}
	for _, endpoint := range []string{"/api/traffic", "/api/traffic/export/har"} {
		wTime := request(http.MethodGet, endpoint+"?"+bounds.Encode(), "")
		if wTime.Code != http.StatusOK {
			t.Fatalf("%s time filter: status=%d body=%s", endpoint, wTime.Code, wTime.Body.String())
		}
		if endpoint == "/api/traffic" {
			if err := json.Unmarshal(wTime.Body.Bytes(), &listResp); err != nil || listResp.Total != 1 || len(listResp.Exchanges) != 1 || listResp.Exchanges[0].Host != "har-b.example" {
				t.Fatalf("time-filtered list = %+v err=%v", listResp, err)
			}
		} else {
			var doc traffic.HAR
			if err := json.Unmarshal(wTime.Body.Bytes(), &doc); err != nil || doc.Log == nil || len(doc.Log.Entries) != 1 || doc.Log.Entries[0].Request.URL != entry.Request.URL {
				t.Fatalf("time-filtered export = %+v err=%v", doc.Log, err)
			}
		}
		for _, name := range []string{"since", "until"} {
			wBad := request(http.MethodGet, endpoint+"?"+url.Values{name: {"2026-06-01T08:00:00"}}.Encode(), "")
			if wBad.Code != http.StatusBadRequest || !strings.Contains(wBad.Body.String(), name) {
				t.Fatalf("%s invalid %s: status=%d body=%s", endpoint, name, wBad.Code, wBad.Body.String())
			}
		}
	}

	for _, tc := range []struct{ name, body, want string }{
		{"malformed", `{"log":`, "malformed JSON"},
		{"missing entries", `{"log":{"version":"1.2"}}`, "missing log.entries"},
		{"unsupported version", `{"log":{"version":"2.0","entries":[]}}`, "unsupported HAR version"},
	} {
		wErr := request(http.MethodPost, "/api/traffic/import/har", tc.body)
		if wErr.Code != http.StatusBadRequest || !strings.Contains(wErr.Body.String(), tc.want) {
			t.Fatalf("%s: status=%d body=%s, want 400 containing %q", tc.name, wErr.Code, wErr.Body.String(), tc.want)
		}
	}

	sOff := &Server{m: &Manager{}}
	wOffImp := httptest.NewRecorder()
	sOff.importTrafficHAR(wOffImp, httptest.NewRequest(http.MethodPost, "/api/traffic/import/har", strings.NewReader(`{}`)))
	if wOffImp.Code != http.StatusServiceUnavailable {
		t.Fatalf("import with traffic off status=%d, want 503", wOffImp.Code)
	}
	wOffExp := httptest.NewRecorder()
	sOff.exportTrafficHAR(wOffExp, httptest.NewRequest(http.MethodGet, "/api/traffic/export/har", nil))
	if wOffExp.Code != http.StatusServiceUnavailable {
		t.Fatalf("export with traffic off status=%d, want 503", wOffExp.Code)
	}
	_ = s
	_ = fmt.Sprint
}
