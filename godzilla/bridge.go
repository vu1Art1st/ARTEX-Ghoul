package godzilla

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// GodzillaBridge.java is our own adapter source; it is compiled at runtime
// against the resolved GSL5 jar and never modified on disk.
//
//go:embed GodzillaBridge.java
var bridgeSource []byte

const (
	maxBridgeStdout  = 64 << 20
	maxBridgeStderr  = 256 << 10
	compileTimeout   = 60 * time.Second
	maxErrorRunes    = 600
	maxBasicsRunes   = 2048
	javaMainClass    = "GodzillaBridge"
	bridgeSourceName = "GodzillaBridge.java"
	classFileName    = "GodzillaBridge.class"
)

var errOutputLimit = errors.New("bridge output limit exceeded")

// Bridge compiles and invokes the Java helper against the resolved GSL5 jar.
// It caches the resolved runtime, compiled classes and protocol catalog; the
// zero value is not usable, call New.
type Bridge struct {
	cfg     Config
	mu      sync.Mutex
	prep    *prepared
	catalog *Catalog
}

// New creates a bridge for cfg. Configuration errors (missing jar/JDK, compile
// failures) are reported by the operations, not here.
func New(cfg Config) *Bridge {
	return &Bridge{cfg: cfg.normalized()}
}

type prepared struct {
	rt       Runtime
	cacheDir string
}

func (b *Bridge) prepare(ctx context.Context) (*prepared, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.prep != nil {
		return b.prep, nil
	}
	rt, err := Resolve(ctx, b.cfg)
	if err != nil {
		return nil, err
	}
	cacheRoot := filepath.Join(os.TempDir(), "ghoul-godzilla")
	if strings.TrimSpace(b.cfg.DataDir) != "" {
		cacheRoot = filepath.Join(b.cfg.DataDir, "tools", "godzilla")
	}
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		return nil, newError(PhaseConfigure, CodeOfficialUnavailable, "无法创建 Godzilla 桥缓存目录: "+err.Error())
	}
	srcHash := sha256Hex(bridgeSource)
	jarPrefix := rt.Jar.SHA256
	if len(jarPrefix) > 16 {
		jarPrefix = jarPrefix[:16]
	}
	cacheKey := sha256Hex([]byte(jarPrefix + srcHash))
	cacheDir := filepath.Join(cacheRoot, "bridge-"+cacheKey)
	if err := compileBridge(ctx, rt, cacheDir); err != nil {
		return nil, err
	}
	b.prep = &prepared{rt: rt, cacheDir: cacheDir}
	return b.prep, nil
}

func compileBridge(ctx context.Context, rt Runtime, cacheDir string) error {
	classFile := filepath.Join(cacheDir, classFileName)
	jarInfo, jarStatErr := os.Stat(rt.Jar.Path)
	if classInfo, err := os.Stat(classFile); err == nil && classInfo.Mode().IsRegular() && jarStatErr == nil && !classInfo.ModTime().Before(jarInfo.ModTime()) {
		return nil
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return newError(PhaseConfigure, CodeOfficialUnavailable, "无法创建 Godzilla 桥编译缓存: "+err.Error())
	}
	srcPath := filepath.Join(cacheDir, bridgeSourceName)
	if existing, err := os.ReadFile(srcPath); err != nil || !bytes.Equal(existing, bridgeSource) {
		if err := os.WriteFile(srcPath, bridgeSource, 0o600); err != nil {
			return newError(PhaseConfigure, CodeOfficialUnavailable, "无法写入 Godzilla 桥源码缓存: "+err.Error())
		}
	}
	cctx, cancel := context.WithTimeout(ctx, compileTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, rt.JDK.Javac, "-encoding", "UTF-8", "-cp", rt.Jar.Path, "-d", cacheDir, srcPath)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	runErr := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return newError(PhaseConfigure, CodeBridgeCompileFailed, "Godzilla Java 桥编译超时（60s）")
	}
	if runErr != nil {
		detail := truncateRunes(strings.TrimSpace(output.String()), maxErrorRunes)
		return &Error{Phase: PhaseConfigure, Code: CodeBridgeCompileFailed, Message: "Godzilla Java 桥编译失败: " + runErr.Error(), JavaError: detail}
	}
	if info, err := os.Stat(classFile); err != nil || !info.Mode().IsRegular() {
		return newError(PhaseConfigure, CodeBridgeCompileFailed, "Godzilla Java 桥编译后未生成 "+classFileName)
	}
	return nil
}

// javaRequest is the JSON document handed to GodzillaBridge via a private temp
// file (never via argv, so passwords/keys do not show up in process listings).
type javaRequest struct {
	Operation     string            `json:"operation"`
	URL           string            `json:"url,omitempty"`
	Password      string            `json:"password,omitempty"`
	SecretKey     string            `json:"secret_key,omitempty"`
	Payload       string            `json:"payload,omitempty"`
	Cryptor       string            `json:"cryptor,omitempty"`
	Encoding      string            `json:"encoding,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Timeout       float64           `json:"timeout,omitempty"`
	VerifyTLS     *bool             `json:"verify_tls,omitempty"`
	Protocol      string            `json:"protocol,omitempty"`
	Container     string            `json:"container,omitempty"`
	OutputName    string            `json:"output_name,omitempty"`
	IncludeSecret bool              `json:"include_secret,omitempty"`
	Command       string            `json:"command,omitempty"`
	Path          string            `json:"path,omitempty"`
	DataBase64    string            `json:"data_base64,omitempty"`
}

// javaResponse is the union of every JSON shape the helper can emit.
type javaResponse struct {
	OK             bool             `json:"ok"`
	Status         string           `json:"status"`
	Operation      string           `json:"operation"`
	Connected      bool             `json:"connected"`
	Phase          string           `json:"phase"`
	Code           string           `json:"code"`
	Error          string           `json:"error"`
	JavaError      string           `json:"java_error"`
	KeyFingerprint string           `json:"key_fingerprint"`
	Payload        string           `json:"payload"`
	Cryptor        string           `json:"cryptor"`
	Alive          bool             `json:"alive"`
	BasicsInfo     string           `json:"basics_info"`
	ReleaseTag     string           `json:"release_tag"`
	Version        string           `json:"version"`
	Payloads       []CatalogPayload `json:"payloads"`
	Cryptors       []string         `json:"cryptors"`
	Encodings      []string         `json:"encodings"`
	Container      string           `json:"container"`
	Encoding       string           `json:"encoding"`
	OutputName     string           `json:"output_name"`
	ContentBase64  string           `json:"content_base64"`
	Size           int              `json:"size"`
	SHA256         string           `json:"sha256"`
	Password       string           `json:"password"`
	SecretKey      string           `json:"secret_key"`
	Stdout         string           `json:"stdout"`
	Path           string           `json:"path"`
	Bytes          int              `json:"bytes"`
}

func (b *Bridge) run(ctx context.Context, req *javaRequest, timeoutSeconds float64) (*javaResponse, error) {
	prep, err := b.prepare(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, newError(PhaseConfigure, CodeBridgeFailed, "无法序列化 Godzilla 桥请求: "+err.Error())
	}
	tmp, err := os.CreateTemp("", "ghoul-godzilla-req-*.json")
	if err != nil {
		return nil, newError(PhaseConfigure, CodeBridgeFailed, "无法创建 Godzilla 桥请求临时文件: "+err.Error())
	}
	reqPath := tmp.Name()
	defer os.Remove(reqPath)
	_ = tmp.Chmod(0o600)
	if _, werr := tmp.Write(payload); werr != nil {
		_ = tmp.Close()
		return nil, newError(PhaseConfigure, CodeBridgeFailed, "写入 Godzilla 桥请求临时文件失败: "+werr.Error())
	}
	if cerr := tmp.Close(); cerr != nil {
		return nil, newError(PhaseConfigure, CodeBridgeFailed, "关闭 Godzilla 桥请求临时文件失败: "+cerr.Error())
	}
	budget := b.cfg.Timeout
	if budget <= 0 {
		budget = DefaultBridgeTimeout
	}
	if timeoutSeconds > 0 {
		need := time.Duration(timeoutSeconds*float64(time.Second))*2 + 15*time.Second
		if need > budget {
			budget = need
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	classpath := prep.rt.Jar.Path + string(os.PathListSeparator) + prep.cacheDir
	cmd := exec.CommandContext(runCtx, prep.rt.JDK.Java, "-Djava.awt.headless=true", "-cp", classpath, javaMainClass, reqPath)
	var stdout, stderr limitedBuffer
	stdout.max = maxBridgeStdout
	stderr.max = maxBridgeStderr
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	secrets := requestSecrets(req)
	if stdout.overflow {
		return nil, &Error{Phase: PhaseConfigure, Code: CodeOutputTooLarge, Message: "Godzilla 桥输出超过上限（64MB）", KeyFingerprint: KeyFingerprint(req.SecretKey)}
	}
	if runErr != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return nil, &Error{Phase: PhaseConfigure, Code: CodeBridgeTimeout, Message: fmt.Sprintf("Godzilla Java 桥执行超时（%s）", budget), KeyFingerprint: KeyFingerprint(req.SecretKey)}
		}
		if ctx.Err() != nil {
			return nil, &Error{Phase: PhaseConfigure, Code: CodeBridgeTimeout, Message: "Godzilla Java 桥请求已取消或超时: " + ctx.Err().Error(), KeyFingerprint: KeyFingerprint(req.SecretKey)}
		}
		if resp, perr := parseBridgeOutput(stdout.Bytes()); perr == nil {
			return resp, nil
		}
		detail := truncateRunes(redactSecrets(strings.TrimSpace(stderr.String()), secrets...), maxErrorRunes)
		return nil, &Error{Phase: PhaseConfigure, Code: CodeBridgeFailed, Message: "Godzilla Java 桥执行失败: " + runErr.Error(), JavaError: detail, KeyFingerprint: KeyFingerprint(req.SecretKey)}
	}
	resp, perr := parseBridgeOutput(stdout.Bytes())
	if perr != nil {
		detail := truncateRunes(redactSecrets(strings.TrimSpace(stderr.String()), secrets...), maxErrorRunes)
		return nil, &Error{Phase: PhaseConfigure, Code: CodeBridgeOutputInvalid, Message: "Godzilla Java 桥未返回有效 JSON 结果", JavaError: detail, KeyFingerprint: KeyFingerprint(req.SecretKey)}
	}
	return resp, nil
}

func parseBridgeOutput(stdout []byte) (*javaResponse, error) {
	text := strings.TrimSpace(string(stdout))
	if text == "" {
		return nil, errors.New("empty bridge output")
	}
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") || !strings.HasSuffix(line, "}") {
			continue
		}
		var resp javaResponse
		if err := json.Unmarshal([]byte(line), &resp); err == nil {
			return &resp, nil
		}
	}
	return nil, errors.New("no JSON object found in bridge output")
}

type limitedBuffer struct {
	buf      bytes.Buffer
	max      int
	overflow bool
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	if w.max > 0 && w.buf.Len()+len(p) > w.max {
		w.overflow = true
		return 0, errOutputLimit
	}
	return w.buf.Write(p)
}

func (w *limitedBuffer) Bytes() []byte { return w.buf.Bytes() }

func (w *limitedBuffer) String() string { return w.buf.String() }

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func requestSecrets(req *javaRequest) []string {
	if req == nil {
		return nil
	}
	return []string{req.SecretKey, req.Password}
}

// redactSecrets replaces known secrets in diagnostic text. Long secrets are
// replaced anywhere; short ones (<4 chars) only when they stand alone, so a
// one/two/three-character password does not mangle unrelated words.
func redactSecrets(text string, secrets ...string) string {
	if text == "" {
		return ""
	}
	uniq := make([]string, 0, len(secrets))
	seen := make(map[string]bool, len(secrets))
	for _, secret := range secrets {
		if secret == "" || seen[secret] {
			continue
		}
		seen[secret] = true
		uniq = append(uniq, secret)
	}
	sort.SliceStable(uniq, func(i, j int) bool { return len(uniq[i]) > len(uniq[j]) })
	out := text
	for _, secret := range uniq {
		if len(secret) >= 4 {
			out = strings.ReplaceAll(out, secret, "***")
		} else {
			out = replaceToken(out, secret)
		}
	}
	return out
}

func replaceToken(text, token string) string {
	if token == "" {
		return text
	}
	var out strings.Builder
	index := 0
	for index < len(text) {
		found := strings.Index(text[index:], token)
		if found < 0 {
			out.WriteString(text[index:])
			break
		}
		found += index
		end := found + len(token)
		leftOK := found == 0 || !isWordByte(text[found-1])
		rightOK := end >= len(text) || !isWordByte(text[end])
		if leftOK && rightOK {
			out.WriteString(text[index:found])
			out.WriteString("***")
			index = end
		} else {
			out.WriteString(text[index : found+1])
			index = found + 1
		}
	}
	return out.String()
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func truncateRunes(text string, max int) string {
	if text == "" || max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return string(runes[:max]) + "...[truncated]"
}

func codeOr(code, fallback string) string {
	if strings.TrimSpace(code) != "" {
		return code
	}
	return fallback
}

func responseErr(op string, resp *javaResponse, req *javaRequest) *Error {
	secrets := requestSecrets(req)
	phase := resp.Phase
	if phase == "" {
		phase = PhaseConfigure
	}
	fp := resp.KeyFingerprint
	if fp == "" {
		fp = KeyFingerprint(req.SecretKey)
	}
	return &Error{
		Phase:          phase,
		Code:           codeOr(resp.Code, CodeProtocolError),
		Message:        truncateRunes(redactSecrets(resp.Error, secrets...), maxErrorRunes),
		JavaError:      truncateRunes(redactSecrets(resp.JavaError, secrets...), maxErrorRunes),
		KeyFingerprint: fp,
	}
}
