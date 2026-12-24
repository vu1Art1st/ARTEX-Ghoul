package godzilla

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBridgeTimeout bounds one Java helper process when Config.Timeout is zero.
	DefaultBridgeTimeout = 60 * time.Second
	// DefaultTimeoutSeconds is the default per-request connect/read timeout for target I/O.
	DefaultTimeoutSeconds = 10.0
	// MinTimeoutSeconds / MaxTimeoutSeconds bound the target timeout setting.
	MinTimeoutSeconds = 0.5
	MaxTimeoutSeconds = 120.0
	// MaxFileBytes bounds one ReadFile/WriteFile payload.
	MaxFileBytes = 32 << 20
	// ExpectedJarSHA256 / ExpectedJarSize identify the vendored official GSL5 3.1.9.2 jar.
	ExpectedJarSHA256 = "b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31"
	ExpectedJarSize   = 80296769
)

// Config controls jar/JDK resolution, bridge caching and default TLS behavior.
// Use DefaultConfig to get the documented defaults (60s bridge timeout, TLS
// verification enabled).
type Config struct {
	DataDir          string
	JarPath          string
	JDK17Dir         string
	JavaHome         string
	Timeout          time.Duration
	TLSVerifyDefault bool
	// AutoInstallJDK lets EnsureJDK run `mise install java@17` when resolution
	// fails; default false (never install silently).
	AutoInstallJDK bool
}

// Options is an alias for Config.
type Options = Config

// DefaultConfig returns the documented defaults for a data directory.
func DefaultConfig(dataDir string) Config {
	return Config{DataDir: dataDir, Timeout: DefaultBridgeTimeout, TLSVerifyDefault: true}
}

func (c Config) normalized() Config {
	if c.Timeout <= 0 {
		c.Timeout = DefaultBridgeTimeout
	}
	return c
}

// Jar describes the resolved GSL5 jar.
type Jar struct {
	Path     string
	SHA256   string
	Size     int64
	Expected bool // true when the file matches the vendored 3.1.9.2 size + SHA256
	Source   string
}

// JDK describes the resolved JDK17 used to compile/run the Java helper.
type JDK struct {
	Home    string
	Java    string
	Javac   string
	Version string
	Source  string
}

// Runtime is the pair of jar + JDK needed by the bridge.
type Runtime struct {
	Jar Jar
	JDK JDK
}

// Resolve resolves both the jar and the JDK without compiling anything.
func Resolve(ctx context.Context, cfg Config) (Runtime, error) {
	jar, err := ResolveJar(cfg)
	if err != nil {
		return Runtime{}, err
	}
	jdk, err := ResolveJDK(ctx, cfg)
	if err != nil {
		return Runtime{}, err
	}
	return Runtime{Jar: jar, JDK: jdk}, nil
}

// ResolveJar locates the GSL5 jar. Order: Config.JarPath -> GHOUL_GODZILLA_JAR
// (ARTEX_ fallback) -> <dataDir>/tools/godzilla/gsl5.jar ->
// packaging/godzilla/gsl5.jar (cwd, executable dir, parent of executable dir).
func ResolveJar(cfg Config) (Jar, error) {
	if explicit := strings.TrimSpace(cfg.JarPath); explicit != "" {
		return loadJar(explicit, "configured")
	}
	if env := strings.TrimSpace(os.Getenv("GHOUL_GODZILLA_JAR")); env != "" {
		return loadJar(env, "env")
	}
	if env := strings.TrimSpace(os.Getenv("ARTEX_GODZILLA_JAR")); env != "" {
		return loadJar(env, "env")
	}
	var candidates []string
	if strings.TrimSpace(cfg.DataDir) != "" {
		candidates = append(candidates, filepath.Join(cfg.DataDir, "tools", "godzilla", "gsl5.jar"))
		// Catalog-installed godzilla manifest lands at <dataDir>/tools/gsl5.jar.
		candidates = append(candidates, filepath.Join(cfg.DataDir, "tools", "gsl5.jar"))
	}
	candidates = append(candidates, filepath.Join("packaging", "godzilla", "gsl5.jar"))
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, "packaging", "godzilla", "gsl5.jar"))
		candidates = append(candidates, filepath.Join(dir, "..", "packaging", "godzilla", "gsl5.jar"))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return loadJar(candidate, "default")
		}
	}
	return Jar{}, newError(PhaseConfigure, CodeOfficialUnavailable,
		"未找到 Godzilla gsl5.jar：请设置 GHOUL_GODZILLA_JAR / godzilla_jar，或放置到 <dataDir>/tools/godzilla/gsl5.jar、<dataDir>/tools/gsl5.jar 或 packaging/godzilla/gsl5.jar")
}

func loadJar(path, source string) (Jar, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Jar{}, newError(PhaseConfigure, CodeOfficialUnavailable, "Godzilla gsl5.jar 路径无效: "+path)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return Jar{}, newError(PhaseConfigure, CodeOfficialUnavailable, "Godzilla gsl5.jar 不存在或不是文件: "+abs+"（来源 "+source+"）")
	}
	if info.Size() == 0 {
		return Jar{}, newError(PhaseConfigure, CodeOfficialUnavailable, "Godzilla gsl5.jar 为空文件: "+abs)
	}
	f, err := os.Open(abs)
	if err != nil {
		return Jar{}, newError(PhaseConfigure, CodeOfficialUnavailable, "无法读取 Godzilla gsl5.jar: "+abs+": "+err.Error())
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return Jar{}, newError(PhaseConfigure, CodeOfficialUnavailable, "计算 Godzilla gsl5.jar SHA256 失败: "+err.Error())
	}
	sha := hex.EncodeToString(h.Sum(nil))
	return Jar{
		Path:     abs,
		SHA256:   sha,
		Size:     info.Size(),
		Expected: sha == ExpectedJarSHA256 && info.Size() == ExpectedJarSize,
		Source:   source,
	}, nil
}

// ResolveJDK locates a JDK17. Order: Config.JDK17Dir -> Config.JavaHome ->
// GHOUL_JDK17_DIR -> GHOUL_JAVA_HOME -> <dataDir>/tools/jdk17 -> host PATH
// java+javac -> mise-managed java@17. Explicit locations that exist but are
// unusable fail loudly instead of silently falling through.
func ResolveJDK(ctx context.Context, cfg Config) (JDK, error) {
	return ensureJDK(ctx, cfg, false)
}

// EnsureJDK resolves a JDK17. When Config.AutoInstallJDK is true and only mise
// is available, it runs `mise install java@17` once before re-resolving; by
// default it never installs anything and returns a clear error instead.
func EnsureJDK(ctx context.Context, cfg Config) (JDK, error) {
	return ensureJDK(ctx, cfg, cfg.AutoInstallJDK)
}

func ensureJDK(ctx context.Context, cfg Config, allowInstall bool) (JDK, error) {
	type candidate struct {
		dir    string
		source string
		exists bool
	}
	var explicit []candidate
	if v := strings.TrimSpace(cfg.JDK17Dir); v != "" {
		explicit = append(explicit, candidate{v, "configured", true})
	}
	if v := strings.TrimSpace(cfg.JavaHome); v != "" {
		explicit = append(explicit, candidate{v, "configured", true})
	}
	if v := strings.TrimSpace(os.Getenv("GHOUL_JDK17_DIR")); v != "" {
		explicit = append(explicit, candidate{v, "env", true})
	}
	if v := strings.TrimSpace(os.Getenv("GHOUL_JAVA_HOME")); v != "" {
		explicit = append(explicit, candidate{v, "env", true})
	}
	if v := strings.TrimSpace(os.Getenv("JAVA_HOME")); v != "" {
		explicit = append(explicit, candidate{v, "env JAVA_HOME", false})
	}
	for _, cand := range explicit {
		jdk, err := validateJDKDir(ctx, cand.dir, cand.source)
		if err != nil {
			if cand.exists {
				return JDK{}, err
			}
			continue
		}
		return jdk, nil
	}
	if strings.TrimSpace(cfg.DataDir) != "" {
		dataDirJDK := filepath.Join(cfg.DataDir, "tools", "jdk17")
		if info, err := os.Stat(dataDirJDK); err == nil && info.IsDir() {
			jdk, verr := validateJDKDir(ctx, dataDirJDK, "dataDir")
			if verr != nil {
				return JDK{}, verr
			}
			return jdk, nil
		}
	}
	javaPath, javaErr := exec.LookPath("java")
	javacPath, javacErr := exec.LookPath("javac")
	if javaErr == nil && javacErr == nil {
		version, verr := javaVersion(ctx, javaPath)
		if verr == nil {
			if major, ok := javaMajor(version); ok && major >= 17 {
				return JDK{Home: "", Java: javaPath, Javac: javacPath, Version: version, Source: "path"}, nil
			}
		}
	}
	miseJDK, miseErr := miseResolve(ctx, allowInstall)
	if miseErr == nil {
		return miseJDK, nil
	}
	msg := "未找到可用 JDK17：请设置 GHOUL_JDK17_DIR / jdk17_dir（含 bin/java 与 bin/javac），或安装到 <dataDir>/tools/jdk17，或在宿主 PATH 提供 JDK17 的 java+javac，或执行 mise install java@17"
	if miseErr != nil && miseErr.Error() != "mise not found" {
		msg += "（mise: " + miseErr.Error() + "）"
	}
	return JDK{}, newError(PhaseConfigure, CodeOfficialUnavailable, msg)
}

func validateJDKDir(ctx context.Context, dir, source string) (JDK, error) {
	abs, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return JDK{}, newError(PhaseConfigure, CodeOfficialUnavailable, "JDK 目录无效: "+dir)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return JDK{}, newError(PhaseConfigure, CodeOfficialUnavailable, "JDK 目录不存在: "+abs+"（来源 "+source+"）")
	}
	javaPath := firstExistingFile(filepath.Join(abs, "bin", "java"), filepath.Join(abs, "bin", "java.exe"))
	javacPath := firstExistingFile(filepath.Join(abs, "bin", "javac"), filepath.Join(abs, "bin", "javac.exe"))
	if javaPath == "" || javacPath == "" {
		return JDK{}, newError(PhaseConfigure, CodeOfficialUnavailable, "JDK 目录不完整（需要 bin/java 与 bin/javac）: "+abs)
	}
	version, verr := javaVersion(ctx, javaPath)
	if verr != nil {
		return JDK{}, newError(PhaseConfigure, CodeOfficialUnavailable, "无法执行 "+javaPath+" -version: "+verr.Error())
	}
	major, ok := javaMajor(version)
	if !ok || major < 17 {
		return JDK{}, newError(PhaseConfigure, CodeOfficialUnavailable, "需要 JDK17，但 "+abs+" 报告 Java "+version)
	}
	return JDK{Home: abs, Java: javaPath, Javac: javacPath, Version: version, Source: source}, nil
}

func firstExistingFile(paths ...string) string {
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

var javaVersionRe = regexp.MustCompile(`version "([^"]+)"`)

func javaVersion(ctx context.Context, javaPath string) (string, error) {
	stdout, stderr, err := runCommand(ctx, 15*time.Second, javaPath, "-version")
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(stderr)))
	}
	combined := string(stderr) + "\n" + string(stdout)
	if m := javaVersionRe.FindStringSubmatch(combined); len(m) == 2 {
		return m[1], nil
	}
	for _, line := range strings.Split(combined, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line, nil
		}
	}
	return "", fmt.Errorf("java -version returned no version text")
}

func javaMajor(version string) (int, bool) {
	version = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(version), "v"))
	if version == "" {
		return 0, false
	}
	parts := strings.Split(version, ".")
	if len(parts) >= 2 && parts[0] == "1" {
		n, err := strconv.Atoi(parts[1])
		return n, err == nil
	}
	first := parts[0]
	for i := 0; i < len(first); i++ {
		if first[i] < '0' || first[i] > '9' {
			first = first[:i]
			break
		}
	}
	n, err := strconv.Atoi(first)
	return n, err == nil
}

func miseResolve(ctx context.Context, allowInstall bool) (JDK, error) {
	misePath, err := exec.LookPath("mise")
	if err != nil {
		return JDK{}, fmt.Errorf("mise not found")
	}
	if allowInstall {
		_, _, _ = runCommand(ctx, 5*time.Minute, misePath, "install", "java@17")
	}
	if out, _, err := runCommand(ctx, 15*time.Second, misePath, "where", "java@17"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			dir := strings.TrimSpace(line)
			if dir == "" {
				continue
			}
			if jdk, verr := validateJDKDir(ctx, dir, "mise"); verr == nil {
				return jdk, nil
			}
		}
	}
	if out, _, err := runCommand(ctx, 15*time.Second, misePath, "which", "java"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			path := strings.TrimSpace(line)
			if path == "" {
				continue
			}
			home := filepath.Dir(filepath.Dir(path))
			if jdk, verr := validateJDKDir(ctx, home, "mise"); verr == nil {
				return jdk, nil
			}
		}
	}
	return JDK{}, fmt.Errorf("mise 未安装 java@17（可执行 mise install java@17）")
}

func runCommand(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, []byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return stdout.Bytes(), stderr.Bytes(), fmt.Errorf("timeout after %s", timeout)
	}
	return stdout.Bytes(), stderr.Bytes(), err
}
