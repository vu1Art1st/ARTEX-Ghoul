package payloadfactory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// GodzillaGenerateRequest is the input passed to GodzillaGenerateHook. Cryptor
// and Payload are resolved canonical gsl5 names (for example JAVA_AES_BASE64
// and JavaDynamicPayload); Container, Password, SecretKey, Encoding and
// OutputName are the validated values for this bundle.
type GodzillaGenerateRequest struct {
	Container  string
	Password   string
	SecretKey  string
	Payload    string
	Cryptor    string
	Encoding   string
	OutputName string
}

// GodzillaGenerateResult is what the injected generator returns. Content is the
// generated shell bytes; the provenance fields feed metadata.json. Empty
// Payload/Cryptor/Version/JARSHA256 values fall back to the resolved request /
// pinned defaults.
type GodzillaGenerateResult struct {
	Content        []byte
	Payload        string
	Cryptor        string
	KeyFingerprint string
	Version        string
	JARPath        string
	JARSHA256      string
}

// GodzillaGenerateHook is the injection point for the Godzilla payload
// generator. The server package installs a bridge to the godzilla package; when
// the hook is nil the Godzilla family fails with a structured
// missing_dependency error while the suo5 family keeps working.
var GodzillaGenerateHook func(ctx context.Context, req GodzillaGenerateRequest) (GodzillaGenerateResult, error)

// Godzilla container allowlist and the cryptor/payload matrix accepted by the
// official generator.
const (
	CryptorJavaAESBase64       = "JAVA_AES_BASE64"
	CryptorJavaAESRaw          = "JAVA_AES_RAW"
	CryptorCSharpEvalAESBase64 = "CSHARP_EVAL_AES_BASE64"
	CryptorCSharpAESBase64     = "CSHARP_AES_BASE64"
	CryptorPHPEvalXORBase64    = "PHP_EVAL_XOR_BASE64"
	CryptorPHPXORBase64        = "PHP_XOR_BASE64"
	CryptorPHPXORRaw           = "PHP_XOR_RAW"
	CryptorPHPAESXORBase64     = "PHP_AES_XOR_BASE64"
	CryptorASPXORBase64        = "ASP_XOR_BASE64"
	CryptorASPXORRaw           = "ASP_XOR_RAW"
	CryptorASPBase64           = "ASP_BASE64"
	CryptorASPEvalBase64       = "ASP_EVAL_BASE64"
	CryptorASPRaw              = "ASP_RAW"
)

const (
	PayloadJavaDynamic   = "JavaDynamicPayload"
	PayloadCSharpDynamic = "CSharpDynamicPayload"
	PayloadPhpDynamic    = "PhpDynamicPayload"
	PayloadAspDynamic    = "AspDynamicPayload"
)

type godzillaContainerSpec struct {
	payload        string
	defaultCryptor string
	cryptors       []string
}

var godzillaContainerOrder = []string{"jsp", "jspx", "aspx", "ashx", "php", "asp"}

var godzillaContainers = map[string]godzillaContainerSpec{
	"jsp":  {PayloadJavaDynamic, CryptorJavaAESBase64, []string{CryptorJavaAESBase64, CryptorJavaAESRaw}},
	"jspx": {PayloadJavaDynamic, CryptorJavaAESBase64, []string{CryptorJavaAESBase64, CryptorJavaAESRaw}},
	"aspx": {PayloadCSharpDynamic, CryptorCSharpEvalAESBase64, []string{CryptorCSharpEvalAESBase64, CryptorCSharpAESBase64}},
	"ashx": {PayloadCSharpDynamic, CryptorCSharpAESBase64, []string{CryptorCSharpAESBase64}},
	"php":  {PayloadPhpDynamic, CryptorPHPEvalXORBase64, []string{CryptorPHPEvalXORBase64, CryptorPHPXORBase64, CryptorPHPXORRaw, CryptorPHPAESXORBase64}},
	"asp":  {PayloadAspDynamic, CryptorASPXORBase64, []string{CryptorASPXORBase64, CryptorASPXORRaw, CryptorASPBase64, CryptorASPEvalBase64, CryptorASPRaw}},
}

var godzillaCryptorAliases = map[string]string{
	"javaaesbase64":       CryptorJavaAESBase64,
	"javaaesraw":          CryptorJavaAESRaw,
	"csharpevalaesbase64": CryptorCSharpEvalAESBase64,
	"csharpaesbase64":     CryptorCSharpAESBase64,
	"cshapaesbase64":      CryptorCSharpAESBase64,
	"phpevalxorbase64":    CryptorPHPEvalXORBase64,
	"phpevalxor":          CryptorPHPEvalXORBase64,
	"phpxor":              CryptorPHPEvalXORBase64,
	"phpxorbase64":        CryptorPHPXORBase64,
	"phpxor64":            CryptorPHPXORBase64,
	"phpxorraw":           CryptorPHPXORRaw,
	"phpaesxor":           CryptorPHPAESXORBase64,
	"phpaesxorbase64":     CryptorPHPAESXORBase64,
	"aspxorbase64":        CryptorASPXORBase64,
	"aspxorbae64":         CryptorASPXORBase64,
	"aspxorraw":           CryptorASPXORRaw,
	"aspbase64":           CryptorASPBase64,
	"aspevalbase64":       CryptorASPEvalBase64,
	"aspraw":              CryptorASPRaw,
}

var godzillaPayloadAliases = map[string]string{
	"javadynamicpayload":   PayloadJavaDynamic,
	"javapayload":          PayloadJavaDynamic,
	"javadynamic":          PayloadJavaDynamic,
	"java":                 PayloadJavaDynamic,
	"csharpdynamicpayload": PayloadCSharpDynamic,
	"csharppayload":        PayloadCSharpDynamic,
	"csharpdynamic":        PayloadCSharpDynamic,
	"csharp":               PayloadCSharpDynamic,
	"phpdynamicpayload":    PayloadPhpDynamic,
	"phppayload":           PayloadPhpDynamic,
	"phpdynamic":           PayloadPhpDynamic,
	"php":                  PayloadPhpDynamic,
	"aspdynamicpayload":    PayloadAspDynamic,
	"asppayload":           PayloadAspDynamic,
	"aspdynamic":           PayloadAspDynamic,
	"asp":                  PayloadAspDynamic,
}

var godzillaFriendlyCryptor = map[string]string{
	CryptorJavaAESBase64:       "JavaAesBase64",
	CryptorJavaAESRaw:          "JavaAesRaw",
	CryptorCSharpEvalAESBase64: "CSharpEvalAesBase64",
	CryptorCSharpAESBase64:     "CSharpAesBase64",
	CryptorPHPEvalXORBase64:    "PhpXor",
	CryptorPHPXORBase64:        "PhpXorBase64",
	CryptorPHPXORRaw:           "PhpXorRaw",
	CryptorPHPAESXORBase64:     "PhpAesXorBase64",
	CryptorASPXORBase64:        "AspXorBase64",
	CryptorASPXORRaw:           "AspXorRaw",
	CryptorASPBase64:           "AspBase64",
	CryptorASPEvalBase64:       "AspEvalBase64",
	CryptorASPRaw:              "AspRaw",
}

func normalizeGodzillaCryptor(raw string) (string, bool) {
	key := normalizeToken(raw)
	if key == "" {
		return "", false
	}
	c, ok := godzillaCryptorAliases[key]
	return c, ok
}

func normalizeGodzillaPayload(raw string) (string, bool) {
	key := normalizeToken(raw)
	if key == "" {
		return "", false
	}
	p, ok := godzillaPayloadAliases[key]
	return p, ok
}

func normalizeToken(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func godzillaSupportedContainers() []string {
	return append([]string(nil), godzillaContainerOrder...)
}

func godzillaSupportedCryptorsFor(container string) []string {
	spec, ok := godzillaContainers[container]
	if !ok {
		return nil
	}
	return append([]string(nil), spec.cryptors...)
}

// godzillaPayloadFor returns the payload paired with a cryptor across the whole
// matrix (used only for error hints).
func godzillaPayloadFor(cryptor string) string {
	for _, container := range godzillaContainerOrder {
		spec := godzillaContainers[container]
		for _, c := range spec.cryptors {
			if c == cryptor {
				return spec.payload
			}
		}
	}
	return ""
}

func planGodzilla(ctx context.Context, container string, req Request, targetURL string, rnd io.Reader) (bundlePlan, error) {
	spec, ok := godzillaContainers[container]
	if !ok {
		return bundlePlan{}, newError(CodeUnsupported, "validate", "Godzilla 不支持容器 "+quoteOrEmpty(container), godzillaSupportedContainers()...)
	}
	if err := validatePort(req.LocalPort); err != nil {
		return bundlePlan{}, err
	}
	password := req.Password
	if password == "" {
		return bundlePlan{}, newError(CodeInvalidOptions, "validate", "Godzilla 家族必须提供 password（请求参数名）")
	}
	secretKey := req.SecretKey
	if secretKey == "" {
		generated, err := randomHex(rnd, 16)
		if err != nil {
			return bundlePlan{}, newError(CodeIOError, "validate", "生成随机 secret_key 失败: "+err.Error())
		}
		secretKey = generated
	}

	cryptor := spec.defaultCryptor
	if strings.TrimSpace(req.Cryptor) != "" {
		normalized, ok := normalizeGodzillaCryptor(req.Cryptor)
		if !ok {
			return bundlePlan{}, newError(CodeUnsupported, "validate", "不支持的 Godzilla cryptor: "+quoteOrEmpty(req.Cryptor), godzillaSupportedCryptorsFor(container)...)
		}
		if !containsString(spec.cryptors, normalized) {
			return bundlePlan{}, newError(CodeUnsupported, "validate", fmt.Sprintf("cryptor %s 与容器 %s 不兼容", normalized, container), godzillaSupportedCryptorsFor(container)...)
		}
		cryptor = normalized
	}

	payload := spec.payload
	if strings.TrimSpace(req.Payload) != "" {
		normalized, ok := normalizeGodzillaPayload(req.Payload)
		if !ok {
			return bundlePlan{}, newError(CodeUnsupported, "validate", "不支持的 Godzilla payload: "+quoteOrEmpty(req.Payload), PayloadJavaDynamic, PayloadCSharpDynamic, PayloadPhpDynamic, PayloadAspDynamic)
		}
		if normalized != spec.payload {
			return bundlePlan{}, newError(CodeUnsupported, "validate", fmt.Sprintf("payload %s 与容器 %s 不匹配（应为 %s）", normalized, container, spec.payload), spec.payload)
		}
		payload = normalized
	}

	encoding := strings.TrimSpace(req.Encoding)
	if encoding == "" {
		encoding = "UTF-8"
	}
	if len(encoding) > 64 || strings.ContainsAny(encoding, "\r\n\x00") {
		return bundlePlan{}, newError(CodeInvalidOptions, "validate", "encoding 非法（上限 64 字符，禁止换行/控制字符）")
	}

	outputName, err := resolveOutputName(req.OutputName, "godzilla_"+container, container)
	if err != nil {
		return bundlePlan{}, err
	}

	hook := GodzillaGenerateHook
	if hook == nil {
		return bundlePlan{}, newError(CodeMissingDependency, "configure", "Godzilla 生成器未配置：需要启用 Godzilla bridge 并提供 JDK17 与 gsl5.jar（suo5 家族不受影响）")
	}
	result, hookErr := hook(ctx, GodzillaGenerateRequest{
		Container:  container,
		Password:   password,
		SecretKey:  secretKey,
		Payload:    payload,
		Cryptor:    cryptor,
		Encoding:   encoding,
		OutputName: outputName,
	})
	if hookErr != nil {
		var pe *Error
		if errors.As(hookErr, &pe) {
			return bundlePlan{}, pe
		}
		return bundlePlan{}, newError(CodeGeneratorFailed, "generate", "Godzilla 生成失败: "+redactSecrets(hookErr.Error(), password, secretKey))
	}
	if len(result.Content) == 0 {
		return bundlePlan{}, newError(CodeGeneratorFailed, "generate", "Godzilla 生成器返回空内容")
	}
	resolvedPayload := result.Payload
	if resolvedPayload == "" {
		resolvedPayload = payload
	}
	resolvedCryptor := result.Cryptor
	if resolvedCryptor == "" {
		resolvedCryptor = cryptor
	}
	version := result.Version
	if version == "" {
		version = GodzillaVersion
	}
	jarSHA := result.JARSHA256
	if jarSHA == "" {
		jarSHA = GodzillaJARSHA256
	}
	friendly := godzillaFriendlyCryptor[resolvedCryptor]
	if friendly == "" {
		friendly = resolvedCryptor
	}

	clientConfig := map[string]any{
		"family":           FamilyGodzilla,
		"shell_file":       outputName,
		"target_url":       targetURL,
		"container":        container,
		"payload":          resolvedPayload,
		"cryptor":          resolvedCryptor,
		"cryptor_friendly": friendly,
		"encoding":         encoding,
		"password":         password,
		"secret_key":       secretKey,
		"protocol":         "official",
		"register_driver":  "godzilla",
		"note":             "Contains real credentials. Operator-side only (mode 0600); do not register as a shared artifact or commit.",
	}

	plan := bundlePlan{
		family:            FamilyGodzilla,
		container:         container,
		payload:           resolvedPayload,
		cryptor:           resolvedCryptor,
		encoding:          encoding,
		targetURL:         targetURL,
		outputName:        outputName,
		localPort:         0,
		shellContent:      result.Content,
		clientConfig:      clientConfig,
		startTunnelScript: buildGodzillaStartTunnelScript(),
		secrets:           &Secrets{Password: password, SecretKey: secretKey},
		godzilla: &godzillaProvenance{
			Payload:        resolvedPayload,
			Cryptor:        resolvedCryptor,
			Encoding:       encoding,
			KeyFingerprint: result.KeyFingerprint,
			Version:        version,
			JARPath:        result.JARPath,
			JARSHA256:      jarSHA,
		},
	}
	return plan, nil
}

func redactSecrets(message string, secrets ...string) string {
	out := message
	for _, secret := range secrets {
		if secret != "" {
			out = strings.ReplaceAll(out, secret, "[redacted]")
		}
	}
	return out
}

func quoteOrEmpty(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "(空)"
	}
	return fmt.Sprintf("%q", v)
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
