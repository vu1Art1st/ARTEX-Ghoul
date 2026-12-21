package server

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
)

func TestFindingDocName(t *testing.T) {
	got := findingDocName(12, `SQL/注入:测试*?"<>|`)
	if !strings.HasPrefix(got, "ghoul-finding-12-") || !strings.HasSuffix(got, ".docx") {
		t.Fatalf("unexpected name %q", got)
	}
	if strings.ContainsAny(strings.TrimPrefix(strings.TrimSuffix(got, ".docx"), "ghoul-finding-12-"), `/\:*?"<>|`) {
		t.Fatalf("unsafe chars survived: %q", got)
	}
	fallback := findingDocName(9, "   ")
	if !strings.HasPrefix(fallback, "ghoul-finding-9-") || !strings.HasSuffix(fallback, ".docx") {
		t.Fatalf("fallback name = %q", fallback)
	}
}

func TestShrinkDocxImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2000, 2000))
	for y := 0; y < 2000; y++ {
		for x := 0; x < 2000; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), uint8(x ^ y), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	out, ok := s.shrinkDocxImage(buf.Bytes())
	if !ok {
		t.Skip("shrink backend unavailable in this environment")
	}
	if len(out) == 0 || len(out) >= buf.Len() {
		t.Fatalf("shrink result len=%d original=%d", len(out), buf.Len())
	}

}

func TestFindingsExportDocxZip(t *testing.T) {
	s, f, req := trafficEvidenceServer(t)
	path := fmt.Sprintf("/api/exploration/findings/export?format=docx-zip&scope=selected&ids=%d", f.FindingID)
	w := req("GET", path, "")
	if w.Code != 200 {
		t.Fatalf("docx-zip status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), ".zip") {
		t.Fatalf("disposition = %q", w.Header().Get("Content-Disposition"))
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, zf := range zr.File {
		if strings.HasPrefix(zf.Name, fmt.Sprintf("ghoul-finding-%d-", f.FindingID)) && strings.HasSuffix(zf.Name, ".docx") {
			found = true
			rc, err := zf.Open()
			if err != nil {
				t.Fatal(err)
			}
			n, _ := io.Copy(io.Discard, rc)
			rc.Close()
			if n == 0 {
				t.Fatal("empty docx in zip")
			}
		}
	}
	if !found {
		t.Fatalf("zip entries = %d, no finding docx", len(zr.File))
	}
	_ = s
}
