// Package payloadfactory builds self-contained WebShell deliverable bundles for
// the Godzilla and suo5 families. Every bundle is written under
// <workspace>/artifacts/payload-factory/<id>/ with directory mode 0700 and file
// mode 0600, and contains a shell file, client-config.json (operator-side real
// credentials), a plain HTTP reachability checker (verify.py), a tunnel helper
// (start_tunnel.py), a parameterized request.http reference, metadata.json and a
// Chinese report.md. Nothing here contacts a target or fabricates verification
// evidence.
//
// The package is pure Go (stdlib only). The Godzilla family delegates payload
// generation to an injected hook (GodzillaGenerateHook) so the actual official
// generator lives in the godzilla package; the suo5 family copies pinned MIT
// server templates verbatim.
package payloadfactory

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Family identifiers accepted by Request.Family.
const (
	FamilyGodzilla = "godzilla"
	FamilySuo5     = "suo5"
)

// Deliverable file names inside a bundle directory.
const (
	ClientConfigFile = "client-config.json"
	VerifyScriptFile = "verify.py"
	StartTunnelFile  = "start_tunnel.py"
	RequestFile      = "request.http"
	MetadataFile     = "metadata.json"
	ReportFile       = "report.md"
)

// Schema and tool metadata.
const (
	// SchemaVersion is the metadata.json schema version.
	SchemaVersion = 1
	// ToolVersion identifies the generator that produced a bundle.
	ToolVersion = "1.0.0"
	// DefaultMaxBytes caps every generated file when Request.MaxBytes is unset.
	DefaultMaxBytes int64 = 10 * 1024 * 1024
	// DefaultLocalPort is the default local SOCKS5 listen port for suo5 bundles.
	DefaultLocalPort = 1111

	// GodzillaVersion and GodzillaJARSHA256 describe the pinned default gsl5.jar.
	// A generator hook may report the resolved jar version/hash; these values
	// are used only when the hook leaves them empty.
	GodzillaVersion     = "3.1.9.2"
	GodzillaJARSHA256   = "b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31"
	GodzillaRepository  = "https://github.com/kali789123/GodzillaSuper"
	GodzillaLicenseNote = "no project-level open-source license; bundled third-party licenses under packaging/godzilla/licenses"

	// Suo5SourceVersion, Suo5SourceCommit and Suo5Repository pin the upstream
	// server templates copied by the suo5 family.
	Suo5Repository    = "https://github.com/zema1/suo5"
	Suo5SourceVersion = "v2.2.0"
	Suo5SourceCommit  = "6904c18e276c2dc36250838d68135a5893c4f66b"
	Suo5SourceLicense = "MIT"
)

// Structured error codes returned by this package.
const (
	CodeInvalidOptions    = "invalid_options"
	CodeUnsupported       = "unsupported"
	CodeMissingDependency = "missing_dependency"
	CodeGeneratorFailed   = "generator_failed"
	CodeArtifactTooLarge  = "artifact_too_large"
	CodeIOError           = "io_error"
)

// Error is the structured error returned by Generate. Code classifies the
// failure, Phase locates it in the pipeline and Message is safe to show to an
// agent (never contains credentials).
type Error struct {
	Code      string   `json:"code"`
	Phase     string   `json:"phase,omitempty"`
	Message   string   `json:"message"`
	Supported []string `json:"supported,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Phase != "" {
		return fmt.Sprintf("payloadfactory %s (%s): %s", e.Code, e.Phase, e.Message)
	}
	return fmt.Sprintf("payloadfactory %s: %s", e.Code, e.Message)
}

func newError(code, phase, msg string, supported ...string) *Error {
	return &Error{Code: code, Phase: phase, Message: msg, Supported: supported}
}

// Request describes one deliverable bundle to generate.
type Request struct {
	// Family is "godzilla" or "suo5".
	Family string
	// Container is the server file type. Godzilla: jsp|jspx|aspx|ashx|php|asp.
	// suo5: jsp|aspx|php|js.
	Container string
	// Password is the Godzilla request parameter name (required for Godzilla).
	// For suo5 it is the optional local SOCKS5 auth password; when empty a
	// strong random value is generated.
	Password string
	// SecretKey is the Godzilla communication secret. When empty a strong
	// random value is generated. It is ignored by the suo5 family.
	SecretKey string
	// Payload is the optional Godzilla payload name (e.g. JavaDynamicPayload).
	// Empty derives it from Container. Not allowed for suo5.
	Payload string
	// Cryptor is the optional Godzilla cryptor name (e.g. JavaAesBase64 or
	// JAVA_AES_BASE64). Empty derives it from Container. Not allowed for suo5.
	Cryptor string
	// Encoding is the optional Godzilla charset (default UTF-8). Ignored by suo5.
	Encoding string
	// TargetURL is the optional full http/https URL where the uploaded shell
	// will live. Userinfo and CR/LF are rejected.
	TargetURL string
	// LocalPort is the optional local SOCKS5 port for suo5 (default 1111).
	LocalPort int
	// OutputName is the optional shell file name (basename only, safe chars).
	OutputName string
	// IncludePlaintextSecrets, when true, makes the Result carry the real
	// credentials and the client-config path. Callers must gate this behind an
	// explicit operator opt-in. The metadata.json/report.md files never embed
	// plaintext credentials regardless of this flag.
	IncludePlaintextSecrets bool
	// MaxBytes caps every generated file. Zero means DefaultMaxBytes.
	MaxBytes int64
}

// Options controls where and how a bundle is written.
type Options struct {
	// Workspace is the root under which artifacts/payload-factory/<id>/ is created.
	Workspace string
	// TemplateDir is the directory holding suo5.jsp/aspx/php/js. When empty the
	// package resolves GHOUL_SUO5_PAYLOADS_DIR, then packaging/suo5-payloads
	// relative to the working directory and executable.
	TemplateDir string
	// Now overrides the clock (tests).
	Now func() time.Time
	// Rand overrides randomness (tests); nil uses crypto/rand.Reader.
	Rand io.Reader
}

// Secrets carries real credentials and is populated only when plaintext
// secrets were explicitly requested. For suo5 the auth password is exposed as
// both password and auth_password.
type Secrets struct {
	Password     string `json:"password,omitempty"`
	SecretKey    string `json:"secret_key,omitempty"`
	AuthUser     string `json:"auth_user,omitempty"`
	AuthPassword string `json:"auth_password,omitempty"`
}

// Result describes one generated bundle. Paths are absolute. ClientConfigPath
// and Secrets are omitted unless plaintext secrets were requested.
type Result struct {
	ArtifactID       string         `json:"artifact_id"`
	Directory        string         `json:"directory"`
	ShellFile        string         `json:"shell_file"`
	ShellPath        string         `json:"shell_path"`
	ShellSHA256      string         `json:"shell_sha256"`
	ShellBytes       int64          `json:"shell_bytes"`
	ClientConfigPath string         `json:"client_config_path,omitempty"`
	ClientConfigHint string         `json:"client_config_hint,omitempty"`
	VerifyPath       string         `json:"verify_path"`
	StartTunnelPath  string         `json:"start_tunnel_path"`
	RequestHTTPPath  string         `json:"request_http_path"`
	MetadataPath     string         `json:"metadata_path"`
	ReportPath       string         `json:"report_path"`
	Metadata         map[string]any `json:"metadata"`
	PlaintextSecret  bool           `json:"plaintext_secret"`
	Secrets          *Secrets       `json:"secrets,omitempty"`

	// RegisteredArtifacts holds the artifact ids returned by the host artifact
	// hook (Shell, metadata.json, report.md). Filled by the server tool layer.
	RegisteredArtifacts []int64 `json:"registered_artifacts,omitempty"`
	// ArtifactRegistrationNote explains why registration was skipped or failed.
	ArtifactRegistrationNote string `json:"artifact_registration_note,omitempty"`
}

// ClientConfigHintText is the non-secret hint returned when client-config.json
// is not disclosed in the result.
const ClientConfigHintText = "client-config.json is stored inside the bundle directory (mode 0600); it contains the real credentials and is not returned unless plaintext-secret mode is explicitly enabled"

var safeOutputNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Generate validates req, produces the bundle under opts.Workspace and returns
// a Result. On any error no partial bundle is left behind.
func Generate(ctx context.Context, opts Options, req Request) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Result{}, newError(CodeGeneratorFailed, "generate", "生成被取消: "+err.Error())
	}
	workspace := strings.TrimSpace(opts.Workspace)
	if workspace == "" {
		return Result{}, newError(CodeInvalidOptions, "validate", "workspace 不能为空")
	}
	absWorkspace, err := filepath.Abs(workspace)
	if err != nil {
		return Result{}, newError(CodeInvalidOptions, "validate", "workspace 路径非法: "+err.Error())
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	rnd := opts.Rand
	if rnd == nil {
		rnd = rand.Reader
	}

	family := strings.ToLower(strings.TrimSpace(req.Family))
	container := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(req.Container), "."))

	// Common validation: target URL and generic credential safety.
	targetURL, err := validateTargetURL(req.TargetURL)
	if err != nil {
		return Result{}, err
	}
	if err := validateCredential("password", req.Password); err != nil {
		return Result{}, err
	}
	if err := validateCredential("secret_key", req.SecretKey); err != nil {
		return Result{}, err
	}

	var plan bundlePlan
	switch family {
	case FamilySuo5:
		plan, err = planSuo5(container, req, targetURL, rnd, opts)
	case FamilyGodzilla:
		plan, err = planGodzilla(ctx, container, req, targetURL, rnd)
	default:
		return Result{}, newError(CodeUnsupported, "validate", "family 必须是 godzilla 或 suo5", "godzilla", "suo5")
	}
	if err != nil {
		return Result{}, err
	}

	// Create the private bundle directory (0700) and write every artifact (0600).
	baseDir := filepath.Join(absWorkspace, "artifacts", "payload-factory")
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return Result{}, newError(CodeIOError, "write", "创建产物目录失败: "+err.Error())
	}
	_ = os.Chmod(baseDir, 0o700)

	artifactID, dir, err := makeBundleDir(baseDir, now, rnd)
	if err != nil {
		return Result{}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }

	shellPath := filepath.Join(dir, plan.outputName)
	if err := writePrivateFile(shellPath, plan.shellContent, maxBytes); err != nil {
		cleanup()
		return Result{}, err
	}
	shellSHA := sha256Hex(plan.shellContent)
	shellBytes := int64(len(plan.shellContent))
	createdAt := now().UTC().Format(time.RFC3339)

	// client-config.json always holds the real credentials so an operator can
	// use the bundle; it is never registered as a shared artifact.
	clientConfig := plan.clientConfig
	clientConfigBytes, err := marshalJSONFile(clientConfig)
	if err != nil {
		cleanup()
		return Result{}, newError(CodeIOError, "write", "序列化 client-config.json 失败: "+err.Error())
	}
	clientConfigPath := filepath.Join(dir, ClientConfigFile)
	if err := writePrivateFile(clientConfigPath, clientConfigBytes, maxBytes); err != nil {
		cleanup()
		return Result{}, err
	}

	verifyPath := filepath.Join(dir, VerifyScriptFile)
	if err := writePrivateFile(verifyPath, []byte(buildVerifyScript(targetURL)), maxBytes); err != nil {
		cleanup()
		return Result{}, err
	}

	startTunnelPath := filepath.Join(dir, StartTunnelFile)
	if err := writePrivateFile(startTunnelPath, []byte(plan.startTunnelScript), maxBytes); err != nil {
		cleanup()
		return Result{}, err
	}

	requestPath := filepath.Join(dir, RequestFile)
	if err := writePrivateFile(requestPath, []byte(buildRequestTemplate(plan)), maxBytes); err != nil {
		cleanup()
		return Result{}, err
	}

	metadata := plan.buildMetadata(artifactID, createdAt, shellSHA, shellBytes)
	metadataBytes, err := marshalJSONFile(metadata)
	if err != nil {
		cleanup()
		return Result{}, newError(CodeIOError, "write", "序列化 metadata.json 失败: "+err.Error())
	}
	metadataPath := filepath.Join(dir, MetadataFile)
	if err := writePrivateFile(metadataPath, metadataBytes, maxBytes); err != nil {
		cleanup()
		return Result{}, err
	}

	reportPath := filepath.Join(dir, ReportFile)
	report := buildReport(reportInput{
		plan:               plan,
		artifactID:         artifactID,
		shellSHA256:        shellSHA,
		shellBytes:         shellBytes,
		createdAt:          createdAt,
		plaintextRequested: req.IncludePlaintextSecrets,
	})
	if err := writePrivateFile(reportPath, []byte(report), maxBytes); err != nil {
		cleanup()
		return Result{}, err
	}

	res := Result{
		ArtifactID:       artifactID,
		Directory:        dir,
		ShellFile:        plan.outputName,
		ShellPath:        shellPath,
		ShellSHA256:      shellSHA,
		ShellBytes:       shellBytes,
		ClientConfigHint: ClientConfigHintText,
		VerifyPath:       verifyPath,
		StartTunnelPath:  startTunnelPath,
		RequestHTTPPath:  requestPath,
		MetadataPath:     metadataPath,
		ReportPath:       reportPath,
		Metadata:         metadata,
		PlaintextSecret:  false,
	}
	if req.IncludePlaintextSecrets {
		res.ClientConfigPath = clientConfigPath
		res.ClientConfigHint = ""
		res.PlaintextSecret = true
		res.Secrets = plan.secrets
	}
	return res, nil
}

// bundlePlan is the family-specific material needed to finish a bundle.
type bundlePlan struct {
	family            string
	container         string
	payload           string // resolved payload name (Godzilla) or "suo5"
	cryptor           string // resolved cryptor name (Godzilla) or ""
	encoding          string
	targetURL         string
	outputName        string
	localPort         int
	shellContent      []byte
	clientConfig      map[string]any
	startTunnelScript string
	secrets           *Secrets
	// suo5 provenance
	suo5 *suo5Provenance
	// godzilla provenance
	godzilla *godzillaProvenance
}

type suo5Provenance struct {
	Template       string
	UpstreamPath   string
	TemplateSHA256 string
	TemplateBytes  int64
}

type godzillaProvenance struct {
	Payload        string
	Cryptor        string
	Encoding       string
	KeyFingerprint string
	Version        string
	JARPath        string
	JARSHA256      string
}

func makeBundleDir(baseDir string, now func() time.Time, rnd io.Reader) (string, string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		id, err := newArtifactID(now, rnd)
		if err != nil {
			return "", "", newError(CodeIOError, "write", "生成 artifact id 失败: "+err.Error())
		}
		dir := filepath.Join(baseDir, id)
		if err := os.Mkdir(dir, 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", "", newError(CodeIOError, "write", "创建产物目录失败: "+err.Error())
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			_ = os.RemoveAll(dir)
			return "", "", newError(CodeIOError, "write", "设置产物目录权限失败: "+err.Error())
		}
		return id, dir, nil
	}
	return "", "", newError(CodeIOError, "write", "无法生成唯一的 artifact id")
}

// newArtifactID formats a UTC yyyymmdd-HHMMSS timestamp plus 6 random hex chars.
func newArtifactID(now func() time.Time, rnd io.Reader) (string, error) {
	buf := make([]byte, 3)
	if _, err := io.ReadFull(rnd, buf); err != nil {
		return "", err
	}
	return now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(buf), nil
}

func writePrivateFile(path string, data []byte, maxBytes int64) error {
	if int64(len(data)) > maxBytes {
		return newError(CodeArtifactTooLarge, "write", fmt.Sprintf("生成文件 %s 超过大小上限（%d > %d 字节）", filepath.Base(path), len(data), maxBytes))
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return newError(CodeIOError, "write", "写入 "+filepath.Base(path)+" 失败: "+err.Error())
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return newError(CodeIOError, "write", "设置 "+filepath.Base(path)+" 权限失败: "+err.Error())
	}
	return nil
}

func marshalJSONFile(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func randomHex(rnd io.Reader, n int) (string, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(rnd, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func validateTargetURL(raw string) (string, error) {
	target := strings.TrimSpace(raw)
	if target == "" {
		return "", nil
	}
	if len(target) > 8192 {
		return "", newError(CodeInvalidOptions, "validate", "target_url 过长（上限 8192 字符）")
	}
	if strings.ContainsAny(target, "\r\n\x00") {
		return "", newError(CodeInvalidOptions, "validate", "target_url 不能包含 CR/LF 或空字符")
	}
	u, err := url.Parse(target)
	if err != nil {
		return "", newError(CodeInvalidOptions, "validate", "target_url 不是合法 URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", newError(CodeInvalidOptions, "validate", "target_url 仅允许 http/https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", newError(CodeInvalidOptions, "validate", "target_url 缺少主机名")
	}
	if u.User != nil {
		return "", newError(CodeInvalidOptions, "validate", "target_url 不允许包含用户名或密码")
	}
	return target, nil
}

func validateCredential(name, value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 512 {
		return newError(CodeInvalidOptions, "validate", name+" 过长（上限 512 字符）")
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return newError(CodeInvalidOptions, "validate", name+" 不能包含换行或控制字符")
		}
	}
	return nil
}

func validateAuthPassword(value string) error {
	if err := validateCredential("password", value); err != nil {
		return err
	}
	if strings.Contains(value, ":") {
		return newError(CodeInvalidOptions, "validate", "suo5 认证口令不能包含冒号（--auth 使用 username:password 形式）")
	}
	return nil
}

func validatePort(port int) error {
	if port == 0 {
		return nil
	}
	if port < 1024 || port > 65535 {
		return newError(CodeInvalidOptions, "validate", fmt.Sprintf("port 必须在 1024-65535 之间，得到 %d", port))
	}
	return nil
}

func resolveOutputName(raw, defaultBase, ext string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return defaultBase + "." + ext, nil
	}
	if len(name) > 80 {
		return "", newError(CodeInvalidOptions, "validate", "output_name 过长（上限 80 字符）")
	}
	if strings.ContainsAny(name, "/\\\x00\r\n") || strings.Contains(name, "..") {
		return "", newError(CodeInvalidOptions, "validate", "output_name 只能是安全文件名（禁止路径分隔符、.. 与换行/控制字符）")
	}
	if !safeOutputNameRE.MatchString(name) {
		return "", newError(CodeInvalidOptions, "validate", "output_name 含非法字符；仅允许字母、数字、点、下划线、连字符，且须以字母或数字开头")
	}
	if !strings.HasSuffix(strings.ToLower(name), "."+ext) {
		name += "." + ext
	}
	if len(name) > 96 {
		return "", newError(CodeInvalidOptions, "validate", "output_name 追加扩展名后过长")
	}
	return name, nil
}

// generatedBy returns the generated_by metadata value.
func generatedBy() string { return "ghoul payloadfactory " + ToolVersion }
