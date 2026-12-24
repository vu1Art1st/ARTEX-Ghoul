package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/godzilla"
)

type fakeGodzillaRunner struct {
	mu             sync.Mutex
	testCalls      int
	execCalls      int
	readCalls      int
	writeCalls     int
	lastExecCmd    string
	lastExecTarget godzilla.Target
	lastRead       string
	lastWrite      string
	lastData       []byte
	lastTarget     godzilla.Target
	testErr        error
	execOut        string
	execErr        error
	readData       []byte
	readErr        error
	writeErr       error
}

func (f *fakeGodzillaRunner) Test(_ context.Context, target godzilla.Target) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.testCalls++
	f.lastTarget = target
	return f.testErr
}

func (f *fakeGodzillaRunner) Exec(_ context.Context, target godzilla.Target, command string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execCalls++
	f.lastTarget = target
	f.lastExecTarget = target
	f.lastExecCmd = command
	return f.execOut, f.execErr
}

func (f *fakeGodzillaRunner) ReadFile(_ context.Context, target godzilla.Target, path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readCalls++
	f.lastTarget = target
	f.lastRead = path
	return f.readData, f.readErr
}

func (f *fakeGodzillaRunner) WriteFile(_ context.Context, target godzilla.Target, path string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writeCalls++
	f.lastTarget = target
	f.lastWrite = path
	f.lastData = append([]byte(nil), data...)
	return f.writeErr
}

func fakeTarget() godzilla.Target {
	return godzilla.Target{
		URL: "http://127.0.0.1:18080/shell.jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef",
		Payload: "JavaDynamicPayload", Cryptor: "JAVA_AES_BASE64", Encoding: "UTF-8",
		TimeoutSeconds: 5, VerifyTLS: boolPointer(true), Protocol: "auto",
	}
}

func boolPointer(v bool) *bool { return &v }

func TestGodzillaShellFakeRunnerRoundTrip(t *testing.T) {
	runner := &fakeGodzillaRunner{execOut: "uid=0(root)\n", readData: []byte("hello\x00world"), execErr: nil}
	sh, err := NewGodzillaShell(KindGodzillaJSP, fakeTarget(), runner)
	if err != nil {
		t.Fatalf("NewGodzillaShell: %v", err)
	}
	if sh.ID() != 0 || sh.Kind() != KindGodzillaJSP || sh.Lang() != "jsp" {
		t.Errorf("identity = id %d kind %q lang %q", sh.ID(), sh.Kind(), sh.Lang())
	}
	sh.SetID(42)
	if sh.ID() != 42 {
		t.Errorf("SetID failed")
	}
	ctx := context.Background()
	if err := sh.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	stdout, stderr, err := sh.Exec(ctx, "id", 3*time.Second)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if stdout != "uid=0(root)\n" || stderr != "" {
		t.Errorf("exec output = %q/%q", stdout, stderr)
	}
	data, err := sh.ReadFile(ctx, "/tmp/a.bin")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "hello\x00world" {
		t.Errorf("read data = %q", data)
	}
	if err := sh.WriteFile(ctx, "/tmp/b.bin", []byte("payload-bytes")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := sh.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.testCalls != 1 || runner.execCalls != 1 || runner.readCalls != 1 || runner.writeCalls != 1 {
		t.Errorf("runner calls = test %d exec %d read %d write %d", runner.testCalls, runner.execCalls, runner.readCalls, runner.writeCalls)
	}
	if runner.lastExecCmd != "id" || runner.lastRead != "/tmp/a.bin" || runner.lastWrite != "/tmp/b.bin" || string(runner.lastData) != "payload-bytes" {
		t.Errorf("runner args = %q %q %q %q", runner.lastExecCmd, runner.lastRead, runner.lastWrite, runner.lastData)
	}
	if runner.lastExecTarget.TimeoutSeconds != 3 {
		t.Errorf("exec timeout should override target timeout, got %v", runner.lastExecTarget.TimeoutSeconds)
	}
	if runner.lastExecTarget.Password != "s3cretPass" || runner.lastExecTarget.SecretKey != "0123456789abcdef" {
		t.Errorf("target secret not forwarded")
	}
}

func TestGodzillaShellErrorsAreSessionErrors(t *testing.T) {
	runner := &fakeGodzillaRunner{
		testErr:  errors.New("godzilla payload_test: handshake failed"),
		execErr:  errors.New("godzilla payload_test: handshake failed"),
		readErr:  errors.New("godzilla payload_test: handshake failed"),
		writeErr: errors.New("godzilla payload_test: handshake failed"),
	}
	sh, err := NewGodzillaShell(KindGodzillaPHP, godzilla.Target{URL: "http://127.0.0.1/x.php", Password: "p", SecretKey: "k", Payload: "PhpDynamicPayload", Cryptor: "PHP_EVAL_XOR_BASE64"}, runner)
	if err != nil {
		t.Fatalf("NewGodzillaShell: %v", err)
	}
	ctx := context.Background()
	cases := []struct {
		name string
		op   string
		run  func() error
	}{
		{"test", "test", func() error { return sh.Test(ctx) }},
		{"exec", "exec", func() error { _, _, err := sh.Exec(ctx, "id", 0); return err }},
		{"read", "read", func() error { _, err := sh.ReadFile(ctx, "/etc/passwd"); return err }},
		{"write", "write", func() error { return sh.WriteFile(ctx, "/tmp/x", []byte("x")) }},
	}
	for _, tc := range cases {
		err := tc.run()
		var serr *Error
		if !errors.As(err, &serr) {
			t.Errorf("%s: error %T %v is not *session.Error", tc.name, err, err)
			continue
		}
		if serr.Op != tc.op {
			t.Errorf("%s: op = %q", tc.name, serr.Op)
		}
		if !strings.Contains(serr.Err, "payload_test") {
			t.Errorf("%s: error should carry driver phase text: %q", tc.name, serr.Err)
		}
	}
}

func TestGodzillaShellRejectsEmptyPaths(t *testing.T) {
	runner := &fakeGodzillaRunner{}
	sh, err := NewGodzillaShell(KindGodzillaJSP, fakeTarget(), runner)
	if err != nil {
		t.Fatalf("NewGodzillaShell: %v", err)
	}
	if _, err := sh.ReadFile(context.Background(), "  "); err == nil {
		t.Errorf("ReadFile with empty path should fail")
	}
	if err := sh.WriteFile(context.Background(), "", []byte("x")); err == nil {
		t.Errorf("WriteFile with empty path should fail")
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.readCalls != 0 || runner.writeCalls != 0 {
		t.Errorf("empty path must not reach the target")
	}
}

func TestGodzillaKindMapping(t *testing.T) {
	cases := map[string]string{
		"JavaDynamicPayload":    KindGodzillaJSP,
		"javadynamicpayload":    KindGodzillaJSP,
		"CSharpDynamicPayload":  KindGodzillaASPX,
		"PhpDynamicPayload":     KindGodzillaPHP,
		"AspDynamicPayload":     KindGodzillaASP,
		"NetCoreDynamicPayload": KindGodzillaNetCore,
		"NodeJSDynamicPayload":  KindGodzillaNodeJS,
	}
	for payload, want := range cases {
		if got := GodzillaKindForPayload(payload); got != want {
			t.Errorf("GodzillaKindForPayload(%q) = %q, want %q", payload, got, want)
		}
	}
	if got := GodzillaLangForKind(KindGodzillaJSP); got != "jsp" {
		t.Errorf("lang(jsp) = %q", got)
	}
	if got := GodzillaLangForKind(KindGodzillaASPX); got != "aspx" {
		t.Errorf("lang(aspx) = %q", got)
	}
	if got := GodzillaLangForKind(KindGodzillaASHX); got != "ashx" {
		t.Errorf("lang(ashx) = %q", got)
	}
	if got := GodzillaLangForKind(KindGodzillaPHP); got != "php" {
		t.Errorf("lang(php) = %q", got)
	}
	if got := GodzillaLangForKind(KindGodzillaASP); got != "asp" {
		t.Errorf("lang(asp) = %q", got)
	}
	for _, kind := range []string{KindGodzillaJSP, KindGodzillaASPX, KindGodzillaASHX, KindGodzillaPHP, KindGodzillaASP} {
		if !IsGodzillaKind(kind) {
			t.Errorf("IsGodzillaKind(%q) = false", kind)
		}
	}
	for _, kind := range []string{"http_php", "http_jsp", "reverse", "ssh", ""} {
		if IsGodzillaKind(kind) {
			t.Errorf("IsGodzillaKind(%q) = true", kind)
		}
	}
}

func TestGodzillaShellValidation(t *testing.T) {
	runner := &fakeGodzillaRunner{}
	if _, err := NewGodzillaShell(KindGodzillaJSP, fakeTarget(), nil); err == nil {
		t.Errorf("nil runner should be rejected")
	}
	if _, err := NewGodzillaShell("http_php", fakeTarget(), runner); err == nil {
		t.Errorf("non-godzilla kind should be rejected")
	}
	bad := fakeTarget()
	bad.URL = "ftp://127.0.0.1/x"
	if _, err := NewGodzillaShell(KindGodzillaJSP, bad, runner); err == nil {
		t.Errorf("non-http url should be rejected")
	}
	bad = fakeTarget()
	bad.Password = ""
	if _, err := NewGodzillaShell(KindGodzillaJSP, bad, runner); err == nil {
		t.Errorf("empty password should be rejected")
	}
	bad = fakeTarget()
	bad.Headers = map[string]string{"X-Test": "a\r\nInjected: 1"}
	if _, err := NewGodzillaShell(KindGodzillaJSP, bad, runner); err == nil {
		t.Errorf("header CRLF should be rejected")
	}
	bad = fakeTarget()
	bad.TimeoutSeconds = 0.2
	if _, err := NewGodzillaShell(KindGodzillaJSP, bad, runner); err == nil {
		t.Errorf("timeout below 0.5 should be rejected")
	}
}

func TestGodzillaSecretRoundTripAndRestore(t *testing.T) {
	target := fakeTarget()
	target.Headers = map[string]string{"Cookie": "sid=abc", "X-Test": "1"}
	target.TimeoutSeconds = 12.5
	target.VerifyTLS = boolPointer(false)
	sec := GodzillaSecret(target, "jsp")
	raw, err := json.Marshal(sec)
	if err != nil {
		t.Fatalf("marshal secret: %v", err)
	}
	// Secret JSON carries provider fields and preserves the existing shape.
	for _, key := range []string{`"url"`, `"password"`, `"secret_key"`, `"payload"`, `"cryptor"`, `"encoding"`, `"headers"`, `"timeout"`, `"tls_verify"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("secret JSON missing %s: %s", key, raw)
		}
	}
	var decoded Secret
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal secret: %v", err)
	}
	runner := &fakeGodzillaRunner{testErr: nil, execOut: "ok"}
	sh, err := RestoreGodzillaShell(7, decoded, runner)
	if err != nil {
		t.Fatalf("RestoreGodzillaShell: %v", err)
	}
	if sh.ID() != 7 || sh.Kind() != KindGodzillaJSP || sh.Lang() != "jsp" {
		t.Errorf("restored identity = id %d kind %q lang %q", sh.ID(), sh.Kind(), sh.Lang())
	}
	tgt := sh.Target()
	if tgt.URL != target.URL || tgt.Password != target.Password || tgt.SecretKey != target.SecretKey || tgt.Payload != target.Payload || tgt.Cryptor != target.Cryptor {
		t.Errorf("restored target connection fields mismatch: %+v", tgt)
	}
	if tgt.Encoding != "UTF-8" || tgt.Protocol != "auto" {
		t.Errorf("restored defaults = %q/%q", tgt.Encoding, tgt.Protocol)
	}
	if tgt.TimeoutSeconds != 12.5 {
		t.Errorf("restored timeout = %v", tgt.TimeoutSeconds)
	}
	if tgt.Headers["Cookie"] != "sid=abc" || tgt.Headers["X-Test"] != "1" {
		t.Errorf("restored headers = %#v", tgt.Headers)
	}
	if tgt.VerifyTLS == nil || *tgt.VerifyTLS {
		t.Errorf("restored tls_verify should be false")
	}
	if err := sh.Test(context.Background()); err != nil {
		t.Errorf("restored Test: %v", err)
	}
	// A corrupt row without payload cannot be restored (and must not be registered).
	bad := decoded
	bad.Payload = ""
	if _, err := RestoreGodzillaShell(8, bad, runner); err == nil {
		t.Errorf("restore without payload should fail")
	}
}

func TestGodzillaRestoreAspAndPhp(t *testing.T) {
	runner := &fakeGodzillaRunner{}
	cases := []struct {
		payload string
		kind    string
		lang    string
	}{
		{"PhpDynamicPayload", KindGodzillaPHP, "php"},
		{"AspDynamicPayload", KindGodzillaASP, "asp"},
		{"CSharpDynamicPayload", KindGodzillaASPX, "aspx"},
	}
	for _, tc := range cases {
		sec := Secret{URL: "http://127.0.0.1/x", Password: "p", SecretKey: "k", Payload: tc.payload, Cryptor: "C", Timeout: 10, TLSVerify: boolPointer(true)}
		sh, err := RestoreGodzillaShell(1, sec, runner)
		if err != nil {
			t.Fatalf("%s restore: %v", tc.payload, err)
		}
		if sh.Kind() != tc.kind || sh.Lang() != tc.lang {
			t.Errorf("%s -> kind %q lang %q, want %q/%q", tc.payload, sh.Kind(), sh.Lang(), tc.kind, tc.lang)
		}
	}
}

func TestGodzillaShellConcurrentCallsAreSerialized(t *testing.T) {
	runner := &fakeGodzillaRunner{execOut: "ok", readData: []byte("x")}
	sh, err := NewGodzillaShell(KindGodzillaJSP, fakeTarget(), runner)
	if err != nil {
		t.Fatalf("NewGodzillaShell: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = sh.Test(context.Background())
			_, _, _ = sh.Exec(context.Background(), "id", time.Second)
			_, _ = sh.ReadFile(context.Background(), "/tmp/a")
		}()
	}
	wg.Wait()
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.testCalls != 8 || runner.execCalls != 8 || runner.readCalls != 8 {
		t.Errorf("calls = test %d exec %d read %d", runner.testCalls, runner.execCalls, runner.readCalls)
	}
}
