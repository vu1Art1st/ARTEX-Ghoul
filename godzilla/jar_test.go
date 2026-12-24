package godzilla

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeJar(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveJarOrder(t *testing.T) {
	root, err := findRepoRoot()
	if err != nil {
		t.Skip("repository root not found")
	}
	dir := t.TempDir()
	explicit := writeFakeJar(t, dir, "explicit.jar", "explicit-jar-bytes")
	envJar := writeFakeJar(t, dir, "env.jar", "env-jar-bytes")
	dataDir := filepath.Join(dir, "data")
	dataJar := writeFakeJar(t, filepath.Join(dataDir, "tools", "godzilla"), "gsl5.jar", "data-jar-bytes")
	t.Setenv("ARTEX_GODZILLA_JAR", "")
	t.Setenv("GHOUL_GODZILLA_JAR", envJar)

	jar, err := ResolveJar(Config{JarPath: explicit, DataDir: dataDir})
	if err != nil {
		t.Fatalf("explicit: %v", err)
	}
	if jar.Path != explicit || jar.Source != "configured" {
		t.Errorf("explicit jar = %+v, want %s", jar, explicit)
	}
	if jar.Expected {
		t.Errorf("fake jar must not be reported as the expected vendored jar")
	}

	jar, err = ResolveJar(Config{DataDir: dataDir})
	if err != nil {
		t.Fatalf("env: %v", err)
	}
	if jar.Path != envJar || jar.Source != "env" {
		t.Errorf("env jar = %+v, want %s", jar, envJar)
	}

	t.Setenv("GHOUL_GODZILLA_JAR", "")
	jar, err = ResolveJar(Config{DataDir: dataDir})
	if err != nil {
		t.Fatalf("dataDir: %v", err)
	}
	if jar.Path != dataJar || jar.Source != "default" {
		t.Errorf("dataDir jar = %+v, want %s", jar, dataJar)
	}

	// packaging/godzilla/gsl5.jar fallback relative to the working directory.
	t.Chdir(root)
	jar, err = ResolveJar(Config{})
	if err != nil {
		t.Fatalf("packaging fallback: %v", err)
	}
	if jar.Path != filepath.Join(root, "packaging", "godzilla", "gsl5.jar") {
		t.Errorf("packaging fallback = %+v", jar)
	}
	if !jar.Expected || jar.SHA256 != ExpectedJarSHA256 {
		t.Errorf("vendored jar metadata = expected=%v sha=%q, want expected=true sha=%q", jar.Expected, jar.SHA256, ExpectedJarSHA256)
	}
	if jar.Size != ExpectedJarSize {
		t.Errorf("vendored jar size = %d, want %d", jar.Size, ExpectedJarSize)
	}
}

func TestResolveJarErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GHOUL_GODZILLA_JAR", "")
	t.Setenv("ARTEX_GODZILLA_JAR", "")

	if _, err := ResolveJar(Config{JarPath: filepath.Join(dir, "missing.jar")}); !IsCode(err, CodeOfficialUnavailable) {
		t.Errorf("missing explicit jar error = %v, want official_unavailable", err)
	}
	t.Setenv("GHOUL_GODZILLA_JAR", filepath.Join(dir, "missing-env.jar"))
	if _, err := ResolveJar(Config{}); !IsCode(err, CodeOfficialUnavailable) {
		t.Errorf("missing env jar error = %v, want official_unavailable", err)
	}
	// Empty file is rejected explicitly instead of failing later in javac.
	emptyJar := writeFakeJar(t, dir, "empty.jar", "")
	t.Setenv("GHOUL_GODZILLA_JAR", "")
	if _, err := ResolveJar(Config{JarPath: emptyJar}); !IsCode(err, CodeOfficialUnavailable) {
		t.Errorf("empty jar error = %v, want official_unavailable", err)
	}
}

func repoTestJDK(t *testing.T, root string) string {
	t.Helper()
	jdk := strings.TrimSpace(os.Getenv("GHOUL_JDK17_DIR"))
	if jdk == "" {
		jdk = filepath.Join(root, ".cache", "jdk17")
	}
	if _, err := os.Stat(filepath.Join(jdk, "bin", "java")); err != nil {
		t.Skip("JDK17 not available at " + jdk)
	}
	return jdk
}

func TestResolveJDKExplicitAndEnv(t *testing.T) {
	root, err := findRepoRoot()
	if err != nil {
		t.Skip("repository root not found")
	}
	jdkDir := repoTestJDK(t, root)
	ctx := context.Background()
	t.Setenv("GHOUL_JDK17_DIR", "")
	t.Setenv("GHOUL_JAVA_HOME", "")
	t.Setenv("JAVA_HOME", "")

	jdk, err := ResolveJDK(ctx, Config{JDK17Dir: jdkDir})
	if err != nil {
		t.Fatalf("explicit JDK: %v", err)
	}
	if jdk.Source != "configured" || jdk.Home != jdkDir {
		t.Errorf("jdk = %+v", jdk)
	}
	if !strings.HasPrefix(jdk.Version, "17") {
		t.Errorf("jdk version = %q, want 17.x", jdk.Version)
	}
	if _, err := os.Stat(jdk.Java); err != nil {
		t.Errorf("resolved java missing: %v", err)
	}
	if _, err := os.Stat(jdk.Javac); err != nil {
		t.Errorf("resolved javac missing: %v", err)
	}

	// Env resolution when no explicit Config field is set (dataDir empty).
	t.Setenv("GHOUL_JDK17_DIR", jdkDir)
	jdk, err = ResolveJDK(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("env JDK: %v", err)
	}
	if jdk.Source != "env" {
		t.Errorf("env jdk source = %q", jdk.Source)
	}
}

func TestResolveJDKDataDirBeforePath(t *testing.T) {
	root, err := findRepoRoot()
	if err != nil {
		t.Skip("repository root not found")
	}
	sourceJDK := repoTestJDK(t, root)
	t.Setenv("GHOUL_JDK17_DIR", "")
	t.Setenv("GHOUL_JAVA_HOME", "")
	t.Setenv("JAVA_HOME", "")
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "tools"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sourceJDK, filepath.Join(dataDir, "tools", "jdk17")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	jdk, err := ResolveJDK(context.Background(), Config{DataDir: dataDir})
	if err != nil {
		t.Fatalf("dataDir JDK: %v", err)
	}
	if jdk.Source != "dataDir" {
		t.Errorf("jdk source = %q, want dataDir (dataDir must win over PATH)", jdk.Source)
	}
}

func TestResolveJDKExplicitMissingIsLoud(t *testing.T) {
	t.Setenv("GHOUL_JDK17_DIR", "")
	t.Setenv("GHOUL_JAVA_HOME", "")
	t.Setenv("JAVA_HOME", "")
	missing := filepath.Join(t.TempDir(), "no-such-jdk")
	_, err := ResolveJDK(context.Background(), Config{JDK17Dir: missing})
	if !IsCode(err, CodeOfficialUnavailable) {
		t.Fatalf("err = %v, want official_unavailable", err)
	}
	if !strings.Contains(err.Error(), "JDK") {
		t.Errorf("error should mention JDK: %v", err)
	}
}

func TestResolveRuntimeAndJavaMajor(t *testing.T) {
	root, err := findRepoRoot()
	if err != nil {
		t.Skip("repository root not found")
	}
	jarPath := filepath.Join(root, "packaging", "godzilla", "gsl5.jar")
	if _, err := os.Stat(jarPath); err != nil {
		t.Skip("gsl5.jar not available")
	}
	jdkDir := repoTestJDK(t, root)
	cfg := DefaultConfig(t.TempDir())
	cfg.JarPath = jarPath
	cfg.JDK17Dir = jdkDir
	rt, err := Resolve(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !rt.Jar.Expected || rt.Jar.SHA256 != ExpectedJarSHA256 {
		t.Errorf("runtime jar = %+v", rt.Jar)
	}
	if rt.JDK.Home != jdkDir {
		t.Errorf("runtime jdk = %+v", rt.JDK)
	}

	cases := map[string]int{"17.0.21.1": 17, "17": 17, "1.8.0_431": 8, "21.0.1": 21, "v17.0.2": 17}
	for version, want := range cases {
		got, ok := javaMajor(version)
		if !ok || got != want {
			t.Errorf("javaMajor(%q) = %d,%v want %d,true", version, got, ok, want)
		}
	}
	if _, ok := javaMajor(""); ok {
		t.Errorf("javaMajor(empty) should not succeed")
	}
}

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig("/data/ghoul")
	if cfg.DataDir != "/data/ghoul" || cfg.TLSVerifyDefault != true || cfg.Timeout <= 0 {
		t.Errorf("DefaultConfig = %+v", cfg)
	}
	if _, err := ResolveJar(Config{JarPath: "/definitely/missing.jar"}); err == nil {
		t.Errorf("missing jar should error")
	} else {
		var gerr *Error
		if !errors.As(err, &gerr) {
			t.Errorf("error type = %T", err)
		}
	}
}
