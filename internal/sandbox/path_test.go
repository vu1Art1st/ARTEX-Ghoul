package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// Covers the confinement rules ported from RuoJi6/ARTEX@c556195 internal/sandbox/path.go.
func TestResolveConfined(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "i7"), 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "i7", "note.txt")
	if err := os.WriteFile(inside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A symlink inside root that points outside must be rejected after resolution.
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	cases := []struct {
		name    string
		subdir  string
		input   string
		want    string
		allowed bool
	}{
		{"relative to subdir", "i7", "note.txt", inside, true},
		{"root relative", "", "i7/note.txt", inside, true},
		{"empty defaults to root", "", "", root, true},
		{"container path", "", "/workspace/i7/note.txt", inside, true},
		{"absolute inside", "", inside, inside, true},
		{"traversal", "i7", "../../etc/passwd", "", false},
		{"absolute outside", "", filepath.Join(outside, "secret.txt"), "", false},
		{"symlink escape", "", filepath.Join(link, "secret.txt"), "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ResolveConfined(root, tc.subdir, tc.input)
			if ok != tc.allowed {
				t.Fatalf("allowed=%v, want %v (got %q)", ok, tc.allowed, got)
			}
			if ok && got != tc.want {
				t.Fatalf("resolved %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCopyRegularFileSafeRefusesNonRegular(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "ok.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, err := CopyRegularFileSafe(src, "ok.txt", dst, "in")
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	if rel != "in/ok.txt" {
		t.Fatalf("rel = %q", rel)
	}
	// A symlink that resolves inside src is copied as its target (ResolveConfined
	// resolves first); one that escapes src must be refused.
	inner := filepath.Join(src, "link.txt")
	if err := os.Symlink(filepath.Join(src, "ok.txt"), inner); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := CopyRegularFileSafe(src, "link.txt", dst, "in"); err != nil {
		t.Fatalf("inside symlink should be copied: %v", err)
	}
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	escape := filepath.Join(src, "escape.txt")
	if err := os.Symlink(outsideFile, escape); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := CopyRegularFileSafe(src, "escape.txt", dst, "in"); err == nil {
		t.Fatal("escaping symlink should be refused")
	}
}
