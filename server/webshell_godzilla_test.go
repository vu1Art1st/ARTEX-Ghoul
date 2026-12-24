package server

// webshell_godzilla_test.go 覆盖 B6 server 侧：工具门控/权限、list/help/test、
// register_session(driver=godzilla) 落库与 session_* 复用、initSessions 恢复、
// 陈旧探活、旧 register_session schema 合并。
// 真实桥用例在 jar/JDK 可用时运行（.cache/jdk17 + packaging/godzilla/gsl5.jar），
// 否则 t.Skip；DB 用例需要 GHOUL_TEST_PG_DSN，未配置时 skip。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/godzilla"
	"github.com/Autumn-27/artex/internal/testdb"
	"github.com/Autumn-27/artex/session"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// ---------------- fakes / helpers ----------------

type fakeGodzillaDriver struct {
	mu           sync.Mutex
	probeFn      func(ctx context.Context, req godzilla.ProbeRequest) (*godzilla.ProbeResult, error)
	probeCalls   int
	lastProbeReq godzilla.ProbeRequest
	execReqs     []godzilla.ExecRequest
	readReqs     []godzilla.ReadRequest
	writeReqs    []godzilla.WriteRequest
	lastCfg      godzilla.Config
	cfgCalls     int
}

func (f *fakeGodzillaDriver) Probe(ctx context.Context, req godzilla.ProbeRequest) (*godzilla.ProbeResult, error) {
	f.mu.Lock()
	f.probeCalls++
	f.lastProbeReq = req
	fn := f.probeFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return &godzilla.ProbeResult{
		OK: true, Status: "connected", Operation: "probe", Connected: true,
		Phase: godzilla.PhaseAlive, Alive: true,
		KeyFingerprint: godzilla.KeyFingerprint(req.SecretKey),
		Payload:        "JavaDynamicPayload", Cryptor: "JAVA_AES_BASE64",
		BasicsInfo: "Linux testhost 6.1 x86_64",
	}, nil
}

func (f *fakeGodzillaDriver) Exec(_ context.Context, req godzilla.ExecRequest) (*godzilla.ExecResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execReqs = append(f.execReqs, req)
	return &godzilla.ExecResult{OK: true, Status: "ok", Operation: "exec", Phase: godzilla.PhaseAlive, Stdout: "uid=0(root)", KeyFingerprint: godzilla.KeyFingerprint(req.Target.SecretKey), Payload: req.Target.Payload, Cryptor: req.Target.Cryptor}, nil
}

func (f *fakeGodzillaDriver) ReadFile(_ context.Context, req godzilla.ReadRequest) (*godzilla.ReadResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readReqs = append(f.readReqs, req)
	return &godzilla.ReadResult{OK: true, Status: "ok", Operation: "read", Phase: godzilla.PhaseAlive, Path: req.Path, Content: []byte("/etc/passwd-content"), Size: len("/etc/passwd-content"), KeyFingerprint: godzilla.KeyFingerprint(req.Target.SecretKey)}, nil
}

func (f *fakeGodzillaDriver) WriteFile(_ context.Context, req godzilla.WriteRequest) (*godzilla.WriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writeReqs = append(f.writeReqs, req)
	return &godzilla.WriteResult{OK: true, Status: "ok", Operation: "write", Phase: godzilla.PhaseAlive, Path: req.Path, Bytes: len(req.Data), KeyFingerprint: godzilla.KeyFingerprint(req.Target.SecretKey)}, nil
}

func (f *fakeGodzillaDriver) Catalog(_ context.Context) (*godzilla.Catalog, error) {
	return &godzilla.Catalog{
		OK: true, Status: "ok", Operation: "catalog", ReleaseTag: "3.1.9.1", Version: "4.15",
		Payloads: []godzilla.CatalogPayload{{Payload: "JavaDynamicPayload", Cryptors: []string{"JAVA_AES_BASE64"}}},
		Cryptors: []string{"JAVA_AES_BASE64"},
		ByCryptor: map[string]godzilla.CryptorRef{
			"javaaesbase64": {Cryptor: "JAVA_AES_BASE64", Payload: "JavaDynamicPayload"},
		},
		CryptorAliases: map[string]string{"phpxor": "PHP_EVAL_XOR_BASE64"},
		PayloadAliases: map[string]string{"java": "JavaDynamicPayload"},
	}, nil
}

func (f *fakeGodzillaDriver) Help(_ context.Context) *godzilla.HelpResult {
	return &godzilla.HelpResult{
		OK: true, Status: "help", Operation: "help", Protocols: []string{"auto", "official"},
		TLSVerifyDefault: true, Containers: []string{"jsp", "jspx", "aspx", "ashx", "php", "asp"},
		Parameters:       map[string]string{"url": "url", "password": "password", "secret_key": "secret_key", "cryptor": "cryptor", "headers": "headers", "protocol": "protocol"},
		Operations:       []string{"list", "help", "test"},
		OfficialCryptors: []string{"JAVA_AES_BASE64"}, ReleaseTag: "3.1.9.1", Version: "4.15",
	}
}

func installFakeGodzilla(t *testing.T, fake *fakeGodzillaDriver) {
	t.Helper()
	old := newGodzillaBridge
	newGodzillaBridge = func(cfg godzilla.Config) godzillaDriver {
		fake.mu.Lock()
		fake.lastCfg = cfg
		fake.cfgCalls++
		fake.mu.Unlock()
		return fake
	}
	t.Cleanup(func() { newGodzillaBridge = old })
}

func setGodzillaFlags(t *testing.T, webshell, godzillaOn bool) {
	t.Helper()
	boolEnv := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}
	t.Setenv("GHOUL_WEBSHELL_ENABLED", boolEnv(webshell))
	t.Setenv("GHOUL_WEBSHELL_GODZILLA", boolEnv(godzillaOn))
	t.Setenv("ARTEX_WEBSHELL_ENABLED", "")
	t.Setenv("ARTEX_WEBSHELL_GODZILLA", "")
	// 固定与工具默认行为相关的设置，避免受库里历史 settings 影响。
	t.Setenv("GHOUL_GODZILLA_TLS_VERIFY", "true")
	t.Setenv("GHOUL_GODZILLA_TIMEOUT", "10")
}

// newGodzillaToolServer 建最小 Server（仅会话注册表/store，不连 DB、不建 Manager）。
func newGodzillaToolServer(t *testing.T) *Server {
	t.Helper()
	return &Server{
		sessStore: db.NewSessionStore(nil, []byte("godzilla-tool-test-key")),
		sessReg:   session.NewRegistry(),
		dataDir:   t.TempDir(),
		ctx:       context.Background(),
	}
}

func findSessionTool(t *testing.T, s *Server, name string) actool.CoreTool {
	t.Helper()
	for _, tool := range s.sessionTools() {
		if tool.Name() == name {
			return tool
		}
	}
	t.Fatalf("tool %q not found in sessionTools()", name)
	return nil
}

func callJSONTool(t *testing.T, tool actool.CoreTool, input string) (map[string]any, string) {
	t.Helper()
	res, err := tool.Call(context.Background(), json.RawMessage(input), nil)
	if err != nil {
		t.Fatalf("tool %s returned Go error: %v", tool.Name(), err)
	}
	text := res.Flatten()
	var out map[string]any
	if jerr := json.Unmarshal([]byte(text), &out); jerr != nil {
		t.Fatalf("tool %s result is not JSON: %v (%q)", tool.Name(), jerr, text)
	}
	return out, text
}

func callTextTool(t *testing.T, tool actool.CoreTool, input string) string {
	t.Helper()
	res, err := tool.Call(context.Background(), json.RawMessage(input), nil)
	if err != nil {
		t.Fatalf("tool %s returned Go error: %v", tool.Name(), err)
	}
	return res.Flatten()
}

func findGodzillaTestRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", os.ErrNotExist
}

// enableRealGodzillaEnv 为真实桥用例准备 jar/JDK env 与共享编译缓存目录；不可用时返回 false。
func enableRealGodzillaEnv(t *testing.T, s *Server) bool {
	t.Helper()
	root, err := findGodzillaTestRepoRoot()
	if err != nil {
		return false
	}
	jar := strings.TrimSpace(os.Getenv("GHOUL_GODZILLA_JAR"))
	if jar == "" {
		jar = filepath.Join(root, "packaging", "godzilla", "gsl5.jar")
	}
	jdk := strings.TrimSpace(os.Getenv("GHOUL_JDK17_DIR"))
	if jdk == "" {
		jdk = filepath.Join(root, ".cache", "jdk17")
	}
	if info, err := os.Stat(jar); err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, bin := range []string{"java", "javac"} {
		if info, err := os.Stat(filepath.Join(jdk, "bin", bin)); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	t.Setenv("GHOUL_GODZILLA_JAR", jar)
	t.Setenv("GHOUL_JDK17_DIR", jdk)
	s.dataDir = filepath.Join(root, ".cache", "godzilla-test")
	return true
}

func openGodzillaTestDB(t *testing.T) *db.DB {
	t.Helper()
	if _, err := testdb.ConfiguredDSN(); err != nil {
		t.Skip("GHOUL_TEST_PG_DSN is required for Godzilla DB tests")
	}
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { pg.Close() })
	return pg
}

func cleanupSessionRows(t *testing.T, pg *db.DB, ids ...int64) {
	t.Helper()
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = pg.Exec(`DELETE FROM sessions WHERE id=$1`, id)
		}
	})
}

// ---------------- gating + permissions ----------------

func TestWebshellGodzillaToolGating(t *testing.T) {
	s := newGodzillaToolServer(t)
	names := func(tools []actool.CoreTool) []string {
		out := make([]string, 0, len(tools))
		for _, tool := range tools {
			out = append(out, tool.Name())
		}
		return out
	}
	has := func(tools []actool.CoreTool, name string) bool {
		for _, tool := range tools {
			if tool.Name() == name {
				return true
			}
		}
		return false
	}

	// webshell=off, godzilla=off：工具不存在，register_session 保持原 schema/描述。
	setGodzillaFlags(t, false, false)
	tools := s.sessionTools()
	if has(tools, "webshell_godzilla") {
		t.Fatalf("webshell_godzilla must be absent when flags are off; got %v", names(tools))
	}
	for _, want := range []string{"register_session", "session_exec", "session_read", "session_write", "generate_webshell", "session_recon"} {
		if !has(tools, want) {
			t.Errorf("existing session tool %q missing when flags off", want)
		}
	}
	regOff := findSessionTool(t, s, "register_session")
	if strings.Contains(regOff.Description(), "driver=godzilla") || strings.Contains(regOff.Description(), "Godzilla") {
		t.Errorf("flags-off register_session description must stay unchanged: %q", regOff.Description())
	}
	offProps, _ := regOff.InputSchema()["properties"].(map[string]any)
	for _, forbidden := range []string{"driver", "secret_key", "payload", "cryptor", "encoding", "headers", "timeout", "tls_verify"} {
		if _, exists := offProps[forbidden]; exists {
			t.Errorf("flags-off register_session schema must not expose %q", forbidden)
		}
	}
	if _, ok := offProps["secret"]; !ok {
		t.Errorf("flags-off register_session schema should keep legacy params")
	}

	// webshell=on, godzilla=off：仍不注册 Godzilla 工具/参数。
	setGodzillaFlags(t, true, false)
	if has(s.sessionTools(), "webshell_godzilla") {
		t.Fatalf("webshell_godzilla must need both webshell and godzilla flags")
	}

	// webshell=off, godzilla=on：也不注册。
	setGodzillaFlags(t, false, true)
	if has(s.sessionTools(), "webshell_godzilla") {
		t.Fatalf("webshell_godzilla must need the webshell master switch")
	}

	// 双开：新增工具追加在既有工具之后，register_session 增加 driver/Godzilla 参数。
	setGodzillaFlags(t, true, true)
	tools = s.sessionTools()
	if !has(tools, "webshell_godzilla") {
		t.Fatalf("webshell_godzilla missing when both flags are on; got %v", names(tools))
	}
	if len(tools) != 7 {
		t.Errorf("sessionTools count = %d, want 7 (6 existing + webshell_godzilla): %v", len(tools), names(tools))
	}
	if got := names(tools)[:6]; strings.Join(got, ",") != "register_session,session_exec,session_read,session_write,generate_webshell,session_recon" {
		t.Errorf("existing session tool order changed: %v", got)
	}
	regOn := findSessionTool(t, s, "register_session")
	if !strings.Contains(regOn.Description(), "driver=\"godzilla\"") {
		t.Errorf("flags-on register_session description should mention driver=godzilla")
	}
	onProps, _ := regOn.InputSchema()["properties"].(map[string]any)
	for _, want := range []string{"driver", "secret_key", "payload", "cryptor", "encoding", "headers", "timeout", "tls_verify", "url", "password", "lang", "secret"} {
		if _, ok := onProps[want]; !ok {
			t.Errorf("flags-on register_session schema missing %q", want)
		}
	}
}

func TestWebshellGodzillaToolPermissions(t *testing.T) {
	setGodzillaFlags(t, true, true)
	s := newGodzillaToolServer(t)
	tool := findSessionTool(t, s, "webshell_godzilla")
	if tool.Description() == "" {
		t.Errorf("description is empty")
	}
	if !tool.IsReadOnly(json.RawMessage(`{"operation":"list"}`)) || !tool.IsReadOnly(json.RawMessage(`{"operation":"help"}`)) || !tool.IsReadOnly(json.RawMessage(`{}`)) {
		t.Errorf("list/help/default must be read-only")
	}
	if tool.IsReadOnly(json.RawMessage(`{"operation":"test"}`)) {
		t.Errorf("test must not be read-only")
	}
	if d := tool.CheckPermissions(context.Background(), json.RawMessage(`{"operation":"test"}`), permission.Context{}); d.Behavior != permission.Ask {
		t.Errorf("test permission = %q, want ask", d.Behavior)
	}
	if d := tool.CheckPermissions(context.Background(), json.RawMessage(`{"operation":"list"}`), permission.Context{}); d.Behavior != permission.Allow {
		t.Errorf("list permission = %q, want allow", d.Behavior)
	}
	if d := tool.CheckPermissions(context.Background(), json.RawMessage(`{}`), permission.Context{}); d.Behavior != permission.Allow {
		t.Errorf("help permission = %q, want allow", d.Behavior)
	}
	// 审批文案里不能出现密码/密钥。
	d := tool.CheckPermissions(context.Background(), json.RawMessage(`{"operation":"test","password":"s3cretPass","secret_key":"0123456789abcdef"}`), permission.Context{})
	if strings.Contains(d.Message, "s3cretPass") || strings.Contains(d.Message, "0123456789abcdef") {
		t.Errorf("ask message leaks secret: %q", d.Message)
	}
	schema := tool.InputSchema()
	props, _ := schema["properties"].(map[string]any)
	for _, name := range []string{"operation", "url", "password", "secret_key", "payload", "cryptor", "encoding", "headers", "timeout", "tls_verify", "protocol"} {
		if _, ok := props[name]; !ok {
			t.Errorf("webshell_godzilla schema missing %q", name)
		}
	}
	opProp, _ := props["operation"].(map[string]any)
	enum, _ := opProp["enum"].([]any)
	if len(enum) != 3 {
		t.Errorf("operation enum = %v, want list/help/test", enum)
	}
	protoProp, _ := props["protocol"].(map[string]any)
	if penum, _ := protoProp["enum"].([]any); len(penum) != 2 {
		t.Errorf("protocol enum = %v, want auto/official only", penum)
	}
}

// ---------------- tool operations with a fake bridge ----------------

func TestWebshellGodzillaToolListHelpWithFake(t *testing.T) {
	setGodzillaFlags(t, true, true)
	fake := &fakeGodzillaDriver{}
	installFakeGodzilla(t, fake)
	s := newGodzillaToolServer(t)
	tool := findSessionTool(t, s, "webshell_godzilla")

	// 默认 operation=help。
	out, _ := callJSONTool(t, tool, `{}`)
	if out["ok"] != true || out["status"] != "help" {
		t.Fatalf("default help = %v", out)
	}
	params, _ := out["parameters"].(map[string]any)
	for _, name := range []string{"url", "password", "secret_key", "cryptor", "headers", "protocol"} {
		if _, ok := params[name]; !ok {
			t.Errorf("help parameters missing %q", name)
		}
	}
	if protocols, _ := out["protocols"].([]any); len(protocols) != 2 {
		t.Errorf("help protocols = %v, want auto/official only", out["protocols"])
	}

	out, _ = callJSONTool(t, tool, `{"operation":"list"}`)
	if out["ok"] != true || out["operation"] != "list" || out["status"] != "ok" {
		t.Fatalf("list = %v", out)
	}
	if out["release_tag"] != "3.1.9.1" {
		t.Errorf("list release_tag = %v", out["release_tag"])
	}
	if payloads, _ := out["payloads"].([]any); len(payloads) == 0 {
		t.Errorf("list payloads empty")
	}
	if cryptors, _ := out["cryptors"].([]any); len(cryptors) == 0 {
		t.Errorf("list cryptors empty")
	}
	// list/help 不触碰目标：fake 的 Probe 不应被调用。
	fake.mu.Lock()
	if fake.probeCalls != 0 {
		t.Errorf("list/help must not probe the target, probeCalls=%d", fake.probeCalls)
	}
	fake.mu.Unlock()

	// 未知 operation 显式拒绝。
	out, _ = callJSONTool(t, tool, `{"operation":"shell"}`)
	if out["ok"] != false || out["status"] != "invalid_options" || out["phase"] != "configure" {
		t.Errorf("unknown operation = %v", out)
	}

	// list 结果不包含任何密钥字段。
	_, raw := callJSONTool(t, tool, `{"operation":"list"}`)
	for _, key := range []string{`"password"`, `"secret_key"`} {
		if strings.Contains(raw, key) {
			t.Errorf("list output must not contain %s: %s", key, raw)
		}
	}
}

func TestWebshellGodzillaToolTestForwardsOptions(t *testing.T) {
	setGodzillaFlags(t, true, true)
	fake := &fakeGodzillaDriver{}
	installFakeGodzilla(t, fake)
	s := newGodzillaToolServer(t)
	tool := findSessionTool(t, s, "webshell_godzilla")

	out, raw := callJSONTool(t, tool, `{"operation":"test","url":"http://127.0.0.1:9/shell.jsp","password":"s3cretPass","secret_key":"0123456789abcdef","cryptor":"JavaAesBase64","protocol":"auto"}`)
	if out["ok"] != true || out["status"] != "connected" || out["phase"] != "alive" || out["connected"] != true {
		t.Fatalf("test result = %v", out)
	}
	if out["key_fingerprint"] != "83e38ba1b4f61677" {
		t.Errorf("key_fingerprint = %v", out["key_fingerprint"])
	}
	if out["basics_info"] != "Linux testhost 6.1 x86_64" {
		t.Errorf("basics_info = %v", out["basics_info"])
	}
	for _, secret := range []string{"s3cretPass", "0123456789abcdef"} {
		if strings.Contains(raw, secret) {
			t.Errorf("test result leaks secret %q: %s", secret, raw)
		}
	}
	fake.mu.Lock()
	req := fake.lastProbeReq
	fake.mu.Unlock()
	if req.URL != "http://127.0.0.1:9/shell.jsp" || req.Password != "s3cretPass" || req.SecretKey != "0123456789abcdef" {
		t.Errorf("probe req fields = %+v", req)
	}
	if req.VerifyTLS == nil || !*req.VerifyTLS {
		t.Errorf("TLS verification must default to true, got %v", req.VerifyTLS)
	}
	if req.TimeoutSeconds != 10 {
		t.Errorf("default timeout = %v, want 10 (from godzilla_timeout)", req.TimeoutSeconds)
	}
	if req.Protocol != "auto" {
		t.Errorf("protocol = %q", req.Protocol)
	}

	// 显式 tls_verify=false / timeout / protocol=official / headers 透传。
	out, _ = callJSONTool(t, tool, `{"operation":"test","url":"https://127.0.0.1:9/s.jsp","password":"p","secret_key":"k","cryptor":"JavaAesBase64","protocol":"official","timeout":5,"tls_verify":false,"headers":{"Cookie":"sid=abc"}}`)
	if out["ok"] != true {
		t.Fatalf("test(verify=false) = %v", out)
	}
	fake.mu.Lock()
	req = fake.lastProbeReq
	fake.mu.Unlock()
	if req.VerifyTLS == nil || *req.VerifyTLS {
		t.Errorf("explicit tls_verify=false not forwarded: %v", req.VerifyTLS)
	}
	if req.TimeoutSeconds != 5 || req.Protocol != "official" {
		t.Errorf("timeout/protocol = %v/%q", req.TimeoutSeconds, req.Protocol)
	}
	if req.Headers["Cookie"] != "sid=abc" {
		t.Errorf("headers = %#v", req.Headers)
	}

	// 探测失败结果透传 phase/error/key_fingerprint，且不含密钥。
	fake.probeFn = func(_ context.Context, req godzilla.ProbeRequest) (*godzilla.ProbeResult, error) {
		return &godzilla.ProbeResult{
			OK: false, Status: "protocol_error", Operation: "probe", Connected: false,
			Phase: "payload_test", Code: "protocol_error",
			KeyFingerprint: godzilla.KeyFingerprint(req.SecretKey),
			Payload:        "JavaDynamicPayload", Cryptor: "JAVA_AES_BASE64",
			Error: "Godzilla 官方协议握手失败", JavaError: "SSLHandshakeException: PKIX path building failed",
		}, nil
	}
	out, raw = callJSONTool(t, tool, `{"operation":"test","url":"https://127.0.0.1:9/s.jsp","password":"s3cretPass","secret_key":"0123456789abcdef"}`)
	if out["ok"] != false || out["status"] != "protocol_error" || out["phase"] != "payload_test" {
		t.Fatalf("failed test result = %v", out)
	}
	if out["error"] != "Godzilla 官方协议握手失败" || !strings.Contains(out["java_error"].(string), "PKIX") {
		t.Errorf("error fields = %v / %v", out["error"], out["java_error"])
	}
	for _, secret := range []string{"s3cretPass", "0123456789abcdef"} {
		if strings.Contains(raw, secret) {
			t.Errorf("failed test result leaks secret %q", secret)
		}
	}
}

// ---------------- real bridge through the tool (validation + list/test) ----------------

func TestWebshellGodzillaToolWithRealBridge(t *testing.T) {
	setGodzillaFlags(t, true, true)
	s := newGodzillaToolServer(t)
	if !enableRealGodzillaEnv(t, s) {
		t.Skip("gsl5.jar or JDK17 not available; skipping real-bridge server test")
	}
	tool := findSessionTool(t, s, "webshell_godzilla")

	// 纯本地校验（无需 JVM）：url/headers/timeout/protocol。
	badCases := []struct {
		name, input, wantSub string
	}{
		{"missing-url", `{"operation":"test","password":"p","secret_key":"k"}`, "url"},
		{"ftp-url", `{"operation":"test","url":"ftp://127.0.0.1/x","password":"p","secret_key":"k"}`, "http/https"},
		{"userinfo-url", `{"operation":"test","url":"http://u:p@127.0.0.1/x","password":"p","secret_key":"k"}`, "用户名或密码"},
		{"header-crlf", `{"operation":"test","url":"http://127.0.0.1:9/x","password":"s3cretPass","secret_key":"0123456789abcdef","headers":{"X-Test":"a\r\nInjected: 1"}}`, "headers"},
		{"timeout-low", `{"operation":"test","url":"http://127.0.0.1:9/x","password":"p","secret_key":"k","timeout":0.1}`, "timeout"},
		{"timeout-high", `{"operation":"test","url":"http://127.0.0.1:9/x","password":"p","secret_key":"k","timeout":121}`, "timeout"},
		{"simplified", `{"operation":"test","url":"http://127.0.0.1:9/x","password":"p","secret_key":"k","protocol":"simplified"}`, "simplified"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			out, raw := callJSONTool(t, tool, tc.input)
			if out["ok"] != false || out["status"] != "invalid_options" || out["phase"] != "configure" {
				t.Fatalf("result = %v", out)
			}
			if !strings.Contains(out["error"].(string), tc.wantSub) {
				t.Errorf("error %q does not mention %q", out["error"], tc.wantSub)
			}
			if strings.Contains(raw, "s3cretPass") || strings.Contains(raw, "0123456789abcdef") {
				t.Errorf("validation result leaks secret: %s", raw)
			}
		})
	}

	// list：动态列出官方 payload/cryptor 与 aliases。
	out, raw := callJSONTool(t, tool, `{"operation":"list"}`)
	if out["ok"] != true || out["release_tag"] != "3.1.9.1" {
		t.Fatalf("list = %v", out)
	}
	var listPayloads []any
	if payloads, ok := out["payloads"].([]any); ok {
		listPayloads = payloads
	}
	foundJava := false
	for _, item := range listPayloads {
		entry, _ := item.(map[string]any)
		if entry["payload"] == "JavaDynamicPayload" {
			foundJava = true
		}
	}
	if !foundJava {
		t.Errorf("list payloads missing JavaDynamicPayload")
	}
	byCryptor, _ := out["by_cryptor"].(map[string]any)
	if _, ok := byCryptor["javaaesbase64"]; !ok {
		t.Errorf("list by_cryptor missing javaaesbase64")
	}
	aliases, _ := out["cryptor_aliases"].(map[string]any)
	if aliases["phpxor"] != "PHP_EVAL_XOR_BASE64" {
		t.Errorf("cryptor alias phpxor = %v", aliases["phpxor"])
	}

	// help：官方 cryptor 清单 + 参数说明。
	out, _ = callJSONTool(t, tool, `{"operation":"help"}`)
	if out["ok"] != true || out["status"] != "help" {
		t.Fatalf("help = %v", out)
	}
	if cryptors, _ := out["official_cryptors"].([]any); len(cryptors) == 0 {
		t.Errorf("help official_cryptors empty")
	}
	if _, hasErr := out["official_catalog_error"]; hasErr {
		t.Errorf("help unexpected official_catalog_error: %v", out["official_catalog_error"])
	}

	// 未知 cryptor：经真实目录解析后返回 unsupported_cryptor（含 supported 列表）。
	out, _ = callJSONTool(t, tool, `{"operation":"test","url":"http://127.0.0.1:9/x","password":"p","secret_key":"k","cryptor":"DefinitelyNotACryptor"}`)
	if out["ok"] != false || out["status"] != "unsupported_cryptor" || out["phase"] != "configure" {
		t.Fatalf("unsupported cryptor result = %v", out)
	}
	if supported, _ := out["supported"].([]any); len(supported) == 0 {
		t.Errorf("unsupported_cryptor should list supported cryptors")
	}

	// 本地假端点返回非协议垃圾：真实官方握手走到 payload_test 阶段失败。
	srv := httptestGarbageServer(t)
	out, raw = callJSONTool(t, tool, `{"operation":"test","url":"`+srv+`/shell.jsp","password":"s3cretPass","secret_key":"0123456789abcdef","cryptor":"JavaAesBase64"}`)
	if out["ok"] != false || out["status"] != "protocol_error" || out["phase"] != "payload_test" {
		t.Fatalf("garbage target result = %v", out)
	}
	if out["key_fingerprint"] != "83e38ba1b4f61677" {
		t.Errorf("key_fingerprint = %v", out["key_fingerprint"])
	}
	if errText, _ := out["error"].(string); errText == "" {
		t.Errorf("payload_test failure should carry error text")
	}
	for _, secret := range []string{"s3cretPass", "0123456789abcdef"} {
		if strings.Contains(raw, secret) {
			t.Errorf("real-bridge test result leaks secret %q: %s", secret, raw)
		}
	}
}

// ---------------- DB-backed register_session / restore / stale probe ----------------

func TestGodzillaRegisterSessionDriverCreatesRecord(t *testing.T) {
	pg := openGodzillaTestDB(t)
	setGodzillaFlags(t, true, true)
	fake := &fakeGodzillaDriver{}
	installFakeGodzilla(t, fake)
	const masterKey = "godzilla-register-master-key"
	store := db.NewSessionStore(pg, []byte(masterKey))
	s := &Server{
		sessStore: store, sessReg: session.NewRegistry(),
		dataDir: t.TempDir(), ctx: context.Background(),
	}
	regTool := findSessionTool(t, s, "register_session")
	const url = "http://127.0.0.1:18081/shell.jsp"
	// 清理可能残留的同 URL 行（测试库跨轮次）。
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM sessions WHERE url=$1`, url) })

	text := callTextTool(t, regTool, `{"driver":"godzilla","url":"`+url+`","password":"s3cretPass","secret_key":"0123456789abcdef","payload":"JavaDynamicPayload","cryptor":"JavaAesBase64","encoding":"UTF-8","headers":{"Cookie":"sid=abc"},"timeout":7}`)
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("register_session result is not JSON: %v (%q)", err, text)
	}
	if out["kind"] != "godzilla_jsp" || out["lang"] != "jsp" || out["driver"] != "godzilla" || out["status"] != db.SessionAlive {
		t.Fatalf("register result = %v", out)
	}
	if out["payload"] != "JavaDynamicPayload" || out["cryptor"] != "JAVA_AES_BASE64" {
		t.Errorf("resolved payload/cryptor = %v/%v", out["payload"], out["cryptor"])
	}
	if out["key_fingerprint"] != "83e38ba1b4f61677" {
		t.Errorf("key_fingerprint = %v", out["key_fingerprint"])
	}
	if out["message"] == nil || !strings.Contains(out["message"].(string), "Godzilla 官方协议会话") {
		t.Errorf("message = %v", out["message"])
	}
	for _, secret := range []string{"s3cretPass", "0123456789abcdef"} {
		if strings.Contains(text, secret) {
			t.Errorf("register result leaks secret %q: %s", secret, text)
		}
	}
	sid := int64(out["session_id"].(float64))
	if sid <= 0 {
		t.Fatalf("session_id = %d", sid)
	}

	// DB 行：kind/url/lang/status 正确；secret 加密落库（gcm1: 前缀，非明文）。
	var rawSecret string
	if err := pg.QueryRow(`SELECT secret FROM sessions WHERE id=$1`, sid).Scan(&rawSecret); err != nil {
		t.Fatalf("read raw secret: %v", err)
	}
	if !strings.HasPrefix(rawSecret, "gcm1:") {
		t.Errorf("secret at rest should be AES-GCM (gcm1:), got %q", rawSecret)
	}
	for _, secret := range []string{"s3cretPass", "0123456789abcdef"} {
		if strings.Contains(rawSecret, secret) {
			t.Errorf("secret at rest leaks plaintext %q", secret)
		}
	}
	rec, err := store.Get(context.Background(), sid)
	if err != nil || rec == nil {
		t.Fatalf("store.Get: %v", err)
	}
	if rec.Kind != "godzilla_jsp" || rec.URL != url || rec.Lang != "jsp" || rec.Status != db.SessionAlive {
		t.Errorf("db record = %+v", rec)
	}
	var sec session.Secret
	if err := json.Unmarshal(rec.Secret, &sec); err != nil {
		t.Fatalf("secret JSON: %v", err)
	}
	if sec.SecretKey != "0123456789abcdef" || sec.Payload != "JavaDynamicPayload" || sec.Cryptor != "JAVA_AES_BASE64" || sec.Timeout != 7 {
		t.Errorf("stored secret fields = %+v", sec)
	}
	if sec.Headers["Cookie"] != "sid=abc" {
		t.Errorf("stored headers = %#v", sec.Headers)
	}
	if sec.TLSVerify == nil || !*sec.TLSVerify {
		t.Errorf("stored tls_verify = %v, want true default", sec.TLSVerify)
	}

	// 注册表：GodzillaShell；后续 session_exec/session_read/session_write 直接复用。
	live, ok := s.sessReg.Get(sid)
	if !ok {
		t.Fatalf("session %d not in registry", sid)
	}
	gsh, ok := live.(*session.GodzillaShell)
	if !ok {
		t.Fatalf("registry session type = %T, want *session.GodzillaShell", live)
	}
	if gsh.Kind() != "godzilla_jsp" || gsh.Lang() != "jsp" {
		t.Errorf("shell kind/lang = %q/%q", gsh.Kind(), gsh.Lang())
	}
	// 伪造的 Probe 结果里 payload 是 JavaDynamicPayload，runner 必须把解析后的 payload/cryptor 传给桥。
	execTool := findSessionTool(t, s, "session_exec")
	execOut, _ := callJSONTool(t, execTool, `{"session_id":`+jsonInt(sid)+`,"command":"id"}`)
	if execOut["stdout"] != "uid=0(root)" {
		t.Errorf("session_exec stdout = %v", execOut["stdout"])
	}
	readTool := findSessionTool(t, s, "session_read")
	readOut, _ := callJSONTool(t, readTool, `{"session_id":`+jsonInt(sid)+`,"path":"/etc/passwd"}`)
	if readOut["content"] != "/etc/passwd-content" {
		t.Errorf("session_read content = %v", readOut["content"])
	}
	writeTool := findSessionTool(t, s, "session_write")
	writeOut, _ := callJSONTool(t, writeTool, `{"session_id":`+jsonInt(sid)+`,"path":"/tmp/x","content":"hello-node"}`)
	if writeOut["bytes"] != float64(len("hello-node")) {
		t.Errorf("session_write bytes = %v", writeOut["bytes"])
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.execReqs) != 1 || fake.execReqs[0].Command != "id" {
		t.Errorf("exec reqs = %+v", fake.execReqs)
	}
	if got := fake.execReqs[0].Target; got.Payload != "JavaDynamicPayload" || got.Cryptor != "JAVA_AES_BASE64" || got.SecretKey != "0123456789abcdef" {
		t.Errorf("exec target = %+v", got)
	}
	if len(fake.readReqs) != 1 || fake.readReqs[0].Path != "/etc/passwd" {
		t.Errorf("read reqs = %+v", fake.readReqs)
	}
	if len(fake.writeReqs) != 1 || string(fake.writeReqs[0].Data) != "hello-node" {
		t.Errorf("write reqs = %+v", fake.writeReqs)
	}
	cleanupSessionRows(t, pg, sid)
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestGodzillaRegisterSessionValidationAndFlags(t *testing.T) {
	pg := openGodzillaTestDB(t)
	store := db.NewSessionStore(pg, []byte("godzilla-validation-master-key"))
	s := &Server{sessStore: store, sessReg: session.NewRegistry(), dataDir: t.TempDir(), ctx: context.Background()}
	const url = "http://127.0.0.1:18082/shell.jsp"
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM sessions WHERE url=$1`, url) })
	countRows := func() int {
		var n int
		if err := pg.QueryRow(`SELECT count(*) FROM sessions WHERE url=$1`, url).Scan(&n); err != nil {
			t.Fatalf("count sessions: %v", err)
		}
		return n
	}

	// 开关关闭：拒绝 driver=godzilla，不探测、不落库。
	t.Run("flags-off", func(t *testing.T) {
		setGodzillaFlags(t, false, false)
		fake := &fakeGodzillaDriver{}
		installFakeGodzilla(t, fake)
		reg := findSessionTool(t, s, "register_session")
		text := callTextTool(t, reg, `{"driver":"godzilla","url":"`+url+`","password":"s3cretPass","secret_key":"0123456789abcdef"}`)
		if !strings.Contains(text, "未启用") {
			t.Errorf("flags-off error = %q, want 未启用", text)
		}
		if strings.Contains(text, "s3cretPass") || strings.Contains(text, "0123456789abcdef") {
			t.Errorf("flags-off error leaks secret: %q", text)
		}
		fake.mu.Lock()
		calls := fake.probeCalls
		fake.mu.Unlock()
		if calls != 0 {
			t.Errorf("flags-off must not probe, calls=%d", calls)
		}
		if n := countRows(); n != 0 {
			t.Errorf("flags-off created %d session rows", n)
		}
	})

	// 开启后：不支持的 driver、缺 secret_key/password 都拒绝且不落库。
	t.Run("validation", func(t *testing.T) {
		setGodzillaFlags(t, true, true)
		fake := &fakeGodzillaDriver{}
		installFakeGodzilla(t, fake)
		reg := findSessionTool(t, s, "register_session")
		cases := []struct {
			name, input, wantSub string
		}{
			{"other-driver", `{"driver":"ssh","url":"` + url + `","password":"p","secret_key":"k"}`, "不支持的 driver"},
			{"missing-secret-key", `{"driver":"godzilla","url":"` + url + `","password":"p"}`, "secret_key"},
			{"missing-password", `{"driver":"godzilla","url":"` + url + `","secret_key":"0123456789abcdef"}`, "password"},
			{"bad-url", `{"driver":"godzilla","url":"ftp://127.0.0.1/x","password":"p","secret_key":"k"}`, "http/https"},
			{"bad-headers", `{"driver":"godzilla","url":"` + url + `","password":"p","secret_key":"k","headers":{"X-Test":"a\r\nInjected: 1"}}`, "headers"},
			{"bad-timeout", `{"driver":"godzilla","url":"` + url + `","password":"p","secret_key":"k","timeout":0.1}`, "timeout"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				text := callTextTool(t, reg, tc.input)
				if !strings.Contains(text, tc.wantSub) {
					t.Errorf("error %q does not mention %q", text, tc.wantSub)
				}
				if strings.Contains(text, "0123456789abcdef") {
					t.Errorf("error leaks secret: %q", text)
				}
			})
		}
		fake.mu.Lock()
		calls := fake.probeCalls
		fake.mu.Unlock()
		if calls != 0 {
			t.Errorf("validation failures must not probe, calls=%d", calls)
		}
		if n := countRows(); n != 0 {
			t.Errorf("validation failures created %d session rows", n)
		}
	})

	// 官方协议阶段失败：错误带 phase/key 指纹，不登记、不回显密钥。
	t.Run("protocol-failure", func(t *testing.T) {
		setGodzillaFlags(t, true, true)
		fake := &fakeGodzillaDriver{
			probeFn: func(_ context.Context, req godzilla.ProbeRequest) (*godzilla.ProbeResult, error) {
				return &godzilla.ProbeResult{
					OK: false, Status: "protocol_error", Operation: "probe", Phase: "payload_test",
					KeyFingerprint: godzilla.KeyFingerprint(req.SecretKey), Error: "Godzilla 官方协议握手失败：响应未返回有效 sessionId",
				}, nil
			},
		}
		installFakeGodzilla(t, fake)
		reg := findSessionTool(t, s, "register_session")
		text := callTextTool(t, reg, `{"driver":"godzilla","url":"`+url+`","password":"s3cretPass","secret_key":"0123456789abcdef"}`)
		if !strings.Contains(text, "payload_test") || !strings.Contains(text, "83e38ba1b4f61677") {
			t.Errorf("protocol failure error = %q, want phase + key fingerprint", text)
		}
		if strings.Contains(text, "s3cretPass") || strings.Contains(text, "0123456789abcdef") {
			t.Errorf("protocol failure leaks secret: %q", text)
		}
		if n := countRows(); n != 0 {
			t.Errorf("protocol failure created %d session rows", n)
		}
	})

	// 本地/桥错误（如 unsupported_cryptor）：错误带 code/phase，不登记。
	t.Run("bridge-error", func(t *testing.T) {
		setGodzillaFlags(t, true, true)
		fake := &fakeGodzillaDriver{
			probeFn: func(_ context.Context, _ godzilla.ProbeRequest) (*godzilla.ProbeResult, error) {
				return nil, &godzilla.Error{Phase: godzilla.PhaseConfigure, Code: godzilla.CodeUnsupportedCryptor, Message: "gsl5.jar 不支持 cryptor: X", KeyFingerprint: "0123456789abcdef"}
			},
		}
		installFakeGodzilla(t, fake)
		reg := findSessionTool(t, s, "register_session")
		text := callTextTool(t, reg, `{"driver":"godzilla","url":"`+url+`","password":"p","secret_key":"k","cryptor":"X"}`)
		if !strings.Contains(text, "unsupported_cryptor") || !strings.Contains(text, "configure") {
			t.Errorf("bridge error = %q, want code+phase", text)
		}
		if n := countRows(); n != 0 {
			t.Errorf("bridge error created %d session rows", n)
		}
	})

	// payload 家族决定 kind/lang：php 会话落库为 godzilla_php/php。
	t.Run("php-kind", func(t *testing.T) {
		setGodzillaFlags(t, true, true)
		fake := &fakeGodzillaDriver{
			probeFn: func(_ context.Context, req godzilla.ProbeRequest) (*godzilla.ProbeResult, error) {
				return &godzilla.ProbeResult{
					OK: true, Status: "connected", Operation: "probe", Connected: true, Phase: godzilla.PhaseAlive, Alive: true,
					KeyFingerprint: godzilla.KeyFingerprint(req.SecretKey), Payload: "PhpDynamicPayload", Cryptor: "PHP_EVAL_XOR_BASE64", BasicsInfo: "Linux php-host",
				}, nil
			},
		}
		installFakeGodzilla(t, fake)
		reg := findSessionTool(t, s, "register_session")
		text := callTextTool(t, reg, `{"driver":"godzilla","url":"http://127.0.0.1:18083/x.php","password":"s3cretPass","secret_key":"0123456789abcdef","cryptor":"PhpXor"}`)
		var out map[string]any
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("result not JSON: %v (%q)", err, text)
		}
		if out["kind"] != "godzilla_php" || out["lang"] != "php" {
			t.Errorf("php register result = %v", out)
		}
		sid := int64(out["session_id"].(float64))
		t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM sessions WHERE id=$1`, sid) })
		if n := countRows(); n != 0 {
			t.Errorf("php session row for shell.jsp url = %d, want 0", n)
		}
		rec, err := store.Get(context.Background(), sid)
		if err != nil || rec == nil || rec.Kind != "godzilla_php" || rec.Lang != "php" {
			t.Errorf("stored php session = %+v (%v)", rec, err)
		}
	})
}

func TestGodzillaInitSessionsRestoreAndHTTPRegression(t *testing.T) {
	pg := openGodzillaTestDB(t)
	setGodzillaFlags(t, true, true)
	fake := &fakeGodzillaDriver{}
	installFakeGodzilla(t, fake)
	const masterKey = "godzilla-restore-master-key"
	store := db.NewSessionStore(pg, []byte(masterKey))
	s := &Server{m: &Manager{pg: pg}, dataDir: t.TempDir(), jwtKey: []byte(masterKey), ctx: context.Background()}
	if !enableRealGodzillaEnv(t, s) {
		t.Skip("gsl5.jar or JDK17 not available; initSessions Resolve would skip restore")
	}
	ctx := context.Background()
	const gURL = "http://127.0.0.1:18084/godzilla.jsp"
	const hURL = "http://127.0.0.1:18084/plain.php"
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM sessions WHERE url IN ($1,$2)`, gURL, hURL)
	})
	target := godzilla.Target{
		URL: gURL, Password: "s3cretPass", SecretKey: "0123456789abcdef",
		Payload: "JavaDynamicPayload", Cryptor: "JAVA_AES_BASE64", Encoding: "UTF-8",
		TimeoutSeconds: 9, VerifyTLS: boolPtr(true), Protocol: "auto",
	}
	secJSON, _ := json.Marshal(session.GodzillaSecret(target, "jsp"))
	gid, err := store.Create(ctx, &db.SessionRecord{Kind: "godzilla_jsp", URL: gURL, Secret: secJSON, Lang: "jsp", Status: db.SessionAlive})
	if err != nil {
		t.Fatalf("create godzilla row: %v", err)
	}
	hsh, err := session.NewHTTPShell(hURL, "cmd", "php")
	if err != nil {
		t.Fatalf("NewHTTPShell: %v", err)
	}
	hsec, _ := json.Marshal(hsh.Secret())
	hid, err := store.Create(ctx, &db.SessionRecord{Kind: "http_php", URL: hURL, Secret: hsec, Lang: "php", Status: db.SessionAlive})
	if err != nil {
		t.Fatalf("create http row: %v", err)
	}

	s.initSessions()
	if s.sessStore == nil || s.sessReg == nil {
		t.Fatalf("initSessions did not initialize store/registry")
	}
	// 既有 HTTP 会话恢复不回归。
	if got, ok := s.sessReg.Get(hid); !ok {
		t.Errorf("http session %d not restored", hid)
	} else if _, ok := got.(*session.HTTPShell); !ok {
		t.Errorf("http session type = %T", got)
	}
	// Godzilla 会话恢复：kind/lang/payload/cryptor/timeout/TLS/headers 从 secret 还原。
	live, ok := s.sessReg.Get(gid)
	if !ok {
		t.Fatalf("godzilla session %d not restored", gid)
	}
	gsh, ok := live.(*session.GodzillaShell)
	if !ok {
		t.Fatalf("restored type = %T, want *session.GodzillaShell", live)
	}
	if gsh.ID() != gid || gsh.Kind() != "godzilla_jsp" || gsh.Lang() != "jsp" {
		t.Errorf("restored identity = %d %q %q", gsh.ID(), gsh.Kind(), gsh.Lang())
	}
	got := gsh.Target()
	if got.URL != gURL || got.Password != "s3cretPass" || got.SecretKey != "0123456789abcdef" || got.Payload != "JavaDynamicPayload" || got.Cryptor != "JAVA_AES_BASE64" {
		t.Errorf("restored target = %+v", got)
	}
	if got.TimeoutSeconds != 9 || got.VerifyTLS == nil || !*got.VerifyTLS || got.Encoding != "UTF-8" || got.Protocol != "auto" {
		t.Errorf("restored target options = %+v", got)
	}
	// 恢复后的 Test 走注入的 fake bridge（startupProbeStale 同路径）。
	if err := gsh.Test(ctx); err != nil {
		t.Fatalf("restored Test: %v", err)
	}
	fake.mu.Lock()
	if fake.probeCalls != 1 {
		t.Errorf("fake probe calls = %d, want 1", fake.probeCalls)
	}
	if fake.lastProbeReq.URL != gURL || fake.lastProbeReq.Password != "s3cretPass" || fake.lastProbeReq.SecretKey != "0123456789abcdef" {
		t.Errorf("restored probe req = %+v", fake.lastProbeReq)
	}
	if fake.lastProbeReq.TimeoutSeconds != 9 || fake.lastProbeReq.VerifyTLS == nil || !*fake.lastProbeReq.VerifyTLS {
		t.Errorf("restored probe options = timeout %v tls %v", fake.lastProbeReq.TimeoutSeconds, fake.lastProbeReq.VerifyTLS)
	}
	fake.mu.Unlock()
	cleanupSessionRows(t, pg, gid, hid)
}

func TestGodzillaInitSessionsSkipsWhenBridgeUnavailable(t *testing.T) {
	pg := openGodzillaTestDB(t)
	setGodzillaFlags(t, true, true)
	fake := &fakeGodzillaDriver{}
	installFakeGodzilla(t, fake)
	// 明确清掉 jar/JDK 配置，让 initSessions 的 Resolve 失败（cwd=server/ 下无 packaging 回退）。
	t.Setenv("GHOUL_GODZILLA_JAR", "")
	t.Setenv("ARTEX_GODZILLA_JAR", "")
	t.Setenv("GHOUL_JDK17_DIR", "")
	t.Setenv("GHOUL_JAVA_HOME", "")
	const masterKey = "godzilla-unavailable-master-key"
	store := db.NewSessionStore(pg, []byte(masterKey))
	s := &Server{m: &Manager{pg: pg}, dataDir: t.TempDir(), jwtKey: []byte(masterKey), ctx: context.Background()}
	ctx := context.Background()
	const url = "http://127.0.0.1:18085/godzilla.jsp"
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM sessions WHERE url=$1`, url) })
	target := godzilla.Target{URL: url, Password: "s3cretPass", SecretKey: "0123456789abcdef", Payload: "JavaDynamicPayload", Cryptor: "JAVA_AES_BASE64", Encoding: "UTF-8", TimeoutSeconds: 10, VerifyTLS: boolPtr(true)}
	secJSON, _ := json.Marshal(session.GodzillaSecret(target, "jsp"))
	gid, err := store.Create(ctx, &db.SessionRecord{Kind: "godzilla_jsp", URL: url, Secret: secJSON, Lang: "jsp", Status: db.SessionAlive})
	if err != nil {
		t.Fatalf("create row: %v", err)
	}
	s.initSessions()
	if _, ok := s.sessReg.Get(gid); ok {
		t.Errorf("godzilla session should not be restored while the bridge is unavailable")
	}
	// 未恢复不能被 startupProbeStale 误标 dead：DB 仍 alive。
	rec, err := store.Get(ctx, gid)
	if err != nil || rec == nil {
		t.Fatalf("store.Get: %v", err)
	}
	if rec.Status != db.SessionAlive {
		t.Errorf("status = %q, want alive (bridge unavailable is not a dead target)", rec.Status)
	}
	fake.mu.Lock()
	if fake.probeCalls != 0 {
		t.Errorf("bridge unavailable must not probe, calls=%d", fake.probeCalls)
	}
	fake.mu.Unlock()
	cleanupSessionRows(t, pg, gid)
}

func TestGodzillaStartupProbeStaleUsesTest(t *testing.T) {
	pg := openGodzillaTestDB(t)
	setGodzillaFlags(t, true, true)
	fake := &fakeGodzillaDriver{
		probeFn: func(_ context.Context, req godzilla.ProbeRequest) (*godzilla.ProbeResult, error) {
			return &godzilla.ProbeResult{
				OK: false, Status: "protocol_error", Operation: "probe", Phase: "payload_test",
				KeyFingerprint: godzilla.KeyFingerprint(req.SecretKey), Error: "Godzilla 官方协议握手失败",
			}, nil
		},
	}
	installFakeGodzilla(t, fake)
	const masterKey = "godzilla-stale-master-key"
	store := db.NewSessionStore(pg, []byte(masterKey))
	s := &Server{m: &Manager{pg: pg}, dataDir: t.TempDir(), jwtKey: []byte(masterKey), ctx: context.Background()}
	if !enableRealGodzillaEnv(t, s) {
		t.Skip("gsl5.jar or JDK17 not available; initSessions Resolve would skip restore")
	}
	ctx := context.Background()
	const url = "http://127.0.0.1:18086/stale.jsp"
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM sessions WHERE url=$1`, url) })
	target := godzilla.Target{URL: url, Password: "s3cretPass", SecretKey: "0123456789abcdef", Payload: "JavaDynamicPayload", Cryptor: "JAVA_AES_BASE64", Encoding: "UTF-8", TimeoutSeconds: 10, VerifyTLS: boolPtr(true)}
	secJSON, _ := json.Marshal(session.GodzillaSecret(target, "jsp"))
	gid, err := store.Create(ctx, &db.SessionRecord{Kind: "godzilla_jsp", URL: url, Secret: secJSON, Lang: "jsp", Status: db.SessionAlive})
	if err != nil {
		t.Fatalf("create row: %v", err)
	}
	// 把 last_beat 拨到 48h 前，使其进入 startupProbeStale 的陈旧探活范围。
	if _, err := pg.Exec(`UPDATE sessions SET last_beat = now() - interval '48 hours' WHERE id=$1`, gid); err != nil {
		t.Fatalf("age session: %v", err)
	}
	s.initSessions()
	// 异步探活：fake Probe 返回 payload_test 失败 -> 应诚实标 dead。
	deadline := time.Now().Add(8 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		rec, gerr := store.Get(ctx, gid)
		if gerr == nil && rec != nil {
			status = rec.Status
			if status == db.SessionDead {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if status != db.SessionDead {
		t.Fatalf("stale godzilla session status = %q, want dead after failed startup Test", status)
	}
	fake.mu.Lock()
	calls := fake.probeCalls
	fake.mu.Unlock()
	if calls == 0 {
		t.Errorf("startupProbeStale did not call Test/probe")
	}
	cleanupSessionRows(t, pg, gid)
}

func TestGodzillaSeedSessionToolsMergesOldRegisterSchema(t *testing.T) {
	pg := openGodzillaTestDB(t)
	setGodzillaFlags(t, true, true)
	const key = "register_session"
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM tools WHERE key=$1`, key) })
	// 先清掉可能的旧行，再种一条「历史版本」：只有 4 个旧参数 + 用户自定义描述/绑定。
	if _, err := pg.Exec(`DELETE FROM tools WHERE key=$1`, key); err != nil {
		t.Fatalf("delete old tool row: %v", err)
	}
	oldSchema := `{"type":"object","properties":{"url":{"type":"string","description":"old url"},"password":{"type":"string"},"lang":{"type":"string"},"secret":{"type":"string"}},"required":["url"]}`
	if err := pg.SeedTool(key, "历史版本的 register_session 描述", json.RawMessage(oldSchema), json.RawMessage(`["worker"]`)); err != nil {
		t.Fatalf("seed old row: %v", err)
	}
	s := &Server{m: &Manager{pg: pg}, sessStore: db.NewSessionStore(pg, []byte("seed-merge-test-key")), sessReg: session.NewRegistry(), dataDir: t.TempDir(), ctx: context.Background()}
	s.seedSessionTools()
	row, err := pg.GetTool(key)
	if err != nil || row == nil {
		t.Fatalf("get register_session: %v", err)
	}
	var schema map[string]any
	if err := json.Unmarshal(row.Schema, &schema); err != nil {
		t.Fatalf("schema JSON: %v", err)
	}
	props, _ := schema["properties"].(map[string]any)
	for _, want := range []string{"driver", "secret_key", "payload", "cryptor", "encoding", "headers", "timeout", "tls_verify"} {
		if _, ok := props[want]; !ok {
			t.Errorf("merged register_session schema missing %q", want)
		}
	}
	// 用户已有属性/描述不能被覆盖；旧 required 保留。
	if oldURL, _ := props["url"].(map[string]any); oldURL["description"] != "old url" {
		t.Errorf("existing property was overwritten: %#v", props["url"])
	}
	if !strings.HasPrefix(row.Description, "历史版本的 register_session 描述") {
		t.Errorf("user description was overwritten: %q", row.Description)
	}
	if !strings.Contains(row.Description, "driver=godzilla") {
		t.Errorf("description hint not appended: %q", row.Description)
	}
	if req, _ := schema["required"].([]any); len(req) != 1 || req[0] != "url" {
		t.Errorf("required changed: %v", schema["required"])
	}
	if len(row.Agents) != 1 || row.Agents[0] != "worker" {
		t.Errorf("agent bindings changed: %v", row.Agents)
	}
	// webshell_godzilla 被 seed 并默认绑 worker。
	gtool, gerr := pg.GetTool("webshell_godzilla")
	if gerr != nil || gtool == nil {
		t.Fatalf("webshell_godzilla not seeded: %v", gerr)
	}
	if len(gtool.Agents) != 1 || gtool.Agents[0] != "worker" {
		t.Errorf("webshell_godzilla bindings = %v, want [worker]", gtool.Agents)
	}
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM tools WHERE key=$1`, "webshell_godzilla") })

	// 二次调用幂等：描述只追加一次、schema 不重复变化。
	before := row.Description
	s.seedSessionTools()
	row2, _ := pg.GetTool(key)
	if row2 == nil || row2.Description != before {
		t.Errorf("seed merge is not idempotent: %q -> %q", before, row2.Description)
	}

	// 开关关闭时 seedSessionTools 不 seed Godzilla 工具/参数。
	setGodzillaFlags(t, false, false)
	if _, err := pg.Exec(`DELETE FROM tools WHERE key=$1`, "webshell_godzilla"); err != nil {
		t.Fatalf("cleanup webshell_godzilla: %v", err)
	}
	s.seedSessionTools()
	if t2, _ := pg.GetTool("webshell_godzilla"); t2 != nil {
		t.Errorf("flags-off seedSessionTools must not seed webshell_godzilla")
	}
}

// boolPtr / httptestGarbageServer are tiny local helpers (kept here to avoid
// coupling with other test files).
func boolPtr(v bool) *bool { return &v }

// TestGodzillaPlannerInterceptPattern 校验 planner 工具拦截规则名称对齐：
// 旧 godzilla/shell_test 举例被实际工具名 webshell_godzilla/register_session 覆盖，
// 同时保留外部 MCP WebShell/远程命令拦截，且不再命中无关工具。
func TestGodzillaPlannerInterceptPattern(t *testing.T) {
	if plannerMCPRuleName == legacyPlannerMCPRuleName {
		t.Fatalf("planner MCP rule name was not aligned")
	}
	if plannerMCPPattern == legacyPlannerMCPPattern {
		t.Fatalf("planner MCP pattern was not aligned to actual tool names")
	}
	if !strings.Contains(plannerMCPPattern, "webshell_godzilla") || !strings.Contains(plannerMCPPattern, "register_session") {
		t.Errorf("planner MCP pattern should name actual tools: %s", plannerMCPPattern)
	}
	if !strings.Contains(plannerMCPMessage, "webshell_godzilla") || !strings.Contains(plannerMCPMessage, "register_session") {
		t.Errorf("planner MCP message should name actual tools: %s", plannerMCPMessage)
	}
	if !strings.Contains(plannerMCPMessage, plannerWorkerGuidance) {
		t.Errorf("planner MCP message should keep the worker guidance suffix")
	}
	re, err := regexp.Compile(plannerMCPPattern)
	if err != nil {
		t.Fatalf("plannerMCPPattern does not compile: %v", err)
	}
	if _, err := regexp.Compile(legacyPlannerMCPPattern); err != nil {
		t.Fatalf("legacyPlannerMCPPattern does not compile: %v", err)
	}
	for _, name := range []string{
		"webshell_godzilla", "register_session", "WEBSHELL_GODZILLA",
		"mcp__godzilla__exec", "mcp__antsword__shell_test", "mcp__x__webshell_exec",
	} {
		if !re.MatchString(name) {
			t.Errorf("planner tool intercept should match %q", name)
		}
	}
	for _, name := range []string{
		"session_exec", "session_read", "generate_webshell", "webshell_godzilla_list",
		"register_session_extra", "mcp__x__list_files", "Bash", "WebFetch",
	} {
		if re.MatchString(name) {
			t.Errorf("planner tool intercept should not match %q", name)
		}
	}
}

// httptestGarbageServer serves a plain non-Godzilla 200 response so the official
// protocol handshake fails at payload_test (loopback fixture only).
func httptestGarbageServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("this is not a godzilla response"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
