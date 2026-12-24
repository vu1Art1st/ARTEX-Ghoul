package godzilla

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }

// garbageServer returns a plain HTTP endpoint that is not a Godzilla shell.
func garbageServer(t *testing.T) (*httptest.Server, *int64) {
	t.Helper()
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("this is not a godzilla response"))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func testTarget(url string) Target {
	return Target{URL: url, Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "JavaAesBase64"}
}

func TestProbeGarbageHTTPReportsPayloadTest(t *testing.T) {
	b := testBridge(t)
	srv, hits := garbageServer(t)
	res, err := b.Probe(context.Background(), ProbeRequest{
		URL: srv.URL + "/shell.jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef",
		Cryptor: "JavaAesBase64", Protocol: "auto",
	})
	if err != nil {
		t.Fatalf("Probe returned local error, want protocol result: %v", err)
	}
	if res == nil || res.OK || res.Connected {
		t.Fatalf("result = %+v, want non-ok protocol result", res)
	}
	if res.Status != CodeProtocolError {
		t.Errorf("status = %q, want protocol_error", res.Status)
	}
	if res.Phase != PhasePayloadTest {
		t.Errorf("phase = %q, want payload_test", res.Phase)
	}
	if res.Error == "" {
		t.Errorf("error message is empty")
	}
	if res.Payload != "JavaDynamicPayload" || res.Cryptor != "JAVA_AES_BASE64" {
		t.Errorf("resolved payload/cryptor = %q/%q", res.Payload, res.Cryptor)
	}
	if res.KeyFingerprint != KeyFingerprint("0123456789abcdef") {
		t.Errorf("key fingerprint = %q", res.KeyFingerprint)
	}
	if atomic.LoadInt64(hits) == 0 {
		t.Errorf("expected the target to receive at least one request")
	}
	raw, _ := json.Marshal(res)
	for _, secret := range []string{"s3cretPass", "0123456789abcdef"} {
		if strings.Contains(string(raw), secret) || strings.Contains(res.Error, secret) || strings.Contains(res.JavaError, secret) {
			t.Errorf("probe result leaks secret %q: %s", secret, headOf(string(raw), 240))
		}
	}
}

func TestProbeProtocolOfficialOnly(t *testing.T) {
	b := testBridge(t)
	srv, _ := garbageServer(t)
	for _, protocol := range []string{"auto", "official", "OFFICIAL"} {
		res, err := b.Probe(context.Background(), ProbeRequest{
			URL: srv.URL + "/shell.jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef",
			Cryptor: "JavaAesBase64", Protocol: protocol,
		})
		if err != nil {
			t.Fatalf("protocol %q: unexpected local error: %v", protocol, err)
		}
		if res.OK || res.Phase != PhasePayloadTest {
			t.Errorf("protocol %q: got ok=%v phase=%q, want payload_test", protocol, res.OK, res.Phase)
		}
	}
	// simplified is rejected outright; there is no fallback path.
	_, err := b.Probe(context.Background(), ProbeRequest{
		URL: srv.URL + "/shell.jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef",
		Protocol: "simplified",
	})
	if err == nil {
		t.Fatalf("simplified protocol must be rejected")
	}
	var gerr *Error
	if !errors.As(err, &gerr) || gerr.Code != CodeInvalidOptions || gerr.Phase != PhaseConfigure {
		t.Fatalf("simplified error = %#v", err)
	}
	if !strings.Contains(gerr.Message, "simplified") {
		t.Errorf("error should explain simplified is unsupported: %q", gerr.Message)
	}
}

func TestProbeValidationRejectsBadOptions(t *testing.T) {
	b := testBridge(t)
	srv, _ := garbageServer(t)
	base := ProbeRequest{URL: srv.URL + "/shell.jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "JavaAesBase64"}
	manyHeaders := map[string]string{}
	for i := 0; i < 33; i++ {
		manyHeaders["X-H"+string(rune('a'+i%26))+string(rune('a'+i/26))] = "v"
	}
	cases := []struct {
		name string
		mut  func(*ProbeRequest)
	}{
		{"empty-url", func(r *ProbeRequest) { r.URL = "" }},
		{"ftp-url", func(r *ProbeRequest) { r.URL = "ftp://127.0.0.1/x" }},
		{"file-url", func(r *ProbeRequest) { r.URL = "file:///etc/passwd" }},
		{"userinfo-url", func(r *ProbeRequest) { r.URL = "http://user:pass@127.0.0.1/x" }},
		{"crlf-url", func(r *ProbeRequest) { r.URL = "http://127.0.0.1/x\r\nX: 1" }},
		{"no-host-url", func(r *ProbeRequest) { r.URL = "http:///x" }},
		{"opaque-url", func(r *ProbeRequest) { r.URL = "http:127.0.0.1/x" }},
		{"too-long-url", func(r *ProbeRequest) { r.URL = "http://127.0.0.1/" + strings.Repeat("a", 8200) }},
		{"empty-password", func(r *ProbeRequest) { r.Password = "" }},
		{"empty-secret", func(r *ProbeRequest) { r.SecretKey = "" }},
		{"crlf-password", func(r *ProbeRequest) { r.Password = "a\r\nb" }},
		{"header-value-crlf", func(r *ProbeRequest) { r.Headers = map[string]string{"X-Test": "a\r\nInjected: 1"} }},
		{"header-name-crlf", func(r *ProbeRequest) { r.Headers = map[string]string{"X-Test\r\n": "v"} }},
		{"header-name-colon", func(r *ProbeRequest) { r.Headers = map[string]string{"X:Y": "v"} }},
		{"header-name-space", func(r *ProbeRequest) { r.Headers = map[string]string{"X Test": "v"} }},
		{"header-empty-name", func(r *ProbeRequest) { r.Headers = map[string]string{"  ": "v"} }},
		{"header-nul-value", func(r *ProbeRequest) { r.Headers = map[string]string{"X-Test": "a\x00b"} }},
		{"too-many-headers", func(r *ProbeRequest) { r.Headers = manyHeaders }},
		{"timeout-too-small", func(r *ProbeRequest) { r.TimeoutSeconds = 0.1 }},
		{"timeout-negative", func(r *ProbeRequest) { r.TimeoutSeconds = -1 }},
		{"timeout-too-large", func(r *ProbeRequest) { r.TimeoutSeconds = 120.5 }},
		{"timeout-nan", func(r *ProbeRequest) { r.TimeoutSeconds = math.NaN() }},
		{"timeout-inf", func(r *ProbeRequest) { r.TimeoutSeconds = math.Inf(1) }},
		{"bad-encoding", func(r *ProbeRequest) { r.Encoding = "not-a-charset" }},
		{"bad-protocol", func(r *ProbeRequest) { r.Protocol = "simplified" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			tc.mut(&req)
			res, err := b.Probe(context.Background(), req)
			if err == nil {
				t.Fatalf("Probe succeeded unexpectedly: %+v", res)
			}
			var gerr *Error
			if !errors.As(err, &gerr) {
				t.Fatalf("error is not *godzilla.Error: %T %v", err, err)
			}
			if gerr.Phase != PhaseConfigure {
				t.Errorf("phase = %q, want configure", gerr.Phase)
			}
			if gerr.Code != CodeInvalidOptions {
				t.Errorf("code = %q, want invalid_options (%v)", gerr.Code, err)
			}
			if strings.Contains(err.Error(), "s3cretPass") || strings.Contains(err.Error(), "0123456789abcdef") {
				t.Errorf("validation error leaks secret: %v", err)
			}
		})
	}
}

func TestProbeUnsupportedProtocolNames(t *testing.T) {
	b := testBridge(t)
	srv, _ := garbageServer(t)
	ctx := context.Background()
	t.Run("cryptor", func(t *testing.T) {
		_, err := b.Probe(ctx, ProbeRequest{
			URL: srv.URL + "/x", Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "DefinitelyNotACryptor",
		})
		var gerr *Error
		if !errors.As(err, &gerr) || gerr.Code != CodeUnsupportedCryptor || gerr.Phase != PhaseConfigure {
			t.Fatalf("err = %#v", err)
		}
		if len(gerr.Supported) == 0 {
			t.Errorf("unsupported cryptor error should list supported cryptors")
		}
	})
	t.Run("payload", func(t *testing.T) {
		_, err := b.Probe(ctx, ProbeRequest{
			URL: srv.URL + "/x", Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "JavaAesBase64", Payload: "NoSuchPayload",
		})
		var gerr *Error
		if !errors.As(err, &gerr) || gerr.Code != CodeUnsupportedPayload {
			t.Fatalf("err = %#v", err)
		}
	})
	t.Run("payload-cryptor-mismatch", func(t *testing.T) {
		_, err := b.Probe(ctx, ProbeRequest{
			URL: srv.URL + "/x", Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "JAVA_AES_BASE64", Payload: "CSharpDynamicPayload",
		})
		var gerr *Error
		if !errors.As(err, &gerr) || gerr.Code != CodeInvalidOptions {
			t.Fatalf("err = %#v", err)
		}
	})
	t.Run("payload-alias-accepted", func(t *testing.T) {
		res, err := b.Probe(ctx, ProbeRequest{
			URL: srv.URL + "/x", Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "JavaAesBase64", Payload: "java",
		})
		if err != nil {
			t.Fatalf("alias payload should resolve: %v", err)
		}
		if res.OK || res.Payload != "JavaDynamicPayload" {
			t.Errorf("res = %+v", res)
		}
	})
}

func TestProbeTLSVerifyDefaultAndOptOut(t *testing.T) {
	b := testBridge(t)
	var hits int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("self-signed garbage"))
	}))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	// Default: VerifyTLS nil -> Config.TLSVerifyDefault (true) -> self-signed rejected.
	res, err := b.Probe(ctx, ProbeRequest{URL: srv.URL + "/x.jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "JavaAesBase64"})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.OK || res.Phase != PhasePayloadTest {
		t.Fatalf("verify=true result = %+v, want payload_test failure", res)
	}
	combined := res.Error + " " + res.JavaError
	if !strings.Contains(combined, "TLS") && !strings.Contains(combined, "PKIX") && !strings.Contains(combined, "SSLHandshake") && !strings.Contains(combined, "certificate") {
		t.Errorf("verify=true error should mention TLS/certificate: error=%q java_error=%q", res.Error, res.JavaError)
	}
	if n := atomic.LoadInt64(&hits); n != 0 {
		t.Errorf("verify=true must not send HTTP requests to an untrusted TLS target, got %d", n)
	}
	// Explicit false opts out: the request reaches the self-signed server and fails protocol-wise.
	res, err = b.Probe(ctx, ProbeRequest{URL: srv.URL + "/x.jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef", Cryptor: "JavaAesBase64", VerifyTLS: boolPtr(false)})
	if err != nil {
		t.Fatalf("Probe(verify=false): %v", err)
	}
	if res.OK || res.Phase != PhasePayloadTest {
		t.Fatalf("verify=false result = %+v, want payload_test (garbage body)", res)
	}
	if strings.Contains(res.Error, "TLS 证书校验失败") {
		t.Errorf("verify=false should skip TLS verification, got %q", res.Error)
	}
	if atomic.LoadInt64(&hits) == 0 {
		t.Errorf("verify=false should reach the target")
	}
}

func TestExecReadWriteValidationAndProtocolError(t *testing.T) {
	b := testBridge(t)
	srv, _ := garbageServer(t)
	ctx := context.Background()
	target := testTarget(srv.URL + "/x.jsp")
	t.Run("exec-empty-command", func(t *testing.T) {
		_, err := b.Exec(ctx, ExecRequest{Target: target, Command: "   "})
		if !IsCode(err, CodeInvalidOptions) {
			t.Fatalf("err = %v, want invalid_options", err)
		}
	})
	t.Run("read-empty-path", func(t *testing.T) {
		_, err := b.ReadFile(ctx, ReadRequest{Target: target, Path: "  "})
		if !IsCode(err, CodeInvalidOptions) {
			t.Fatalf("err = %v, want invalid_options", err)
		}
	})
	t.Run("read-crlf-path", func(t *testing.T) {
		_, err := b.ReadFile(ctx, ReadRequest{Target: target, Path: "/etc/passwd\r\n"})
		if !IsCode(err, CodeInvalidOptions) {
			t.Fatalf("err = %v, want invalid_options", err)
		}
	})
	t.Run("write-too-large", func(t *testing.T) {
		_, err := b.WriteFile(ctx, WriteRequest{Target: target, Path: "/tmp/x", Data: make([]byte, MaxFileBytes+1)})
		if !IsCode(err, CodeFileTooLarge) {
			t.Fatalf("err = %v, want file_too_large", err)
		}
	})
	t.Run("exec-protocol-error", func(t *testing.T) {
		_, err := b.Exec(ctx, ExecRequest{Target: target, Command: "id"})
		var gerr *Error
		if !errors.As(err, &gerr) {
			t.Fatalf("err = %T %v, want *Error", err, err)
		}
		if gerr.Phase != PhasePayloadTest {
			t.Errorf("phase = %q, want payload_test", gerr.Phase)
		}
		if gerr.KeyFingerprint != KeyFingerprint(target.SecretKey) {
			t.Errorf("key fingerprint = %q", gerr.KeyFingerprint)
		}
		if strings.Contains(err.Error(), target.Password) || strings.Contains(err.Error(), target.SecretKey) {
			t.Errorf("error leaks secret: %v", err)
		}
	})
	t.Run("read-protocol-error", func(t *testing.T) {
		_, err := b.ReadFile(ctx, ReadRequest{Target: target, Path: "/etc/passwd"})
		if !IsCode(err, CodeProtocolError) && PhaseOf(err) != PhasePayloadTest {
			t.Fatalf("err = %v, want payload_test protocol error", err)
		}
	})
}

func TestNormalizeTargetDefaults(t *testing.T) {
	tgt, err := NormalizeTarget(Target{
		URL: "  http://127.0.0.1:8080/shell.jsp  ", Password: "p", SecretKey: "k",
		Headers: map[string]string{" X-Test ": " v "}, VerifyTLS: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("NormalizeTarget: %v", err)
	}
	if tgt.URL != "http://127.0.0.1:8080/shell.jsp" {
		t.Errorf("url not trimmed: %q", tgt.URL)
	}
	if tgt.TimeoutSeconds != DefaultTimeoutSeconds || tgt.Encoding != "UTF-8" || tgt.Protocol != "auto" {
		t.Errorf("defaults = timeout %v, encoding %q, protocol %q", tgt.TimeoutSeconds, tgt.Encoding, tgt.Protocol)
	}
	if got := tgt.Headers["X-Test"]; got != "v" {
		t.Errorf("headers not normalized: %#v", tgt.Headers)
	}
	if tgt.VerifyTLS == nil || *tgt.VerifyTLS {
		t.Errorf("explicit tls=false should survive normalization")
	}
	// Mutating the source pointer must not mutate the normalized copy.
	*tgt.VerifyTLS = true
	if !*tgt.VerifyTLS {
		t.Errorf("pointer copy failed")
	}
}

func TestNormalizeTargetPureValidation(t *testing.T) {
	valid := Target{URL: "https://example.test/a", Password: "p", SecretKey: "k"}
	if _, err := NormalizeTarget(valid); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
	badURLs := []string{"", "ftp://h/x", "http://user:pw@h/x", "http://h/\n", "http:///x", "http:opaque", "javascript:alert(1)"}
	for _, raw := range badURLs {
		tgt := valid
		tgt.URL = raw
		if _, err := NormalizeTarget(tgt); err == nil {
			t.Errorf("URL %q should be rejected", raw)
		} else if !IsCode(err, CodeInvalidOptions) {
			t.Errorf("URL %q error = %v, want invalid_options", raw, err)
		}
	}
	badHeaders := []map[string]string{
		{"X-Test": "a\r\nInjected: 1"},
		{"X-Test\r\n": "v"},
		{"X:Y": "v"},
		{"X Test": "v"},
		{"X-Test": "a\x00b"},
	}
	for _, headers := range badHeaders {
		tgt := valid
		tgt.Headers = headers
		if _, err := NormalizeTarget(tgt); err == nil {
			t.Errorf("headers %#v should be rejected", headers)
		}
	}
	for _, timeout := range []float64{0.1, -1, 120.5, math.NaN(), math.Inf(1)} {
		tgt := valid
		tgt.TimeoutSeconds = timeout
		if _, err := NormalizeTarget(tgt); err == nil {
			t.Errorf("timeout %v should be rejected", timeout)
		}
	}
	for _, enc := range []string{"utf-8", "UTF8", "utf8", "gbk", "GB2312", "big5", "gb18030", "iso-8859-1", "latin1", "utf-16", "ascii", "cp850", "Auto"} {
		tgt := valid
		tgt.Encoding = enc
		if _, err := NormalizeTarget(tgt); err != nil {
			t.Errorf("encoding %q rejected: %v", enc, err)
		}
	}
	for _, proto := range []string{"auto", "official", "OFFICIAL", ""} {
		tgt := valid
		tgt.Protocol = proto
		normalized, err := NormalizeTarget(tgt)
		if err != nil {
			t.Errorf("protocol %q rejected: %v", proto, err)
		}
		if normalized.Protocol != "auto" && normalized.Protocol != "official" {
			t.Errorf("protocol %q normalized to %q", proto, normalized.Protocol)
		}
	}
	for _, proto := range []string{"simplified", "raw", "http"} {
		tgt := valid
		tgt.Protocol = proto
		if _, err := NormalizeTarget(tgt); err == nil {
			t.Errorf("protocol %q should be rejected", proto)
		}
	}
}

var _ = time.Second
