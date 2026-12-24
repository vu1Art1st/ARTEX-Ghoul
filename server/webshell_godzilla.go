// webshell_godzilla.go 装配 B6 Godzilla 官方协议桥的 server 侧：
//   - s.godzillaConfig()/s.godzillaBridge()：从系统设置解析 jar/JDK/TLS/超时；
//   - webshell_godzilla host 工具（list/help/test，受 webshell+godzilla 双开关门控）；
//   - register_session(driver=godzilla) 的探测登记逻辑；
//   - seedSessionTools 的 register_session 旧行 schema/描述追加与 webshell_godzilla 绑定。
//
// 所有返回给 Agent 的结果都不含 password/secret_key；错误文本经桥层脱敏。
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/godzilla"
	"github.com/Autumn-27/artex/session"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// godzillaDriver 是 server 侧使用的桥接口：session 驱动所需四个操作 + 目录 + 帮助。
// *godzilla.Bridge 直接满足；测试用 fake 注入（newGodzillaBridge 可替换）。
type godzillaDriver interface {
	session.GodzillaBridge
	Catalog(ctx context.Context) (*godzilla.Catalog, error)
	Help(ctx context.Context) *godzilla.HelpResult
}

// newGodzillaBridge 生产构造 *godzilla.Bridge；单测替换为 fake（记得 t.Cleanup 还原）。
var newGodzillaBridge = func(cfg godzilla.Config) godzillaDriver { return godzilla.New(cfg) }

// godzillaConfig 从现有 Sophon 开关读取 Godzilla 配置。超时/证书默认与设置页一致：
// 目标请求超时取 godzilla_timeout（默认 10s），TLS 校验默认 true（显式 false 才关闭）。
// Bridge 进程预算给 120s：探测/命令受目标 HTTP 超时约束，大文件读写留出分块时间。
func (s *Server) godzillaConfig() godzilla.Config {
	return godzilla.Config{
		DataDir:          s.dataDir,
		JarPath:          s.godzillaJarPath(),
		JDK17Dir:         s.jdk17Dir(),
		Timeout:          120 * time.Second,
		TLSVerifyDefault: s.godzillaTLSVerify(),
	}
}

// godzillaBridge 返回本次调用用的桥（设置可热变；*godzilla.Bridge 缓存 jar/JDK/目录）。
func (s *Server) godzillaBridge() godzillaDriver {
	return newGodzillaBridge(s.godzillaConfig())
}

// godzillaFeaturesOn：Godzilla 桥需要 webshell 总门 + godzilla 分门同时开启。
func (s *Server) godzillaFeaturesOn() bool {
	return s.webShellEnabled() && s.godzillaEnabled()
}

type godzillaToolInput struct {
	Operation string            `json:"operation"`
	URL       string            `json:"url"`
	Password  string            `json:"password"`
	SecretKey string            `json:"secret_key"`
	Payload   string            `json:"payload"`
	Cryptor   string            `json:"cryptor"`
	Encoding  string            `json:"encoding"`
	Headers   map[string]string `json:"headers"`
	Timeout   *float64          `json:"timeout"`
	TLSVerify *bool             `json:"tls_verify"`
	Protocol  string            `json:"protocol"`
}

func godzillaToolOperation(in json.RawMessage) string {
	var probe struct {
		Operation string `json:"operation"`
	}
	_ = json.Unmarshal(in, &probe)
	op := strings.ToLower(strings.TrimSpace(probe.Operation))
	if op == "" {
		return "help"
	}
	return op
}

// webshellGodzillaTool 是 Godzilla 官方协议桥 host 工具：list/help 只读且无目标网络
// 流量；test 向目标发官方协议探测，权限层要求用户审批（AskUser）。
func (s *Server) webshellGodzillaTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "webshell_godzilla",
		Description: "【Godzilla 官方协议桥】用 gsl5.jar 的官方 payload/cryptor 实现验证 Godzilla WebShell；不重写协议、不降级简化马。" +
			"operation=list 从 gsl5.jar 动态列出全部 payload/cryptor 组合；help 查看参数与官方 cryptor 清单；" +
			"test 按指定 payload/cryptor 与目标做官方握手（需用户审批），返回阶段、key 指纹（仅审计，不回显密钥）与基础信息；" +
			"失败返回具体阶段（configure/cryptor_init/cryptor_check/payload_init/payload_test/basics_info/alive）与 Java 原始错误。" +
			"URL 仅允许 http/https，headers 禁 CR/LF，TLS 默认校验（显式 tls_verify=false 才跳过），timeout 0.5-120s。" +
			"需要可复用的立足点会话时，用 register_session(driver=godzilla) 登记，之后 session_exec/session_read/session_write 与隧道工具直接可用。" +
			"仅用于已授权测试。",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"operation": map[string]any{
					"type":        "string",
					"enum":        []any{"list", "help", "test"},
					"description": "操作类型：list 列出官方协议目录；help 查看参数；test 验证目标连通性（默认 help）",
				},
				"url":        strParam("test 必填，Godzilla WebShell 完整 URL，仅允许 http/https（不允许内嵌用户名/密码）"),
				"password":   strParam("test 必填，WebShell 密码参数名（不返回/不落日志）"),
				"secret_key": strParam("test 必填，Godzilla 通信密钥（不返回/不落日志；仅派生 key 指纹用于审计）"),
				"payload":    strParam("可选 gsl5 payload 名（如 JavaDynamicPayload）；省略时按 cryptor 自动选择，指定不匹配会报错"),
				"cryptor":    strParam("加密器名或别名（如 JavaAesBase64、CSharpEvalAesBase64、PhpXor、AspXorBase64）；默认 JavaAesBase64；可用 list 查看官方列表"),
				"encoding":   strParam("目标输出编码，默认 UTF-8"),
				"headers": map[string]any{
					"type":                 "object",
					"description":          "可选 HTTP 请求头对象（最多 32 项，禁止 CR/LF）",
					"additionalProperties": map[string]any{"type": "string"},
				},
				"timeout": map[string]any{
					"type":        "number",
					"description": "连接/读取超时秒数，0.5-120；默认取系统设置 godzilla_timeout（默认 10）",
				},
				"tls_verify": map[string]any{
					"type":        "boolean",
					"description": "HTTPS 是否校验证书（默认 true；显式 false 才跳过，校验含证书链与主机名）",
				},
				"protocol": map[string]any{
					"type":        "string",
					"enum":        []any{"auto", "official"},
					"description": "协议模式：auto/official 都走官方 gsl5.jar；不提供 simplified 简化马，失败也不会降级",
				},
			},
		},
		ReadOnly: func(in json.RawMessage) bool { return godzillaToolOperation(in) != "test" },
		Permissions: func(_ context.Context, in json.RawMessage, _ permission.Context) permission.Decision {
			if godzillaToolOperation(in) == "test" {
				return permission.AskUser("webshell_godzilla test 将向目标发送 Godzilla 官方协议探测请求（目标可能记录访问日志/流量），是否允许？")
			}
			return permission.Allowed()
		},
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a godzillaToolInput
			if err := json.Unmarshal(in, &a); err != nil {
				return jsonResult(godzillaErrorResult("webshell_godzilla", &godzilla.Error{
					Phase: godzilla.PhaseConfigure, Code: godzilla.CodeInvalidOptions, Message: "参数必须是合法 JSON 对象",
				}, ""))
			}
			op := strings.ToLower(strings.TrimSpace(a.Operation))
			if op == "" {
				op = "help"
			}
			keyFp := godzilla.KeyFingerprint(a.SecretKey)
			switch op {
			case "list":
				cat, err := s.godzillaBridge().Catalog(ctx)
				if err != nil {
					return jsonResult(godzillaErrorResult("list", err, keyFp))
				}
				return jsonResult(map[string]any{
					"ok": true, "status": "ok", "operation": "list",
					"release_tag": cat.ReleaseTag, "version": cat.Version,
					"payloads": cat.Payloads, "cryptors": cat.Cryptors, "encodings": cat.Encodings,
					"by_cryptor": cat.ByCryptor, "cryptor_aliases": cat.CryptorAliases, "payload_aliases": cat.PayloadAliases,
				})
			case "help":
				return jsonResult(s.godzillaBridge().Help(ctx))
			case "test":
				return s.webshellGodzillaTest(ctx, a, keyFp)
			default:
				return jsonResult(godzillaErrorResult("webshell_godzilla", &godzilla.Error{
					Phase: godzilla.PhaseConfigure, Code: godzilla.CodeInvalidOptions,
					Message: "不支持的 operation: " + op + "（仅支持 list/help/test）",
				}, keyFp))
			}
		},
	})
}

func (s *Server) webshellGodzillaTest(ctx context.Context, a godzillaToolInput, keyFp string) (actool.Result, error) {
	req := godzilla.ProbeRequest{
		URL: a.URL, Password: a.Password, SecretKey: a.SecretKey,
		Payload: a.Payload, Cryptor: a.Cryptor, Encoding: a.Encoding,
		Headers: a.Headers, Protocol: a.Protocol,
	}
	req.TimeoutSeconds = float64(s.godzillaTimeoutSeconds())
	if a.Timeout != nil {
		req.TimeoutSeconds = *a.Timeout
	}
	tls := s.godzillaTLSVerify()
	if a.TLSVerify != nil {
		tls = *a.TLSVerify
	}
	req.VerifyTLS = &tls
	res, err := s.godzillaBridge().Probe(ctx, req)
	if err != nil {
		return jsonResult(godzillaErrorResult("test", err, keyFp))
	}
	if res == nil {
		return jsonResult(godzillaErrorResult("test", &godzilla.Error{Phase: godzilla.PhaseConfigure, Code: godzilla.CodeBridgeFailed, Message: "Godzilla 探测返回空结果"}, keyFp))
	}
	fp := res.KeyFingerprint
	if fp == "" {
		fp = keyFp
	}
	out := map[string]any{
		"ok": res.OK, "operation": "test", "status": res.Status, "phase": res.Phase,
		"connected": res.Connected, "key_fingerprint": fp,
		"payload": res.Payload, "cryptor": res.Cryptor,
		"protocol": normalizedGodzillaProtocol(a.Protocol), "tls_verify": tls,
	}
	if trimmed := strings.TrimSpace(a.URL); trimmed != "" && res.Phase != godzilla.PhaseConfigure {
		out["url"] = trimmed // 已通过 http/https 校验且不含用户信息，可安全回显
	}
	if res.Code != "" {
		out["code"] = res.Code
	}
	if res.Error != "" {
		out["error"] = res.Error
	}
	if res.JavaError != "" {
		out["java_error"] = res.JavaError
	}
	if res.OK {
		out["alive"] = true
		out["basics_info"] = res.BasicsInfo
		out["message"] = "Godzilla 官方协议握手成功"
	} else {
		out["alive"] = false
		out["status"] = godzilla.CodeProtocolError
	}
	return jsonResult(out)
}

func normalizedGodzillaProtocol(raw string) string {
	protocol := strings.ToLower(strings.TrimSpace(raw))
	if protocol == "" {
		return "auto"
	}
	return protocol
}

// godzillaErrorResult 把 *godzilla.Error / 普通错误映射成 Agent 可见 JSON（无密钥）。
func godzillaErrorResult(operation string, err error, fallbackFingerprint string) map[string]any {
	out := map[string]any{"ok": false, "operation": operation, "connected": false}
	var gerr *godzilla.Error
	if errors.As(err, &gerr) {
		out["status"] = gerr.Code
		out["phase"] = gerr.Phase
		out["code"] = gerr.Code
		out["error"] = gerr.Message
		if gerr.JavaError != "" {
			out["java_error"] = gerr.JavaError
		}
		fp := gerr.KeyFingerprint
		if fp == "" {
			fp = fallbackFingerprint
		}
		if fp != "" {
			out["key_fingerprint"] = fp
		}
		if len(gerr.Supported) > 0 {
			out["supported"] = gerr.Supported
		}
		return out
	}
	msg := "未知错误"
	if err != nil {
		msg = err.Error()
	}
	out["status"] = godzilla.CodeBridgeFailed
	out["phase"] = godzilla.PhaseConfigure
	out["code"] = godzilla.CodeBridgeFailed
	out["error"] = msg
	if fallbackFingerprint != "" {
		out["key_fingerprint"] = fallbackFingerprint
	}
	return out
}

// godzillaErrText 给 register_session 生成紧凑、带阶段/错误码的错误文本（不含密钥）。
func godzillaErrText(err error) string {
	if err == nil {
		return ""
	}
	var gerr *godzilla.Error
	if errors.As(err, &gerr) {
		text := fmt.Sprintf("%s（阶段 %s，code=%s）", gerr.Message, gerr.Phase, gerr.Code)
		if gerr.KeyFingerprint != "" {
			text += " key_fingerprint=" + gerr.KeyFingerprint
		}
		return text
	}
	return err.Error()
}

// godzillaRegisterParams 是 register_session(driver=godzilla) 的入参。
type godzillaRegisterParams struct {
	URL       string
	Password  string
	SecretKey string
	Payload   string
	Cryptor   string
	Encoding  string
	Headers   map[string]string
	Timeout   *float64
	TLSVerify *bool
}

// registerGodzillaSession 先经官方协议桥 Probe 验证目标，成功才落库登记为
// godzilla_* 会话；返回 session_id/kind/lang/status/message 与审计用 key 指纹，
// 绝不返回 password/secret_key。失败诚实返回原因（阶段/错误码），不登记。
func (s *Server) registerGodzillaSession(ctx context.Context, p godzillaRegisterParams) (actool.Result, error) {
	if !s.godzillaFeaturesOn() {
		return actool.Errorf("Godzilla 驱动未启用：需同时开启 webshell_enabled 与 godzilla_enabled（GHOUL_WEBSHELL_ENABLED / GHOUL_WEBSHELL_GODZILLA）"), nil
	}
	url := strings.TrimSpace(p.URL)
	if url == "" {
		return actool.Errorf("url 为必填参数"), nil
	}
	if strings.TrimSpace(p.Password) == "" {
		return actool.Errorf("Godzilla 登记需要 password（WebShell 密码参数名）"), nil
	}
	if strings.TrimSpace(p.SecretKey) == "" {
		return actool.Errorf("Godzilla 登记需要 secret_key（Godzilla 通信密钥）"), nil
	}
	warn, roeErr := s.sessionRoECheck(ctx, url)
	if roeErr != nil {
		return actool.Errorf(roeErr.Error()), nil
	}
	timeoutSecs := float64(s.godzillaTimeoutSeconds())
	if p.Timeout != nil {
		timeoutSecs = *p.Timeout
	}
	tls := s.godzillaTLSVerify()
	if p.TLSVerify != nil {
		tls = *p.TLSVerify
	}
	// 先做纯本地校验（URL/headers/timeout/encoding），坏参数不触发探测、不产生目标流量。
	preTarget, nerr := godzilla.NormalizeTarget(godzilla.Target{
		URL: url, Password: p.Password, SecretKey: p.SecretKey,
		Payload: p.Payload, Cryptor: p.Cryptor, Encoding: p.Encoding, Headers: p.Headers,
		TimeoutSeconds: timeoutSecs, VerifyTLS: &tls, Protocol: "auto",
	})
	if nerr != nil {
		return actool.Errorf("Godzilla 会话参数校验失败：" + godzillaErrText(nerr)), nil
	}
	keyFp := godzilla.KeyFingerprint(preTarget.SecretKey)
	bridge := s.godzillaBridge()
	res, err := bridge.Probe(ctx, godzilla.ProbeRequest{
		URL: preTarget.URL, Password: preTarget.Password, SecretKey: preTarget.SecretKey,
		Payload: preTarget.Payload, Cryptor: preTarget.Cryptor, Encoding: preTarget.Encoding, Headers: preTarget.Headers,
		TimeoutSeconds: preTarget.TimeoutSeconds, VerifyTLS: preTarget.VerifyTLS, Protocol: preTarget.Protocol,
	})
	if err != nil {
		return actool.Errorf("Godzilla 探测失败：" + godzillaErrText(err)), nil
	}
	if res == nil {
		return actool.Errorf("Godzilla 探测失败：返回空结果"), nil
	}
	if !res.OK {
		fp := res.KeyFingerprint
		if fp == "" {
			fp = keyFp
		}
		return actool.Errorf(fmt.Sprintf("Godzilla 探测失败（阶段 %s，key 指纹 %s）：%s", res.Phase, fp, res.Error)), nil
	}
	payload := strings.TrimSpace(res.Payload)
	cryptor := strings.TrimSpace(res.Cryptor)
	if payload == "" || cryptor == "" {
		return actool.Errorf("Godzilla 探测成功但未返回解析后的 payload/cryptor，拒绝登记"), nil
	}
	kind := session.GodzillaKindForPayload(payload)
	lang := session.GodzillaLangForKind(kind)
	target := preTarget
	target.Payload = payload
	target.Cryptor = cryptor
	runner := session.NewGodzillaRunner(bridge)
	sh, err := session.NewGodzillaShell(kind, target, runner)
	if err != nil {
		return actool.Errorf("Godzilla 会话构造失败：" + err.Error()), nil
	}
	secretJSON, err := json.Marshal(session.GodzillaSecret(target, lang))
	if err != nil {
		return actool.Errorf("Godzilla secret 序列化失败：" + err.Error()), nil
	}
	ri := agent.RunInfoFrom(ctx)
	rec := &db.SessionRecord{
		Kind: kind, URL: url, Secret: secretJSON, Lang: lang,
		Status: db.SessionAlive, CreatedByTask: ri.TaskID, CreatedByIntent: ri.IntentID,
	}
	id, err := s.sessStore.Create(ctx, rec)
	if err != nil {
		return actool.Errorf("会话落库失败：" + err.Error()), nil
	}
	sh.SetID(id)
	s.sessReg.Add(sh)
	var assetID int64
	if s.m != nil && s.m.Assets() != nil {
		if aid, aerr := s.m.Assets().UpsertEndpoint(db.UpsertEndpointReq{
			URL: url, Method: "POST", TaskID: ri.TaskID,
		}); aerr == nil {
			assetID = aid
			s.sessStore.SetHostAsset(ctx, id, aid)
		}
	}
	fp := res.KeyFingerprint
	if fp == "" {
		fp = keyFp
	}
	message := fmt.Sprintf("已登记为 Godzilla 官方协议会话（%s，payload=%s，cryptor=%s，TLS 校验=%s）：session_exec/session_read/session_write、session_recon 与 tunnel_deploy(adapter=suo5) 可直接使用",
		kind, payload, cryptor, tlsLabel(tls))
	out := map[string]any{
		"session_id": id, "kind": kind, "lang": lang, "status": db.SessionAlive,
		"driver": "godzilla", "payload": payload, "cryptor": cryptor,
		"key_fingerprint": fp, "tls_verify": tls, "message": message,
	}
	if res.BasicsInfo != "" {
		out["basics_info"] = res.BasicsInfo
	}
	if assetID > 0 {
		out["host_asset_id"] = assetID
	}
	if warn != "" {
		out["roe_warning"] = warn
	}
	return jsonResult(out)
}

func tlsLabel(verify bool) string {
	if verify {
		return "on"
	}
	return "off"
}

// mergeRegisterSessionGodzillaSchema 在 Godzilla 开关开启时，把新增的可选参数合并进
// 已 seed 的 register_session 行（SeedTool 首插 only，否则旧库模型看不到 driver 参数）。
// 只补缺失属性/追加一次描述提示，保留用户已有编辑、绑定与启停状态；幂等。
func (s *Server) mergeRegisterSessionGodzillaSchema() {
	pg := s.pgOrNil()
	if pg == nil {
		return
	}
	row, err := pg.GetTool("register_session")
	if err != nil || row == nil {
		return
	}
	codeTool := s.registerSessionTool()
	codeSchemaRaw, _ := json.Marshal(codeTool.InputSchema())
	var codeSchema map[string]any
	_ = json.Unmarshal(codeSchemaRaw, &codeSchema)
	codeProps, _ := codeSchema["properties"].(map[string]any)
	var existing map[string]any
	if err := json.Unmarshal(row.Schema, &existing); err != nil || existing == nil {
		existing = map[string]any{}
	}
	props, _ := existing["properties"].(map[string]any)
	if props == nil {
		props = map[string]any{}
		existing["properties"] = props
	}
	changed := false
	for key, def := range codeProps {
		if _, exists := props[key]; !exists {
			props[key] = def
			changed = true
		}
	}
	if changed {
		merged, merr := json.Marshal(existing)
		if merr == nil {
			if _, uerr := pg.Exec(`UPDATE tools SET schema=$2, updated_at=now() WHERE key=$1 AND system`, "register_session", merged); uerr != nil {
				log.Printf("[tools] register_session schema 追加 Godzilla 参数失败: %v", uerr)
			} else {
				log.Printf("[tools] register_session schema 已追加 Godzilla 可选参数（driver/secret_key/payload/cryptor/encoding/headers/timeout/tls_verify）")
			}
		}
	}
	if !strings.Contains(row.Description, "driver=godzilla") {
		hint := " 也支持 driver=godzilla 登记 Godzilla 官方协议会话（需开启 webshell/godzilla 开关；传 secret_key 及可选 payload/cryptor/encoding/headers/timeout/tls_verify；先经 gsl5.jar 官方协议握手验证）。"
		if _, uerr := pg.Exec(`UPDATE tools SET description=description || $2, updated_at=now() WHERE key=$1 AND system AND NOT (description LIKE $3)`, "register_session", hint, "%driver=godzilla%"); uerr != nil {
			log.Printf("[tools] register_session 描述追加 Godzilla 提示失败: %v", uerr)
		}
	}
}
