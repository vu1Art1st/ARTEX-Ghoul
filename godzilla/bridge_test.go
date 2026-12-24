package godzilla

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	testBridgeOnce sync.Once
	testBridgeInst *Bridge
	testBridgeSkip string
)

func findRepoRoot() (string, error) {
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

// testBridge returns one shared bridge backed by the real vendored jar + JDK17.
// When either is missing the calling test is skipped (never a hard failure on
// machines without the optional toolchain).
func testBridge(t *testing.T) *Bridge {
	t.Helper()
	testBridgeOnce.Do(func() {
		root, err := findRepoRoot()
		if err != nil {
			testBridgeSkip = "repository root not found"
			return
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
			testBridgeSkip = "gsl5.jar not available at " + jar
			return
		}
		for _, bin := range []string{"java", "javac"} {
			if info, err := os.Stat(filepath.Join(jdk, "bin", bin)); err != nil || !info.Mode().IsRegular() {
				testBridgeSkip = "JDK17 not available at " + jdk
				return
			}
		}
		cfg := DefaultConfig(filepath.Join(root, ".cache", "godzilla-test"))
		cfg.JarPath = jar
		cfg.JDK17Dir = jdk
		cfg.Timeout = 90 * time.Second
		cfg.TLSVerifyDefault = true
		testBridgeInst = New(cfg)
	})
	if testBridgeSkip != "" {
		t.Skip(testBridgeSkip)
	}
	return testBridgeInst
}

func TestCatalogFromJar(t *testing.T) {
	b := testBridge(t)
	cat, err := b.Catalog(context.Background())
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if cat.ReleaseTag != "3.1.9.1" {
		t.Errorf("release_tag = %q, want 3.1.9.1 (embedded tag of the 3.1.9.2 jar)", cat.ReleaseTag)
	}
	if cat.Version == "" {
		t.Errorf("version is empty")
	}
	wantPayloads := []string{"JavaDynamicPayload", "CSharpDynamicPayload", "PhpDynamicPayload", "AspDynamicPayload", "NetCoreDynamicPayload", "NodeJSDynamicPayload", "CPayload"}
	for _, want := range wantPayloads {
		found := false
		for _, p := range cat.Payloads {
			if p.Payload == want {
				found = true
			}
		}
		if !found {
			t.Errorf("payload %q missing from catalog", want)
		}
	}
	for _, pair := range [][2]string{
		{"javaaesbase64", "JAVA_AES_BASE64"},
		{"javaaesraw", "JAVA_AES_RAW"},
		{"csharpevalaesbase64", "CSHARP_EVAL_AES_BASE64"},
		{"csharpaesbase64", "CSHARP_AES_BASE64"},
		{"phpevalxorbase64", "PHP_EVAL_XOR_BASE64"},
		{"phpxorraw", "PHP_XOR_RAW"},
		{"aspxorbase64", "ASP_XOR_BASE64"},
	} {
		ref, ok := cat.ByCryptor[pair[0]]
		if !ok {
			t.Errorf("by_cryptor[%q] missing", pair[0])
			continue
		}
		if ref.Cryptor != pair[1] {
			t.Errorf("by_cryptor[%q].cryptor = %q, want %q", pair[0], ref.Cryptor, pair[1])
		}
		if ref.Payload == "" {
			t.Errorf("by_cryptor[%q].payload is empty", pair[0])
		}
	}
	if got := cat.CryptorAliases["phpxor"]; got != "PHP_EVAL_XOR_BASE64" {
		t.Errorf("alias phpxor = %q, want PHP_EVAL_XOR_BASE64", got)
	}
	if got := cat.CryptorAliases["aspxorbae64"]; got != "ASP_XOR_BASE64" {
		t.Errorf("alias aspxorbae64 = %q, want ASP_XOR_BASE64", got)
	}
	if got := cat.PayloadAliases["java"]; got != "JavaDynamicPayload" {
		t.Errorf("payload alias java = %q, want JavaDynamicPayload", got)
	}
	if len(cat.Encodings) == 0 {
		t.Errorf("encodings list is empty")
	}
}

func TestHelpStaticAndCatalog(t *testing.T) {
	b := testBridge(t)
	help := b.Help(context.Background())
	if !help.OK || help.Status != "help" {
		t.Fatalf("help = %+v", help)
	}
	for _, protocol := range help.Protocols {
		if protocol == "simplified" {
			t.Errorf("help must not advertise simplified protocol")
		}
	}
	if !help.TLSVerifyDefault {
		t.Errorf("tls_verify_default should be true")
	}
	for _, name := range []string{"url", "password", "secret_key", "payload", "cryptor", "encoding", "headers", "timeout", "tls_verify", "protocol"} {
		if _, ok := help.Parameters[name]; !ok {
			t.Errorf("help parameters missing %q", name)
		}
	}
	if len(help.OfficialCryptors) == 0 {
		t.Errorf("official cryptor list should be populated when jar/JDK are present")
	}
	if help.OfficialCatalogError != nil {
		t.Errorf("unexpected official_catalog_error: %+v", help.OfficialCatalogError)
	}
	if help.ReleaseTag != "3.1.9.1" {
		t.Errorf("help release_tag = %q", help.ReleaseTag)
	}
}

func TestKeyFingerprintDeterministic(t *testing.T) {
	const secretKey = "0123456789abcdef"
	got := KeyFingerprint(secretKey)
	// md5(secretKey)[:16] = 4032af8d61035123; sha256(keyX)[:16] = 83e38ba1b4f61677
	if got != "83e38ba1b4f61677" {
		t.Fatalf("KeyFingerprint = %q, want 83e38ba1b4f61677", got)
	}
	if again := KeyFingerprint(secretKey); again != got {
		t.Errorf("KeyFingerprint not deterministic: %q vs %q", got, again)
	}
	if other := KeyFingerprint("fedcba9876543210"); other == got {
		t.Errorf("different secret keys produced the same fingerprint %q", got)
	}
	if got != KeyFingerprintFromX("4032af8d61035123") {
		t.Errorf("KeyFingerprint must equal sha256(secretKeyX)[:16]")
	}
	if KeyFingerprint("") != "" {
		t.Errorf("empty secret key should have empty fingerprint")
	}
}

func TestGenerateOfficialShells(t *testing.T) {
	b := testBridge(t)
	const password = "s3cretPass"
	const secretKey = "0123456789abcdef"
	cases := []struct {
		name, container, cryptor, payload, wantPayload, wantCryptor string
		markers                                                     []string
		wantPassword                                                bool
	}{
		{"jsp-aes-base64", "jsp", "JAVA_AES_BASE64", "JavaDynamicPayload", "JavaDynamicPayload", "JAVA_AES_BASE64", []string{"<%!", `xc="`}, true},
		{"jsp-aes-raw", "jsp", "JAVA_AES_RAW", "", "JavaDynamicPayload", "JAVA_AES_RAW", []string{"<%!", `xc="`, "4032af8d61035123"}, false},
		{"jspx-aes-base64", "jspx", "JavaAesBase64", "", "JavaDynamicPayload", "JAVA_AES_BASE64", []string{"<jsp:root", `xc="`, "4032af8d61035123"}, true},
		{"aspx-eval-aes", "aspx", "CSharpEvalAesBase64", "", "CSharpDynamicPayload", "CSHARP_EVAL_AES_BASE64", []string{"<%@ Page", "Jscript"}, true},
		{"aspx-aes-base64", "aspx", "CSHARP_AES_BASE64", "", "CSharpDynamicPayload", "CSHARP_AES_BASE64", []string{"<%@ Page", "4032af8d61035123"}, true},
		{"ashx-aes-base64", "ashx", "CSharpAesBase64", "", "CSharpDynamicPayload", "CSHARP_AES_BASE64", []string{"<%@", `Class="Handler1"`, "4032af8d61035123"}, true},
		{"php-eval-xor", "php", "PhpXor", "", "PhpDynamicPayload", "PHP_EVAL_XOR_BASE64", []string{"<?php", "$_POST"}, true},
		{"php-xor-base64", "php", "PHP_XOR_BASE64", "", "PhpDynamicPayload", "PHP_XOR_BASE64", []string{"<?php", "4032af8d61035123"}, true},
		{"php-xor-raw", "php", "PhpXorRaw", "", "PhpDynamicPayload", "PHP_XOR_RAW", []string{"<?php", "function encode", "4032af8d61035123"}, false},
		{"asp-xor-base64", "asp", "AspXorBase64", "", "AspDynamicPayload", "ASP_XOR_BASE64", []string{"<%", "4032af8d61035123"}, true},
	}
	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := b.Generate(ctx, GenerateRequest{
				Container: tc.container, Password: password, SecretKey: secretKey,
				Payload: tc.payload, Cryptor: tc.cryptor, Encoding: "UTF-8", OutputName: "shell." + tc.container,
			})
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if !res.OK || res.Status != "generated" {
				t.Fatalf("result = %+v", res)
			}
			if res.Payload != tc.wantPayload || res.Cryptor != tc.wantCryptor {
				t.Errorf("resolved payload/cryptor = %q/%q, want %q/%q", res.Payload, res.Cryptor, tc.wantPayload, tc.wantCryptor)
			}
			if len(res.Content) == 0 || res.Size != len(res.Content) {
				t.Fatalf("content empty or size mismatch: %d/%d", len(res.Content), res.Size)
			}
			sum := sha256.Sum256(res.Content)
			wantSHA := hex.EncodeToString(sum[:])
			if res.SHA256 != wantSHA {
				t.Errorf("sha256 = %q, want %q", res.SHA256, wantSHA)
			}
			decoded, err := base64.StdEncoding.DecodeString(res.ContentBase64)
			if err != nil || string(decoded) != string(res.Content) {
				t.Errorf("content_base64 does not round-trip")
			}
			text := string(res.Content)
			if tc.wantPassword && !strings.Contains(text, password) {
				t.Errorf("generated shell does not reference the password (len=%d, head=%q)", len(text), headOf(text, 90))
			}
			for _, marker := range tc.markers {
				if !strings.Contains(text, marker) {
					t.Errorf("generated shell lacks marker %q: %q", marker, headOf(text, 100))
				}
			}
			if res.KeyFingerprint != KeyFingerprint(secretKey) {
				t.Errorf("key fingerprint = %q", res.KeyFingerprint)
			}
			if res.JARPath == "" || res.JARSHA256 != ExpectedJarSHA256 {
				t.Errorf("jar metadata = %q / %q", res.JARPath, res.JARSHA256)
			}
			if res.Version == "" || res.ReleaseTag != "3.1.9.1" {
				t.Errorf("version metadata = %q / %q", res.Version, res.ReleaseTag)
			}
			if res.Password != "" || res.SecretKey != "" {
				t.Errorf("secrets must be omitted by default")
			}
			raw, _ := json.Marshal(res)
			if strings.Contains(string(raw), password) || strings.Contains(string(raw), secretKey) {
				t.Errorf("result JSON leaks secrets: %s", headOf(string(raw), 160))
			}
			if !strings.Contains(string(raw), `"content_base64"`) || !strings.Contains(string(raw), `"sha256"`) {
				t.Errorf("result JSON missing content_base64/sha256")
			}
		})
	}
}

func headOf(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func TestGenerateIncludeSecretOnlyWhenAsked(t *testing.T) {
	b := testBridge(t)
	res, err := b.Generate(context.Background(), GenerateRequest{
		Container: "jsp", Password: "s3cretPass", SecretKey: "0123456789abcdef", IncludeSecret: true,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if res.Password != "s3cretPass" || res.SecretKey != "0123456789abcdef" {
		t.Errorf("IncludeSecret result missing secrets")
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), `"password":"s3cretPass"`) {
		t.Errorf("JSON should carry secrets only when include_secret=true")
	}
}

func TestGenerateUnsupportedCombinations(t *testing.T) {
	b := testBridge(t)
	ctx := context.Background()
	base := GenerateRequest{Password: "s3cretPass", SecretKey: "0123456789abcdef"}
	cases := []struct {
		name      string
		mutate    func(*GenerateRequest)
		wantCode  string
		wantPhase string
	}{
		{"bad-container", func(r *GenerateRequest) { r.Container = "war" }, CodeUnsupportedContainer, PhaseConfigure},
		{"bad-cryptor", func(r *GenerateRequest) { r.Container = "jsp"; r.Cryptor = "NoSuchCryptor" }, CodeUnsupportedCryptor, PhaseConfigure},
		{"container-cryptor-mismatch", func(r *GenerateRequest) { r.Container = "jsp"; r.Cryptor = "PHP_EVAL_XOR_BASE64" }, CodeUnsupportedCombination, PhaseConfigure},
		{"eval-on-ashx", func(r *GenerateRequest) { r.Container = "ashx"; r.Cryptor = "CSharpEvalAesBase64" }, CodeUnsupportedCombination, PhaseConfigure},
		{"payload-mismatch", func(r *GenerateRequest) {
			r.Container = "jsp"
			r.Cryptor = "JAVA_AES_BASE64"
			r.Payload = "CSharpDynamicPayload"
		}, CodeInvalidOptions, PhaseConfigure},
		{"empty-password", func(r *GenerateRequest) { r.Container = "jsp"; r.Password = "" }, CodeInvalidOptions, PhaseConfigure},
		{"empty-secret", func(r *GenerateRequest) { r.Container = "jsp"; r.SecretKey = "" }, CodeInvalidOptions, PhaseConfigure},
		{"bad-encoding", func(r *GenerateRequest) { r.Container = "jsp"; r.Encoding = "no-such-charset" }, CodeInvalidOptions, PhaseConfigure},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			req.Container = "jsp"
			tc.mutate(&req)
			res, err := b.Generate(ctx, req)
			if err == nil {
				t.Fatalf("Generate succeeded unexpectedly: %+v", res)
			}
			var gerr *Error
			if !errors.As(err, &gerr) {
				t.Fatalf("error is not *godzilla.Error: %T %v", err, err)
			}
			if gerr.Code != tc.wantCode {
				t.Errorf("code = %q, want %q (%v)", gerr.Code, tc.wantCode, err)
			}
			if gerr.Phase != tc.wantPhase {
				t.Errorf("phase = %q, want %q", gerr.Phase, tc.wantPhase)
			}
			if strings.Contains(err.Error(), "s3cretPass") || strings.Contains(err.Error(), "0123456789abcdef") {
				t.Errorf("error leaks secret: %v", err)
			}
		})
	}
}
