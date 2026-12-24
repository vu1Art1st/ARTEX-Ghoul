package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Autumn-27/artex/payloadfactory"
)

// TestPayloadGodzillaGeneratorWiring exercises the lead-wired bridge from
// payloadfactory to the official gsl5.jar generator. It skips when the offline
// JDK17 or the pinned JAR are not present in the workspace.
func TestPayloadGodzillaGeneratorWiring(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	jar := filepath.Join(root, "packaging", "godzilla", "gsl5.jar")
	jdk := filepath.Join(root, ".cache", "jdk17")
	if info, err := os.Stat(jar); err != nil || info.IsDir() {
		t.Skipf("gsl5.jar not present at %s", jar)
	}
	if info, err := os.Stat(filepath.Join(jdk, "bin", "javac")); err != nil || info.IsDir() {
		t.Skipf("JDK17 not present at %s", jdk)
	}
	t.Setenv("GHOUL_GODZILLA_JAR", jar)
	t.Setenv("GHOUL_JDK17_DIR", jdk)
	s := &Server{dataDir: t.TempDir(), m: &Manager{dir: t.TempDir()}}
	s.wirePayloadGodzillaGenerator()
	if payloadGodzillaGenerator == nil {
		t.Fatal("payloadGodzillaGenerator not wired")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	res, err := payloadGodzillaGenerator(ctx, payloadfactory.GodzillaGenerateRequest{
		Container: "jsp", Password: "integration-pw-123", SecretKey: "0123456789abcdef0123456789abcdef",
		Payload: "JavaDynamicPayload", Cryptor: "JAVA_AES_BASE64", Encoding: "UTF-8", OutputName: "shell.jsp",
	})
	if err != nil {
		t.Fatalf("generator failed: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("generated shell content is empty")
	}
	if res.Cryptor == "" || res.Payload == "" || res.Version == "" {
		t.Fatalf("missing provenance: %+v", map[string]any{"cryptor": res.Cryptor, "payload": res.Payload, "version": res.Version, "jar": res.JARSHA256})
	}
	if res.KeyFingerprint == "" {
		t.Fatal("missing key fingerprint")
	}
}
