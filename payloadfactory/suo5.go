package payloadfactory

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// suo5AuthUser is the fixed local SOCKS5 username for generated suo5 bundles.
const suo5AuthUser = "ghoul"

type suo5TemplateSpec struct {
	File         string
	UpstreamPath string
	UpstreamSHA  string
}

// suo5Templates maps each supported container to its pinned upstream server
// template (zema1/suo5 v2.2.0, commit 6904c18e276c2dc36250838d68135a5893c4f66b,
// MIT). The templates are copied verbatim: they are parameterless, so the
// target URL, local port and SOCKS5 auth live in client-config.json and
// start_tunnel.py rather than being injected into the script.
var suo5Templates = map[string]suo5TemplateSpec{
	"jsp":  {File: "suo5.jsp", UpstreamPath: "assets/java/suo5.jsp", UpstreamSHA: "dce872632388cd739190e1c7ffbb48beb89d8653e44ffa805852a2857699f13f"},
	"aspx": {File: "suo5.aspx", UpstreamPath: "assets/dotnet/suo5.aspx", UpstreamSHA: "6e159e3e0ee8d5dc17a26b89c985761e35f0c52c0702027b88d8c5f8135d21af"},
	"php":  {File: "suo5.php", UpstreamPath: "assets/php/suo5.php", UpstreamSHA: "fd324c46f155c49f843429171b7aeabaf93f07474c0f58f937d8d3f2666fe883"},
	"js":   {File: "suo5.js", UpstreamPath: "assets/nodejs/suo5.js", UpstreamSHA: "1dea0a79f21ff7b74e5920cc8a6dc5aa6f3955b10afe3dc586776e3dff5b0364"},
}

// suo5ContainerOrder is the stable order used in error hints.
var suo5ContainerOrder = []string{"jsp", "aspx", "php", "js"}

func suo5SupportedContainers() []string {
	return append([]string(nil), suo5ContainerOrder...)
}

// FindSuo5TemplateDir resolves the directory holding the pinned suo5 server
// templates. Resolution order: explicit, GHOUL_SUO5_PAYLOADS_DIR,
// ARTEX_SUO5_PAYLOADS_DIR, <dataDir>/tools/suo5-payloads,
// packaging/suo5-payloads relative to the working directory, then relative to
// the executable. It returns "" when no candidate directory exists.
func FindSuo5TemplateDir(explicit, dataDir string) string {
	candidates := make([]string, 0, 8)
	if s := strings.TrimSpace(explicit); s != "" {
		candidates = append(candidates, s)
	}
	for _, env := range []string{"GHOUL_SUO5_PAYLOADS_DIR", "ARTEX_SUO5_PAYLOADS_DIR"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			candidates = append(candidates, v)
		}
	}
	if d := strings.TrimSpace(dataDir); d != "" {
		candidates = append(candidates, filepath.Join(d, "tools", "suo5-payloads"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "packaging", "suo5-payloads"),
			filepath.Join(wd, "..", "packaging", "suo5-payloads"),
			filepath.Join(wd, "..", "..", "packaging", "suo5-payloads"))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "packaging", "suo5-payloads"),
			filepath.Join(dir, "..", "packaging", "suo5-payloads"))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			if abs, err := filepath.Abs(candidate); err == nil {
				return abs
			}
			return candidate
		}
	}
	return ""
}

func planSuo5(container string, req Request, targetURL string, rnd io.Reader, opts Options) (bundlePlan, error) {
	spec, ok := suo5Templates[container]
	if !ok {
		return bundlePlan{}, newError(CodeUnsupported, "validate", "suo5 不支持容器 "+quoteOrEmpty(container), suo5SupportedContainers()...)
	}
	if strings.TrimSpace(req.Payload) != "" {
		return bundlePlan{}, newError(CodeUnsupported, "validate", "suo5 家族不使用 payload 参数（该参数仅适用于 Godzilla）")
	}
	if strings.TrimSpace(req.Cryptor) != "" {
		return bundlePlan{}, newError(CodeUnsupported, "validate", "suo5 家族不使用 cryptor 参数（该参数仅适用于 Godzilla）")
	}
	port := req.LocalPort
	if port == 0 {
		port = DefaultLocalPort
	}
	if err := validatePort(port); err != nil {
		return bundlePlan{}, err
	}
	if err := validateAuthPassword(req.Password); err != nil {
		return bundlePlan{}, err
	}
	authPassword := req.Password
	if authPassword == "" {
		generated, err := randomHex(rnd, 16)
		if err != nil {
			return bundlePlan{}, newError(CodeIOError, "validate", "生成随机 suo5 认证口令失败: "+err.Error())
		}
		authPassword = generated
	}

	outputName, err := resolveOutputName(req.OutputName, "suo5_"+container, container)
	if err != nil {
		return bundlePlan{}, err
	}

	templateDir := strings.TrimSpace(opts.TemplateDir)
	if templateDir == "" {
		templateDir = FindSuo5TemplateDir("", "")
	}
	if templateDir == "" {
		return bundlePlan{}, newError(CodeMissingDependency, "template", "未找到 suo5 模板目录（需要 suo5.jsp/aspx/php/js；可设置 GHOUL_SUO5_PAYLOADS_DIR 或安装到 dataDir/tools/suo5-payloads）")
	}
	if info, statErr := os.Stat(templateDir); statErr != nil || !info.IsDir() {
		return bundlePlan{}, newError(CodeMissingDependency, "template", "suo5 模板目录不存在或不是目录: "+templateDir)
	}
	templatePath := filepath.Join(templateDir, spec.File)
	templateBytes, readErr := os.ReadFile(templatePath)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return bundlePlan{}, newError(CodeMissingDependency, "template", "缺少 suo5 服务端模板: "+spec.File)
		}
		return bundlePlan{}, newError(CodeIOError, "template", "读取 suo5 模板失败: "+readErr.Error())
	}
	if len(templateBytes) == 0 {
		return bundlePlan{}, newError(CodeMissingDependency, "template", "suo5 服务端模板为空: "+spec.File)
	}
	templateSHA := sha256Hex(templateBytes)

	clientConfig := map[string]any{
		"family":       FamilySuo5,
		"shell_file":   outputName,
		"target_url":   targetURL,
		"container":    container,
		"local_port":   port,
		"socks_listen": fmt.Sprintf("127.0.0.1:%d", port),
		"auth": map[string]any{
			"username": suo5AuthUser,
			"password": authPassword,
		},
		"template": spec.File,
		"note":     "Contains real SOCKS5 credentials. Operator-side only (mode 0600); do not register as a shared artifact or commit.",
	}

	plan := bundlePlan{
		family:            FamilySuo5,
		container:         container,
		payload:           "suo5",
		cryptor:           "",
		encoding:          "",
		targetURL:         targetURL,
		outputName:        outputName,
		localPort:         port,
		shellContent:      templateBytes,
		clientConfig:      clientConfig,
		startTunnelScript: buildSuo5StartTunnelScript(),
		secrets: &Secrets{
			Password:     authPassword,
			AuthUser:     suo5AuthUser,
			AuthPassword: authPassword,
		},
		suo5: &suo5Provenance{
			Template:       spec.File,
			UpstreamPath:   spec.UpstreamPath,
			TemplateSHA256: templateSHA,
			TemplateBytes:  int64(len(templateBytes)),
		},
	}
	return plan, nil
}
