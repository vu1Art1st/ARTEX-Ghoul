// Ported from vu1Art1st/artex-ymh@48adc7f cmd/artex/doctor.go helpers.
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDoctorLoopback(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8787": true,
		"localhost:8787": true,
		"[::1]:8787":     true,
		":8787":          false,
		"0.0.0.0:8787":   false,
		"10.0.0.5:8787":  false,
	}
	for addr, want := range cases {
		if got := doctorLoopback(addr); got != want {
			t.Errorf("doctorLoopback(%q)=%v, want %v", addr, got, want)
		}
	}
}

func TestReadEnvFileValue(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ghoul.env")
	body := "# comment\nGHOUL_CALLBACK_ADDR=1.2.3.4:4444\nQUOTED=\"a=b\"\nEMPTY=\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, ok := readEnvFileValue(p, "GHOUL_CALLBACK_ADDR"); !ok || v != "1.2.3.4:4444" {
		t.Fatalf("callback = %q ok=%v", v, ok)
	}
	if v, ok := readEnvFileValue(p, "QUOTED"); !ok || v != "a=b" {
		t.Fatalf("quoted = %q ok=%v", v, ok)
	}
	if _, ok := readEnvFileValue(p, "EMPTY"); ok {
		t.Fatal("empty value must report ok=false")
	}
	if _, ok := readEnvFileValue(filepath.Join(t.TempDir(), "nope.env"), "X"); ok {
		t.Fatal("missing file must report ok=false")
	}
}
