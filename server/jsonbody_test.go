// Ported from IcebergN2026/artex-ld@f89a374 server/jsonbody_test.go（B2，节选）
package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONBoundedErrors(t *testing.T) {
	type body struct {
		X int `json:"x"`
	}
	// 正常
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"x":1}`))
		var b body
		if !decodeJSON(w, r, &b, maxSmallJSONBodyBytes) || b.X != 1 {
			t.Fatalf("decode valid: ok=false body=%+v status=%d", b, w.Code)
		}
	}
	// 空 body → 400
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(""))
		var b body
		if decodeJSON(w, r, &b, maxSmallJSONBodyBytes) {
			t.Fatal("decode empty returned true")
		}
		if w.Code != http.StatusBadRequest {
			t.Fatalf("decode empty status = %d, want 400", w.Code)
		}
	}
	// 超限 → 413
	{
		w := httptest.NewRecorder()
		big := `{"x":` + strings.Repeat("9", maxSmallJSONBodyBytes+10) + `}`
		r := httptest.NewRequest("POST", "/", strings.NewReader(big))
		var b body
		if decodeJSON(w, r, &b, maxSmallJSONBodyBytes) {
			t.Fatal("decode oversize returned true")
		}
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("decode oversize status = %d, want 413", w.Code)
		}
	}
	// 非法 JSON → 400
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{bad`))
		var b body
		if decodeJSON(w, r, &b, maxSmallJSONBodyBytes) {
			t.Fatal("decode invalid returned true")
		}
		if w.Code != http.StatusBadRequest {
			t.Fatalf("decode invalid status = %d, want 400", w.Code)
		}
	}
}

func TestValidateWorkerCount(t *testing.T) {
	for _, n := range []int{-1, 17} {
		if err := validateWorkerCount(n); err == nil {
			t.Fatalf("validateWorkerCount(%d) = nil, want error", n)
		}
	}
	for _, n := range []int{0, 1, 16} {
		if err := validateWorkerCount(n); err != nil {
			t.Fatalf("validateWorkerCount(%d) = %v", n, err)
		}
	}
}
