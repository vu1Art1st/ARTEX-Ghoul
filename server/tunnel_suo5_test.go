package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/session"
)

// writeTestExec creates a tiny executable file at dir/name.
func writeTestExec(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// withTunnelSuo5EnvClean clears the suo5 resolution env vars and DB settings for
// the duration of a test so each resolver case starts from a known state.
func withTunnelSuo5EnvClean(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"GHOUL_SUO5_PATH", "ARTEX_SUO5_PATH",
		"GHOUL_SUO5_PAYLOADS_DIR", "ARTEX_SUO5_PAYLOADS_DIR",
		"GHOUL_AGENT_TOOL_REGISTRY", "ARTEX_AGENT_TOOL_REGISTRY",
		"GHOUL_TUNNEL_ALLOW_PROXY", "ARTEX_TUNNEL_ALLOW_PROXY",
		"GHOUL_TOOLS_DIR", "ARTEX_TOOLS_DIR",
	} {
		t.Setenv(k, "")
	}
}

func TestSuo5ResolverPathPriority(t *testing.T) {
	dataDir := t.TempDir()
	catalog := writeTestExec(t, filepath.Join(dataDir, "tools"), "suo5")
	explicitDir := t.TempDir()
	explicit := writeTestExec(t, explicitDir, "suo5-explicit")
	registryDir := t.TempDir()
	registry := writeTestExec(t, registryDir, "suo5-registry")
	missing := filepath.Join(t.TempDir(), "missing")

	// 1) 显式 > 注册表 > catalog。
	p, src, ex, x := resolveSuo5Path(explicit, registry, dataDir, "amd64")
	if p != explicit || src != suo5SourceExplicit || !ex || !x {
		t.Errorf("显式应胜出: p=%q src=%q ex=%v x=%v", p, src, ex, x)
	}
	// 2) 显式缺失也原样返回并标 exists=false，不静默回退。
	p, src, ex, x = resolveSuo5Path(missing, registry, dataDir, "amd64")
	if p != missing || src != suo5SourceExplicit || ex || x {
		t.Errorf("显式缺失应不回退: p=%q src=%q ex=%v x=%v", p, src, ex, x)
	}
	// 3) 显式空 → 注册表胜出。
	p, src, ex, x = resolveSuo5Path("", registry, dataDir, "amd64")
	if p != registry || src != suo5SourceRegistry || !ex || !x {
		t.Errorf("注册表应胜出: p=%q src=%q ex=%v x=%v", p, src, ex, x)
	}
	// 4) 注册表指向不存在的文件 → 回退 catalog。
	p, src, ex, x = resolveSuo5Path("", missing, dataDir, "amd64")
	if p != catalog || src != suo5SourceCatalog || !ex || !x {
		t.Errorf("注册表无效应回退 catalog: p=%q src=%q ex=%v x=%v", p, src, ex, x)
	}
	// 5) 无显式/注册表 → dataDir/tools/suo5 视为 catalog 安装。
	p, src, ex, x = resolveSuo5Path("", "", dataDir, "amd64")
	if p != catalog || src != suo5SourceCatalog || !ex || !x {
		t.Errorf("catalog 安装: p=%q src=%q ex=%v x=%v", p, src, ex, x)
	}
	// 6) 仅存在带平台后缀的 release 产物名。
	armDir := t.TempDir()
	armBin := writeTestExec(t, filepath.Join(armDir, "tools"), "suo5-linux-arm64")
	p, src, ex, _ = resolveSuo5Path("", "", armDir, "arm64")
	if p != armBin || src != suo5SourceCatalog || !ex {
		t.Errorf("arm64 后缀兜底: p=%q src=%q ex=%v", p, src, ex)
	}
	// 7) 仅存在源码构建 wrapper <dataDir>/tools/bin/suo5。
	binDir := t.TempDir()
	binBin := writeTestExec(t, filepath.Join(binDir, "tools", "bin"), "suo5")
	p, src, _, _ = resolveSuo5Path("", "", binDir, "amd64")
	if p != binBin || src != suo5SourceCatalog {
		t.Errorf("tools/bin wrapper 兜底: p=%q src=%q", p, src)
	}
	// 8) 全部缺失 → 默认路径 + source=default + exists=false。
	emptyDir := t.TempDir()
	wantDef := filepath.Join(emptyDir, "tools", "suo5")
	p, src, ex, x = resolveSuo5Path("", "", emptyDir, "amd64")
	if p != wantDef || src != suo5SourceDefault || ex || x {
		t.Errorf("默认路径: p=%q src=%q ex=%v x=%v", p, src, ex, x)
	}
	// 9) 非可执行文件仍返回 exists=true/executable=false（由 server 层拒绝）。
	nonExec := filepath.Join(t.TempDir(), "suo5-noexec")
	if err := os.WriteFile(nonExec, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, src, ex, x = resolveSuo5Path(nonExec, "", emptyDir, "amd64")
	if p != nonExec || src != suo5SourceExplicit || !ex || x {
		t.Errorf("非可执行显式路径: p=%q src=%q ex=%v x=%v", p, src, ex, x)
	}
}

func TestSuo5ResolverPayloadsPriority(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()
	dataPayloads := filepath.Join(dataDir, "tools", "suo5-payloads")
	if err := os.MkdirAll(dataPayloads, 0o755); err != nil {
		t.Fatal(err)
	}
	pkgPayloads := filepath.Join(cwd, "packaging", "suo5-payloads")
	if err := os.MkdirAll(pkgPayloads, 0o755); err != nil {
		t.Fatal(err)
	}
	explicitDir := t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing")

	// 1) 显式存在 → 胜出。
	got, src, ex := resolveSuo5PayloadsDir(explicitDir, dataDir, cwd)
	if got != explicitDir || src != suo5SourceExplicit || !ex {
		t.Errorf("显式胜出: %q %q %v", got, src, ex)
	}
	// 2) 显式缺失 → 原样返回且 exists=false，不回退。
	got, src, ex = resolveSuo5PayloadsDir(missing, dataDir, cwd)
	if got != missing || src != suo5SourceExplicit || ex {
		t.Errorf("显式缺失不回退: %q %q %v", got, src, ex)
	}
	// 3) dataDir/tools/suo5-payloads 存在 → data。
	got, src, ex = resolveSuo5PayloadsDir("", dataDir, cwd)
	if got != dataPayloads || src != suo5SourceDataDir || !ex {
		t.Errorf("data 目录: %q %q %v", got, src, ex)
	}
	// 4) data 目录缺 → 回退 cwd/packaging/suo5-payloads（绝对路径）。
	emptyData := t.TempDir()
	got, src, ex = resolveSuo5PayloadsDir("", emptyData, cwd)
	wantPkg, _ := filepath.Abs(pkgPayloads)
	if got != wantPkg || src != suo5SourcePackaging || !ex {
		t.Errorf("packaging 兜底: got=%q want=%q src=%q ex=%v", got, wantPkg, src, ex)
	}
	// 5) 全缺 → 默认路径 + exists=false。
	emptyCwd := t.TempDir()
	wantDef := filepath.Join(emptyData, "tools", "suo5-payloads")
	got, src, ex = resolveSuo5PayloadsDir("", emptyData, emptyCwd)
	if got != wantDef || src != suo5SourceDefault || ex {
		t.Errorf("默认: got=%q want=%q src=%q ex=%v", got, wantDef, src, ex)
	}
	// 6) dataDir 为空字符串时回退 "data" 前缀。
	got, _, _ = resolveSuo5PayloadsDir("", "", emptyCwd)
	if got != filepath.Join("data", "tools", "suo5-payloads") {
		t.Errorf("空 dataDir: got=%q", got)
	}
}

func TestSuo5ResolverServerEnvAndPayloads(t *testing.T) {
	withTunnelSuo5EnvClean(t)
	dataDir := t.TempDir()
	catalog := writeTestExec(t, filepath.Join(dataDir, "tools"), "suo5")
	payloadDir := filepath.Join(dataDir, "tools", "suo5-payloads")
	if err := os.MkdirAll(payloadDir, 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Server{dataDir: dataDir}
	res := s.resolveSuo5(context.Background(), dataDir)
	if res.Path != catalog || res.PathSource != suo5SourceCatalog || !res.PathExists || !res.PathExecutable {
		t.Errorf("catalog 解析: %+v", res)
	}
	if res.PayloadsDir != payloadDir || res.PayloadsSource != suo5SourceDataDir || !res.PayloadsExists {
		t.Errorf("data payload 解析: %+v", res)
	}
	// env 显式覆盖优先于 catalog/data 目录。
	expBin := writeTestExec(t, t.TempDir(), "suo5-env")
	expPayloads := t.TempDir()
	t.Setenv("GHOUL_SUO5_PATH", expBin)
	t.Setenv("GHOUL_SUO5_PAYLOADS_DIR", expPayloads)
	res = s.resolveSuo5(context.Background(), dataDir)
	if res.Path != expBin || res.PathSource != suo5SourceExplicit || !res.PathExists {
		t.Errorf("env 显式二进制未优先: %+v", res)
	}
	if res.PayloadsDir != expPayloads || res.PayloadsSource != suo5SourceExplicit || !res.PayloadsExists {
		t.Errorf("env 显式模板目录未优先: %+v", res)
	}
	// 旧 ARTEX_* 名也生效（GHOUL_* 为空时）。
	t.Setenv("GHOUL_SUO5_PATH", "")
	legacyBin := writeTestExec(t, t.TempDir(), "suo5-legacy")
	t.Setenv("ARTEX_SUO5_PATH", legacyBin)
	res = s.resolveSuo5(context.Background(), dataDir)
	if res.Path != legacyBin || res.PathSource != suo5SourceExplicit {
		t.Errorf("ARTEX_SUO5_PATH 兼容失效: %+v", res)
	}
}

func TestSuo5ResolverRegistryAndSettingsPriority(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	withTunnelSuo5EnvClean(t)
	const cleanupSQL = "DELETE FROM agent_tool_registry WHERE name='suo5'"
	_, _ = d.Exec(cleanupSQL)
	t.Cleanup(func() { _, _ = d.Exec(cleanupSQL) })
	t.Cleanup(func() { _, _ = d.Exec("DELETE FROM settings WHERE key=$1", settingSuo5Path) })

	dataDir := t.TempDir()
	_ = writeTestExec(t, filepath.Join(dataDir, "tools"), "suo5") // catalog 安装
	registryBin := writeTestExec(t, t.TempDir(), "suo5-registry")
	if _, err := d.UpsertAgentTool(context.Background(), db.AgentTool{
		Scope: "global", Name: "suo5", Command: registryBin,
		Enabled: true, Status: "verified",
	}); err != nil {
		t.Fatalf("UpsertAgentTool: %v", err)
	}
	s := &Server{dataDir: dataDir, m: &Manager{pg: d}}
	// 注册表开关关闭 → 忽略注册表，落到 catalog。
	res := s.resolveSuo5(context.Background(), dataDir)
	if res.PathSource != suo5SourceCatalog {
		t.Errorf("注册表关闭时应落到 catalog: %+v", res)
	}
	// 注册表开启 → registry 优先于 catalog。
	t.Setenv("GHOUL_AGENT_TOOL_REGISTRY", "on")
	res = s.resolveSuo5(context.Background(), dataDir)
	if res.Path != registryBin || res.PathSource != suo5SourceRegistry || !res.PathExists || !res.PathExecutable {
		t.Errorf("注册表应优先于 catalog: %+v", res)
	}
	// 显式 env 仍高于注册表。
	explicitBin := writeTestExec(t, t.TempDir(), "suo5-explicit")
	t.Setenv("GHOUL_SUO5_PATH", explicitBin)
	res = s.resolveSuo5(context.Background(), dataDir)
	if res.Path != explicitBin || res.PathSource != suo5SourceExplicit {
		t.Errorf("显式 env 应高于注册表: %+v", res)
	}
	// 页面设置（DB settings）在 env 为空时生效，且高于注册表。
	t.Setenv("GHOUL_SUO5_PATH", "")
	settingBin := writeTestExec(t, t.TempDir(), "suo5-setting")
	if err := d.SetSetting(settingSuo5Path, settingBin); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	res = s.resolveSuo5(context.Background(), dataDir)
	if res.Path != settingBin || res.PathSource != suo5SourceExplicit {
		t.Errorf("DB setting 应高于注册表: %+v", res)
	}
	// 清掉设置、删注册表 → catalog。
	_, _ = d.Exec("DELETE FROM settings WHERE key=$1", settingSuo5Path)
	_, _ = d.Exec(cleanupSQL)
	res = s.resolveSuo5(context.Background(), dataDir)
	if res.PathSource != suo5SourceCatalog {
		t.Errorf("删除注册表/设置后应落到 catalog: %+v", res)
	}
}

func TestSuo5TunnelHelpTool(t *testing.T) {
	withTunnelSuo5EnvClean(t)
	dataDir := t.TempDir()
	bin := writeTestExec(t, filepath.Join(dataDir, "tools"), "suo5")
	payloadDir := filepath.Join(dataDir, "tools", "suo5-payloads")
	if err := os.MkdirAll(payloadDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"suo5.jsp", "suo5.php", "suo5.aspx", "suo5.js", "LICENSE", "SOURCE.md"} {
		if err := os.WriteFile(filepath.Join(payloadDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{dataDir: dataDir}
	tool := s.tunnelHelpTool()
	if tool.Name() != "tunnel_help" {
		t.Fatalf("tool name = %q", tool.Name())
	}
	res, err := tool.Call(context.Background(), json.RawMessage("{}"), nil)
	if err != nil || res.IsError {
		t.Fatalf("tunnel_help call: err=%v res=%q", err, res.Flatten())
	}
	text := res.Flatten()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("tunnel_help output not JSON: %v (%q)", err, text)
	}
	if out["suo5_path"] != bin || out["suo5_exists"] != true || out["suo5_executable"] != true || out["suo5_source"] != suo5SourceCatalog {
		t.Errorf("suo5 resolution fields: %v", out)
	}
	if out["payloads_dir"] != payloadDir || out["payloads_exists"] != true || out["payloads_source"] != suo5SourceDataDir {
		t.Errorf("payloads resolution fields: %v", out)
	}
	files, _ := out["payload_files"].([]any)
	gotFiles := make([]string, 0, len(files))
	for _, f := range files {
		gotFiles = append(gotFiles, f.(string))
	}
	wantFiles := []string{"LICENSE", "SOURCE.md", "suo5.aspx", "suo5.js", "suo5.jsp", "suo5.php"}
	if strings.Join(gotFiles, ",") != strings.Join(wantFiles, ",") {
		t.Errorf("payload_files = %v, want %v", gotFiles, wantFiles)
	}
	if out["allow_proxy"] != false {
		t.Errorf("allow_proxy default = %v, want false", out["allow_proxy"])
	}
	// 参数说明必须覆盖 tunnel_deploy 的全部 schema 属性，且有描述。
	params, _ := out["params"].(map[string]any)
	if len(params) == 0 {
		t.Fatalf("params missing: %v", out)
	}
	props, _ := s.tunnelDeployTool().InputSchema()["properties"].(map[string]any)
	for name := range props {
		p, ok := params[name].(map[string]any)
		if !ok {
			t.Errorf("help params missing schema property %q", name)
			continue
		}
		if desc, _ := p["description"].(string); strings.TrimSpace(desc) == "" {
			t.Errorf("help param %q has no description", name)
		}
	}
	for name := range params {
		if _, ok := props[name]; !ok {
			t.Errorf("help param %q not in tunnel_deploy schema", name)
		}
	}
	// 默认值 & suo5-only 标注。
	for name, want := range map[string]any{"timeout": float64(5), "retry": float64(1), "mode": "auto", "method": "POST"} {
		p, _ := params[name].(map[string]any)
		if p["default"] != want {
			t.Errorf("param %s default = %v, want %v", name, p["default"], want)
		}
	}
	if p, _ := params["proxy"].(map[string]any); p["suo5_only"] != true {
		t.Errorf("proxy should be marked suo5_only: %v", p)
	}
	// 不泄露认证：帮助正文不含 auth/auth_pass/socks_url 等敏感键或口令。
	lower := strings.ToLower(text)
	for _, forbidden := range []string{"auth", "socks_url", "password", "deadbeef"} {
		if strings.Contains(lower, forbidden) {
			t.Errorf("tunnel_help output must not contain %q: %s", forbidden, text)
		}
	}
	// allow_proxy 随开关变化。
	t.Setenv("GHOUL_TUNNEL_ALLOW_PROXY", "on")
	out2 := s.tunnelHelpPayload(context.Background())
	if out2["allow_proxy"] != true {
		t.Errorf("allow_proxy with env on = %v, want true", out2["allow_proxy"])
	}
	// 缺失二进制/模板时如实报告 exists=false。
	emptyDir := t.TempDir()
	s2 := &Server{dataDir: emptyDir}
	res2 := s2.tunnelHelpPayload(context.Background())
	if res2["suo5_exists"] != false || res2["suo5_source"] != suo5SourceDefault {
		t.Errorf("missing binary should report exists=false/default: %v", res2)
	}
	if res2["payloads_exists"] != false || res2["suo5_path"] != filepath.Join(emptyDir, "tools", "suo5") {
		t.Errorf("missing payloads should report exists=false: %v", res2)
	}
}

func TestSuo5TunnelDeployProxyGateAndArgs(t *testing.T) {
	withTunnelSuo5EnvClean(t)
	s := &Server{sessReg: session.NewRegistry()}
	tool := s.tunnelDeployTool()
	call := func(in string) string {
		t.Helper()
		res, err := tool.Call(context.Background(), json.RawMessage(in), nil)
		if err != nil {
			t.Fatalf("tool call error: %v", err)
		}
		if !res.IsError {
			t.Fatalf("expected error result, got: %s", res.Flatten())
		}
		return res.Flatten()
	}
	// proxy 默认关闭：在会话查找之前即被拒绝。
	msg := call(`{"session_id":1,"kind":"socks","adapter":"suo5","proxy":"http://127.0.0.1:8080"}`)
	if !strings.Contains(msg, "proxy 参数被禁用") || !strings.Contains(msg, "GHOUL_TUNNEL_ALLOW_PROXY") {
		t.Errorf("proxy gate message = %q", msg)
	}
	// 开启后门控放行，继续走到会话查找（证明不是被 proxy 门拦下）。
	t.Setenv("GHOUL_TUNNEL_ALLOW_PROXY", "on")
	msg = call(`{"session_id":1,"kind":"socks","adapter":"suo5","proxy":"http://127.0.0.1:8080"}`)
	if strings.Contains(msg, "proxy 参数被禁用") {
		t.Errorf("proxy gate should pass when enabled: %q", msg)
	}
	if !strings.Contains(msg, "session 1 不存在") {
		t.Errorf("expected to reach session lookup, got %q", msg)
	}
	// 非 suo5 适配器传 suo5 专属参数：明确报错而不是静默忽略。
	t.Setenv("GHOUL_TUNNEL_ALLOW_PROXY", "")
	t.Setenv("GHOUL_CALLBACK_ADDR", "127.0.0.1:20000")
	s.sessReg.Add(&tunnelStubSession{id: 1, kind: "http_jsp"})
	msg = call(`{"session_id":1,"kind":"socks","adapter":"chisel","timeout":5}`)
	if !strings.Contains(msg, "仅适用于 adapter=suo5") || !strings.Contains(msg, "chisel") {
		t.Errorf("suo5-only params on chisel should error: %q", msg)
	}
	// 参数类型错误：明确报解析失败，而不是静默用默认值。
	msg = call(`{"session_id":1,"kind":"socks","adapter":"suo5","timeout":"abc"}`)
	if !strings.Contains(msg, "参数解析失败") {
		t.Errorf("bad timeout type should fail parse: %q", msg)
	}
}

func TestSuo5HeaderArgParsing(t *testing.T) {
	// 对象
	m, raw, err := parseTunnelHeadersArg(json.RawMessage(`{"Cookie":"sid=abc","X-A":"1"}`))
	if err != nil || len(m) != 2 || raw != "" || m["Cookie"] != "sid=abc" {
		t.Errorf("object headers: m=%v raw=%q err=%v", m, raw, err)
	}
	// 字符串
	m, raw, err = parseTunnelHeadersArg(json.RawMessage(`"Cookie: sid=abc"`))
	if err != nil || m != nil || raw != "Cookie: sid=abc" {
		t.Errorf("string headers: m=%v raw=%q err=%v", m, raw, err)
	}
	// 数组 → JSON 字符串数组
	m, raw, err = parseTunnelHeadersArg(json.RawMessage(`["A: 1","B: 2"]`))
	if err != nil || m != nil || !strings.HasPrefix(raw, "[") {
		t.Errorf("array headers: m=%v raw=%q err=%v", m, raw, err)
	}
	// 空值
	for _, in := range []string{"", "null", "{}", "[]"} {
		m, raw, err = parseTunnelHeadersArg(json.RawMessage(in))
		if err != nil || m != nil || raw != "" {
			t.Errorf("empty headers %q: m=%v raw=%q err=%v", in, m, raw, err)
		}
	}
	// 非法形态
	for _, in := range []string{`{"A":1}`, "123", "true", `[1,2]`} {
		if _, _, err := parseTunnelHeadersArg(json.RawMessage(in)); err == nil {
			t.Errorf("headers %s should error", in)
		}
	}
	// suo5OnlySet：headers 空形态不算传参；非空对象/字符串算。
	if (&tunnelDeployArgs{}).suo5OnlySet() {
		t.Error("empty args should not report suo5-only")
	}
	for _, raw := range []string{`{}`, `[]`, "null", ""} {
		if (&tunnelDeployArgs{Headers: json.RawMessage(raw)}).suo5OnlySet() {
			t.Errorf("headers %q should not report suo5-only", raw)
		}
	}
	for _, raw := range []string{`{"A":"1"}`, `["A: 1"]`, `"A: 1"`} {
		if !(&tunnelDeployArgs{Headers: json.RawMessage(raw)}).suo5OnlySet() {
			t.Errorf("headers %q should report suo5-only", raw)
		}
	}
	zero := 0
	if !(&tunnelDeployArgs{Retry: &zero}).suo5OnlySet() {
		t.Error("explicit retry=0 should count as suo5-only")
	}
}

// tunnelStubSession is a do-nothing session.Session for server-side tool argument
// tests that only need lookupSession to succeed.
type tunnelStubSession struct {
	id   int64
	kind string
}

func (s *tunnelStubSession) ID() int64                   { return s.id }
func (s *tunnelStubSession) Kind() string                { return s.kind }
func (s *tunnelStubSession) Test(context.Context) error  { return nil }
func (s *tunnelStubSession) Close(context.Context) error { return nil }
func (s *tunnelStubSession) ReadFile(context.Context, string) ([]byte, error) {
	return nil, os.ErrNotExist
}
func (s *tunnelStubSession) WriteFile(context.Context, string, []byte) error { return nil }
func (s *tunnelStubSession) Exec(context.Context, string, time.Duration) (string, string, error) {
	return "", "", nil
}

func TestSuo5InitTunnelsUsesResolverAndSeeds(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	withTunnelSuo5EnvClean(t)
	const delTools = "DELETE FROM tools WHERE key IN ('tunnel_probe','tunnel_deploy','tunnel_list','tunnel_teardown','tunnel_help')"
	_, _ = d.Exec(delTools)
	t.Cleanup(func() { _, _ = d.Exec(delTools) })

	dataDir := t.TempDir()
	payloadDir := filepath.Join(dataDir, "tools", "suo5-payloads")
	if err := os.MkdirAll(payloadDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 只有 env 显式路径（不在 dataDir/tools/suo5），验证 initTunnels 不再只认 env
	// 与默认路径，而是走 s.resolveSuo5（此处 env 显式胜过缺失的 catalog 默认）。
	envBin := writeTestExec(t, t.TempDir(), "suo5-env")
	t.Setenv("GHOUL_SUO5_PATH", envBin)
	t.Setenv("GHOUL_CALLBACK_ADDR", "127.0.0.1:20000")
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{ctx: ctx, dataDir: dataDir, m: &Manager{pg: d}, sessReg: session.NewRegistry()}
	s.initTunnels(dataDir)
	if s.tunnels == nil {
		t.Fatal("initTunnels returned without a manager")
	}
	t.Cleanup(cancel)
	if got := s.tunnels.Suo5Path(); got != envBin {
		t.Errorf("manager suo5 path = %q, want env %q", got, envBin)
	}
	if got := s.tunnels.Suo5PayloadsDir(); got != payloadDir {
		t.Errorf("manager suo5 payloads = %q, want %q", got, payloadDir)
	}
	tools := s.tunnelTools()
	if len(tools) != 5 {
		t.Fatalf("tunnelTools count = %d, want 5", len(tools))
	}
	names := []string{}
	for _, tl := range tools {
		names = append(names, tl.Name())
	}
	if strings.Join(names, ",") != "tunnel_probe,tunnel_deploy,tunnel_list,tunnel_teardown,tunnel_help" {
		t.Errorf("tunnel tool names = %v", names)
	}
	// 再在脚本入口直接调用 seedTunnelTools（避免需要完整 server 启动）：验证只读
	// tunnel_help 绑 worker/planner/mainagent/auto，其余四个仍只绑 worker；重复
	// seed 幂等、不报错。
	s.seedTunnelTools()
	s.seedTunnelTools()
	rows, err := d.Query("SELECT key, agents FROM tools WHERE key LIKE 'tunnel_%'")
	if err != nil {
		t.Fatalf("query tools: %v", err)
	}
	defer rows.Close()
	agentsByTool := map[string][]string{}
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			t.Fatal(err)
		}
		var agents []string
		if err := json.Unmarshal(raw, &agents); err != nil {
			t.Fatalf("agents for %s: %v (%s)", key, err, raw)
		}
		agentsByTool[key] = agents
	}
	if len(agentsByTool) != 5 {
		t.Fatalf("seeded tunnel tools = %d, want 5: %v", len(agentsByTool), agentsByTool)
	}
	wantHelp := []string{"worker", "planner", "mainagent", "auto"}
	if strings.Join(agentsByTool["tunnel_help"], ",") != strings.Join(wantHelp, ",") {
		t.Errorf("tunnel_help bindings = %v, want %v", agentsByTool["tunnel_help"], wantHelp)
	}
	for _, key := range []string{"tunnel_probe", "tunnel_deploy", "tunnel_list", "tunnel_teardown"} {
		if len(agentsByTool[key]) != 1 || agentsByTool[key][0] != "worker" {
			t.Errorf("%s bindings = %v, want [worker] (unchanged)", key, agentsByTool[key])
		}
	}
}
