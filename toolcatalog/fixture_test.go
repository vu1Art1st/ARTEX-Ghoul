package toolcatalog

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// testCatalog creates an isolated catalog directory plus separate install,
// state and cache directories under one temp root.
func testCatalog(t *testing.T, sourceBuild bool) (*Catalog, string) {
	t.Helper()
	base := t.TempDir()
	catDir := filepath.Join(base, "catalog")
	root := filepath.Join(base, "tools")
	state := filepath.Join(base, ".catalog")
	cache := filepath.Join(base, "tool-catalog-cache")
	for _, d := range []string{catDir, root, state, cache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c := New(Options{
		CatalogDir:         catDir,
		InstallRoot:        root,
		StateDir:           state,
		CacheDir:           cache,
		SourceBuildEnabled: sourceBuild,
	})
	return c, catDir
}

// writeManifest marshals a manifest to YAML and writes it into dir.
func writeManifest(t *testing.T, dir string, m Manifest) {
	t.Helper()
	raw, err := yaml.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest %s: %v", m.Name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.Name+".yaml"), raw, 0o644); err != nil {
		t.Fatalf("write manifest %s: %v", m.Name, err)
	}
}

func yamlMarshal(m Manifest) ([]byte, error) {
	return yaml.Marshal(m)
}

func writeRawManifest(t *testing.T, dir, file, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testAssetServer is a loopback file server that counts hits per path, can
// serve redirects and non-2xx statuses, and serves byte fixtures.
type testAssetServer struct {
	mu        sync.Mutex
	hits      map[string]int
	files     map[string][]byte
	redirects map[string]string
	statuses  map[string]int
	server    *httptest.Server
}

func newTestAssetServer(t *testing.T, files map[string][]byte, redirects map[string]string, statuses map[string]int) *testAssetServer {
	t.Helper()
	a := &testAssetServer{
		hits:      map[string]int{},
		files:     files,
		redirects: redirects,
		statuses:  statuses,
	}
	a.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.hits[r.URL.Path]++
		a.mu.Unlock()
		if target, ok := a.redirects[r.URL.Path]; ok {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		if code, ok := a.statuses[r.URL.Path]; ok {
			w.WriteHeader(code)
			return
		}
		data, ok := a.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(a.server.Close)
	return a
}

func (a *testAssetServer) url(path string) string { return a.server.URL + path }

func (a *testAssetServer) hitsFor(path string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hits[path]
}

type zipFixtureEntry struct {
	Name string
	Mode os.FileMode
	Body []byte
}

func makeZip(t *testing.T, entries []zipFixtureEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.Name, Method: zip.Deflate}
		header.SetMode(entry.Mode)
		part, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatalf("zip create %s: %v", entry.Name, err)
		}
		if _, err := part.Write(entry.Body); err != nil {
			t.Fatalf("zip write %s: %v", entry.Name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

type tarFixtureEntry struct {
	Name     string
	Mode     int64
	Typeflag byte
	Body     []byte
	Linkname string
}

func makeTarGz(t *testing.T, entries []tarFixtureEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		typeflag := entry.Typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := entry.Mode
		if mode == 0 {
			if typeflag == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		header := &tar.Header{
			Name:     entry.Name,
			Mode:     mode,
			Typeflag: typeflag,
			Size:     int64(len(entry.Body)),
			Linkname: entry.Linkname,
		}
		if typeflag == tar.TypeDir {
			header.Size = 0
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatalf("tar header %s: %v", entry.Name, err)
		}
		if typeflag == tar.TypeReg && len(entry.Body) > 0 {
			if _, err := tw.Write(entry.Body); err != nil {
				t.Fatalf("tar write %s: %v", entry.Name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func makeGz(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

// fixtureScript is a POSIX shell tool used as a fake release binary. It
// responds to --help and --version, fails on --fail, and echoes anything else.
func fixtureScript(version string) []byte {
	return []byte("#!/bin/sh\ncase \"$1\" in\n  --help) echo \"usage: fixture\"; exit 0;;\n  --version) echo \"fixture " + version + "\"; exit 0;;\n  --fail) echo \"boom\" >&2; exit 3;;\n  *) echo \"fixture $*\"; exit 0;;\nesac\n")
}

// installRootFile returns the resolved destination path under the catalog's
// install root for tests.
func installRootFile(c *Catalog, rel string) string {
	return filepath.Join(c.InstallRoot(), filepath.FromSlash(rel))
}

// requireNoStagingLeftovers asserts that no .catalog-stage-* / .catalog-build-*
// / .catalog-backup-* temp entries remain under dir.
func requireNoStagingLeftovers(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if len(name) >= 15 && name[:15] == ".catalog-stage-" {
			t.Fatalf("staging directory left behind: %s", filepath.Join(dir, name))
		}
		if len(name) >= 17 && name[:17] == ".catalog-backup-" {
			t.Fatalf("backup directory left behind: %s", filepath.Join(dir, name))
		}
		if len(name) >= 16 && name[:16] == ".catalog-build-" {
			t.Fatalf("build directory left behind: %s", filepath.Join(dir, name))
		}
		if len(name) >= 13 && name[:13] == ".catalog-tmp-" {
			t.Fatalf("temp file left behind: %s", filepath.Join(dir, name))
		}
	}
}
