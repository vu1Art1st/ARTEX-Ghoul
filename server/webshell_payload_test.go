package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/payloadfactory"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// clearPayloadEnv removes every Sophon webshell/payload switch so each test
// starts from the documented defaults (all off). t.Setenv restores afterwards.
func clearPayloadEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GHOUL_WEBSHELL_ENABLED", "ARTEX_WEBSHELL_ENABLED",
		"GHOUL_WEBSHELL_PAYLOAD_FACTORY", "ARTEX_WEBSHELL_PAYLOAD_FACTORY",
		"GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT", "ARTEX_WEBSHELL_PAYLOAD_PLAINTEXT",
		"GHOUL_WEBSHELL_GODZILLA", "ARTEX_WEBSHELL_GODZILLA",
		"GHOUL_SUO5_PAYLOADS_DIR", "ARTEX_SUO5_PAYLOADS_DIR",
		"GHOUL_WEBSHELL_PAYLOAD_MAX_BYTES", "ARTEX_WEBSHELL_PAYLOAD_MAX_BYTES",
	} {
		t.Setenv(key, "")
	}
}

// repoTemplateDir returns the absolute packaging/suo5-payloads directory (tests
// run from server/). B5 templates are required; skip otherwise.
func repoTemplateDir(t *testing.T) string {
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

func enablePayloadTool(t *testing.T) *Server {
	t.Helper()
	t.Setenv("GHOUL_WEBSHELL_ENABLED", "true")
	t.Setenv("GHOUL_WEBSHELL_PAYLOAD_FACTORY", "true")
	return &Server{dataDir: t.TempDir()}
}

func callPayloadTool(t *testing.T, tool actool.CoreTool, ctx context.Context, tc *actool.ToolContext, input string) (actool.Result, string, payloadfactory.Result) {
	t.Helper()
	res, err := tool.Call(ctx, json.RawMessage(input), tc)
	if err != nil {
		t.Fatalf("tool.Call transport error: %v", err)
	}
	out := res.Flatten()
	var parsed payloadfactory.Result
	if !res.IsError {
		if jErr := json.Unmarshal([]byte(out), &parsed); jErr != nil {
			t.Fatalf("result is not payloadfactory.Result JSON: %v\n%s", jErr, out)
		}
	}
	return res, out, parsed
}

func assertFilePerm(t *testing.T, path string, want os.FileMode) []byte {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if perm := info.Mode().Perm(); perm != want {
		t.Fatalf("%s perm = %04o, want %04o", path, perm, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func assertDirPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat dir %s: %v", path, err)
	}
	if !info.IsDir() {
		t.Fatalf("%s is not a directory", path)
	}
	if perm := info.Mode().Perm(); perm != want {
		t.Fatalf("%s perm = %04o, want %04o", path, perm, want)
	}
}

func TestPayloadToolGatedOff(t *testing.T) {
	clearPayloadEnv(t)
	s := &Server{dataDir: t.TempDir()}
	ctx := context.Background()

	// Default: everything off -> no tool, seed returns ok=false.
	if tools := s.agentPayloadTools(); len(tools) != 0 {
		t.Fatalf("default config must expose no payload tool, got %d", len(tools))
	}
	if tool, bindings, ok := s.seedPayloadTools(ctx); ok || tool != nil || bindings != nil {
		t.Fatalf("default seed = (%v, %v, %v), want disabled", tool, bindings, ok)
	}

	// WebShell master switch alone is not enough.
	t.Setenv("GHOUL_WEBSHELL_ENABLED", "true")
	if tools := s.agentPayloadTools(); len(tools) != 0 {
		t.Fatalf("payload factory off but webShell on must not expose the tool")
	}

	// Payload factory flag alone is not enough either.
	t.Setenv("GHOUL_WEBSHELL_ENABLED", "")
	t.Setenv("GHOUL_WEBSHELL_PAYLOAD_FACTORY", "true")
	if tools := s.agentPayloadTools(); len(tools) != 0 {
		t.Fatalf("webShell off but payload factory on must not expose the tool")
	}

	// Both on -> exactly payload_factory, with the documented bindings.
	t.Setenv("GHOUL_WEBSHELL_ENABLED", "true")
	tools := s.agentPayloadTools()
	if len(tools) != 1 || tools[0].Name() != "payload_factory" {
		t.Fatalf("agentPayloadTools = %v, want [payload_factory]", tools)
	}
	if len(tools[0].Description()) == 0 {
		t.Fatalf("payload_factory description must not be empty")
	}
	tool, bindings, ok := s.seedPayloadTools(ctx)
	if !ok || tool == nil || tool.Name() != "payload_factory" {
		t.Fatalf("seedPayloadTools = (%v, %v, %v), want enabled tool", tool, bindings, ok)
	}
	if got := bindings["payload_factory"]; !reflect.DeepEqual(got, []string{"worker", "planner", "mainagent", "auto"}) {
		t.Fatalf("bindings = %v", bindings)
	}

	// A cancelled context makes seeding a no-op.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if tool, bindings, ok := s.seedPayloadTools(cancelled); ok || tool != nil || bindings != nil {
		t.Fatalf("cancelled seed = (%v, %v, %v), want disabled", tool, bindings, ok)
	}
}

func TestPayloadToolSuo5SecretBoundary(t *testing.T) {
	clearPayloadEnv(t)
	templateDir := repoTemplateDir(t)
	t.Setenv("GHOUL_SUO5_PAYLOADS_DIR", templateDir)
	s := enablePayloadTool(t)
	ctx := context.Background()
	workspace := t.TempDir()
	tc := &actool.ToolContext{WorkingDir: workspace}

	tools := s.agentPayloadTools()
	if len(tools) != 1 {
		t.Fatalf("agentPayloadTools = %d, want 1", len(tools))
	}
	tool := tools[0]

	// Schema advertises the expected parameters.
	schemaRaw, _ := json.Marshal(tool.InputSchema())
	for _, want := range []string{"family", "container", "password", "secret_key", "payload", "cryptor", "encoding", "target_url", "port", "output_name", "include_plaintext_secrets"} {
		if !strings.Contains(string(schemaRaw), `"`+want+`"`) {
			t.Fatalf("input schema missing %q", want)
		}
	}
	if tool.IsReadOnly(json.RawMessage(`{"family":"suo5","container":"jsp"}`)) {
		t.Fatalf("payload_factory writes artifacts and must not be read-only")
	}
	// Generation writes files -> AskUser approval.
	dec := tool.CheckPermissions(ctx, json.RawMessage(`{"family":"suo5","container":"jsp"}`), permission.Context{})
	if dec.Behavior != permission.Ask {
		t.Fatalf("permission behavior = %q, want ask", dec.Behavior)
	}
	if strings.TrimSpace(dec.Message) == "" {
		t.Fatalf("AskUser decision should explain what is being approved")
	}

	// 1) Default: auto-generated SOCKS5 auth stays in client-config.json only.
	res, out, parsed := callPayloadTool(t, tool, ctx, tc, `{"family":"suo5","container":"jsp","target_url":"https://target.example/up/s.jsp","port":12345}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if parsed.ArtifactID == "" || !strings.HasPrefix(parsed.Directory, workspace) {
		t.Fatalf("result paths = %+v", parsed)
	}
	if parsed.ShellFile != "suo5_jsp.jsp" || parsed.ShellBytes == 0 {
		t.Fatalf("shell = %q / %d", parsed.ShellFile, parsed.ShellBytes)
	}
	for _, p := range []string{parsed.ShellPath, filepath.Join(parsed.Directory, payloadfactory.ClientConfigFile), parsed.VerifyPath, parsed.StartTunnelPath, parsed.RequestHTTPPath, parsed.MetadataPath, parsed.ReportPath} {
		assertFilePerm(t, p, 0o600)
	}
	assertDirPerm(t, parsed.Directory, 0o700)
	if parsed.PlaintextSecret || parsed.Secrets != nil || parsed.ClientConfigPath != "" {
		t.Fatalf("default result leaked secret material: %+v", parsed)
	}
	if parsed.ClientConfigHint == "" {
		t.Fatalf("default result should explain where client-config.json is stored")
	}
	cfgRaw := assertFilePerm(t, filepath.Join(parsed.Directory, payloadfactory.ClientConfigFile), 0o600)
	var cfg map[string]any
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		t.Fatalf("client-config json: %v", err)
	}
	auth := cfg["auth"].(map[string]any)
	generatedAuth, _ := auth["password"].(string)
	if len(generatedAuth) != 32 || auth["username"] != "ghoul" {
		t.Fatalf("client-config auth = %v", auth)
	}
	if strings.Contains(out, generatedAuth) {
		t.Fatalf("default tool JSON leaked the generated auth password")
	}
	if meta, _ := os.ReadFile(parsed.MetadataPath); strings.Contains(string(meta), generatedAuth) {
		t.Fatalf("metadata.json leaked the auth password")
	}
	if report, _ := os.ReadFile(parsed.ReportPath); strings.Contains(string(report), generatedAuth) {
		t.Fatalf("report.md leaked the auth password")
	}
	if parsed.ArtifactRegistrationNote == "" {
		t.Fatalf("nil artifact hook should add a note to the result")
	}

	// 2) include_plaintext_secrets=true is ignored while the server switch is off.
	res, out, parsed = callPayloadTool(t, tool, ctx, tc, `{"family":"suo5","container":"php","password":"ServerPlainPass-1","include_plaintext_secrets":true}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if parsed.PlaintextSecret || parsed.Secrets != nil || parsed.ClientConfigPath != "" {
		t.Fatalf("plaintext must stay hidden while server switch is off: %+v", parsed)
	}
	if strings.Contains(out, "ServerPlainPass-1") {
		t.Fatalf("tool JSON leaked password while plaintext switch is off")
	}

	// 3) Server switch on, but request did not opt in -> still hidden.
	t.Setenv("GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT", "true")
	res, out, parsed = callPayloadTool(t, tool, ctx, tc, `{"family":"suo5","container":"aspx","password":"ServerPlainPass-2"}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if parsed.PlaintextSecret || parsed.Secrets != nil || parsed.ClientConfigPath != "" {
		t.Fatalf("plaintext must stay hidden without per-call opt-in: %+v", parsed)
	}
	if strings.Contains(out, "ServerPlainPass-2") {
		t.Fatalf("tool JSON leaked password without per-call opt-in")
	}

	// 4) Server switch on AND per-call opt-in -> result returns path + secrets;
	// metadata.json/report.md still never contain the plaintext.
	res, out, parsed = callPayloadTool(t, tool, ctx, tc, `{"family":"suo5","container":"aspx","password":"ServerPlainPass-3","include_plaintext_secrets":true}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if !parsed.PlaintextSecret || parsed.Secrets == nil {
		t.Fatalf("plaintext opt-in result missing secrets: %+v", parsed)
	}
	if parsed.Secrets.Password != "ServerPlainPass-3" || parsed.Secrets.AuthPassword != "ServerPlainPass-3" || parsed.Secrets.AuthUser != "ghoul" {
		t.Fatalf("plaintext secrets = %+v", parsed.Secrets)
	}
	wantCfgPath := filepath.Join(parsed.Directory, payloadfactory.ClientConfigFile)
	if parsed.ClientConfigPath != wantCfgPath {
		t.Fatalf("client_config_path = %q, want %q", parsed.ClientConfigPath, wantCfgPath)
	}
	if !strings.Contains(out, "ServerPlainPass-3") {
		t.Fatalf("plaintext opt-in tool JSON missing the password")
	}
	if meta, _ := os.ReadFile(parsed.MetadataPath); strings.Contains(string(meta), "ServerPlainPass-3") {
		t.Fatalf("metadata.json leaked the opt-in password")
	}
	if report, _ := os.ReadFile(parsed.ReportPath); strings.Contains(string(report), "ServerPlainPass-3") {
		t.Fatalf("report.md leaked the opt-in password")
	}
}

func TestPayloadToolArtifactHookAndErrors(t *testing.T) {
	clearPayloadEnv(t)
	templateDir := repoTemplateDir(t)
	t.Setenv("GHOUL_SUO5_PAYLOADS_DIR", templateDir)
	s := enablePayloadTool(t)
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 42})
	workspace := t.TempDir()
	tc := &actool.ToolContext{WorkingDir: workspace}
	tool := s.agentPayloadTools()[0]

	// 1) Hook registers Shell + metadata + report only, never client-config.
	type call struct {
		name, kind, path string
		taskID           int64
	}
	var calls []call
	prevHook := payloadArtifactHook
	t.Cleanup(func() { payloadArtifactHook = prevHook })
	nextID := int64(100)
	payloadArtifactHook = func(_ context.Context, _ *actool.ToolContext, taskID int64, name, kind, path string) (int64, error) {
		calls = append(calls, call{name: name, kind: kind, path: path, taskID: taskID})
		nextID++
		return nextID, nil
	}
	res, out, parsed := callPayloadTool(t, tool, ctx, tc, `{"family":"suo5","container":"jsp"}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if len(calls) != 3 {
		t.Fatalf("artifact hook calls = %d (%+v), want 3 (shell, metadata, report)", len(calls), calls)
	}
	for _, c := range calls {
		if c.taskID != 42 {
			t.Fatalf("hook task id = %d, want 42", c.taskID)
		}
		if strings.Contains(c.name, "client-config") || strings.Contains(c.path, "client-config") {
			t.Fatalf("client-config.json must never be registered: %+v", c)
		}
	}
	if calls[0].name != parsed.ShellFile || calls[0].kind != "webshell" || calls[0].path != parsed.ShellPath {
		t.Fatalf("shell registration = %+v", calls[0])
	}
	if calls[1].name != "metadata.json" || calls[1].kind != "metadata" || calls[1].path != parsed.MetadataPath {
		t.Fatalf("metadata registration = %+v", calls[1])
	}
	if calls[2].name != "report.md" || calls[2].kind != "report" || calls[2].path != parsed.ReportPath {
		t.Fatalf("report registration = %+v", calls[2])
	}
	if !reflect.DeepEqual(parsed.RegisteredArtifacts, []int64{101, 102, 103}) {
		t.Fatalf("registered artifacts = %v", parsed.RegisteredArtifacts)
	}
	if parsed.ArtifactRegistrationNote != "" {
		t.Fatalf("unexpected registration note: %q", parsed.ArtifactRegistrationNote)
	}

	// 2) Without task context the hook is skipped and noted.
	calls = nil
	res, out, parsed = callPayloadTool(t, tool, context.Background(), tc, `{"family":"suo5","container":"php"}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if len(calls) != 0 {
		t.Fatalf("hook should not run without task context: %+v", calls)
	}
	if !strings.Contains(parsed.ArtifactRegistrationNote, "no task context") {
		t.Fatalf("missing no-task-context note: %q", parsed.ArtifactRegistrationNote)
	}

	// 3) A failing hook is surfaced in the note, other artifacts still register.
	calls = nil
	payloadArtifactHook = func(_ context.Context, _ *actool.ToolContext, _ int64, name, _ string, _ string) (int64, error) {
		if name == "metadata.json" {
			return 0, errors.New("quota exceeded")
		}
		return 7, nil
	}
	res, out, parsed = callPayloadTool(t, tool, ctx, tc, `{"family":"suo5","container":"js"}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if !strings.Contains(parsed.ArtifactRegistrationNote, "metadata.json") || !strings.Contains(parsed.ArtifactRegistrationNote, "quota exceeded") {
		t.Fatalf("registration note = %q", parsed.ArtifactRegistrationNote)
	}
	if len(parsed.RegisteredArtifacts) != 2 {
		t.Fatalf("registered artifacts = %v, want shell+report", parsed.RegisteredArtifacts)
	}
	if _, statErr := os.Stat(parsed.ReportPath); statErr != nil {
		t.Fatalf("generated files should remain after hook failure: %v", statErr)
	}
	payloadArtifactHook = prevHook

	// 4) Validation errors are structured JSON, not prose.
	for _, tcErr := range []struct {
		input string
		code  string
	}{
		{`{"family":"suo5","container":"asp"}`, payloadfactory.CodeUnsupported},
		{`{"family":"suo5","container":"jsp","cryptor":"JavaAesBase64"}`, payloadfactory.CodeUnsupported},
		{`{"family":"suo5","container":"jsp","output_name":"../evil"}`, payloadfactory.CodeInvalidOptions},
		{`{"family":"suo5","container":"jsp","target_url":"ftp://target.example/x"}`, payloadfactory.CodeInvalidOptions},
		{`{"family":"suo5","container":"jsp","port":80}`, payloadfactory.CodeInvalidOptions},
		{`{"family":"bogus","container":"jsp"}`, payloadfactory.CodeUnsupported},
	} {
		res, out, _ := callPayloadTool(t, tool, ctx, tc, tcErr.input)
		if !res.IsError {
			t.Fatalf("input %s: expected error result, got %s", tcErr.input, out)
		}
		var env struct {
			OK    bool `json:"ok"`
			Error struct {
				Code  string `json:"code"`
				Phase string `json:"phase"`
			} `json:"error"`
		}
		if jErr := json.Unmarshal([]byte(out), &env); jErr != nil {
			t.Fatalf("error result is not JSON (%v): %s", jErr, out)
		}
		if env.OK || env.Error.Code != tcErr.code || env.Error.Phase == "" {
			t.Fatalf("input %s: error envelope = %+v, want code %q", tcErr.input, env, tcErr.code)
		}
	}

	// 5) MaxBytes comes from the server switch and caps generated files.
	t.Setenv("GHOUL_WEBSHELL_PAYLOAD_MAX_BYTES", "16")
	smallWorkspace := t.TempDir()
	res, out, _ = callPayloadTool(t, tool, ctx, &actool.ToolContext{WorkingDir: smallWorkspace}, `{"family":"suo5","container":"jsp"}`)
	if !res.IsError || !strings.Contains(out, payloadfactory.CodeArtifactTooLarge) {
		t.Fatalf("expected artifact_too_large with tiny MaxBytes, got isError=%v %s", res.IsError, out)
	}
	if entries, _ := os.ReadDir(filepath.Join(smallWorkspace, "artifacts", "payload-factory")); len(entries) != 0 {
		t.Fatalf("oversized generation left %d bundle dirs behind", len(entries))
	}
	t.Setenv("GHOUL_WEBSHELL_PAYLOAD_MAX_BYTES", "")
}

func TestPayloadToolGodzillaGateAndHook(t *testing.T) {
	clearPayloadEnv(t)
	templateDir := repoTemplateDir(t)
	t.Setenv("GHOUL_SUO5_PAYLOADS_DIR", templateDir)
	s := enablePayloadTool(t)
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 7})
	workspace := t.TempDir()
	tc := &actool.ToolContext{WorkingDir: workspace}
	tool := s.agentPayloadTools()[0]

	prevGen := payloadGodzillaGenerator
	prevHook := payloadfactory.GodzillaGenerateHook
	t.Cleanup(func() {
		payloadGodzillaGenerator = prevGen
		payloadfactory.GodzillaGenerateHook = prevHook
	})

	// 1) Godzilla switch off -> structured missing_dependency even if a generator is wired.
	var generatorCalled bool
	payloadGodzillaGenerator = func(_ context.Context, req payloadfactory.GodzillaGenerateRequest) (payloadfactory.GodzillaGenerateResult, error) {
		generatorCalled = true
		return payloadfactory.GodzillaGenerateResult{Content: []byte("fake-" + req.Container + "-" + req.Cryptor)}, nil
	}
	res, out, _ := callPayloadTool(t, tool, ctx, tc, `{"family":"godzilla","container":"jsp","password":"GatePass-1"}`)
	if !res.IsError || !strings.Contains(out, payloadfactory.CodeMissingDependency) {
		t.Fatalf("godzilla disabled should return missing_dependency, got isError=%v %s", res.IsError, out)
	}
	if generatorCalled {
		t.Fatalf("generator must not run while Godzilla switch is off")
	}
	if strings.Contains(out, "GatePass-1") {
		t.Fatalf("error result leaked the password")
	}

	// 2) Switch on but no wired generator -> missing_dependency from payloadfactory.
	t.Setenv("GHOUL_WEBSHELL_GODZILLA", "true")
	payloadGodzillaGenerator = nil
	res, out, _ = callPayloadTool(t, tool, ctx, tc, `{"family":"godzilla","container":"jsp","password":"GatePass-2"}`)
	if !res.IsError || !strings.Contains(out, payloadfactory.CodeMissingDependency) {
		t.Fatalf("nil generator should return missing_dependency, got isError=%v %s", res.IsError, out)
	}

	// 3) Switch on + wired fake generator -> success, hook field passthrough, secret hidden.
	t.Setenv("GHOUL_WEBSHELL_PAYLOAD_PLAINTEXT", "true")
	var gotReq payloadfactory.GodzillaGenerateRequest
	payloadGodzillaGenerator = func(_ context.Context, req payloadfactory.GodzillaGenerateRequest) (payloadfactory.GodzillaGenerateResult, error) {
		generatorCalled = true
		gotReq = req
		return payloadfactory.GodzillaGenerateResult{
			Content:        []byte("server-fake-godzilla-shell"),
			Payload:        req.Payload,
			Cryptor:        req.Cryptor,
			KeyFingerprint: "fedcba9876543210",
			Version:        "3.1.9.2",
			JARSHA256:      payloadfactory.GodzillaJARSHA256,
		}, nil
	}
	res, out, parsed := callPayloadTool(t, tool, ctx, tc, `{"family":"godzilla","container":"jsp","password":"GodzillaPass-3","secret_key":"GodzillaSecret-4","output_name":"custom"}`)
	if res.IsError {
		t.Fatalf("godzilla generate failed: %s", out)
	}
	if !generatorCalled || gotReq.Container != "jsp" || gotReq.Password != "GodzillaPass-3" || gotReq.SecretKey != "GodzillaSecret-4" {
		t.Fatalf("generator request = %+v", gotReq)
	}
	if gotReq.Payload != payloadfactory.PayloadJavaDynamic || gotReq.Cryptor != payloadfactory.CryptorJavaAESBase64 || gotReq.Encoding != "UTF-8" || gotReq.OutputName != "custom.jsp" {
		t.Fatalf("generator resolved fields = %+v", gotReq)
	}
	if parsed.ShellFile != "custom.jsp" || parsed.ShellPath != filepath.Join(parsed.Directory, "custom.jsp") {
		t.Fatalf("shell = %q @ %q", parsed.ShellFile, parsed.ShellPath)
	}
	if meta := parsed.Metadata; meta["payload"] != payloadfactory.PayloadJavaDynamic || meta["cryptor"] != payloadfactory.CryptorJavaAESBase64 || meta["jar_sha256"] != payloadfactory.GodzillaJARSHA256 || meta["key_fingerprint"] != "fedcba9876543210" {
		t.Fatalf("metadata = %v", meta)
	}
	// Server plaintext switch is on but per-call opt-in is absent -> still hidden.
	if parsed.PlaintextSecret || parsed.Secrets != nil || strings.Contains(out, "GodzillaPass-3") || strings.Contains(out, "GodzillaSecret-4") {
		t.Fatalf("godzilla result leaked secrets without per-call opt-in: %+v", parsed)
	}
	// With per-call opt-in (and server switch on) -> secrets returned; files stay clean.
	res, out, parsed = callPayloadTool(t, tool, ctx, tc, `{"family":"godzilla","container":"php","password":"GodzillaPass-5","secret_key":"GodzillaSecret-6","include_plaintext_secrets":true}`)
	if res.IsError {
		t.Fatalf("godzilla generate failed: %s", out)
	}
	if !parsed.PlaintextSecret || parsed.Secrets == nil || parsed.Secrets.Password != "GodzillaPass-5" || parsed.Secrets.SecretKey != "GodzillaSecret-6" {
		t.Fatalf("godzilla plaintext secrets = %+v", parsed.Secrets)
	}
	if !strings.Contains(out, "GodzillaPass-5") || !strings.Contains(out, "GodzillaSecret-6") {
		t.Fatalf("plaintext opt-in tool JSON missing godzilla credentials")
	}
	if meta, _ := os.ReadFile(parsed.MetadataPath); strings.Contains(string(meta), "GodzillaPass-5") || strings.Contains(string(meta), "GodzillaSecret-6") {
		t.Fatalf("metadata.json leaked godzilla credentials")
	}
	if report, _ := os.ReadFile(parsed.ReportPath); strings.Contains(string(report), "GodzillaPass-5") || strings.Contains(string(report), "GodzillaSecret-6") {
		t.Fatalf("report.md leaked godzilla credentials")
	}

	// 4) Generator error is mapped to a structured JSON error without secrets.
	payloadGodzillaGenerator = func(_ context.Context, _ payloadfactory.GodzillaGenerateRequest) (payloadfactory.GodzillaGenerateResult, error) {
		return payloadfactory.GodzillaGenerateResult{}, errors.New("generator blew up for GodzillaPass-7 / GodzillaSecret-8")
	}
	res, out, _ = callPayloadTool(t, tool, ctx, tc, `{"family":"godzilla","container":"jsp","password":"GodzillaPass-7","secret_key":"GodzillaSecret-8"}`)
	if !res.IsError || !strings.Contains(out, payloadfactory.CodeGeneratorFailed) {
		t.Fatalf("generator failure should be structured generator_failed, got isError=%v %s", res.IsError, out)
	}
	if strings.Contains(out, "GodzillaPass-7") || strings.Contains(out, "GodzillaSecret-8") {
		t.Fatalf("generator error leaked credentials: %s", out)
	}
}

func TestPayloadToolFallsBackToDataDir(t *testing.T) {
	clearPayloadEnv(t)
	templateDir := repoTemplateDir(t)
	t.Setenv("GHOUL_SUO5_PAYLOADS_DIR", templateDir)
	s := enablePayloadTool(t)
	tool := s.agentPayloadTools()[0]
	// WorkingDir empty -> workspace falls back to s.dataDir.
	res, out, parsed := callPayloadTool(t, tool, context.Background(), &actool.ToolContext{}, `{"family":"suo5","container":"php"}`)
	if res.IsError {
		t.Fatalf("suo5 generate failed: %s", out)
	}
	if !strings.HasPrefix(parsed.Directory, s.dataDir) {
		t.Fatalf("directory = %q, want under dataDir %q", parsed.Directory, s.dataDir)
	}
	if _, err := os.Stat(parsed.ShellPath); err != nil {
		t.Fatalf("shell file missing: %v", err)
	}
}

// TestPayloadToolGodzillaRealGenerator exercises the full payload_factory tool
// against the real official gsl5.jar generator through the lead-wired bridge.
// It skips cleanly when the offline JAR or JDK17 directory is absent. No network
// or target is involved: the generated shell is only inspected statically.
func TestPayloadToolGodzillaRealGenerator(t *testing.T) {
	clearPayloadEnv(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	jar := filepath.Join(root, "packaging", "godzilla", "gsl5.jar")
	jdk := filepath.Join(root, ".cache", "jdk17")
	if info, statErr := os.Stat(jar); statErr != nil || info.IsDir() {
		t.Skipf("gsl5.jar not present at %s (%v); skipping real Godzilla generation test", jar, statErr)
	}
	if info, statErr := os.Stat(filepath.Join(jdk, "bin", "javac")); statErr != nil || info.IsDir() {
		t.Skipf("JDK17 not present at %s (%v); skipping real Godzilla generation test", jdk, statErr)
	}
	t.Setenv("GHOUL_GODZILLA_JAR", jar)
	t.Setenv("GHOUL_JDK17_DIR", jdk)
	t.Setenv("GHOUL_WEBSHELL_GODZILLA", "true")
	s := enablePayloadTool(t)
	s.wirePayloadGodzillaGenerator()
	if payloadGodzillaGenerator == nil {
		t.Fatal("payloadGodzillaGenerator not wired")
	}
	tool := s.agentPayloadTools()[0]
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	workspace := t.TempDir()
	tc := &actool.ToolContext{WorkingDir: workspace}
	const password = "RealGwPass-123"
	res, out, parsed := callPayloadTool(t, tool, ctx, tc, `{"family":"godzilla","container":"jsp","password":"`+password+`","target_url":"https://target.example/upload/shell.jsp"}`)
	if res.IsError {
		t.Fatalf("real Godzilla generation failed: %s", out)
	}
	if parsed.ShellFile != "godzilla_jsp.jsp" || parsed.ShellBytes < 1000 {
		t.Fatalf("generated shell = %q (%d bytes), expected a real JSP payload", parsed.ShellFile, parsed.ShellBytes)
	}
	shellBytes, err := os.ReadFile(parsed.ShellPath)
	if err != nil {
		t.Fatalf("read generated shell: %v", err)
	}
	if int64(len(shellBytes)) != parsed.ShellBytes {
		t.Fatalf("shell size mismatch: file %d vs result %d", len(shellBytes), parsed.ShellBytes)
	}
	// Static sanity: JSP payload text references the request parameter name.
	if !bytes.Contains(shellBytes, []byte(password)) {
		t.Fatalf("generated JSP does not reference the password parameter")
	}
	if !bytes.Contains(bytes.ToLower(shellBytes), []byte("jsp")) && !bytes.Contains(shellBytes, []byte("<%")) {
		t.Fatalf("generated file does not look like a JSP shell")
	}
	sum := sha256.Sum256(shellBytes)
	if parsed.ShellSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("shell sha mismatch: %q", parsed.ShellSHA256)
	}
	assertDirPerm(t, parsed.Directory, 0o700)
	for _, p := range []string{parsed.ShellPath, filepath.Join(parsed.Directory, payloadfactory.ClientConfigFile), parsed.VerifyPath, parsed.StartTunnelPath, parsed.RequestHTTPPath, parsed.MetadataPath, parsed.ReportPath} {
		assertFilePerm(t, p, 0o600)
	}
	// Metadata provenance matches the pinned JAR on disk.
	jarSHA, err := payloadFileSHA256(jar)
	if err != nil {
		t.Fatalf("hash jar: %v", err)
	}
	meta := parsed.Metadata
	if meta["family"] != "godzilla" || meta["container"] != "jsp" || meta["payload"] != payloadfactory.PayloadJavaDynamic || meta["cryptor"] != payloadfactory.CryptorJavaAESBase64 || meta["encoding"] != "UTF-8" {
		t.Fatalf("metadata = %v", meta)
	}
	if meta["jar_sha256"] != jarSHA {
		t.Fatalf("metadata jar_sha256 = %v, want actual %s", meta["jar_sha256"], jarSHA)
	}
	if meta["gsl5_release"] != payloadfactory.GodzillaVersion {
		t.Fatalf("metadata gsl5_release = %v, want %s", meta["gsl5_release"], payloadfactory.GodzillaVersion)
	}
	if fp, _ := meta["key_fingerprint"].(string); len(fp) != 16 {
		t.Fatalf("metadata key_fingerprint = %v, want 16 hex chars", meta["key_fingerprint"])
	}
	src, _ := meta["source"].(map[string]any)
	if src["repository"] != payloadfactory.GodzillaRepository || src["license"] != payloadfactory.GodzillaLicenseNote || src["release"] != payloadfactory.GodzillaVersion || src["jar_sha256"] != jarSHA {
		t.Fatalf("metadata source = %v", src)
	}
	if meta["shell_sha256"] != parsed.ShellSHA256 || meta["shell_bytes"] != float64(parsed.ShellBytes) {
		t.Fatalf("metadata shell digest/size = %v/%v", meta["shell_sha256"], meta["shell_bytes"])
	}
	// Credentials: client-config has real values; result/metadata/report do not.
	cfgRaw := assertFilePerm(t, filepath.Join(parsed.Directory, payloadfactory.ClientConfigFile), 0o600)
	var cfg map[string]any
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		t.Fatalf("client-config json: %v", err)
	}
	secretKey, _ := cfg["secret_key"].(string)
	if cfg["password"] != password || len(secretKey) != 32 {
		t.Fatalf("client-config credentials: password=%v secret_key len=%d", cfg["password"], len(secretKey))
	}
	if parsed.PlaintextSecret || parsed.Secrets != nil || parsed.ClientConfigPath != "" {
		t.Fatalf("default result leaked secret material: %+v", parsed)
	}
	if strings.Contains(out, password) || strings.Contains(out, secretKey) {
		t.Fatalf("tool JSON leaked credentials")
	}
	metaRaw, _ := os.ReadFile(parsed.MetadataPath)
	reportRaw, _ := os.ReadFile(parsed.ReportPath)
	for name, body := range map[string]string{"metadata.json": string(metaRaw), "report.md": string(reportRaw)} {
		if strings.Contains(body, password) || strings.Contains(body, secretKey) {
			t.Fatalf("%s leaked credentials", name)
		}
		if strings.Contains(body, "%!") {
			t.Fatalf("%s contains a Go format error marker", name)
		}
	}
	for _, want := range []string{"未验证", "未连接真实目标", "webshell_godzilla", "register_session", "driver=godzilla", payloadfactory.GodzillaVersion} {
		if !strings.Contains(string(reportRaw), want) {
			t.Fatalf("report.md missing %q", want)
		}
	}
	assertPayloadPythonCompiles(t, parsed.Directory, payloadfactory.VerifyScriptFile, payloadfactory.StartTunnelFile)
}

func payloadFileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// assertPayloadPythonCompiles syntax-checks generated Python helpers with
// py_compile when python3 is available. The Go runtime does not depend on
// Python; a missing interpreter only skips the check.
func assertPayloadPythonCompiles(t *testing.T, dir string, scripts ...string) {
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
