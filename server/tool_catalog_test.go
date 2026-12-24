package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
	"github.com/Autumn-27/artex/toolcatalog"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"gopkg.in/yaml.v3"
)

// catalogTestEnv wires an isolated catalog dir, install root and data dir via
// environment variables (the same seam the server uses in production).
type catalogTestEnv struct {
	s       *Server
	dataDir string
	catDir  string
	root    string
}

func setupCatalogEnv(t *testing.T) *catalogTestEnv {
	t.Helper()
	dataDir := t.TempDir()
	catDir := filepath.Join(dataDir, "catalog")
	root := filepath.Join(dataDir, "tools")
	if err := os.MkdirAll(catDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GHOUL_TOOL_CATALOG_DIR", catDir)
	t.Setenv("GHOUL_TOOL_CATALOG_ROOT", root)
	t.Setenv("GHOUL_TOOL_CATALOG", "on")
	t.Setenv("GHOUL_TOOL_CATALOG_SOURCE_BUILD", "off")
	t.Setenv("GHOUL_TOOL_CATALOG_AGENT_INSTALL", "off")
	// Isolate from registry hooks installed by other tests in this package.
	previousLookup := toolCatalogPathLookup
	toolCatalogPathLookup = nil
	t.Cleanup(func() { toolCatalogPathLookup = previousLookup })
	return &catalogTestEnv{s: &Server{dataDir: dataDir}, dataDir: dataDir, catDir: catDir, root: root}
}

func (e *catalogTestEnv) mux() *http.ServeMux {
	mux := http.NewServeMux()
	e.s.toolCatalogRoutes(mux)
	return mux
}

func catalogScript(version string) []byte {
	return []byte("#!/bin/sh\ncase \"$1\" in\n  --version) echo \"fixture " + version + "\"; exit 0;;\n  --help) echo \"usage: fixture\"; exit 0;;\n  *) echo \"fixture $*\"; exit 0;;\nesac\n")
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeCatalogManifest(t *testing.T, dir string, m toolcatalog.Manifest) {
	t.Helper()
	raw, err := yaml.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.Name+".yaml"), raw, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func newCatalogHTTPServer(t *testing.T, files map[string][]byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func catalogDirectManifest(name, version, url string, data []byte, dest string) toolcatalog.Manifest {
	return toolcatalog.Manifest{
		Name: name, Version: version, Description: "fixture tool", License: "MIT",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]toolcatalog.Artifact{
			toolcatalog.CurrentArchitecture(): {
				URL: url, SHA256: sha256HexBytes(data), Destination: dest, Mode: "0755",
			},
		},
	}
}

type catalogTarFile struct {
	Name string
	Mode int64
	Body []byte
}

func catalogTarGz(t *testing.T, files []catalogTarFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.Name, Mode: f.Mode, Size: int64(len(f.Body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write(f.Body); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func doCatalogRequest(t *testing.T, mux *http.ServeMux, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func decodeCatalogJSON(t *testing.T, rr *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rr.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode response %q: %v", rr.Body.String(), err)
	}
}

func catalogErrText(rr *httptest.ResponseRecorder) string {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	return body.Error
}

func TestToolCatalogHandlersListStatusAndGates(t *testing.T) {
	env := setupCatalogEnv(t)
	script := catalogScript("1.0.0")
	asset := newCatalogHTTPServer(t, map[string][]byte{"/fixture": script})
	writeCatalogManifest(t, env.catDir, catalogDirectManifest("fixture", "1.0.0", asset.URL+"/fixture", script, "fixture"))
	mux := env.mux()

	// List: item shape and flags.
	rr := doCatalogRequest(t, mux, http.MethodGet, "/api/tools/catalog", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rr.Code, rr.Body.String())
	}
	var listed struct {
		Items               []toolcatalog.Status `json:"items"`
		SourceBuildEnabled  bool                 `json:"sourceBuildEnabled"`
		AgentInstallEnabled bool                 `json:"agentInstallEnabled"`
	}
	decodeCatalogJSON(t, rr, &listed)
	if len(listed.Items) != 1 || listed.Items[0].Name != "fixture" || listed.Items[0].State != toolcatalog.StateMissing {
		t.Fatalf("unexpected list: %s", rr.Body.String())
	}
	if listed.SourceBuildEnabled || listed.AgentInstallEnabled {
		t.Fatalf("flags should be false by default: %s", rr.Body.String())
	}
	// Executable must be a JSON string (frontend renders it as the entry path).
	var rawList map[string]any
	decodeCatalogJSON(t, rr, &rawList)
	item := rawList["items"].([]any)[0].(map[string]any)
	execVal, ok := item["executable"]
	if !ok {
		t.Fatalf("missing executable field: %s", rr.Body.String())
	}
	if _, isString := execVal.(string); !isString {
		t.Fatalf("executable must be a string path, got %T", execVal)
	}
	for _, field := range []string{"name", "version", "description", "license", "architecture", "source", "installable", "installed", "installedVersion", "state", "detail", "sha256"} {
		if _, present := item[field]; !present {
			t.Fatalf("status field %q missing from item: %s", field, rr.Body.String())
		}
	}

	// Single status.
	rr = doCatalogRequest(t, mux, http.MethodGet, "/api/tools/catalog/fixture", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var st toolcatalog.Status
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateMissing || st.Installed || !st.Installable || st.Executable != "" {
		t.Fatalf("unexpected single status: %+v", st)
	}

	// Unknown name => 404 readable.
	rr = doCatalogRequest(t, mux, http.MethodGet, "/api/tools/catalog/nope", "")
	if rr.Code != http.StatusNotFound || !strings.Contains(catalogErrText(rr), "不存在") {
		t.Fatalf("unknown status: code=%d body=%s", rr.Code, rr.Body.String())
	}

	// Invalid name (path value with traversal) => 400, never reaches filesystem.
	req := httptest.NewRequest(http.MethodGet, "/api/tools/catalog/x", nil)
	req.SetPathValue("name", "../fixture")
	rec := httptest.NewRecorder()
	env.s.toolCatalogStatus(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid name: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Flags reflect env switches immediately.
	t.Setenv("GHOUL_TOOL_CATALOG_SOURCE_BUILD", "on")
	t.Setenv("GHOUL_TOOL_CATALOG_AGENT_INSTALL", "on")
	rr = doCatalogRequest(t, mux, http.MethodGet, "/api/tools/catalog", "")
	decodeCatalogJSON(t, rr, &listed)
	if !listed.SourceBuildEnabled || !listed.AgentInstallEnabled {
		t.Fatalf("flags should reflect env switches: %s", rr.Body.String())
	}

	// Disabled catalog => every endpoint 404.
	t.Setenv("GHOUL_TOOL_CATALOG", "off")
	for _, tc := range []struct{ method, target, body string }{
		{http.MethodGet, "/api/tools/catalog", ""},
		{http.MethodGet, "/api/tools/catalog/fixture", ""},
		{http.MethodPost, "/api/tools/catalog/fixture/install", "{\"confirm\":true}"},
		{http.MethodPost, "/api/tools/catalog/fixture/verify", "{}"},
	} {
		rr = doCatalogRequest(t, mux, tc.method, tc.target, tc.body)
		if rr.Code != http.StatusNotFound || !strings.Contains(catalogErrText(rr), "未启用") {
			t.Fatalf("disabled %s %s: code=%d body=%s", tc.method, tc.target, rr.Code, rr.Body.String())
		}
	}
}

func TestToolCatalogInstallConfirmAndFieldRejection(t *testing.T) {
	env := setupCatalogEnv(t)
	script := catalogScript("1.0.0")
	asset := newCatalogHTTPServer(t, map[string][]byte{"/fixture": script})
	writeCatalogManifest(t, env.catDir, catalogDirectManifest("fixture", "1.0.0", asset.URL+"/fixture", script, "fixture"))
	mux := env.mux()
	installPath := "/api/tools/catalog/fixture/install"
	verifyPath := "/api/tools/catalog/fixture/verify"
	dest := filepath.Join(env.root, "fixture")

	badInstall := []struct {
		name string
		body string
		code int
		want string
	}{
		{"empty body", "", http.StatusBadRequest, "不能为空"},
		{"missing confirm", "{}", http.StatusBadRequest, "confirm=true"},
		{"confirm false", "{\"confirm\":false}", http.StatusBadRequest, "confirm=true"},
		{"url field", "{\"confirm\":true,\"url\":\"https://evil.example/x\"}", http.StatusBadRequest, "不支持的字段"},
		{"command field", "{\"confirm\":true,\"command\":\"rm -rf /\"}", http.StatusBadRequest, "不支持的字段"},
		{"path field", "{\"confirm\":true,\"path\":\"/tmp/x\"}", http.StatusBadRequest, "不支持的字段"},
		{"name field", "{\"confirm\":true,\"name\":\"fixture\"}", http.StatusBadRequest, "不支持的字段"},
		{"malformed json", "{not json", http.StatusBadRequest, "请求格式错误"},
		{"trailing json", "{\"confirm\":true}{\"confirm\":true}", http.StatusBadRequest, "只能包含一个"},
	}
	for _, tc := range badInstall {
		t.Run("install/"+tc.name, func(t *testing.T) {
			rr := doCatalogRequest(t, mux, http.MethodPost, installPath, tc.body)
			if rr.Code != tc.code {
				t.Fatalf("code=%d want %d body=%s", rr.Code, tc.code, rr.Body.String())
			}
			if msg := catalogErrText(rr); !strings.Contains(msg, tc.want) && !strings.Contains(rr.Body.String(), tc.want) {
				t.Fatalf("error %q does not contain %q", rr.Body.String(), tc.want)
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatalf("install target created by rejected request: %v", err)
			}
		})
	}

	// Unknown tool with confirm => 404.
	rr := doCatalogRequest(t, mux, http.MethodPost, "/api/tools/catalog/nope/install", "{\"confirm\":true}")
	if rr.Code != http.StatusNotFound || !strings.Contains(catalogErrText(rr), "不存在") {
		t.Fatalf("unknown install: code=%d body=%s", rr.Code, rr.Body.String())
	}

	// Oversized body => 413.
	huge := "{\"confirm\":true,\"force\":false}" + strings.Repeat(" ", toolCatalogDefaultBodyLimit+128)
	rr = doCatalogRequest(t, mux, http.MethodPost, installPath, huge)
	if rr.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: code=%d body=%s", rr.Code, rr.Body.String())
	}

	// Rejected verify bodies (URL / malformed / non-object) never touch state.
	badVerify := []struct {
		name string
		body string
	}{
		{"url field", "{\"url\":\"https://evil.example/x\"}"},
		{"command field", "{\"command\":\"id\"}"},
		{"malformed", "{oops"},
	}
	for _, tc := range badVerify {
		t.Run("verify/"+tc.name, func(t *testing.T) {
			rr := doCatalogRequest(t, mux, http.MethodPost, verifyPath, tc.body)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("code=%d want 400 body=%s", rr.Code, rr.Body.String())
			}
		})
	}

	// Valid install (confirm=true) and empty/{} verify bodies.
	rr = doCatalogRequest(t, mux, http.MethodPost, installPath, "{\"confirm\":true}")
	if rr.Code != http.StatusOK {
		t.Fatalf("install: code=%d body=%s", rr.Code, rr.Body.String())
	}
	var st toolcatalog.Status
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateInstalled || !st.Installed || st.InstalledVersion != "1.0.0" || st.Executable != dest {
		t.Fatalf("install status = %+v", st)
	}
	if info, err := os.Stat(dest); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed file wrong: %v, %v", info, err)
	}

	for _, body := range []string{"", "{}"} {
		rr = doCatalogRequest(t, mux, http.MethodPost, verifyPath, body)
		if rr.Code != http.StatusOK {
			t.Fatalf("verify body=%q: code=%d body=%s", body, rr.Code, rr.Body.String())
		}
		decodeCatalogJSON(t, rr, &st)
		if st.State != toolcatalog.StateInstalled {
			t.Fatalf("verify body=%q state=%+v", body, st)
		}
	}

	// Tamper then verify => checksum_mismatch; forced install repairs.
	if err := os.WriteFile(dest, []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rr = doCatalogRequest(t, mux, http.MethodPost, verifyPath, "{}")
	if rr.Code != http.StatusOK {
		t.Fatalf("verify tampered: code=%d body=%s", rr.Code, rr.Body.String())
	}
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateChecksumMismatch {
		t.Fatalf("tampered verify state=%+v", st)
	}
	rr = doCatalogRequest(t, mux, http.MethodPost, installPath, "{\"confirm\":true,\"force\":true}")
	if rr.Code != http.StatusOK {
		t.Fatalf("force install: code=%d body=%s", rr.Code, rr.Body.String())
	}
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateInstalled {
		t.Fatalf("force install state=%+v", st)
	}
	rr = doCatalogRequest(t, mux, http.MethodPost, verifyPath, "{}")
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateInstalled {
		t.Fatalf("verify after repair state=%+v", st)
	}

	// List reflects the installed entry.
	rr = doCatalogRequest(t, mux, http.MethodGet, "/api/tools/catalog", "")
	var listed struct {
		Items []toolcatalog.Status `json:"items"`
	}
	decodeCatalogJSON(t, rr, &listed)
	if len(listed.Items) != 1 || !listed.Items[0].Installed || listed.Items[0].State != toolcatalog.StateInstalled || listed.Items[0].Executable != dest {
		t.Fatalf("list after install = %+v", listed.Items)
	}
}

func TestToolCatalogSourceBuildGating(t *testing.T) {
	env := setupCatalogEnv(t)
	src := catalogTarGz(t, []catalogTarFile{
		{Name: "src/run.sh", Mode: 0o755, Body: catalogScript("5.0.0")},
	})
	asset := newCatalogHTTPServer(t, map[string][]byte{"/src.tar.gz": src})
	writeCatalogManifest(t, env.catDir, toolcatalog.Manifest{
		Name: "srvbuildtool", Version: "5.0.0", Description: "server build fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Build: &toolcatalog.BuildSpec{
			URL: asset.URL + "/src.tar.gz", SHA256: sha256HexBytes(src), Archive: toolcatalog.ArchiveTarGz, StripComponents: 1,
			Recipe: toolcatalog.RecipeCopy, Destination: "srvbuildtool", Directory: true, Entry: "run.sh",
			Command: "srvbuildtool", CommandMode: toolcatalog.CommandModeExec, CommandTarget: "run.sh",
		},
	})
	mux := env.mux()
	installPath := "/api/tools/catalog/srvbuildtool/install"

	// Source builds disabled: status is disabled/not installable and install is a
	// readable 400.
	rr := doCatalogRequest(t, mux, http.MethodGet, "/api/tools/catalog/srvbuildtool", "")
	var st toolcatalog.Status
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateDisabled || st.Installable || st.Source != toolcatalog.SourceSourceBuild {
		t.Fatalf("disabled build status = %+v", st)
	}
	rr = doCatalogRequest(t, mux, http.MethodPost, installPath, "{\"confirm\":true}")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("disabled build install: code=%d body=%s", rr.Code, rr.Body.String())
	}
	if msg := catalogErrText(rr); !strings.Contains(msg, "source build") && !strings.Contains(msg, "源码构建") {
		t.Fatalf("disabled build error not readable: %s", rr.Body.String())
	}
	if _, err := os.Stat(filepath.Join(env.root, "srvbuildtool")); !os.IsNotExist(err) {
		t.Fatalf("build ran while source builds were disabled: %v", err)
	}

	// Enable source builds: list flag flips, install builds and verify passes.
	t.Setenv("GHOUL_TOOL_CATALOG_SOURCE_BUILD", "on")
	rr = doCatalogRequest(t, mux, http.MethodPost, installPath, "{\"confirm\":true}")
	if rr.Code != http.StatusOK {
		t.Fatalf("enabled build install: code=%d body=%s", rr.Code, rr.Body.String())
	}
	decodeCatalogJSON(t, rr, &st)
	wrapper := filepath.Join(env.root, "bin", "srvbuildtool")
	if st.State != toolcatalog.StateInstalled || st.Source != toolcatalog.SourceSourceBuild || st.Executable != wrapper {
		t.Fatalf("built status = %+v", st)
	}
	if _, err := os.Stat(wrapper); err != nil {
		t.Fatalf("wrapper missing: %v", err)
	}
	rr = doCatalogRequest(t, mux, http.MethodPost, "/api/tools/catalog/srvbuildtool/verify", "{}")
	if rr.Code != http.StatusOK {
		t.Fatalf("verify built: code=%d body=%s", rr.Code, rr.Body.String())
	}
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateInstalled {
		t.Fatalf("verify built state = %+v", st)
	}
	// Turning source builds back off keeps the existing artifact visible but
	// no longer installable.
	t.Setenv("GHOUL_TOOL_CATALOG_SOURCE_BUILD", "off")
	rr = doCatalogRequest(t, mux, http.MethodGet, "/api/tools/catalog/srvbuildtool", "")
	decodeCatalogJSON(t, rr, &st)
	if st.State != toolcatalog.StateInstalled || st.Installable || !st.Installed {
		t.Fatalf("installed build with source build off = %+v", st)
	}
}

// ---- Agent tool helpers ----

func catalogToolMap(t *testing.T, s *Server) map[string]actool.CoreTool {
	t.Helper()
	out := map[string]actool.CoreTool{}
	for _, tool := range s.agentToolCatalogTools() {
		out[tool.Name()] = tool
	}
	return out
}

func callCatalogTool(t *testing.T, tool actool.CoreTool, input string) (string, bool) {
	t.Helper()
	res, err := tool.Call(context.Background(), json.RawMessage(input), &actool.ToolContext{})
	if err != nil {
		t.Fatalf("tool %s returned Go error: %v", tool.Name(), err)
	}
	return res.Flatten(), res.IsError
}

func catalogDecision(tool actool.CoreTool, input string) permission.Decision {
	return tool.CheckPermissions(context.Background(), json.RawMessage(input), permission.Context{Mode: permission.ModeDefault})
}

func TestToolCatalogAgentToolPermissionsAndStatus(t *testing.T) {
	env := setupCatalogEnv(t)
	script := catalogScript("1.0.0")
	asset := newCatalogHTTPServer(t, map[string][]byte{"/fixture": script})
	writeCatalogManifest(t, env.catDir, catalogDirectManifest("fixture", "1.0.0", asset.URL+"/fixture", script, "fixture"))
	toolCatalogPathLookup = nil

	tools := catalogToolMap(t, env.s)
	if len(tools) != 4 {
		t.Fatalf("expected 4 catalog tools, got %d", len(tools))
	}
	wantNames := []string{"tool_catalog_status", "tool_catalog_install", "tool_catalog_verify", "tool_catalog_ensure"}
	for _, name := range wantNames {
		if _, ok := tools[name]; !ok {
			t.Fatalf("missing tool %s", name)
		}
	}
	// status/verify are read-only and always allowed.
	for _, name := range []string{"tool_catalog_status", "tool_catalog_verify"} {
		tool := tools[name]
		if !tool.IsReadOnly(json.RawMessage("{}")) {
			t.Fatalf("%s should be read-only", name)
		}
		if got := catalogDecision(tool, "{\"name\":\"fixture\"}"); got.Behavior != permission.Allow {
			t.Fatalf("%s permission = %v, want allow", name, got.Behavior)
		}
	}

	installTool := tools["tool_catalog_install"]
	// confirm=false is denied before any prompt.
	if got := catalogDecision(installTool, "{\"name\":\"fixture\",\"confirm\":false}"); got.Behavior != permission.Deny {
		t.Fatalf("install confirm=false permission = %v, want deny", got.Behavior)
	}
	// confirm=true with agent install disabled is denied.
	if got := catalogDecision(installTool, "{\"name\":\"fixture\",\"confirm\":true}"); got.Behavior != permission.Deny {
		t.Fatalf("install agent-install-off permission = %v, want deny", got.Behavior)
	}
	// confirm=true with agent install enabled asks the user.
	t.Setenv("GHOUL_TOOL_CATALOG_AGENT_INSTALL", "on")
	if got := catalogDecision(installTool, "{\"name\":\"fixture\",\"confirm\":true}"); got.Behavior != permission.Ask {
		t.Fatalf("install enabled permission = %v, want ask", got.Behavior)
	}
	t.Setenv("GHOUL_TOOL_CATALOG", "off")
	if got := catalogDecision(installTool, "{\"name\":\"fixture\",\"confirm\":true}"); got.Behavior != permission.Deny {
		t.Fatalf("install catalog-off permission = %v, want deny", got.Behavior)
	}
	t.Setenv("GHOUL_TOOL_CATALOG", "on")

	// status tool: list / single / error.
	text, isErr := callCatalogTool(t, tools["tool_catalog_status"], "{}")
	if isErr {
		t.Fatalf("status list error: %s", text)
	}
	var listed struct {
		Items               []toolcatalog.Status `json:"items"`
		SourceBuildEnabled  bool                 `json:"sourceBuildEnabled"`
		AgentInstallEnabled bool                 `json:"agentInstallEnabled"`
	}
	if err := json.Unmarshal([]byte(text), &listed); err != nil {
		t.Fatalf("decode status list: %v (%s)", err, text)
	}
	if len(listed.Items) != 1 || listed.Items[0].Name != "fixture" || listed.Items[0].State != toolcatalog.StateMissing {
		t.Fatalf("status list = %s", text)
	}
	if !listed.AgentInstallEnabled || listed.SourceBuildEnabled {
		t.Fatalf("status list flags wrong: %s", text)
	}
	text, isErr = callCatalogTool(t, tools["tool_catalog_status"], "{\"name\":\"fixture\"}")
	if isErr {
		t.Fatalf("status single error: %s", text)
	}
	var st toolcatalog.Status
	if err := json.Unmarshal([]byte(text), &st); err != nil || st.Name != "fixture" || st.State != toolcatalog.StateMissing {
		t.Fatalf("status single = %s (%v)", text, err)
	}
	text, isErr = callCatalogTool(t, tools["tool_catalog_status"], "{\"name\":\"nope\"}")
	if !isErr || !strings.Contains(text, "not found") {
		t.Fatalf("status unknown: isErr=%v text=%s", isErr, text)
	}

	// verify on a missing tool is a read-only no-op => missing.
	text, isErr = callCatalogTool(t, tools["tool_catalog_verify"], "{\"name\":\"fixture\"}")
	if isErr {
		t.Fatalf("verify missing error: %s", text)
	}
	if err := json.Unmarshal([]byte(text), &st); err != nil || st.State != toolcatalog.StateMissing {
		t.Fatalf("verify missing = %s (%v)", text, err)
	}
	// verify requires name.
	if _, isErr = callCatalogTool(t, tools["tool_catalog_verify"], "{}"); !isErr {
		t.Fatal("verify without name should be a tool error")
	}
}

func TestToolCatalogAgentInstallTool(t *testing.T) {
	env := setupCatalogEnv(t)
	script := catalogScript("1.0.0")
	asset := newCatalogHTTPServer(t, map[string][]byte{"/fixture": script})
	writeCatalogManifest(t, env.catDir, catalogDirectManifest("fixture", "1.0.0", asset.URL+"/fixture", script, "fixture"))
	toolCatalogPathLookup = nil
	tools := catalogToolMap(t, env.s)
	installTool := tools["tool_catalog_install"]
	dest := filepath.Join(env.root, "fixture")

	// Missing confirm: rejected without touching files.
	text, isErr := callCatalogTool(t, installTool, "{\"name\":\"fixture\",\"confirm\":false}")
	if !isErr || !strings.Contains(text, "confirm=true") {
		t.Fatalf("confirm=false: isErr=%v text=%s", isErr, text)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("install ran without confirm: %v", err)
	}
	// Agent install switch off: rejected.
	text, isErr = callCatalogTool(t, installTool, "{\"name\":\"fixture\",\"confirm\":true}")
	if !isErr || !strings.Contains(text, "未启用") {
		t.Fatalf("agent-install-off: isErr=%v text=%s", isErr, text)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("install ran with agent install off: %v", err)
	}
	// Enable agent install: confirm=true installs.
	t.Setenv("GHOUL_TOOL_CATALOG_AGENT_INSTALL", "on")
	text, isErr = callCatalogTool(t, installTool, "{\"name\":\"fixture\",\"confirm\":true}")
	if isErr {
		t.Fatalf("install failed: %s", text)
	}
	var st toolcatalog.Status
	if err := json.Unmarshal([]byte(text), &st); err != nil || st.State != toolcatalog.StateInstalled || st.Executable != dest {
		t.Fatalf("install result = %s (%v)", text, err)
	}
	if info, err := os.Stat(dest); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed file wrong: %v, %v", info, err)
	}
	// Unknown tool is a readable tool error.
	text, isErr = callCatalogTool(t, installTool, "{\"name\":\"nope\",\"confirm\":true}")
	if !isErr || !strings.Contains(text, "not found") {
		t.Fatalf("unknown install: isErr=%v text=%s", isErr, text)
	}
	// Missing name is a readable tool error.
	if _, isErr = callCatalogTool(t, installTool, "{\"confirm\":true}"); !isErr {
		t.Fatal("install without name should be a tool error")
	}
	// Tamper -> verify tool reports checksum_mismatch; force reinstall repairs.
	if err := os.WriteFile(dest, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	text, isErr = callCatalogTool(t, tools["tool_catalog_verify"], "{\"name\":\"fixture\"}")
	if isErr {
		t.Fatalf("verify tampered error: %s", text)
	}
	if err := json.Unmarshal([]byte(text), &st); err != nil || st.State != toolcatalog.StateChecksumMismatch {
		t.Fatalf("verify tampered = %s (%v)", text, err)
	}
	text, isErr = callCatalogTool(t, installTool, "{\"name\":\"fixture\",\"confirm\":true,\"force\":true}")
	if isErr {
		t.Fatalf("force reinstall failed: %s", text)
	}
	if err := json.Unmarshal([]byte(text), &st); err != nil || st.State != toolcatalog.StateInstalled {
		t.Fatalf("force reinstall = %s (%v)", text, err)
	}
	// Non-forced reinstall on an installed tool returns installed without downloading again.
	text, isErr = callCatalogTool(t, installTool, "{\"name\":\"fixture\",\"confirm\":true}")
	if isErr {
		t.Fatalf("idempotent install failed: %s", text)
	}
	if err := json.Unmarshal([]byte(text), &st); err != nil || st.State != toolcatalog.StateInstalled {
		t.Fatalf("idempotent install = %s (%v)", text, err)
	}
}

func TestToolCatalogAgentEnsure(t *testing.T) {
	t.Run("already available via PATH", func(t *testing.T) {
		env := setupCatalogEnv(t)
		binDir := t.TempDir()
		script := filepath.Join(binDir, "pathonly")
		if err := os.WriteFile(script, catalogScript("1.0.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		tools := catalogToolMap(t, env.s)
		ensure := tools["tool_catalog_ensure"]
		if got := catalogDecision(ensure, "{\"name\":\"pathonly\"}"); got.Behavior != permission.Allow {
			t.Fatalf("PATH hit should be allowed without asking, got %v", got.Behavior)
		}
		text, isErr := callCatalogTool(t, ensure, "{\"name\":\"pathonly\"}")
		if isErr {
			t.Fatalf("ensure PATH error: %s", text)
		}
		var res map[string]any
		if err := json.Unmarshal([]byte(text), &res); err != nil {
			t.Fatalf("decode: %v (%s)", err, text)
		}
		if res["action"] != "already_available" || res["path"] != script {
			t.Fatalf("ensure PATH = %s", text)
		}
	})

	t.Run("registered path hook resolves tool", func(t *testing.T) {
		env := setupCatalogEnv(t)
		binDir := t.TempDir()
		path := filepath.Join(binDir, "registeredtool")
		if err := os.WriteFile(path, catalogScript("1.0.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		old := toolCatalogPathLookup
		toolCatalogPathLookup = func(_ context.Context, name string) (string, bool) {
			if name == "registeredtool" {
				return path, true
			}
			return "", false
		}
		t.Cleanup(func() { toolCatalogPathLookup = old })
		tools := catalogToolMap(t, env.s)
		text, isErr := callCatalogTool(t, tools["tool_catalog_ensure"], "{\"name\":\"registeredtool\"}")
		if isErr {
			t.Fatalf("ensure hook error: %s", text)
		}
		var res map[string]any
		_ = json.Unmarshal([]byte(text), &res)
		if res["action"] != "already_available" || res["path"] != path {
			t.Fatalf("ensure hook result = %s", text)
		}
	})

	t.Run("tool in dataDir/tools counts as available", func(t *testing.T) {
		env := setupCatalogEnv(t)
		if err := os.MkdirAll(env.root, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(env.root, "manualtool")
		if err := os.WriteFile(path, catalogScript("1.0.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", "/usr/bin:/bin")
		tools := catalogToolMap(t, env.s)
		text, isErr := callCatalogTool(t, tools["tool_catalog_ensure"], "{\"name\":\"manualtool\"}")
		if isErr {
			t.Fatalf("ensure manual error: %s", text)
		}
		var res map[string]any
		_ = json.Unmarshal([]byte(text), &res)
		if res["action"] != "already_available" || res["path"] != path {
			t.Fatalf("ensure manual = %s", text)
		}
	})

	t.Run("not in catalog returns not_installable with hint", func(t *testing.T) {
		env := setupCatalogEnv(t)
		tools := catalogToolMap(t, env.s)
		ensure := tools["tool_catalog_ensure"]
		if got := catalogDecision(ensure, "{\"name\":\"missingtool\"}"); got.Behavior != permission.Allow {
			t.Fatalf("not-in-catalog ensure should not prompt, got %v", got.Behavior)
		}
		text, isErr := callCatalogTool(t, ensure, "{\"name\":\"missingtool\"}")
		if isErr {
			t.Fatalf("ensure missing error: %s", text)
		}
		var res map[string]any
		if err := json.Unmarshal([]byte(text), &res); err != nil {
			t.Fatalf("decode: %v (%s)", err, text)
		}
		if res["action"] != "not_installable" {
			t.Fatalf("ensure missing action = %s", text)
		}
		hint, _ := res["hint"].(string)
		if !strings.Contains(hint, "Bash") || !strings.Contains(hint, "tool_register") {
			t.Fatalf("ensure missing hint = %q", hint)
		}
		if next, _ := res["next"].(string); next != hint {
			t.Fatalf("ensure next != hint: %q vs %q", next, hint)
		}
	})

	t.Run("installable but agent install disabled => not_allowed", func(t *testing.T) {
		env := setupCatalogEnv(t)
		script := catalogScript("1.0.0")
		asset := newCatalogHTTPServer(t, map[string][]byte{"/fixture": script})
		writeCatalogManifest(t, env.catDir, catalogDirectManifest("fixture", "1.0.0", asset.URL+"/fixture", script, "fixture"))
		tools := catalogToolMap(t, env.s)
		ensure := tools["tool_catalog_ensure"]
		if got := catalogDecision(ensure, "{\"name\":\"fixture\"}"); got.Behavior != permission.Allow {
			t.Fatalf("agent-install-off ensure should not prompt, got %v", got.Behavior)
		}
		text, isErr := callCatalogTool(t, ensure, "{\"name\":\"fixture\"}")
		if isErr {
			t.Fatalf("ensure not_allowed error: %s", text)
		}
		var res map[string]any
		if err := json.Unmarshal([]byte(text), &res); err != nil || res["action"] != "not_allowed" {
			t.Fatalf("ensure not_allowed = %s (%v)", text, err)
		}
		if _, err := os.Stat(filepath.Join(env.root, "fixture")); !os.IsNotExist(err) {
			t.Fatalf("ensure installed while agent install disabled: %v", err)
		}
	})

	t.Run("build-only disabled => not_installable", func(t *testing.T) {
		env := setupCatalogEnv(t)
		src := catalogTarGz(t, []catalogTarFile{{Name: "run.sh", Mode: 0o755, Body: catalogScript("1.0.0")}})
		asset := newCatalogHTTPServer(t, map[string][]byte{"/src.tar.gz": src})
		writeCatalogManifest(t, env.catDir, toolcatalog.Manifest{
			Name: "onlybuild", Version: "1.0.0", Description: "only build", License: "MIT",
			Build: &toolcatalog.BuildSpec{
				URL: asset.URL + "/src.tar.gz", SHA256: sha256HexBytes(src), Archive: toolcatalog.ArchiveTarGz,
				Recipe: toolcatalog.RecipeCopy, Destination: "onlybuild", Directory: true, Entry: "run.sh",
			},
		})
		tools := catalogToolMap(t, env.s)
		text, isErr := callCatalogTool(t, tools["tool_catalog_ensure"], "{\"name\":\"onlybuild\"}")
		if isErr {
			t.Fatalf("ensure build-only error: %s", text)
		}
		var res map[string]any
		if err := json.Unmarshal([]byte(text), &res); err != nil || res["action"] != "not_installable" {
			t.Fatalf("ensure build-only = %s (%v)", text, err)
		}
		hint, _ := res["hint"].(string)
		if !strings.Contains(hint, "tool_register") {
			t.Fatalf("build-only hint = %q", hint)
		}
	})

	t.Run("agent install enabled installs and verifies", func(t *testing.T) {
		env := setupCatalogEnv(t)
		t.Setenv("GHOUL_TOOL_CATALOG_AGENT_INSTALL", "on")
		script := catalogScript("1.0.0")
		asset := newCatalogHTTPServer(t, map[string][]byte{"/fixture": script})
		writeCatalogManifest(t, env.catDir, catalogDirectManifest("fixture", "1.0.0", asset.URL+"/fixture", script, "fixture"))
		tools := catalogToolMap(t, env.s)
		ensure := tools["tool_catalog_ensure"]
		// Would install => AskUser.
		if got := catalogDecision(ensure, "{\"name\":\"fixture\"}"); got.Behavior != permission.Ask {
			t.Fatalf("ensure install permission = %v, want ask", got.Behavior)
		}
		text, isErr := callCatalogTool(t, ensure, "{\"name\":\"fixture\"}")
		if isErr {
			t.Fatalf("ensure install error: %s", text)
		}
		var res struct {
			Action   string             `json:"action"`
			Verified bool               `json:"verified"`
			Status   toolcatalog.Status `json:"status"`
			Verify   toolcatalog.Status `json:"verification"`
			Error    string             `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &res); err != nil {
			t.Fatalf("decode ensure result: %v (%s)", err, text)
		}
		dest := filepath.Join(env.root, "fixture")
		if res.Action != "installed" || !res.Verified || res.Error != "" || res.Status.State != toolcatalog.StateInstalled || res.Status.Executable != dest {
			t.Fatalf("ensure install result = %s", text)
		}
		if info, err := os.Stat(dest); err != nil || info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("ensure installed file wrong: %v, %v", info, err)
		}
		// Now already available: no prompt, returns already_available with path.
		if got := catalogDecision(ensure, "{\"name\":\"fixture\"}"); got.Behavior != permission.Allow {
			t.Fatalf("installed ensure permission = %v, want allow", got.Behavior)
		}
		text, isErr = callCatalogTool(t, ensure, "{\"name\":\"fixture\"}")
		if isErr {
			t.Fatalf("ensure installed error: %s", text)
		}
		var again map[string]any
		if err := json.Unmarshal([]byte(text), &again); err != nil || again["action"] != "already_available" || again["path"] != dest {
			t.Fatalf("ensure installed = %s", text)
		}
		// With force=true an installed tool is reinstalled after user approval.
		if got := catalogDecision(ensure, "{\"name\":\"fixture\",\"force\":true}"); got.Behavior != permission.Ask {
			t.Fatalf("ensure force permission = %v, want ask", got.Behavior)
		}
		if text, isErr = callCatalogTool(t, ensure, "{\"name\":\"fixture\",\"force\":true}"); isErr {
			t.Fatalf("ensure force error: %s", text)
		}
		if err := json.Unmarshal([]byte(text), &again); err != nil || again["action"] != "installed" {
			t.Fatalf("ensure force = %s", text)
		}
	})

	t.Run("probe helper and disabled tool list", func(t *testing.T) {
		env := setupCatalogEnv(t)
		script := catalogScript("1.0.0")
		asset := newCatalogHTTPServer(t, map[string][]byte{"/fixture": script})
		writeCatalogManifest(t, env.catDir, catalogDirectManifest("fixture", "1.0.0", asset.URL+"/fixture", script, "fixture"))

		summary, ok := env.s.toolCatalogProbeStatus(context.Background(), "")
		if !ok || summary["items"] == nil {
			t.Fatalf("probe summary = %v, %v", summary, ok)
		}
		one, ok := env.s.toolCatalogProbeStatus(context.Background(), "fixture")
		if !ok || one["name"] != "fixture" || one["state"] != toolcatalog.StateMissing {
			t.Fatalf("probe one = %v, %v", one, ok)
		}
		if _, ok := env.s.toolCatalogProbeStatus(context.Background(), "nope"); ok {
			t.Fatal("probe unknown should not be ok")
		}

		// Catalog switch off => no agent tools and seeding is a no-op.
		t.Setenv("GHOUL_TOOL_CATALOG", "off")
		if tools := env.s.agentToolCatalogTools(); tools != nil {
			t.Fatalf("disabled catalog returned tools: %v", tools)
		}
		if err := env.s.seedToolCatalogTools(context.Background()); err != nil {
			t.Fatalf("disabled seed: %v", err)
		}
		t.Setenv("GHOUL_TOOL_CATALOG", "on")
		// No DB configured: seed is a safe no-op.
		if err := env.s.seedToolCatalogTools(context.Background()); err != nil {
			t.Fatalf("seed without DB: %v", err)
		}
	})
}

func openCatalogTestDB(t *testing.T) *db.DB {
	t.Helper()
	if _, err := testdb.ConfiguredDSN(); err != nil {
		t.Skipf("no isolated test DB (GHOUL_TEST_PG_DSN): %v", err)
	}
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config: %v", err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = pg.Close() })
	return pg
}

func TestToolCatalogSeedWithIsolatedDB(t *testing.T) {
	pg := openCatalogTestDB(t)
	env := setupCatalogEnv(t)
	env.s = &Server{m: &Manager{pg: pg}}

	keys := []string{"tool_catalog_status", "tool_catalog_install", "tool_catalog_verify", "tool_catalog_ensure"}
	cleanup := func() {
		for _, k := range keys {
			_, _ = pg.Exec("DELETE FROM tools WHERE key=$1", k)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	// Pre-existing row is never overwritten (SeedTool first-insert only), but
	// bindings are added for the four default agents.
	if err := pg.SeedTool("tool_catalog_status", "custom description preserved", json.RawMessage("{}"), json.RawMessage("[]")); err != nil {
		t.Fatalf("seed pre-existing row: %v", err)
	}
	if err := env.s.seedToolCatalogTools(context.Background()); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Idempotent re-seed.
	if err := env.s.seedToolCatalogTools(context.Background()); err != nil {
		t.Fatalf("re-seed: %v", err)
	}
	for _, k := range keys {
		tool, err := pg.GetTool(k)
		if err != nil || tool == nil {
			t.Fatalf("tool %s not seeded: %v", k, err)
		}
		bound := map[string]bool{}
		for _, agentKey := range tool.Agents {
			bound[agentKey] = true
		}
		for _, want := range []string{"worker", "planner", "mainagent", "auto"} {
			if !bound[want] {
				t.Fatalf("tool %s missing binding %s (agents=%v)", k, want, tool.Agents)
			}
		}
		if k == "tool_catalog_status" {
			if tool.Description != "custom description preserved" {
				t.Fatalf("existing description was overwritten: %q", tool.Description)
			}
		} else if !strings.Contains(tool.Description, "Tool Catalog") {
			t.Fatalf("seeded description for %s looks wrong: %q", k, tool.Description)
		}
		if !tool.Enabled || !tool.System {
			t.Fatalf("tool %s should be enabled/system, got %+v", k, tool)
		}
	}
	// With the catalog switch off, seeding does not recreate deleted rows.
	cleanup()
	t.Setenv("GHOUL_TOOL_CATALOG", "off")
	if err := env.s.seedToolCatalogTools(context.Background()); err != nil {
		t.Fatalf("disabled seed: %v", err)
	}
	if tool, _ := pg.GetTool("tool_catalog_install"); tool != nil {
		t.Fatalf("disabled catalog seeded %s", tool.Key)
	}
}
