package godzilla

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// cryptorAliases maps friendly/classic cryptor names onto the canonical form of
// the gsl5 catalog entry. Direct canonical matches need no entry.
var cryptorAliases = map[string]string{
	"phpxor":         "phpevalxorbase64", // classic PhpXor name; GSL5 eval-xor shell
	"phpevalxor":     "phpevalxorbase64",
	"phpaesxor":      "phpaesxorbase64",
	"aspxor":         "aspxorbase64",
	"aspxorbae64":    "aspxorbase64", // historical misspelling some configs carry
	"cshapaesbase64": "csharpaesbase64",
	"cshapaesraw":    "csharpaesraw",
}

// payloadAliases maps short family names onto the gsl5 payload names.
var payloadAliases = map[string]string{
	"java": "javadynamicpayload", "jsp": "javadynamicpayload", "jspx": "javadynamicpayload",
	"csharp": "csharpdynamicpayload", "c#": "csharpdynamicpayload", "dotnet": "csharpdynamicpayload",
	"aspx": "csharpdynamicpayload", "ashx": "csharpdynamicpayload",
	"php": "phpdynamicpayload", "asp": "aspdynamicpayload",
	"netcore": "netcoredynamicpayload", "nodejs": "nodejsdynamicpayload", "node": "nodejsdynamicpayload",
	"c": "cpayload",
}

// CatalogPayload is one payload entry with its cryptors.
type CatalogPayload struct {
	Payload  string   `json:"payload"`
	Cryptors []string `json:"cryptors"`
}

// CryptorRef identifies the payload a cryptor belongs to.
type CryptorRef struct {
	Cryptor string `json:"cryptor"`
	Payload string `json:"payload"`
}

// Catalog is the official protocol inventory read from the jar.
type Catalog struct {
	OK             bool                  `json:"ok"`
	Status         string                `json:"status"`
	Operation      string                `json:"operation,omitempty"`
	ReleaseTag     string                `json:"release_tag"`
	Version        string                `json:"version"`
	Payloads       []CatalogPayload      `json:"payloads"`
	Cryptors       []string              `json:"cryptors,omitempty"`
	Encodings      []string              `json:"encodings,omitempty"`
	ByCryptor      map[string]CryptorRef `json:"by_cryptor"`
	CryptorAliases map[string]string     `json:"cryptor_aliases,omitempty"`
	PayloadAliases map[string]string     `json:"payload_aliases,omitempty"`
}

// Catalog returns the official payload/cryptor inventory. It is read from the
// jar once per Bridge and cached; no network traffic is involved.
func (b *Bridge) Catalog(ctx context.Context) (*Catalog, error) {
	b.mu.Lock()
	if b.catalog != nil {
		c := b.catalog
		b.mu.Unlock()
		return c, nil
	}
	b.mu.Unlock()
	resp, err := b.run(ctx, &javaRequest{Operation: "catalog"}, 0)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, responseErr("catalog", resp, &javaRequest{})
	}
	cat := buildCatalog(resp)
	b.mu.Lock()
	if b.catalog == nil {
		b.catalog = cat
	}
	c := b.catalog
	b.mu.Unlock()
	return c, nil
}

func buildCatalog(resp *javaResponse) *Catalog {
	cat := &Catalog{
		OK:             true,
		Status:         "ok",
		Operation:      "catalog",
		ReleaseTag:     resp.ReleaseTag,
		Version:        resp.Version,
		Payloads:       resp.Payloads,
		Cryptors:       resp.Cryptors,
		Encodings:      resp.Encodings,
		ByCryptor:      make(map[string]CryptorRef),
		CryptorAliases: make(map[string]string),
		PayloadAliases: make(map[string]string),
	}
	if cat.Payloads == nil {
		cat.Payloads = []CatalogPayload{}
	}
	for _, payload := range cat.Payloads {
		for _, cryptor := range payload.Cryptors {
			cat.ByCryptor[canonicalName(cryptor)] = CryptorRef{Cryptor: cryptor, Payload: payload.Payload}
		}
	}
	for alias, target := range cryptorAliases {
		if ref, ok := cat.ByCryptor[target]; ok {
			cat.CryptorAliases[alias] = ref.Cryptor
		}
	}
	for alias, target := range payloadAliases {
		for _, payload := range cat.Payloads {
			if canonicalName(payload.Payload) == target {
				cat.PayloadAliases[alias] = payload.Payload
				break
			}
		}
	}
	return cat
}

func (c *Catalog) payloadNames() []string {
	out := make([]string, 0, len(c.Payloads))
	for _, payload := range c.Payloads {
		out = append(out, payload.Payload)
	}
	sort.Strings(out)
	return out
}

func (c *Catalog) cryptorNames() []string {
	seen := make(map[string]bool, len(c.ByCryptor))
	out := make([]string, 0, len(c.ByCryptor))
	for _, ref := range c.ByCryptor {
		if !seen[ref.Cryptor] {
			seen[ref.Cryptor] = true
			out = append(out, ref.Cryptor)
		}
	}
	sort.Strings(out)
	return out
}

func (c *Catalog) hasPayloadCanon(canon string) bool {
	for _, payload := range c.Payloads {
		if canonicalName(payload.Payload) == canon {
			return true
		}
	}
	return false
}

// ResolveProtocol maps a user cryptor/payload pair onto the actual gsl5 names.
// Payload is optional; when provided it must match the cryptor's payload.
func (c *Catalog) ResolveProtocol(rawCryptor, rawPayload string) (cryptor, payload string, err *Error) {
	cryptorRaw := strings.TrimSpace(rawCryptor)
	if cryptorRaw == "" {
		cryptorRaw = "JavaAesBase64"
	}
	canon := canonicalName(cryptorRaw)
	if alias, ok := cryptorAliases[canon]; ok {
		canon = alias
	}
	ref, ok := c.ByCryptor[canon]
	if !ok {
		return "", "", &Error{
			Phase:     PhaseConfigure,
			Code:      CodeUnsupportedCryptor,
			Message:   "gsl5.jar 不支持 cryptor: " + cryptorRaw + "（可用 webshell_godzilla operation=list 查看支持列表）",
			Supported: c.cryptorNames(),
		}
	}
	requested := strings.TrimSpace(rawPayload)
	if requested != "" {
		pcanon := canonicalName(requested)
		if alias, ok := payloadAliases[pcanon]; ok {
			pcanon = alias
		}
		if !c.hasPayloadCanon(pcanon) {
			return "", "", &Error{
				Phase:     PhaseConfigure,
				Code:      CodeUnsupportedPayload,
				Message:   "gsl5.jar 不支持 payload: " + requested,
				Supported: c.payloadNames(),
			}
		}
		if canonicalName(ref.Payload) != pcanon {
			return "", "", &Error{
				Phase:   PhaseConfigure,
				Code:    CodeInvalidOptions,
				Message: fmt.Sprintf("cryptor %s 仅适用于 payload %s，不能指定为 %s", ref.Cryptor, ref.Payload, requested),
			}
		}
	}
	return ref.Cryptor, ref.Payload, nil
}

func canonicalName(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	var out strings.Builder
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			out.WriteByte(c)
		}
	}
	return out.String()
}

// ---------------- help ----------------

// HelpCatalogError explains why the official cryptor list could not be read.
type HelpCatalogError struct {
	Status  string `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// HelpResult is the self-describing parameter/operations reference for the
// webshell_godzilla tool. It never contains secrets.
type HelpResult struct {
	OK                   bool               `json:"ok"`
	Status               string             `json:"status"`
	Operation            string             `json:"operation"`
	Protocols            []string           `json:"protocols"`
	TLSVerifyDefault     bool               `json:"tls_verify_default"`
	TimeoutSeconds       map[string]float64 `json:"timeout_seconds"`
	Containers           []string           `json:"containers"`
	DefaultCryptors      map[string]string  `json:"default_cryptors"`
	Operations           []string           `json:"operations"`
	Parameters           map[string]string  `json:"parameters"`
	Example              map[string]any     `json:"example"`
	CryptorAliases       map[string]string  `json:"cryptor_aliases,omitempty"`
	PayloadAliases       map[string]string  `json:"payload_aliases,omitempty"`
	OfficialCryptors     []string           `json:"official_cryptors,omitempty"`
	OfficialPayloads     []string           `json:"official_payloads,omitempty"`
	ReleaseTag           string             `json:"release_tag,omitempty"`
	Version              string             `json:"version,omitempty"`
	OfficialCatalogError *HelpCatalogError  `json:"official_catalog_error,omitempty"`
}

// allowedContainers is the fixed container allowlist for shell generation.
var allowedContainers = []string{"jsp", "jspx", "aspx", "ashx", "php", "asp"}

// defaultGenerateCryptors maps each container to the cryptor used when the
// caller omits it.
var defaultGenerateCryptors = map[string]string{
	"jsp":  "JavaAesBase64",
	"jspx": "JavaAesBase64",
	"aspx": "CSharpEvalAesBase64",
	"ashx": "CSharpAesBase64",
	"php":  "PhpXor",
	"asp":  "AspXorBase64",
}

func generateCombinations() []string {
	return []string{
		"jsp:JAVA_AES_BASE64", "jsp:JAVA_AES_RAW",
		"jspx:JAVA_AES_BASE64", "jspx:JAVA_AES_RAW",
		"aspx:CSHARP_EVAL_AES_BASE64", "aspx:CSHARP_AES_BASE64",
		"ashx:CSHARP_AES_BASE64",
		"php:PHP_EVAL_XOR_BASE64", "php:PHP_XOR_BASE64", "php:PHP_XOR_RAW", "php:PHP_AES_XOR_BASE64",
		"asp:ASP_XOR_BASE64", "asp:ASP_XOR_RAW", "asp:ASP_BASE64", "asp:ASP_EVAL_BASE64", "asp:ASP_RAW",
	}
}

func normalizeContainer(value string) string {
	text := strings.ToLower(strings.TrimSpace(value))
	for strings.HasPrefix(text, ".") {
		text = strings.TrimPrefix(text, ".")
	}
	return text
}

func generateCombinationAllowed(container, payloadName, cryptorName string) bool {
	p := canonicalName(payloadName)
	c := canonicalName(cryptorName)
	switch p {
	case "javadynamicpayload":
		return (container == "jsp" || container == "jspx") && (c == "javaaesbase64" || c == "javaaesraw")
	case "csharpdynamicpayload":
		if container == "aspx" {
			return c == "csharpevalaesbase64" || c == "csharpaesbase64"
		}
		if container == "ashx" {
			return c == "csharpaesbase64"
		}
		return false
	case "phpdynamicpayload":
		return container == "php" && (c == "phpevalxorbase64" || c == "phpxorbase64" || c == "phpxorraw" || c == "phpaesxorbase64")
	case "aspdynamicpayload":
		return container == "asp" && (c == "aspxorbase64" || c == "aspxorraw" || c == "aspbase64" || c == "aspevalbase64" || c == "aspraw")
	}
	return false
}

// Help returns the static operations/parameters reference, augmented with the
// official cryptor list when the jar/JDK are available. No target network I/O.
func (b *Bridge) Help(ctx context.Context) *HelpResult {
	res := &HelpResult{
		OK:               true,
		Status:           "help",
		Operation:        "help",
		Protocols:        []string{"auto", "official"},
		TLSVerifyDefault: true,
		TimeoutSeconds:   map[string]float64{"min": MinTimeoutSeconds, "max": MaxTimeoutSeconds, "default": DefaultTimeoutSeconds},
		Containers:       append([]string(nil), allowedContainers...),
		DefaultCryptors:  map[string]string{},
		Operations:       []string{"list", "help", "test", "generate", "exec", "read", "write"},
		Parameters: map[string]string{
			"operation":  "list 列出官方 payload/cryptor；help 查看参数；test 验证目标连通性（需要审批）",
			"url":        "http/https Godzilla WebShell 地址；不允许用户信息与 CR/LF",
			"password":   "WebShell 密码参数名（不返回/不落日志）",
			"secret_key": "Godzilla 通信密钥（不返回/不落日志）",
			"payload":    "可选 gsl5 payload 名；省略时按 cryptor 自动选择，不匹配会报错",
			"cryptor":    "加密器名或别名；默认 JavaAesBase64；可用 list 查看官方列表",
			"encoding":   "目标输出编码，默认 UTF-8",
			"headers":    "可选 HTTP 请求头对象（最多 32 项，禁止 CR/LF）",
			"timeout":    "连接/读取超时秒数，0.5-120，默认 10",
			"tls_verify": "HTTPS 是否校验证书，默认 true；显式 false 才跳过（证书链与主机名双校验）",
			"protocol":   "仅 auto/official（都走官方 gsl5.jar）；不提供 simplified 简化马，也不会失败后降级",
		},
		Example: map[string]any{
			"operation":  "test",
			"url":        "http://authorized.example/shell.jsp",
			"password":   "<password>",
			"secret_key": "<secret-key>",
			"cryptor":    "JavaAesBase64",
			"protocol":   "official",
		},
	}
	for container, cryptor := range defaultGenerateCryptors {
		res.DefaultCryptors[container] = cryptor
	}
	cat, err := b.Catalog(ctx)
	if err != nil {
		res.OfficialCatalogError = &HelpCatalogError{Status: "official_unavailable", Code: codeOr(PhaseOf(err), CodeOfficialUnavailable), Message: err.Error()}
		if gerr, ok := err.(*Error); ok {
			res.OfficialCatalogError.Code = codeOr(gerr.Code, CodeOfficialUnavailable)
			res.OfficialCatalogError.Message = gerr.Message
		}
		return res
	}
	res.OfficialCryptors = cat.cryptorNames()
	res.OfficialPayloads = cat.payloadNames()
	res.ReleaseTag = cat.ReleaseTag
	res.Version = cat.Version
	res.CryptorAliases = cat.CryptorAliases
	res.PayloadAliases = cat.PayloadAliases
	return res
}

// resolveGenerate validates container/cryptor/payload for shell generation and
// returns the actual gsl5 names plus the defaulted encoding.
func (b *Bridge) resolveGenerate(ctx context.Context, containerRaw, cryptorRaw, payloadRaw, encodingRaw string) (container, cryptor, payload, encoding string, err error) {
	container = normalizeContainer(containerRaw)
	if !containsString(allowedContainers, container) {
		return "", "", "", "", &Error{
			Phase:     PhaseConfigure,
			Code:      CodeUnsupportedContainer,
			Message:   "不支持的容器: " + strings.TrimSpace(containerRaw) + "（支持 jsp/jspx/aspx/ashx/php/asp）",
			Supported: append([]string(nil), allowedContainers...),
		}
	}
	encoding, encErr := normalizeEncoding(encodingRaw)
	if encErr != nil {
		return "", "", "", "", encErr
	}
	cat, cerr := b.Catalog(ctx)
	if cerr != nil {
		return "", "", "", "", cerr
	}
	cryptorInput := strings.TrimSpace(cryptorRaw)
	if cryptorInput == "" {
		cryptorInput = defaultGenerateCryptors[container]
	}
	cryptor, payload, rerr := cat.ResolveProtocol(cryptorInput, payloadRaw)
	if rerr != nil {
		return "", "", "", "", rerr
	}
	if !generateCombinationAllowed(container, payload, cryptor) {
		return "", "", "", "", &Error{
			Phase:     PhaseConfigure,
			Code:      CodeUnsupportedCombination,
			Message:   fmt.Sprintf("官方生成器不支持该组合: container=%s payload=%s cryptor=%s", container, payload, cryptor),
			Supported: generateCombinations(),
		}
	}
	return container, cryptor, payload, encoding, nil
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
