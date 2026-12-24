package tunnel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// findRepoRoot walks up from the test working directory looking for a directory
// that contains packaging/tools-manifest.json. Tests that depend on repository
// assets skip when run from a trimmed tree.
func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(dir, "packaging", "tools-manifest.json")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Skip("packaging/tools-manifest.json not found above cwd; skipping packaging consistency test")
	return ""
}

func fileDigest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// TestSuo5PackagingTemplatesMatchManifest pins the vendored suo5 server templates
// against packaging/tools-manifest.json and (when present) against the Sophon
// reference copies, so a silent template or hash edit fails the suite.
func TestSuo5PackagingTemplatesMatchManifest(t *testing.T) {
	root := findRepoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "packaging", "tools-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Tools []struct {
			Name      string `json:"name"`
			Version   string `json:"version"`
			Platform  string `json:"platform"`
			SHA256    string `json:"sha256"`
			Path      string `json:"path"`
			Upstream  string `json:"upstream"`
			Commit    string `json:"commit"`
			License   string `json:"license"`
			Artifacts map[string]struct {
				URL    string `json:"url"`
				SHA256 string `json:"sha256"`
				Path   string `json:"path"`
			} `json:"artifacts"`
			Files map[string]string `json:"files"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse tools-manifest.json: %v", err)
	}
	byName := map[string]int{}
	for i, e := range manifest.Tools {
		byName[e.Name] = i
	}
	si, ok := byName["suo5"]
	if !ok {
		t.Fatal("manifest missing suo5 entry")
	}
	suo5 := manifest.Tools[si]
	const (
		amd64SHA = "629dc3e537d611e2da7e5e0274900213e817d4057b344e6cb82bd95dee937d3b"
		arm64SHA = "06ce70daa0b33a2abfbac790a8923df732dcd2b524a107763b8ac77df4fc6842"
		commit   = "6904c18e276c2dc36250838d68135a5893c4f66b"
	)
	if suo5.Version != "2.2.0" {
		t.Errorf("suo5.version = %q, want 2.2.0", suo5.Version)
	}
	if suo5.SHA256 != amd64SHA {
		t.Errorf("suo5.sha256 = %q, want amd64 %s", suo5.SHA256, amd64SHA)
	}
	if suo5.Platform != "linux/amd64" {
		t.Errorf("suo5.platform = %q, want linux/amd64 (old field kept)", suo5.Platform)
	}
	if suo5.Path != "tools/suo5" || suo5.Upstream != "https://github.com/zema1/suo5" || suo5.Commit != commit || suo5.License != "MIT" {
		t.Errorf("suo5 metadata mismatch: %+v", suo5)
	}
	for _, arch := range []string{"linux/amd64", "linux/arm64"} {
		a, ok := suo5.Artifacts[arch]
		if !ok {
			t.Errorf("suo5.artifacts missing %s", arch)
			continue
		}
		wantSHA := amd64SHA
		if arch == "linux/arm64" {
			wantSHA = arm64SHA
		}
		if a.SHA256 != wantSHA {
			t.Errorf("suo5.artifacts[%s].sha256 = %q, want %q", arch, a.SHA256, wantSHA)
		}
		wantURL := "https://github.com/zema1/suo5/releases/download/v2.2.0/suo5-" + strings.ReplaceAll(arch, "linux/", "linux-")
		if a.URL != wantURL {
			t.Errorf("suo5.artifacts[%s].url = %q, want %q", arch, a.URL, wantURL)
		}
		if a.Path != "tools/suo5" {
			t.Errorf("suo5.artifacts[%s].path = %q, want tools/suo5", arch, a.Path)
		}
	}

	pi, ok := byName["suo5-payloads"]
	if !ok {
		t.Fatal("manifest missing suo5-payloads entry")
	}
	payloads := manifest.Tools[pi]
	if payloads.Version != "2.2.0" || payloads.Upstream != "https://github.com/zema1/suo5" || payloads.Commit != commit || payloads.License != "MIT" {
		t.Errorf("suo5-payloads metadata mismatch: %+v", payloads)
	}
	// 旧字段保持：目录条目 sha256 为空、path/env/category 不变。
	if payloads.SHA256 != "" || payloads.Path != "tools/suo5-payloads" || payloads.Platform != "any" {
		t.Errorf("suo5-payloads legacy fields changed: %+v", payloads)
	}
	dir := filepath.Join(root, "packaging", "suo5-payloads")
	wantFiles := map[string]string{
		"suo5.jsp":  "dce872632388cd739190e1c7ffbb48beb89d8653e44ffa805852a2857699f13f",
		"suo5.php":  "fd324c46f155c49f843429171b7aeabaf93f07474c0f58f937d8d3f2666fe883",
		"suo5.aspx": "6e159e3e0ee8d5dc17a26b89c985761e35f0c52c0702027b88d8c5f8135d21af",
		"suo5.js":   "1dea0a79f21ff7b74e5920cc8a6dc5aa6f3955b10afe3dc586776e3dff5b0364",
		"LICENSE":   "5b7811ea5434fa0d6af9cd9e40d54f91d28bf52cb208a3c553695439722a736d",
	}
	for name, want := range wantFiles {
		if got := payloads.Files[name]; got != want {
			t.Errorf("suo5-payloads.files[%s] = %q, want %q", name, got, want)
		}
		if got := fileDigest(t, filepath.Join(dir, name)); got != want {
			t.Errorf("packaging/suo5-payloads/%s sha256 = %q, want %q", name, got, want)
		}
	}
	// SOURCE.md 是 Ghoul 自写的来源说明：必须写明上游/commit/version/license，
	// 且其哈希与 manifest 一致。
	if got := fileDigest(t, filepath.Join(dir, "SOURCE.md")); got != payloads.Files["SOURCE.md"] {
		t.Errorf("SOURCE.md sha256 = %q, manifest = %q", got, payloads.Files["SOURCE.md"])
	}
	src, err := os.ReadFile(filepath.Join(dir, "SOURCE.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https://github.com/zema1/suo5", commit, "v2.2.0", "MIT"} {
		if !strings.Contains(string(src), want) {
			t.Errorf("SOURCE.md 缺 %q", want)
		}
	}
	// 与参考 vendor 目录逐字节比对（参考目录存在时）。
	refDir := filepath.Join(root, ".reference", "Sophon", "customTools", "vendor", "suo5")
	if _, err := os.Stat(refDir); err == nil {
		for name := range wantFiles {
			got, err1 := os.ReadFile(filepath.Join(dir, name))
			ref, err2 := os.ReadFile(filepath.Join(refDir, name))
			if err1 != nil || err2 != nil {
				t.Errorf("compare %s: %v / %v", name, err1, err2)
				continue
			}
			if string(got) != string(ref) {
				t.Errorf("%s 与参考 vendor 不一致", name)
			}
		}
	}
}
