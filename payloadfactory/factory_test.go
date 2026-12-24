package payloadfactory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func repoSuo5TemplateDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "packaging", "suo5-payloads"))
	if err != nil {
		t.Fatalf("resolve template dir: %v", err)
	}
	for _, name := range []string{"suo5.jsp", "suo5.aspx", "suo5.php", "suo5.js"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Skipf("suo5 templates missing at %s (%v); B5 templates required", dir, err)
		}
	}
	return dir
}

func fixedNow() time.Time { return time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC) }

func testOptions(t *testing.T, templateDir string) Options {
	t.Helper()
	return Options{
		Workspace:   t.TempDir(),
		TemplateDir: templateDir,
		Now:         fixedNow,
		Rand:        bytes.NewReader(make([]byte, 256)),
	}
}

func mustGenerate(t *testing.T, opts Options, req Request) Result {
	t.Helper()
	res, err := Generate(context.Background(), opts, req)
	if err != nil {
		t.Fatalf("Generate(%s/%s): %v", req.Family, req.Container, err)
	}
	return res
}

func assertPrivateFile(t *testing.T, path string) []byte {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("%s is not a regular file", path)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("%s perm = %04o, want 0600", path, perm)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func assertPrivateDir(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir %s: %v", dir, err)
	}
	if !info.IsDir() {
		t.Fatalf("%s is not a directory", dir)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("dir %s perm = %04o, want 0700", dir, perm)
	}
}

func resultJSON(t *testing.T, res Result) string {
	t.Helper()
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	return string(b)
}

func assertNoPlaintext(t *testing.T, where, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		if strings.Contains(text, secret) {
			t.Fatalf("%s unexpectedly contains plaintext secret %q", where, secret)
		}
	}
}

// assertPythonCompiles runs py_compile on the generated scripts when python3 is
// available; it never fails the test for a missing interpreter (the runtime does
// not depend on Python), only for a syntax error.
func assertPythonCompiles(t *testing.T, dir string, scripts ...string) {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Logf("python3 not available; skipping py_compile for %v", scripts)
		return
	}
	cacheDir := t.TempDir()
	for _, script := range scripts {
		cmd := exec.Command(py, "-m", "py_compile", filepath.Join(dir, script))
		cmd.Env = append(os.Environ(), "PYTHONPYCACHEPREFIX="+cacheDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("py_compile %s failed: %v\n%s", script, err, out)
		}
	}
}

func TestGenerateSuo5AllContainers(t *testing.T) {
	templateDir := repoSuo5TemplateDir(t)
	for _, container := range []string{"jsp", "aspx", "php", "js"} {
		container := container
		t.Run(container, func(t *testing.T) {
			opts := testOptions(t, templateDir)
			const authPassword = "Suo5AuthPass-123"
			target := "https://target.example/up/shell." + container
			res := mustGenerate(t, opts, Request{
				Family:    FamilySuo5,
				Container: container,
				Password:  authPassword,
				TargetURL: target,
				LocalPort: 1111,
			})

			if res.ArtifactID != "20261224-080000-000000" {
				t.Fatalf("artifact id = %q", res.ArtifactID)
			}
			if !regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`).MatchString(res.ArtifactID) {
				t.Fatalf("artifact id format = %q", res.ArtifactID)
			}
			wantDir := filepath.Join(opts.Workspace, "artifacts", "payload-factory", res.ArtifactID)
			if res.Directory != wantDir {
				t.Fatalf("directory = %q, want %q", res.Directory, wantDir)
			}
			assertPrivateDir(t, res.Directory)

			for _, p := range []string{
				res.ShellPath, filepath.Join(res.Directory, ClientConfigFile), res.VerifyPath,
				res.StartTunnelPath, res.RequestHTTPPath, res.MetadataPath, res.ReportPath,
			} {
				assertPrivateFile(t, p)
			}
			if res.VerifyPath == "" || res.StartTunnelPath == "" || res.RequestHTTPPath == "" || res.MetadataPath == "" || res.ReportPath == "" {
				t.Fatalf("missing deliverable paths in result: %+v", res)
			}

			// Shell bytes are the verbatim upstream template.
			templateBytes, err := os.ReadFile(filepath.Join(templateDir, "suo5."+container))
			if err != nil {
				t.Fatalf("read template: %v", err)
			}
			shellBytes := assertPrivateFile(t, res.ShellPath)
			if !bytes.Equal(shellBytes, templateBytes) {
				t.Fatalf("shell file differs from upstream template")
			}
			sum := sha256.Sum256(templateBytes)
			wantSHA := hex.EncodeToString(sum[:])
			if res.ShellSHA256 != wantSHA {
				t.Fatalf("shell sha = %q, want %q", res.ShellSHA256, wantSHA)
			}
			if res.ShellBytes != int64(len(templateBytes)) {
				t.Fatalf("shell bytes = %d, want %d", res.ShellBytes, len(templateBytes))
			}
			if res.ShellFile != "suo5_"+container+"."+container {
				t.Fatalf("shell file = %q", res.ShellFile)
			}

			// Metadata file and returned map agree and carry provenance.
			metaBytes := assertPrivateFile(t, res.MetadataPath)
			var fileMeta map[string]any
			if err := json.Unmarshal(metaBytes, &fileMeta); err != nil {
				t.Fatalf("metadata json: %v", err)
			}
			resMetaRaw, _ := json.Marshal(res.Metadata)
			var resMeta map[string]any
			_ = json.Unmarshal(resMetaRaw, &resMeta)
			if !reflect.DeepEqual(fileMeta, resMeta) {
				t.Fatalf("metadata file and result metadata differ")
			}
			if fileMeta["shell_sha256"] != wantSHA {
				t.Fatalf("metadata shell_sha256 = %v, want %s", fileMeta["shell_sha256"], wantSHA)
			}
			if fileMeta["template_sha256"] != wantSHA {
				t.Fatalf("metadata template_sha256 = %v, want %s", fileMeta["template_sha256"], wantSHA)
			}
			if fileMeta["family"] != "suo5" || fileMeta["container"] != container {
				t.Fatalf("metadata family/container = %v/%v", fileMeta["family"], fileMeta["container"])
			}
			src, ok := fileMeta["source"].(map[string]any)
			if !ok {
				t.Fatalf("metadata source missing: %v", fileMeta["source"])
			}
			if src["repository"] != "https://github.com/zema1/suo5" || src["version"] != "v2.2.0" || src["license"] != "MIT" {
				t.Fatalf("unexpected source: %v", src)
			}
			commit, _ := src["commit"].(string)
			if !strings.HasPrefix(commit, "6904c18") {
				t.Fatalf("source commit = %q, want 6904c18...", commit)
			}
			if src["template"] != "suo5."+container || src["template_sha256"] != wantSHA {
				t.Fatalf("template provenance = %v", src)
			}
			if fileMeta["target_url"] != target {
				t.Fatalf("metadata target_url = %v", fileMeta["target_url"])
			}
			if fileMeta["local_port"] != float64(1111) {
				t.Fatalf("metadata local_port = %v", fileMeta["local_port"])
			}
			if fileMeta["schema_version"] != float64(SchemaVersion) || fileMeta["tool_version"] != ToolVersion {
				t.Fatalf("metadata versions = %v/%v", fileMeta["schema_version"], fileMeta["tool_version"])
			}
			if fileMeta["secrets_included"] != false {
				t.Fatalf("metadata secrets_included = %v", fileMeta["secrets_included"])
			}
			genBy, _ := fileMeta["generated_by"].(string)
			if !strings.Contains(genBy, "ghoul") {
				t.Fatalf("metadata generated_by = %q", genBy)
			}

			// Default result hides plaintext secrets and the client-config path.
			if res.PlaintextSecret || res.Secrets != nil || res.ClientConfigPath != "" {
				t.Fatalf("default result leaked secrets/path: %+v", res)
			}
			if res.ClientConfigHint == "" {
				t.Fatalf("expected non-secret client_config_hint")
			}
			clientConfigPath := filepath.Join(res.Directory, ClientConfigFile)
			cfgBytes := assertPrivateFile(t, clientConfigPath)
			var cfg map[string]any
			if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
				t.Fatalf("client-config json: %v", err)
			}
			auth, _ := cfg["auth"].(map[string]any)
			if auth["username"] != "ghoul" || auth["password"] != authPassword {
				t.Fatalf("client-config auth = %v", auth)
			}
			if cfg["target_url"] != target || cfg["shell_file"] != res.ShellFile || cfg["local_port"] != float64(1111) {
				t.Fatalf("client-config fields = %v", cfg)
			}

			resJSON := resultJSON(t, res)
			reportBytes := assertPrivateFile(t, res.ReportPath)
			reqHTTP := assertPrivateFile(t, res.RequestHTTPPath)
			assertNoPlaintext(t, "result JSON", resJSON, authPassword)
			assertNoPlaintext(t, "metadata.json", string(metaBytes), authPassword)
			assertNoPlaintext(t, "report.md", string(reportBytes), authPassword)
			assertNoPlaintext(t, "request.http", string(reqHTTP), authPassword)

			// request.http is a parameterized template, not a fake upload package.
			for _, placeholder := range []string{"@TARGET_URL@", "@PASSWORD@", "@SECRET_KEY@"} {
				if !strings.Contains(string(reqHTTP), placeholder) {
					t.Fatalf("request.http missing %s", placeholder)
				}
			}
			if strings.Contains(string(reqHTTP), "POST /upload") {
				t.Fatalf("request.http must not be a fake upload package")
			}
			if !strings.Contains(string(reqHTTP), "NOT an upload package") {
				t.Fatalf("request.http should state it is not an upload package")
			}

			// report.md: Chinese, explicit unverified statement, no fabricated results.
			report := string(reportBytes)
			for _, want := range []string{"未验证", "未连接真实目标", "未执行协议", "不伪造", "verify.py", "start_tunnel.py", "client-config.json"} {
				if !strings.Contains(report, want) {
					t.Fatalf("report.md missing %q", want)
				}
			}
			if strings.Contains(report, "Ported from") {
				t.Fatalf("report.md must not contain ported-from markers")
			}

			// verify.py is a plain GET checker with an honest non-claim.
			verify := string(assertPrivateFile(t, res.VerifyPath))
			for _, want := range []string{"GET", "urllib.request", "protocol_validated", "does not prove the shell works"} {
				if !strings.Contains(verify, want) {
					t.Fatalf("verify.py missing %q", want)
				}
			}
			assertNoPlaintext(t, "verify.py", verify, authPassword)

			// start_tunnel.py execs suo5 with --auth read from client-config and never prints it.
			start := string(assertPrivateFile(t, res.StartTunnelPath))
			for _, want := range []string{"--auth", "127.0.0.1", "client-config.json", "auth=redacted", "GHOUL_SUO5_PATH", "-t"} {
				if !strings.Contains(start, want) {
					t.Fatalf("start_tunnel.py missing %q", want)
				}
			}
			assertNoPlaintext(t, "start_tunnel.py", start, authPassword)
			for name, body := range map[string]string{"report.md": report, "request.http": string(reqHTTP), "verify.py": verify, "start_tunnel.py": start} {
				if strings.Contains(body, "%!") {
					t.Fatalf("%s contains a Go format error marker", name)
				}
			}

			assertPythonCompiles(t, res.Directory, VerifyScriptFile, StartTunnelFile)
		})
	}
}

func TestGenerateSuo5AutoAuthAndPlaintextOptIn(t *testing.T) {
	templateDir := repoSuo5TemplateDir(t)

	// Default: generated auth password is stored in client-config only and never
	// appears in result JSON, metadata.md or report.md.
	defaultOpts := testOptions(t, templateDir)
	defaultRes := mustGenerate(t, defaultOpts, Request{Family: FamilySuo5, Container: "php"})
	cfgBytes := assertPrivateFile(t, filepath.Join(defaultRes.Directory, ClientConfigFile))
	var cfg map[string]any
	if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
		t.Fatalf("client-config json: %v", err)
	}
	auth := cfg["auth"].(map[string]any)
	generatedPassword, _ := auth["password"].(string)
	if len(generatedPassword) != 32 {
		t.Fatalf("auto-generated auth password length = %d (%q), want 32 hex chars", len(generatedPassword), generatedPassword)
	}
	if defaultRes.PlaintextSecret || defaultRes.Secrets != nil || defaultRes.ClientConfigPath != "" {
		t.Fatalf("default result leaked secret material: %+v", defaultRes)
	}
	assertNoPlaintext(t, "default result JSON", resultJSON(t, defaultRes), generatedPassword)
	metaBytes, _ := os.ReadFile(defaultRes.MetadataPath)
	assertNoPlaintext(t, "default metadata.json", string(metaBytes), generatedPassword)
	reportBytes, _ := os.ReadFile(defaultRes.ReportPath)
	assertNoPlaintext(t, "default report.md", string(reportBytes), generatedPassword)

	// Explicit opt-in: result carries client_config_path and the real credentials;
	// metadata.json/report.md still never embed them.
	plainOpts := testOptions(t, templateDir)
	plainRes := mustGenerate(t, plainOpts, Request{
		Family:                  FamilySuo5,
		Container:               "jsp",
		Password:                "ExplicitAuth-Pass-9",
		IncludePlaintextSecrets: true,
	})
	if !plainRes.PlaintextSecret || plainRes.Secrets == nil {
		t.Fatalf("plaintext opt-in result missing secrets: %+v", plainRes)
	}
	wantCfgPath := filepath.Join(plainRes.Directory, ClientConfigFile)
	if plainRes.ClientConfigPath != wantCfgPath {
		t.Fatalf("client_config_path = %q, want %q", plainRes.ClientConfigPath, wantCfgPath)
	}
	if plainRes.Secrets.Password != "ExplicitAuth-Pass-9" || plainRes.Secrets.AuthPassword != "ExplicitAuth-Pass-9" || plainRes.Secrets.AuthUser != "ghoul" {
		t.Fatalf("plaintext secrets = %+v", plainRes.Secrets)
	}
	if plainRes.Secrets.SecretKey != "" {
		t.Fatalf("suo5 secrets must not include secret_key: %+v", plainRes.Secrets)
	}
	plainJSON := resultJSON(t, plainRes)
	if !strings.Contains(plainJSON, "ExplicitAuth-Pass-9") {
		t.Fatalf("plaintext opt-in result JSON does not carry the password")
	}
	plainMeta, _ := os.ReadFile(plainRes.MetadataPath)
	plainReport, _ := os.ReadFile(plainRes.ReportPath)
	assertNoPlaintext(t, "opt-in metadata.json", string(plainMeta), "ExplicitAuth-Pass-9")
	assertNoPlaintext(t, "opt-in report.md", string(plainReport), "ExplicitAuth-Pass-9")
	if !strings.Contains(string(plainReport), "include_plaintext_secrets") {
		t.Fatalf("report.md should mention the explicit plaintext opt-in")
	}
	if strings.Contains(plainJSON, "client_config_hint") {
		t.Fatalf("plaintext result should not include the redacted hint")
	}
}

func TestGenerateSuo5OutputNameHandling(t *testing.T) {
	templateDir := repoSuo5TemplateDir(t)
	// Valid custom names: extension appended when missing, kept when present.
	for _, tc := range []struct{ in, want string }{
		{"custom-name", "custom-name.jsp"},
		{"already.jsp", "already.jsp"},
		{"", "suo5_jsp.jsp"},
	} {
		opts := testOptions(t, templateDir)
		res := mustGenerate(t, opts, Request{Family: FamilySuo5, Container: "jsp", OutputName: tc.in})
		if res.ShellFile != tc.want {
			t.Fatalf("output_name %q -> %q, want %q", tc.in, res.ShellFile, tc.want)
		}
		if filepath.Base(res.ShellPath) != tc.want || filepath.Dir(res.ShellPath) != res.Directory {
			t.Fatalf("shell path escaped bundle dir: %q (dir %q)", res.ShellPath, res.Directory)
		}
	}

	// Traversal and unsafe names are rejected before anything is written.
	for _, bad := range []string{"../evil", "..\\evil", "sub/evil.jsp", "sub\\evil.jsp", "a/../b", "..", ".hidden", "bad name.jsp", "evil;rm.jsp", "x\x00.jsp", strings.Repeat("a", 81)} {
		opts := testOptions(t, templateDir)
		_, err := Generate(context.Background(), opts, Request{Family: FamilySuo5, Container: "jsp", OutputName: bad})
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != CodeInvalidOptions {
			t.Fatalf("output_name %q: got %v, want invalid_options", bad, err)
		}
		if _, statErr := os.Stat(filepath.Join(opts.Workspace, "artifacts")); !os.IsNotExist(statErr) {
			t.Fatalf("output_name %q: artifacts dir was created on rejected request", bad)
		}
	}
}

func TestGenerateSuo5ValidationErrors(t *testing.T) {
	templateDir := repoSuo5TemplateDir(t)
	cases := []struct {
		name     string
		opts     func(t *testing.T) Options
		req      Request
		wantCode string
	}{
		{"unsupported container asp", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "asp"}, CodeUnsupported},
		{"unsupported container exe", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "exe"}, CodeUnsupported},
		{"payload rejected for suo5", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", Payload: "JavaDynamicPayload"}, CodeUnsupported},
		{"cryptor rejected for suo5", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", Cryptor: "JavaAesBase64"}, CodeUnsupported},
		{"unknown family", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: "other", Container: "jsp"}, CodeUnsupported},
		{"ftp target", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", TargetURL: "ftp://target.example/x"}, CodeInvalidOptions},
		{"target credentials", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", TargetURL: "http://user:pass@target.example/x"}, CodeInvalidOptions},
		{"javascript target", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", TargetURL: "javascript:alert(1)"}, CodeInvalidOptions},
		{"target CRLF", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", TargetURL: "http://target.example/a\r\nX: y"}, CodeInvalidOptions},
		{"target no host", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", TargetURL: "http:///path"}, CodeInvalidOptions},
		{"port too low", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", LocalPort: 80}, CodeInvalidOptions},
		{"port too high", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", LocalPort: 70000}, CodeInvalidOptions},
		{"password CRLF", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", Password: "abc\r\nX: y"}, CodeInvalidOptions},
		{"password colon", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", Password: "user:pass"}, CodeInvalidOptions},
		{"secret_key CRLF", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", SecretKey: "abc\nxyz"}, CodeInvalidOptions},
		{"missing template dir", func(t *testing.T) Options {
			return Options{Workspace: t.TempDir(), TemplateDir: filepath.Join(t.TempDir(), "missing")}
		}, Request{Family: FamilySuo5, Container: "jsp"}, CodeMissingDependency},
		{"empty workspace", func(t *testing.T) Options { return Options{TemplateDir: templateDir} }, Request{Family: FamilySuo5, Container: "jsp"}, CodeInvalidOptions},
		{"max bytes cap", func(t *testing.T) Options { return testOptions(t, templateDir) }, Request{Family: FamilySuo5, Container: "jsp", MaxBytes: 100}, CodeArtifactTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts(t)
			_, err := Generate(context.Background(), opts, tc.req)
			var pe *Error
			if !errors.As(err, &pe) {
				t.Fatalf("got error %v (%T), want *Error", err, err)
			}
			if pe.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q (message: %s)", pe.Code, tc.wantCode, pe.Message)
			}
			if pe.Phase == "" {
				t.Fatalf("structured error missing phase: %+v", pe)
			}
			if pe.Message == "" {
				t.Fatalf("structured error missing message")
			}
			if opts.Workspace != "" {
				if entries, _ := os.ReadDir(filepath.Join(opts.Workspace, "artifacts", "payload-factory")); len(entries) != 0 {
					t.Fatalf("failed generation left %d bundle dirs behind", len(entries))
				}
			}
		})
	}
}

func TestGenerateSuo5DefaultPortAndTargetOptional(t *testing.T) {
	templateDir := repoSuo5TemplateDir(t)
	opts := testOptions(t, templateDir)
	res := mustGenerate(t, opts, Request{Family: FamilySuo5, Container: "aspx"})
	metaBytes, _ := os.ReadFile(res.MetadataPath)
	var meta map[string]any
	_ = json.Unmarshal(metaBytes, &meta)
	if meta["local_port"] != float64(DefaultLocalPort) {
		t.Fatalf("default local_port = %v, want %d", meta["local_port"], DefaultLocalPort)
	}
	if _, ok := meta["target_url"]; ok {
		t.Fatalf("target_url should be omitted when not provided")
	}
	cfgBytes, _ := os.ReadFile(filepath.Join(res.Directory, ClientConfigFile))
	var cfg map[string]any
	_ = json.Unmarshal(cfgBytes, &cfg)
	if cfg["target_url"] != "" {
		t.Fatalf("client-config target_url = %v, want empty", cfg["target_url"])
	}
}

// --- Godzilla family -------------------------------------------------------

func withFakeGodzillaHook(t *testing.T, hook func(ctx context.Context, req GodzillaGenerateRequest) (GodzillaGenerateResult, error)) {
	t.Helper()
	prev := GodzillaGenerateHook
	GodzillaGenerateHook = hook
	t.Cleanup(func() { GodzillaGenerateHook = prev })
}

func TestGenerateGodzillaWithFakeHook(t *testing.T) {
	var gotReq GodzillaGenerateRequest
	shellContent := []byte("public class FakeShell { /* generated bytes */ }")
	withFakeGodzillaHook(t, func(_ context.Context, req GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
		gotReq = req
		return GodzillaGenerateResult{
			Content:        shellContent,
			Payload:        PayloadJavaDynamic,
			Cryptor:        CryptorJavaAESBase64,
			KeyFingerprint: "0123456789abcdef",
			Version:        "3.1.9.2",
			JARPath:        "/opt/gsl5.jar",
			JARSHA256:      GodzillaJARSHA256,
		}, nil
	})

	opts := testOptions(t, repoSuo5TemplateDir(t))
	const password = "GwPassword!42"
	const target = "https://target.example/upload/shell.jsp"
	res := mustGenerate(t, opts, Request{
		Family:    FamilyGodzilla,
		Container: "jsp",
		Password:  password,
		TargetURL: target,
	})

	if gotReq.Container != "jsp" || gotReq.Password != password || gotReq.Payload != PayloadJavaDynamic || gotReq.Cryptor != CryptorJavaAESBase64 || gotReq.Encoding != "UTF-8" {
		t.Fatalf("hook request = %+v", gotReq)
	}
	if len(gotReq.SecretKey) != 32 {
		t.Fatalf("auto-generated secret_key = %q (len %d), want 32 hex chars", gotReq.SecretKey, len(gotReq.SecretKey))
	}
	if gotReq.OutputName != "godzilla_jsp.jsp" {
		t.Fatalf("hook output name = %q", gotReq.OutputName)
	}

	assertPrivateDir(t, res.Directory)
	shellBytes := assertPrivateFile(t, res.ShellPath)
	if !bytes.Equal(shellBytes, shellContent) {
		t.Fatalf("shell file content mismatch")
	}
	if res.ShellFile != "godzilla_jsp.jsp" || res.ShellBytes != int64(len(shellContent)) {
		t.Fatalf("shell result = %q/%d", res.ShellFile, res.ShellBytes)
	}
	sum := sha256.Sum256(shellContent)
	if res.ShellSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("shell sha mismatch: %q", res.ShellSHA256)
	}
	for _, p := range []string{res.ShellPath, filepath.Join(res.Directory, ClientConfigFile), res.VerifyPath, res.StartTunnelPath, res.RequestHTTPPath, res.MetadataPath, res.ReportPath} {
		assertPrivateFile(t, p)
	}

	metaBytes, _ := os.ReadFile(res.MetadataPath)
	var meta map[string]any
	_ = json.Unmarshal(metaBytes, &meta)
	if meta["family"] != "godzilla" || meta["container"] != "jsp" || meta["payload"] != PayloadJavaDynamic || meta["cryptor"] != CryptorJavaAESBase64 || meta["encoding"] != "UTF-8" {
		t.Fatalf("metadata = %v", meta)
	}
	if meta["jar_version"] != "3.1.9.2" || meta["jar_sha256"] != GodzillaJARSHA256 {
		t.Fatalf("metadata jar provenance = %v / %v", meta["jar_version"], meta["jar_sha256"])
	}
	if meta["gsl5_release"] != GodzillaVersion {
		t.Fatalf("metadata gsl5_release = %v, want %s", meta["gsl5_release"], GodzillaVersion)
	}
	if meta["key_fingerprint"] != "0123456789abcdef" {
		t.Fatalf("metadata key_fingerprint = %v", meta["key_fingerprint"])
	}
	src, _ := meta["source"].(map[string]any)
	if src["repository"] != GodzillaRepository || src["version"] != "3.1.9.2" || src["license"] != GodzillaLicenseNote || src["jar_sha256"] != GodzillaJARSHA256 {
		t.Fatalf("metadata source = %v", src)
	}
	if src["release"] != GodzillaVersion {
		t.Fatalf("metadata source release = %v, want %s", src["release"], GodzillaVersion)
	}
	if _, hasPath := src["jar_path"]; hasPath {
		t.Fatalf("metadata must not leak local jar path")
	}
	if _, hasPath := meta["jar_path"]; hasPath {
		t.Fatalf("metadata must not leak local jar path")
	}
	if meta["target_url"] != target {
		t.Fatalf("metadata target_url = %v", meta["target_url"])
	}

	cfgBytes := assertPrivateFile(t, filepath.Join(res.Directory, ClientConfigFile))
	var cfg map[string]any
	_ = json.Unmarshal(cfgBytes, &cfg)
	if cfg["password"] != password || cfg["secret_key"] != gotReq.SecretKey {
		t.Fatalf("client-config credentials = %v / %v", cfg["password"], cfg["secret_key"])
	}
	if cfg["cryptor"] != CryptorJavaAESBase64 || cfg["cryptor_friendly"] != "JavaAesBase64" || cfg["payload"] != PayloadJavaDynamic || cfg["protocol"] != "official" || cfg["register_driver"] != "godzilla" {
		t.Fatalf("client-config fields = %v", cfg)
	}

	// Default result: no plaintext, no client-config path, no leak in any file.
	if res.PlaintextSecret || res.Secrets != nil || res.ClientConfigPath != "" {
		t.Fatalf("default result leaked secrets/path: %+v", res)
	}
	resJSON := resultJSON(t, res)
	reportBytes := assertPrivateFile(t, res.ReportPath)
	assertNoPlaintext(t, "result JSON", resJSON, password, gotReq.SecretKey)
	assertNoPlaintext(t, "metadata.json", string(metaBytes), password, gotReq.SecretKey)
	assertNoPlaintext(t, "report.md", string(reportBytes), password, gotReq.SecretKey)
	assertNoPlaintext(t, "request.http", string(assertPrivateFile(t, res.RequestHTTPPath)), password, gotReq.SecretKey)

	report := string(reportBytes)
	for _, want := range []string{"未验证", "未连接真实目标", "webshell_godzilla", "register_session", "driver=godzilla", "start_tunnel.py"} {
		if !strings.Contains(report, want) {
			t.Fatalf("report.md missing %q", want)
		}
	}
	if strings.Contains(report, "%!") {
		t.Fatalf("report.md contains a Go format error marker")
	}
	if strings.Contains(report, "Ported from") {
		t.Fatalf("report.md must not contain ported-from markers")
	}
	start := string(assertPrivateFile(t, res.StartTunnelPath))
	for _, want := range []string{"register_session", "driver=godzilla", "webshell_godzilla", "client-config.json", "never prints"} {
		if !strings.Contains(start, want) {
			t.Fatalf("godzilla start_tunnel.py missing %q", want)
		}
	}
	assertNoPlaintext(t, "start_tunnel.py", start, password, gotReq.SecretKey)
	for name, body := range map[string]string{"report.md": report, "start_tunnel.py": start} {
		if strings.Contains(body, "%!") {
			t.Fatalf("%s contains a Go format error marker", name)
		}
	}
	assertPythonCompiles(t, res.Directory, VerifyScriptFile, StartTunnelFile)
}

func TestGenerateGodzillaPlaintextOptIn(t *testing.T) {
	withFakeGodzillaHook(t, func(_ context.Context, req GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
		return GodzillaGenerateResult{Content: []byte("fake shell bytes")}, nil
	})
	opts := testOptions(t, repoSuo5TemplateDir(t))
	const password = "PlainPass!77"
	const secretKey = "PlainSecretKey!88"
	res := mustGenerate(t, opts, Request{
		Family:                  FamilyGodzilla,
		Container:               "php",
		Password:                password,
		SecretKey:               secretKey,
		IncludePlaintextSecrets: true,
	})
	if !res.PlaintextSecret || res.Secrets == nil {
		t.Fatalf("plaintext result missing secrets: %+v", res)
	}
	if res.Secrets.Password != password || res.Secrets.SecretKey != secretKey {
		t.Fatalf("secrets = %+v", res.Secrets)
	}
	if res.Secrets.AuthUser != "" || res.Secrets.AuthPassword != "" {
		t.Fatalf("godzilla secrets must not include suo5 auth: %+v", res.Secrets)
	}
	if res.ClientConfigPath != filepath.Join(res.Directory, ClientConfigFile) {
		t.Fatalf("client_config_path = %q", res.ClientConfigPath)
	}
	resJSON := resultJSON(t, res)
	if !strings.Contains(resJSON, password) || !strings.Contains(resJSON, secretKey) {
		t.Fatalf("plaintext result JSON does not carry both credentials")
	}
	metaBytes, _ := os.ReadFile(res.MetadataPath)
	reportBytes, _ := os.ReadFile(res.ReportPath)
	assertNoPlaintext(t, "opt-in metadata.json", string(metaBytes), password, secretKey)
	assertNoPlaintext(t, "opt-in report.md", string(reportBytes), password, secretKey)
	if !strings.Contains(string(reportBytes), "include_plaintext_secrets") {
		t.Fatalf("report.md should mention the explicit plaintext opt-in")
	}
}

func TestGenerateGodzillaMatrixAndAliases(t *testing.T) {
	cases := []struct {
		container string
		cryptor   string
		payload   string
		wantCrypt string
		wantPay   string
	}{
		{"jsp", "", "", CryptorJavaAESBase64, PayloadJavaDynamic},
		{"jsp", "JavaAesBase64", "", CryptorJavaAESBase64, PayloadJavaDynamic},
		{"jsp", "JAVA_AES_RAW", "", CryptorJavaAESRaw, PayloadJavaDynamic},
		{"jsp", "JavaAesRaw", "JavaDynamicPayload", CryptorJavaAESRaw, PayloadJavaDynamic},
		{"jspx", "", "", CryptorJavaAESBase64, PayloadJavaDynamic},
		{"jspx", "JavaAesBase64", "", CryptorJavaAESBase64, PayloadJavaDynamic},
		{"aspx", "", "", CryptorCSharpEvalAESBase64, PayloadCSharpDynamic},
		{"aspx", "CSharpEvalAesBase64", "", CryptorCSharpEvalAESBase64, PayloadCSharpDynamic},
		{"aspx", "CSHARP_AES_BASE64", "", CryptorCSharpAESBase64, PayloadCSharpDynamic},
		{"aspx", "CSharpAesBase64", "CSharpDynamicPayload", CryptorCSharpAESBase64, PayloadCSharpDynamic},
		{"ashx", "", "", CryptorCSharpAESBase64, PayloadCSharpDynamic},
		{"ashx", "csharpaesbase64", "", CryptorCSharpAESBase64, PayloadCSharpDynamic},
		{"php", "", "", CryptorPHPEvalXORBase64, PayloadPhpDynamic},
		{"php", "PhpXor", "", CryptorPHPEvalXORBase64, PayloadPhpDynamic},
		{"php", "PHP_XOR_BASE64", "", CryptorPHPXORBase64, PayloadPhpDynamic},
		{"php", "PhpXorRaw", "", CryptorPHPXORRaw, PayloadPhpDynamic},
		{"php", "PHP_AES_XOR_BASE64", "PhpDynamicPayload", CryptorPHPAESXORBase64, PayloadPhpDynamic},
		{"asp", "", "", CryptorASPXORBase64, PayloadAspDynamic},
		{"asp", "AspXorBase64", "", CryptorASPXORBase64, PayloadAspDynamic},
		{"asp", "ASP_XOR_RAW", "", CryptorASPXORRaw, PayloadAspDynamic},
		{"asp", "AspBase64", "", CryptorASPBase64, PayloadAspDynamic},
		{"asp", "ASP_EVAL_BASE64", "", CryptorASPEvalBase64, PayloadAspDynamic},
		{"asp", "ASP_RAW", "AspDynamicPayload", CryptorASPRaw, PayloadAspDynamic},
	}
	for _, tc := range cases {
		tc := tc
		name := tc.container + "/" + tc.cryptor
		t.Run(name, func(t *testing.T) {
			var got GodzillaGenerateRequest
			withFakeGodzillaHook(t, func(_ context.Context, req GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
				got = req
				return GodzillaGenerateResult{Content: []byte("shell:" + req.Container + ":" + req.Cryptor)}, nil
			})
			opts := testOptions(t, repoSuo5TemplateDir(t))
			res := mustGenerate(t, opts, Request{
				Family:    FamilyGodzilla,
				Container: tc.container,
				Password:  "pw-" + tc.container,
				Cryptor:   tc.cryptor,
				Payload:   tc.payload,
			})
			if got.Cryptor != tc.wantCrypt || got.Payload != tc.wantPay {
				t.Fatalf("hook got cryptor=%q payload=%q, want %q/%q", got.Cryptor, got.Payload, tc.wantCrypt, tc.wantPay)
			}
			if res.ShellFile != "godzilla_"+tc.container+"."+tc.container {
				t.Fatalf("shell file = %q", res.ShellFile)
			}
			metaBytes, _ := os.ReadFile(res.MetadataPath)
			var meta map[string]any
			_ = json.Unmarshal(metaBytes, &meta)
			if meta["payload"] != tc.wantPay || meta["cryptor"] != tc.wantCrypt {
				t.Fatalf("metadata payload/cryptor = %v/%v", meta["payload"], meta["cryptor"])
			}
			if meta["jar_version"] != GodzillaVersion || meta["jar_sha256"] != GodzillaJARSHA256 {
				t.Fatalf("metadata fallback jar provenance = %v/%v", meta["jar_version"], meta["jar_sha256"])
			}
		})
	}
}

func TestGenerateGodzillaValidationErrors(t *testing.T) {
	withFakeGodzillaHook(t, func(_ context.Context, req GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
		return GodzillaGenerateResult{Content: []byte("shell")}, nil
	})
	templateDir := repoSuo5TemplateDir(t)
	cases := []struct {
		name     string
		req      Request
		wantCode string
	}{
		{"unsupported container js", Request{Family: FamilyGodzilla, Container: "js", Password: "pw"}, CodeUnsupported},
		{"unsupported container php5", Request{Family: FamilyGodzilla, Container: "php5", Password: "pw"}, CodeUnsupported},
		{"unsupported cryptor", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", Cryptor: "bogus"}, CodeUnsupported},
		{"cryptor mismatched with php", Request{Family: FamilyGodzilla, Container: "php", Password: "pw", Cryptor: "JAVA_AES_BASE64"}, CodeUnsupported},
		{"cryptor mismatched with ashx", Request{Family: FamilyGodzilla, Container: "ashx", Password: "pw", Cryptor: "CSHARP_EVAL_AES_BASE64"}, CodeUnsupported},
		{"payload mismatched with jsp", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", Payload: "PhpDynamicPayload"}, CodeUnsupported},
		{"unsupported payload", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", Payload: "NetCoreDynamicPayload"}, CodeUnsupported},
		{"missing password", Request{Family: FamilyGodzilla, Container: "jsp"}, CodeInvalidOptions},
		{"password CRLF", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw\r\nX: 1"}, CodeInvalidOptions},
		{"secret key CRLF", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", SecretKey: "sk\r\nX: 1"}, CodeInvalidOptions},
		{"encoding CRLF", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", Encoding: "UTF-8\r\nX: 1"}, CodeInvalidOptions},
		{"bad target", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", TargetURL: "ftp://x/y"}, CodeInvalidOptions},
		{"bad port", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", LocalPort: 22}, CodeInvalidOptions},
		{"output traversal", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", OutputName: "../../evil"}, CodeInvalidOptions},
		{"max bytes", Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw", MaxBytes: 2}, CodeArtifactTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := testOptions(t, templateDir)
			_, err := Generate(context.Background(), opts, tc.req)
			var pe *Error
			if !errors.As(err, &pe) {
				t.Fatalf("got %v (%T), want *Error", err, err)
			}
			if pe.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q (%s)", pe.Code, tc.wantCode, pe.Message)
			}
			if pe.Phase == "" {
				t.Fatalf("missing phase: %+v", pe)
			}
			if entries, _ := os.ReadDir(filepath.Join(opts.Workspace, "artifacts", "payload-factory")); len(entries) != 0 {
				t.Fatalf("failed generation left %d bundle dirs behind", len(entries))
			}
		})
	}
}

func TestGenerateGodzillaHookErrors(t *testing.T) {
	templateDir := repoSuo5TemplateDir(t)
	const password = "HookPass!321"
	const secretKey = "HookSecretKey!654"

	t.Run("nil hook", func(t *testing.T) {
		withFakeGodzillaHook(t, nil)
		opts := testOptions(t, templateDir)
		_, err := Generate(context.Background(), opts, Request{Family: FamilyGodzilla, Container: "jsp", Password: password, SecretKey: secretKey})
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != CodeMissingDependency || pe.Phase == "" {
			t.Fatalf("got %v, want missing_dependency structured error", err)
		}
		if entries, _ := os.ReadDir(filepath.Join(opts.Workspace, "artifacts", "payload-factory")); len(entries) != 0 {
			t.Fatalf("nil hook left bundle dirs behind")
		}
	})

	t.Run("hook structured error preserved", func(t *testing.T) {
		withFakeGodzillaHook(t, func(_ context.Context, _ GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
			return GodzillaGenerateResult{}, &Error{Code: CodeMissingDependency, Phase: "configure", Message: "jar/JDK unavailable"}
		})
		opts := testOptions(t, templateDir)
		_, err := Generate(context.Background(), opts, Request{Family: FamilyGodzilla, Container: "jsp", Password: password, SecretKey: secretKey})
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != CodeMissingDependency || pe.Phase != "configure" || !strings.Contains(pe.Message, "jar/JDK") {
			t.Fatalf("got %v, want preserved structured error", err)
		}
	})

	t.Run("hook generic error redacts secrets", func(t *testing.T) {
		withFakeGodzillaHook(t, func(_ context.Context, req GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
			return GodzillaGenerateResult{}, errors.New("javac failed with password " + req.Password + " and key " + req.SecretKey)
		})
		opts := testOptions(t, templateDir)
		_, err := Generate(context.Background(), opts, Request{Family: FamilyGodzilla, Container: "jsp", Password: password, SecretKey: secretKey})
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != CodeGeneratorFailed || pe.Phase != "generate" {
			t.Fatalf("got %v, want generator_failed/generate", err)
		}
		if strings.Contains(pe.Message, password) || strings.Contains(pe.Message, secretKey) {
			t.Fatalf("error message leaked credentials: %s", pe.Message)
		}
		if !strings.Contains(pe.Message, "[redacted]") {
			t.Fatalf("expected redaction marker in %q", pe.Message)
		}
	})

	t.Run("hook empty content", func(t *testing.T) {
		withFakeGodzillaHook(t, func(_ context.Context, _ GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
			return GodzillaGenerateResult{}, nil
		})
		opts := testOptions(t, templateDir)
		_, err := Generate(context.Background(), opts, Request{Family: FamilyGodzilla, Container: "jsp", Password: password})
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != CodeGeneratorFailed || pe.Phase != "generate" {
			t.Fatalf("got %v, want generator_failed/generate", err)
		}
	})
}

func TestGenerateGodzillaCustomGeneratorVersionProvenance(t *testing.T) {
	// When the hook reports a different generator version (e.g. gsl5 embedded
	// version) the metadata keeps both the pinned release and the reported value.
	withFakeGodzillaHook(t, func(_ context.Context, _ GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
		return GodzillaGenerateResult{
			Content:   []byte("custom-variant-shell"),
			Version:   "4.15",
			JARSHA256: "custom-jar-sha256",
		}, nil
	})
	opts := testOptions(t, repoSuo5TemplateDir(t))
	res := mustGenerate(t, opts, Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw"})
	metaBytes, _ := os.ReadFile(res.MetadataPath)
	var meta map[string]any
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatalf("metadata json: %v", err)
	}
	if meta["jar_version"] != "4.15" || meta["jar_sha256"] != "custom-jar-sha256" {
		t.Fatalf("reported jar provenance = %v/%v", meta["jar_version"], meta["jar_sha256"])
	}
	if meta["gsl5_release"] != GodzillaVersion {
		t.Fatalf("pinned release = %v, want %s", meta["gsl5_release"], GodzillaVersion)
	}
	src, _ := meta["source"].(map[string]any)
	if src["release"] != GodzillaVersion || src["version"] != "4.15" {
		t.Fatalf("source release/version = %v/%v", src["release"], src["version"])
	}
	reportBytes, _ := os.ReadFile(res.ReportPath)
	report := string(reportBytes)
	if !strings.Contains(report, "发行版 `3.1.9.2`") || !strings.Contains(report, "4.15") {
		t.Fatalf("report should name both the pinned release and the reported generator version")
	}
	if strings.Contains(report, "%!") {
		t.Fatalf("report contains a Go format error marker")
	}
}

func TestGodzillaHookSeesContextCancellation(t *testing.T) {
	withFakeGodzillaHook(t, func(ctx context.Context, _ GodzillaGenerateRequest) (GodzillaGenerateResult, error) {
		if err := ctx.Err(); err != nil {
			return GodzillaGenerateResult{}, err
		}
		return GodzillaGenerateResult{Content: []byte("ok")}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	opts := testOptions(t, repoSuo5TemplateDir(t))
	_, err := Generate(ctx, opts, Request{Family: FamilyGodzilla, Container: "jsp", Password: "pw"})
	var pe *Error
	if !errors.As(err, &pe) {
		t.Fatalf("got %v, want structured error", err)
	}
	if pe.Code != CodeGeneratorFailed {
		t.Fatalf("code = %q, want generator_failed", pe.Code)
	}
}

func TestFindSuo5TemplateDir(t *testing.T) {
	explicit := t.TempDir()
	envDir := t.TempDir()
	dataDir := t.TempDir()
	dataTemplates := filepath.Join(dataDir, "tools", "suo5-payloads")
	if err := os.MkdirAll(dataTemplates, 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GHOUL_SUO5_PAYLOADS_DIR", envDir)
	if got := FindSuo5TemplateDir(explicit, dataDir); got != explicit {
		t.Fatalf("explicit should win: got %q, want %q", got, explicit)
	}
	if got := FindSuo5TemplateDir("", dataDir); got != envDir {
		t.Fatalf("env should win over dataDir: got %q, want %q", got, envDir)
	}
	t.Setenv("GHOUL_SUO5_PAYLOADS_DIR", "")
	t.Setenv("ARTEX_SUO5_PAYLOADS_DIR", "")
	if got := FindSuo5TemplateDir("", dataDir); got != dataTemplates {
		t.Fatalf("dataDir fallback: got %q, want %q", got, dataTemplates)
	}
	if got := FindSuo5TemplateDir("", ""); got == "" {
		t.Fatalf("expected cwd packaging/suo5-payloads fallback to resolve")
	}
}
