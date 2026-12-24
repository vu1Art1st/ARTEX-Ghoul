package godzilla

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
)

// Target carries one Godzilla connection configuration. It mirrors the fields
// stored in a session secret; passwords and secret keys must never be logged or
// returned to agents.
type Target struct {
	URL            string            `json:"url"`
	Password       string            `json:"password"`
	SecretKey      string            `json:"secret_key"`
	Payload        string            `json:"payload,omitempty"`
	Cryptor        string            `json:"cryptor,omitempty"`
	Encoding       string            `json:"encoding,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	TimeoutSeconds float64           `json:"timeout,omitempty"`
	VerifyTLS      *bool             `json:"tls_verify,omitempty"`
	Protocol       string            `json:"protocol,omitempty"`
}

// ProbeRequest is the input to Bridge.Probe. VerifyTLS is a pointer so nil
// means "use Config.TLSVerifyDefault" and an explicit false is the only way to
// disable certificate verification.
type ProbeRequest struct {
	URL            string
	Password       string
	SecretKey      string
	Payload        string
	Cryptor        string
	Encoding       string
	Headers        map[string]string
	TimeoutSeconds float64
	VerifyTLS      *bool
	Protocol       string
}

// ProbeResult is the structured outcome of a probe. Target/protocol failures
// are returned as a result with OK=false and Status="protocol_error" plus the
// phase; caller/local configuration failures are returned as *Error instead.
type ProbeResult struct {
	OK             bool   `json:"ok"`
	Status         string `json:"status"`
	Operation      string `json:"operation,omitempty"`
	Connected      bool   `json:"connected"`
	Phase          string `json:"phase"`
	Code           string `json:"code,omitempty"`
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	Payload        string `json:"payload,omitempty"`
	Cryptor        string `json:"cryptor,omitempty"`
	Alive          bool   `json:"alive,omitempty"`
	BasicsInfo     string `json:"basics_info,omitempty"`
	Error          string `json:"error,omitempty"`
	JavaError      string `json:"java_error,omitempty"`
}

// GenerateRequest is the input to Bridge.Generate. Password and SecretKey are
// required; IncludeSecret controls whether they are echoed in the result.
type GenerateRequest struct {
	Container     string
	Password      string
	SecretKey     string
	Payload       string
	Cryptor       string
	Encoding      string
	OutputName    string
	IncludeSecret bool
}

// GenerateResult is the outcome of official shell generation. Content holds the
// shell bytes; ContentBase64 mirrors them for JSON callers. Password/SecretKey
// are populated only when IncludeSecret was set.
type GenerateResult struct {
	OK             bool   `json:"ok"`
	Status         string `json:"status"`
	Operation      string `json:"operation,omitempty"`
	Container      string `json:"container"`
	Payload        string `json:"payload"`
	Cryptor        string `json:"cryptor"`
	Encoding       string `json:"encoding"`
	OutputName     string `json:"output_name,omitempty"`
	Content        []byte `json:"-"`
	ContentBase64  string `json:"content_base64"`
	Size           int    `json:"size"`
	SHA256         string `json:"sha256"`
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	Version        string `json:"version,omitempty"`
	ReleaseTag     string `json:"release_tag,omitempty"`
	JARPath        string `json:"jar_path,omitempty"`
	JARSHA256      string `json:"jar_sha256,omitempty"`
	Password       string `json:"password,omitempty"`
	SecretKey      string `json:"secret_key,omitempty"`
}

// ExecRequest runs one command through the official payload.
type ExecRequest struct {
	Target  Target
	Command string
}

// ExecResult is the command stdout (stderr is merged by the target payload).
type ExecResult struct {
	OK             bool   `json:"ok"`
	Status         string `json:"status"`
	Operation      string `json:"operation,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Stdout         string `json:"stdout"`
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	Payload        string `json:"payload,omitempty"`
	Cryptor        string `json:"cryptor,omitempty"`
}

// ReadRequest downloads one target file.
type ReadRequest struct {
	Target Target
	Path   string
}

// ReadResult carries the downloaded bytes and their digest.
type ReadResult struct {
	OK             bool   `json:"ok"`
	Status         string `json:"status"`
	Operation      string `json:"operation,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Path           string `json:"path"`
	Size           int    `json:"size"`
	SHA256         string `json:"sha256"`
	Content        []byte `json:"-"`
	ContentBase64  string `json:"content_base64"`
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	Payload        string `json:"payload,omitempty"`
	Cryptor        string `json:"cryptor,omitempty"`
}

// WriteRequest uploads bytes to one target path.
type WriteRequest struct {
	Target Target
	Path   string
	Data   []byte
}

// WriteResult reports the uploaded byte count and digest.
type WriteResult struct {
	OK             bool   `json:"ok"`
	Status         string `json:"status"`
	Operation      string `json:"operation,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Path           string `json:"path"`
	Bytes          int    `json:"bytes"`
	SHA256         string `json:"sha256"`
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	Payload        string `json:"payload,omitempty"`
	Cryptor        string `json:"cryptor,omitempty"`
}

// KeyFingerprint derives the audit-only key fingerprint from a secret key:
// sha256(secretKeyX)[:16] where secretKeyX = md5(secretKey)[:16] (the same
// derivation GSL5 ShellEntity.getSecretKeyX uses). It never reveals the key.
func KeyFingerprint(secretKey string) string {
	if secretKey == "" {
		return ""
	}
	sum := md5.Sum([]byte(secretKey))
	keyX := hex.EncodeToString(sum[:])[:16]
	return KeyFingerprintFromX(keyX)
}

// KeyFingerprintFromX hashes an already-derived secretKeyX (16 hex chars).
func KeyFingerprintFromX(keyX string) string {
	if keyX == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(keyX))
	return hex.EncodeToString(sum[:])[:16]
}

func keyFingerprintForReq(req *javaRequest, fallback string) string {
	if req != nil && req.SecretKey != "" {
		return KeyFingerprint(req.SecretKey)
	}
	return fallback
}

// NormalizeTarget validates and canonicalizes the local connection fields. It
// does not contact the jar, so tests and session restore can validate secrets
// without a JDK; payload/cryptor are resolved later by the bridge.
func NormalizeTarget(raw Target) (Target, error) {
	var out Target
	if containsControlBytes(raw.URL) {
		return Target{}, newError(PhaseConfigure, CodeInvalidOptions, "url 不允许包含控制字符或换行")
	}
	out.URL = strings.TrimSpace(raw.URL)
	if err := validateURL(out.URL); err != nil {
		return Target{}, err
	}
	out.Password = raw.Password
	out.SecretKey = raw.SecretKey
	if err := validateSecretValue("password", out.Password, true); err != nil {
		return Target{}, err
	}
	if err := validateSecretValue("secret_key", out.SecretKey, true); err != nil {
		return Target{}, err
	}
	headers, herr := normalizeHeaders(raw.Headers)
	if herr != nil {
		return Target{}, herr
	}
	out.Headers = headers
	timeout, terr := normalizeTimeout(raw.TimeoutSeconds)
	if terr != nil {
		return Target{}, terr
	}
	out.TimeoutSeconds = timeout
	encoding, eerr := normalizeEncoding(raw.Encoding)
	if eerr != nil {
		return Target{}, eerr
	}
	out.Encoding = encoding
	protocol, perr := normalizeProtocol(raw.Protocol)
	if perr != nil {
		return Target{}, perr
	}
	out.Protocol = protocol
	if raw.VerifyTLS != nil {
		v := *raw.VerifyTLS
		out.VerifyTLS = &v
	}
	out.Payload = strings.TrimSpace(raw.Payload)
	out.Cryptor = strings.TrimSpace(raw.Cryptor)
	return out, nil
}

func (b *Bridge) normalizeTarget(ctx context.Context, raw Target) (Target, *Error) {
	out, err := NormalizeTarget(raw)
	if err != nil {
		return Target{}, asGodzillaError(err)
	}
	cat, cerr := b.Catalog(ctx)
	if cerr != nil {
		return Target{}, asGodzillaError(cerr)
	}
	cryptor, payload, rerr := cat.ResolveProtocol(out.Cryptor, out.Payload)
	if rerr != nil {
		return Target{}, rerr
	}
	out.Cryptor = cryptor
	out.Payload = payload
	return out, nil
}

func asGodzillaError(err error) *Error {
	if err == nil {
		return nil
	}
	var gerr *Error
	if errors.As(err, &gerr) {
		return gerr
	}
	return newError(PhaseConfigure, CodeBridgeFailed, err.Error())
}

func effectiveVerifyTLS(t Target, cfg Config) bool {
	if t.VerifyTLS != nil {
		return *t.VerifyTLS
	}
	return cfg.TLSVerifyDefault
}

func targetFromProbe(req ProbeRequest) Target {
	return Target{
		URL: req.URL, Password: req.Password, SecretKey: req.SecretKey,
		Payload: req.Payload, Cryptor: req.Cryptor, Encoding: req.Encoding,
		Headers: req.Headers, TimeoutSeconds: req.TimeoutSeconds,
		VerifyTLS: req.VerifyTLS, Protocol: req.Protocol,
	}
}

func buildTargetJavaRequest(operation string, t Target, verify bool) *javaRequest {
	return &javaRequest{
		Operation: operation, URL: t.URL, Password: t.Password, SecretKey: t.SecretKey,
		Payload: t.Payload, Cryptor: t.Cryptor, Encoding: t.Encoding, Headers: t.Headers,
		Timeout: t.TimeoutSeconds, VerifyTLS: &verify, Protocol: t.Protocol,
	}
}

// Probe runs the official protocol handshake against the target and collects
// basics info. Local validation / jar / JDK / bridge failures return *Error;
// target/protocol failures return a non-nil ProbeResult with OK=false.
func (b *Bridge) Probe(ctx context.Context, req ProbeRequest) (*ProbeResult, error) {
	t, nerr := b.normalizeTarget(ctx, targetFromProbe(req))
	if nerr != nil {
		return nil, nerr
	}
	verify := effectiveVerifyTLS(t, b.cfg)
	jreq := buildTargetJavaRequest("probe", t, verify)
	resp, err := b.run(ctx, jreq, t.TimeoutSeconds)
	if err != nil {
		return nil, err
	}
	secrets := []string{t.SecretKey, t.Password}
	fp := resp.KeyFingerprint
	if fp == "" {
		fp = KeyFingerprint(t.SecretKey)
	}
	payload := resp.Payload
	if payload == "" {
		payload = t.Payload
	}
	cryptor := resp.Cryptor
	if cryptor == "" {
		cryptor = t.Cryptor
	}
	if resp.OK {
		return &ProbeResult{
			OK: true, Status: "connected", Operation: "probe", Connected: true,
			Phase: PhaseAlive, KeyFingerprint: fp, Payload: payload, Cryptor: cryptor, Alive: true,
			BasicsInfo: truncateRunes(redactSecrets(resp.BasicsInfo, secrets...), maxBasicsRunes),
		}, nil
	}
	phase := resp.Phase
	if phase == "" {
		phase = PhaseConfigure
	}
	code := codeOr(resp.Code, CodeProtocolError)
	message := truncateRunes(redactSecrets(resp.Error, secrets...), maxErrorRunes)
	javaErr := truncateRunes(redactSecrets(resp.JavaError, secrets...), maxErrorRunes)
	if !IsProtocolPhase(phase) {
		return nil, &Error{Phase: phase, Code: code, Message: message, JavaError: javaErr, KeyFingerprint: fp}
	}
	return &ProbeResult{
		OK: false, Status: CodeProtocolError, Operation: "probe", Connected: false,
		Phase: phase, Code: code, KeyFingerprint: fp, Payload: payload, Cryptor: cryptor,
		Error: message, JavaError: javaErr,
	}, nil
}

// Generate invokes the jar's official shell generator (same path as the GSL5
// generator dialog: cryption.generate after suffix + processor selection, with
// auto processor set to "none"). No file is written here.
func (b *Bridge) Generate(ctx context.Context, req GenerateRequest) (*GenerateResult, error) {
	keyFp := KeyFingerprint(req.SecretKey)
	fail := func(e *Error) (*GenerateResult, error) {
		if e != nil && e.KeyFingerprint == "" {
			e.KeyFingerprint = keyFp
		}
		return nil, e
	}
	if err := validateSecretValue("password", req.Password, true); err != nil {
		return fail(asGodzillaError(err))
	}
	if err := validateSecretValue("secret_key", req.SecretKey, true); err != nil {
		return fail(asGodzillaError(err))
	}
	outputName := strings.TrimSpace(req.OutputName)
	if err := validateSecretValue("output_name", outputName, false); err != nil {
		return fail(asGodzillaError(err))
	}
	container, cryptor, payload, encoding, rerr := b.resolveGenerate(ctx, req.Container, req.Cryptor, req.Payload, req.Encoding)
	if rerr != nil {
		return fail(asGodzillaError(rerr))
	}
	cat, cerr := b.Catalog(ctx)
	if cerr != nil {
		return fail(asGodzillaError(cerr))
	}
	prep, perr := b.prepare(ctx)
	if perr != nil {
		return fail(asGodzillaError(perr))
	}
	jreq := &javaRequest{
		Operation: "generate", Container: container, Password: req.Password, SecretKey: req.SecretKey,
		Payload: payload, Cryptor: cryptor, Encoding: encoding, OutputName: outputName,
		IncludeSecret: req.IncludeSecret,
	}
	resp, err := b.run(ctx, jreq, 0)
	if err != nil {
		return fail(asGodzillaError(err))
	}
	if !resp.OK {
		return fail(responseErr("generate", resp, jreq))
	}
	content, derr := base64.StdEncoding.DecodeString(resp.ContentBase64)
	if derr != nil || len(content) == 0 {
		return fail(&Error{Phase: PhaseGenerate, Code: CodeGenerateFailed, Message: "官方生成器返回内容无法解码或为空"})
	}
	sha := sha256Hex(content)
	if resp.SHA256 != "" && resp.SHA256 != sha {
		return fail(&Error{Phase: PhaseGenerate, Code: CodeBridgeOutputInvalid, Message: "生成器返回的 SHA256 校验不一致"})
	}
	out := &GenerateResult{
		OK: true, Status: "generated", Operation: "generate",
		Container: container, Payload: payload, Cryptor: cryptor, Encoding: encoding, OutputName: outputName,
		Content: content, ContentBase64: base64.StdEncoding.EncodeToString(content),
		Size: len(content), SHA256: sha, KeyFingerprint: keyFp,
		Version: cat.Version, ReleaseTag: cat.ReleaseTag,
		JARPath: prep.rt.Jar.Path, JARSHA256: prep.rt.Jar.SHA256,
	}
	if req.IncludeSecret {
		out.Password = req.Password
		out.SecretKey = req.SecretKey
	}
	return out, nil
}

// Exec runs one command through the official payload (a probe handshake runs
// first, then payload.execCommand).
func (b *Bridge) Exec(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	t, nerr := b.normalizeTarget(ctx, req.Target)
	if nerr != nil {
		return nil, nerr
	}
	command := req.Command
	if strings.TrimSpace(command) == "" {
		return nil, &Error{Phase: PhaseConfigure, Code: CodeInvalidOptions, Message: "command 不能为空", KeyFingerprint: KeyFingerprint(t.SecretKey)}
	}
	verify := effectiveVerifyTLS(t, b.cfg)
	jreq := buildTargetJavaRequest("exec", t, verify)
	jreq.Command = command
	resp, err := b.run(ctx, jreq, t.TimeoutSeconds)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, responseErr("exec", resp, jreq)
	}
	secrets := []string{t.SecretKey, t.Password}
	return &ExecResult{
		OK: true, Status: "ok", Operation: "exec", Phase: PhaseAlive,
		Stdout:         redactSecrets(resp.Stdout, secrets...),
		KeyFingerprint: keyFingerprintForReq(jreq, ""), Payload: payloadOr(resp, t), Cryptor: cryptorOr(resp, t),
	}, nil
}

// ReadFile downloads a target file (chunked via bigFileDownload above 2MB).
func (b *Bridge) ReadFile(ctx context.Context, req ReadRequest) (*ReadResult, error) {
	t, nerr := b.normalizeTarget(ctx, req.Target)
	if nerr != nil {
		return nil, nerr
	}
	if verr := validateTargetPath(req.Path); verr != nil {
		return nil, verr
	}
	path := strings.TrimSpace(req.Path)
	verify := effectiveVerifyTLS(t, b.cfg)
	jreq := buildTargetJavaRequest("read", t, verify)
	jreq.Path = path
	resp, err := b.run(ctx, jreq, t.TimeoutSeconds)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, responseErr("read", resp, jreq)
	}
	content, derr := base64.StdEncoding.DecodeString(resp.ContentBase64)
	if derr != nil {
		return nil, &Error{Phase: PhaseRead, Code: CodeBridgeOutputInvalid, Message: "读取响应不是有效 Base64", KeyFingerprint: keyFingerprintForReq(jreq, "")}
	}
	if len(content) > MaxFileBytes {
		return nil, &Error{Phase: PhaseRead, Code: CodeFileTooLarge, Message: "目标文件超过读取上限", KeyFingerprint: keyFingerprintForReq(jreq, "")}
	}
	sha := sha256Hex(content)
	if resp.SHA256 != "" && resp.SHA256 != sha {
		return nil, &Error{Phase: PhaseRead, Code: CodeBridgeOutputInvalid, Message: "读取内容的 SHA256 校验不一致", KeyFingerprint: keyFingerprintForReq(jreq, "")}
	}
	return &ReadResult{
		OK: true, Status: "ok", Operation: "read", Phase: PhaseAlive, Path: path,
		Size: len(content), SHA256: sha, Content: content, ContentBase64: base64.StdEncoding.EncodeToString(content),
		KeyFingerprint: keyFingerprintForReq(jreq, ""), Payload: payloadOr(resp, t), Cryptor: cryptorOr(resp, t),
	}, nil
}

// WriteFile uploads bytes to a target path (chunked via bigFileUpload above 1MB).
func (b *Bridge) WriteFile(ctx context.Context, req WriteRequest) (*WriteResult, error) {
	t, nerr := b.normalizeTarget(ctx, req.Target)
	if nerr != nil {
		return nil, nerr
	}
	if verr := validateTargetPath(req.Path); verr != nil {
		return nil, verr
	}
	path := strings.TrimSpace(req.Path)
	if len(req.Data) > MaxFileBytes {
		return nil, &Error{Phase: PhaseWrite, Code: CodeFileTooLarge, Message: fmt.Sprintf("写入数据超过上限 %d 字节", MaxFileBytes), KeyFingerprint: KeyFingerprint(t.SecretKey)}
	}
	verify := effectiveVerifyTLS(t, b.cfg)
	jreq := buildTargetJavaRequest("write", t, verify)
	jreq.Path = path
	jreq.DataBase64 = base64.StdEncoding.EncodeToString(req.Data)
	resp, err := b.run(ctx, jreq, t.TimeoutSeconds)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, responseErr("write", resp, jreq)
	}
	sha := sha256Hex(req.Data)
	if resp.SHA256 != "" && resp.SHA256 != sha {
		return nil, &Error{Phase: PhaseWrite, Code: CodeBridgeOutputInvalid, Message: "写入响应的 SHA256 校验不一致", KeyFingerprint: keyFingerprintForReq(jreq, "")}
	}
	return &WriteResult{
		OK: true, Status: "ok", Operation: "write", Phase: PhaseAlive, Path: path,
		Bytes: len(req.Data), SHA256: sha,
		KeyFingerprint: keyFingerprintForReq(jreq, ""), Payload: payloadOr(resp, t), Cryptor: cryptorOr(resp, t),
	}, nil
}

func payloadOr(resp *javaResponse, t Target) string {
	if resp != nil && resp.Payload != "" {
		return resp.Payload
	}
	return t.Payload
}

func cryptorOr(resp *javaResponse, t Target) string {
	if resp != nil && resp.Cryptor != "" {
		return resp.Cryptor
	}
	return t.Cryptor
}

// ---------------- validation ----------------

func validateURL(raw string) *Error {
	if raw == "" {
		return newError(PhaseConfigure, CodeInvalidOptions, "url 不能为空")
	}
	if len(raw) > 8192 {
		return newError(PhaseConfigure, CodeInvalidOptions, "url 长度不能超过 8192")
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < 0x20 || c == 0x7f {
			return newError(PhaseConfigure, CodeInvalidOptions, "url 不允许包含控制字符或换行")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return newError(PhaseConfigure, CodeInvalidOptions, "url 仅允许有效的 http/https 地址")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return newError(PhaseConfigure, CodeInvalidOptions, "url 仅允许 http/https 地址")
	}
	if u.Opaque != "" || u.Hostname() == "" {
		return newError(PhaseConfigure, CodeInvalidOptions, "url 缺少有效主机名")
	}
	if u.User != nil {
		return newError(PhaseConfigure, CodeInvalidOptions, "url 不允许包含用户名或密码")
	}
	return nil
}

func validateSecretValue(name, value string, required bool) *Error {
	if required && value == "" {
		return newError(PhaseConfigure, CodeInvalidOptions, name+" 不能为空")
	}
	if len(value) > 512 {
		return newError(PhaseConfigure, CodeInvalidOptions, name+" 长度不能超过 512")
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return newError(PhaseConfigure, CodeInvalidOptions, name+" 不允许包含换行或 NUL")
	}
	return nil
}

func validateTargetPath(path string) *Error {
	if strings.TrimSpace(path) == "" {
		return newError(PhaseConfigure, CodeInvalidOptions, "path 不能为空")
	}
	if len(path) > 4096 {
		return newError(PhaseConfigure, CodeInvalidOptions, "path 长度不能超过 4096")
	}
	if strings.ContainsAny(path, "\r\n\x00") {
		return newError(PhaseConfigure, CodeInvalidOptions, "path 不允许包含换行或 NUL")
	}
	return nil
}

func normalizeHeaders(raw map[string]string) (map[string]string, *Error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > 32 {
		return nil, newError(PhaseConfigure, CodeInvalidOptions, "headers 最多允许 32 项")
	}
	out := make(map[string]string, len(raw))
	for name, value := range raw {
		if containsControlBytes(name) {
			return nil, newError(PhaseConfigure, CodeInvalidOptions, "headers 包含非法名称")
		}
		n := strings.TrimSpace(name)
		if n == "" || len(n) > 128 || !validHeaderName(n) {
			return nil, newError(PhaseConfigure, CodeInvalidOptions, "headers 包含非法名称")
		}
		v := strings.TrimSpace(value)
		if len(v) > 4096 || hasHeaderValueBreaker(v) {
			return nil, newError(PhaseConfigure, CodeInvalidOptions, "headers 包含非法换行或控制字符")
		}
		out[n] = v
	}
	return out, nil
}

func validHeaderName(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		}
		return false
	}
	return true
}

func hasHeaderValueBreaker(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\r' || c == '\n' || c == 0 || (c < 0x20 && c != '\t') || c == 0x7f {
			return true
		}
	}
	return false
}

func containsControlBytes(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

func normalizeTimeout(v float64) (float64, *Error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, newError(PhaseConfigure, CodeInvalidOptions, "timeout 必须是数字")
	}
	if v == 0 {
		return DefaultTimeoutSeconds, nil
	}
	if v < MinTimeoutSeconds || v > MaxTimeoutSeconds {
		return 0, newError(PhaseConfigure, CodeInvalidOptions, "timeout 必须在 0.5-120 秒之间")
	}
	return v, nil
}

func normalizeProtocol(raw string) (string, *Error) {
	protocol := strings.ToLower(strings.TrimSpace(raw))
	if protocol == "" {
		return "auto", nil
	}
	if protocol == "auto" || protocol == "official" {
		return protocol, nil
	}
	return "", newError(PhaseConfigure, CodeInvalidOptions, "protocol 仅支持 auto/official（不提供 simplified 简化马，也不会在失败后降级）")
}

var encodingAliases = map[string]string{
	"auto":  "Auto",
	"utf-8": "UTF-8", "utf8": "UTF-8",
	"gbk":        "GBK",
	"gb2312":     "GB2312",
	"big5":       "BIG5",
	"gb18030":    "GB18030",
	"iso-8859-1": "ISO-8859-1", "latin1": "ISO-8859-1", "latin-1": "ISO-8859-1",
	"utf16": "UTF16", "utf-16": "UTF16", "utf-16le": "UTF16", "utf-16be": "UTF16",
	"ascii": "ascii",
	"cp850": "cp850",
}

func normalizeEncoding(raw string) (string, *Error) {
	text := strings.ToLower(strings.TrimSpace(raw))
	if text == "" {
		return "UTF-8", nil
	}
	if canonical, ok := encodingAliases[text]; ok {
		return canonical, nil
	}
	return "", newError(PhaseConfigure, CodeInvalidOptions, "不支持的 encoding: "+strings.TrimSpace(raw)+"（支持 Auto/UTF-8/GBK/GB2312/BIG5/GB18030/ISO-8859-1/UTF16/ascii/cp850）")
}
