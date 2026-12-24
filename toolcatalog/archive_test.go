package toolcatalog

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractZipTreeSafety(t *testing.T) {
	t.Run("valid tree with strip and modes", func(t *testing.T) {
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "pkg/", Mode: os.ModeDir | 0o755},
			{Name: "pkg/bin/", Mode: os.ModeDir | 0o755},
			{Name: "pkg/bin/tool", Mode: 0o755, Body: []byte("#!/bin/sh\necho ok\n")},
			{Name: "pkg/lib/data.txt", Mode: 0o644, Body: []byte("hello")},
		})
		dest := t.TempDir()
		if err := extractTree(ArchiveZip, zipData, dest, 1); err != nil {
			t.Fatalf("extract: %v", err)
		}
		info, err := os.Stat(filepath.Join(dest, "bin", "tool"))
		if err != nil {
			t.Fatalf("entry missing: %v", err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("expected executable entry, mode=%v", info.Mode())
		}
		data, err := os.ReadFile(filepath.Join(dest, "lib", "data.txt"))
		if err != nil || string(data) != "hello" {
			t.Fatalf("nested file = %q, %v", data, err)
		}
	})

	t.Run("path traversal rejected", func(t *testing.T) {
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "../evil", Mode: 0o644, Body: []byte("evil")},
		})
		dest := filepath.Join(t.TempDir(), "out")
		err := extractTree(ArchiveZip, zipData, dest, 0)
		if err == nil || !strings.Contains(err.Error(), "escapes") && !strings.Contains(err.Error(), "forbidden") {
			t.Fatalf("expected traversal error, got %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(dest), "evil")); statErr == nil {
			t.Fatal("traversal entry was written outside destination")
		}
	})

	t.Run("absolute entry rejected", func(t *testing.T) {
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "/etc/evil", Mode: 0o644, Body: []byte("evil")},
		})
		if err := extractTree(ArchiveZip, zipData, t.TempDir(), 0); err == nil {
			t.Fatal("expected absolute entry error")
		}
	})

	t.Run("symlink rejected", func(t *testing.T) {
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "link", Mode: os.ModeSymlink | 0o777, Body: []byte("/etc/passwd")},
		})
		err := extractTree(ArchiveZip, zipData, t.TempDir(), 0)
		if err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("expected symlink error, got %v", err)
		}
	})

	t.Run("size cap enforced", func(t *testing.T) {
		old := maxExtractBytes
		maxExtractBytes = 16
		t.Cleanup(func() { maxExtractBytes = old })
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "big.bin", Mode: 0o644, Body: bytes.Repeat([]byte("x"), 64)},
		})
		err := extractTree(ArchiveZip, zipData, t.TempDir(), 0)
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size cap error, got %v", err)
		}
	})

	t.Run("file count cap enforced", func(t *testing.T) {
		old := maxArchiveFiles
		maxArchiveFiles = 1
		t.Cleanup(func() { maxArchiveFiles = old })
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "a", Mode: 0o644, Body: []byte("a")},
			{Name: "b", Mode: 0o644, Body: []byte("b")},
		})
		err := extractTree(ArchiveZip, zipData, t.TempDir(), 0)
		if err == nil || !strings.Contains(err.Error(), "more than 1 files") {
			t.Fatalf("expected file count error, got %v", err)
		}
	})

	t.Run("empty archive rejected", func(t *testing.T) {
		zipData := makeZip(t, []zipFixtureEntry{{Name: "only/", Mode: os.ModeDir | 0o755}})
		if err := extractTree(ArchiveZip, zipData, t.TempDir(), 0); err == nil {
			t.Fatal("expected empty archive error")
		}
	})
}

func TestExtractTarGzTreeSafety(t *testing.T) {
	valid := func() []byte {
		return makeTarGz(t, []tarFixtureEntry{
			{Name: "pkg/", Mode: 0o755, Typeflag: tar.TypeDir},
			{Name: "pkg/run.sh", Mode: 0o755, Body: []byte("#!/bin/sh\necho ok\n")},
			{Name: "pkg/lib/x.txt", Mode: 0o644, Body: []byte("data")},
		})
	}

	t.Run("valid tree with strip", func(t *testing.T) {
		dest := t.TempDir()
		if err := extractTree(ArchiveTarGz, valid(), dest, 1); err != nil {
			t.Fatalf("extract: %v", err)
		}
		info, err := os.Stat(filepath.Join(dest, "run.sh"))
		if err != nil {
			t.Fatalf("run.sh missing: %v", err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("mode = %v, want 0755", info.Mode().Perm())
		}
	})

	t.Run("path traversal rejected", func(t *testing.T) {
		data := makeTarGz(t, []tarFixtureEntry{{Name: "../../evil", Mode: 0o644, Body: []byte("evil")}})
		if err := extractTree(ArchiveTarGz, data, t.TempDir(), 0); err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected traversal error, got %v", err)
		}
	})

	t.Run("symlink rejected", func(t *testing.T) {
		data := makeTarGz(t, []tarFixtureEntry{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}})
		if err := extractTree(ArchiveTarGz, data, t.TempDir(), 0); err == nil || !strings.Contains(err.Error(), "link") {
			t.Fatalf("expected link error, got %v", err)
		}
	})

	t.Run("hardlink rejected", func(t *testing.T) {
		data := makeTarGz(t, []tarFixtureEntry{{Name: "hard", Typeflag: tar.TypeLink, Linkname: "run.sh"}})
		if err := extractTree(ArchiveTarGz, data, t.TempDir(), 0); err == nil {
			t.Fatal("expected hardlink error")
		}
	})

	t.Run("size cap enforced", func(t *testing.T) {
		old := maxExtractBytes
		maxExtractBytes = 4
		t.Cleanup(func() { maxExtractBytes = old })
		data := makeTarGz(t, []tarFixtureEntry{{Name: "big.bin", Mode: 0o644, Body: bytes.Repeat([]byte("x"), 64)}})
		err := extractTree(ArchiveTarGz, data, t.TempDir(), 0)
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size cap error, got %v", err)
		}
	})

	t.Run("malformed gzip rejected", func(t *testing.T) {
		if err := extractTree(ArchiveTarGz, []byte("not gzip"), t.TempDir(), 0); err == nil {
			t.Fatal("expected gzip error")
		}
	})
}

func TestExtractSingleMember(t *testing.T) {
	t.Run("zip member", func(t *testing.T) {
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "README.md", Mode: 0o644, Body: []byte("readme")},
			{Name: "bin/tool", Mode: 0o755, Body: []byte("binary")},
		})
		content, err := extractZipMember(zipData, "bin/tool")
		if err != nil || string(content) != "binary" {
			t.Fatalf("member = %q, %v", content, err)
		}
		if _, err := extractZipMember(zipData, "missing"); err == nil || !strings.Contains(err.Error(), "does not contain member") {
			t.Fatalf("expected missing member error, got %v", err)
		}
	})

	t.Run("zip symlink member rejected", func(t *testing.T) {
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "tool", Mode: os.ModeSymlink | 0o777, Body: []byte("/bin/sh")},
		})
		if _, err := extractZipMember(zipData, "tool"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("expected symlink member error, got %v", err)
		}
	})

	t.Run("tar member", func(t *testing.T) {
		data := makeTarGz(t, []tarFixtureEntry{
			{Name: "README.md", Mode: 0o644, Body: []byte("readme")},
			{Name: "ffuf", Mode: 0o755, Body: []byte("tar-binary")},
		})
		content, err := extractTarGzMember(data, "ffuf")
		if err != nil || string(content) != "tar-binary" {
			t.Fatalf("member = %q, %v", content, err)
		}
		if _, err := extractTarGzMember(data, "nope"); err == nil || !strings.Contains(err.Error(), "does not contain member") {
			t.Fatalf("expected missing member error, got %v", err)
		}
	})

	t.Run("tar symlink member rejected", func(t *testing.T) {
		data := makeTarGz(t, []tarFixtureEntry{{Name: "tool", Typeflag: tar.TypeSymlink, Linkname: "/bin/sh"}})
		if _, err := extractTarGzMember(data, "tool"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("expected non-regular member error, got %v", err)
		}
	})

	t.Run("gz single file", func(t *testing.T) {
		content, err := gunzipLimited(makeGz(t, []byte("gz-binary")))
		if err != nil || string(content) != "gz-binary" {
			t.Fatalf("gunzip = %q, %v", content, err)
		}
		if _, err := gunzipLimited([]byte("not gzip")); err == nil {
			t.Fatal("expected gzip error")
		}
	})

	t.Run("gz size cap", func(t *testing.T) {
		old := maxArtifactBytes
		maxArtifactBytes = 8
		t.Cleanup(func() { maxArtifactBytes = old })
		if _, err := gunzipLimited(makeGz(t, bytes.Repeat([]byte("x"), 32))); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected gz size error, got %v", err)
		}
	})
}

func TestDirectorySHA256(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("bin/tool", "tool-body", 0o755)
	mustWrite("lib/data.txt", "data", 0o644)

	h1, err := directorySHA256(root)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	h2, err := directorySHA256(root)
	if err != nil || h2 != h1 {
		t.Fatalf("directory hash not deterministic: %s vs %s (%v)", h1, h2, err)
	}
	// Content change changes the hash.
	mustWrite("lib/data.txt", "changed", 0o644)
	h3, err := directorySHA256(root)
	if err != nil || h3 == h1 {
		t.Fatalf("content change not detected: %s vs %s (%v)", h3, h1, err)
	}
	// Mode change changes the hash.
	mustWrite("lib/data.txt", "changed", 0o600)
	h4, err := directorySHA256(root)
	if err != nil || h4 == h3 {
		t.Fatalf("mode change not detected: %s vs %s (%v)", h4, h3, err)
	}
	// Python caches are ignored.
	mustWrite("__pycache__/x.cpython-312.pyc", "cache", 0o644)
	h5, err := directorySHA256(root)
	if err != nil || h5 != h4 {
		t.Fatalf("pycache should be ignored: %s vs %s (%v)", h5, h4, err)
	}
	// Symlinks are rejected.
	if err := os.Symlink("bin/tool", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := directorySHA256(root); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
}

func TestAtomicWriteAndReplaceDirectory(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "file")
	if err := atomicWriteFile(target, []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteFile(target, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "second" {
		t.Fatalf("atomic write = %q, %v", data, err)
	}
	requireNoStagingLeftovers(t, dir)

	// replaceDirectory over an existing file (directory install replacing a file).
	stage := filepath.Join(dir, "stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "entry"), []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replaceDirectory(target, stage); err != nil {
		t.Fatalf("replace over file: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "entry")); err != nil || string(data) != "new" {
		t.Fatalf("replaced tree = %q, %v", data, err)
	}
	requireNoStagingLeftovers(t, dir)
}

func TestGzipTruncation(t *testing.T) {
	// A truncated gzip stream must fail, not silently return partial bytes.
	full := makeGz(t, bytes.Repeat([]byte("abcdef"), 100))
	if _, err := gunzipLimited(full[:len(full)/2]); err == nil {
		t.Fatal("expected truncated gzip error")
	}
	// Sanity: a complete stream still works.
	if _, err := gunzipLimited(full); err != nil {
		t.Fatalf("complete gzip failed: %v", err)
	}
}

func TestTarGzMalformedTruncated(t *testing.T) {
	full := makeTarGz(t, []tarFixtureEntry{{Name: "a", Mode: 0o644, Body: bytes.Repeat([]byte("z"), 2048)}})
	// Truncate the compressed payload: gzip or tar parsing must error.
	truncated := full[:len(full)-20]
	if err := extractTree(ArchiveTarGz, truncated, t.TempDir(), 0); err == nil {
		t.Fatal("expected truncated tar.gz error")
	}
	// Ensure archive/tar import is used even if future helpers change.
	_ = tar.TypeReg
	_ = gzip.ErrHeader
}
