// session.go 装配立足点会话子系统（内网渗透期 1a,INTRANET-PIVOT-DESIGN.md §4.2):
// 进程内 Registry + DB 恢复 + 四个 host 工具（register_session/session_exec/
// session_read/session_write)。工具全部是普通工具调用——自动过 guard 审批、
// 自动进 activity 留痕，这是相对外部通道的本质优势。
//
// 立足点策略（foothold ladder):webshell 优先为主通道；反弹/隧道后期经主通道投递。
package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/godzilla"
	"github.com/Autumn-27/artex/guard"
	"github.com/Autumn-27/artex/session"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// maxSessionToolOutput 是 session_exec/session_read 返回给模型的输出上限（64KB)。
const maxSessionToolOutput = 64 * 1024

// 启动探活参数（治理假存活：靶场已停、台账仍显示 alive):只探 last_beat 超过
// sessionStaleProbeAge 的 alive 会话（新鲜会话近期刚用过，不必再探）;每会话
// startupProbePerTimeout 超时，最多 startupProbeMaxConc 并发，整体预算
// startupProbeBudget。阈值改动只动 sessionStaleProbeAge 这一个常量。
const (
	sessionStaleProbeAge   = 24 * time.Hour
	startupProbePerTimeout = 8 * time.Second
	startupProbeBudget     = 60 * time.Second
	startupProbeMaxConc    = 8
)

// sessionNeedsStartupProbe 是启动探活的阈值判定（纯函数，可测）:
// alive 且 last_beat 距今超过 age 才需要探活；恰好在边界上不算陈旧。
func sessionNeedsStartupProbe(rec *db.SessionRecord, now time.Time, age time.Duration) bool {
	return rec != nil && rec.Status == db.SessionAlive && now.Sub(rec.LastBeat) > age
}

// initSessions 建会话注册表与落库访问层，并从 DB 恢复存活会话
// (restore_reverse_listeners 模式：启动重建驱动，不逐条重探马型）。恢复后对
// 陈旧（last_beat 超 sessionStaleProbeAge）会话做一次异步启动探活
// (startupProbeStale)：失败诚实标 dead，治理假存活；新鲜会话仍由下次使用时的
// 真实请求验证。失败只记日志，不拖垮启动。
func (s *Server) initSessions() {
	if s.m.pg == nil {
		return
	}
	s.sessStore = db.NewSessionStore(s.m.pg, s.jwtKey)
	s.sessReg = session.NewRegistry()
	recs, err := s.sessStore.List(s.ctx, db.SessionAlive)
	if err != nil {
		log.Printf("[session] 启动恢复读取失败: %v", err)
		return
	}
	restored := 0
	// B6：Godzilla 驱动仅在双开关开启且 jar/JDK 可解析时恢复，避免把「桥不可用」
	// 误判成陈旧会话死亡（startupProbeStale 只探注册表内会话）。
	var godzillaRunner session.GodzillaRunner
	if s.godzillaFeaturesOn() {
		gcfg := s.godzillaConfig()
		if _, rerr := godzilla.Resolve(s.ctx, gcfg); rerr != nil {
			log.Printf("[session] Godzilla 桥不可用，跳过 Godzilla 会话恢复: %v", rerr)
		} else {
			godzillaRunner = session.NewGodzillaRunner(newGodzillaBridge(gcfg))
		}
	}
	for _, rec := range recs {
		var sec session.Secret
		if err := json.Unmarshal(rec.Secret, &sec); err != nil {
			log.Printf("[session] 会话 %d secret 解析失败，跳过: %v", rec.ID, err)
			continue
		}
		var sess session.Session
		switch {
		case rec.Kind == "http_php" || rec.Kind == "http_phpcmd" || rec.Kind == "http_jsp" || rec.Kind == "http_aspx" || rec.Kind == "http_phpenc" || rec.Kind == "http_jspenc":
			sh, rerr := session.RestoreHTTPShell(rec.ID, sec)
			if rerr != nil {
				log.Printf("[session] 会话 %d 恢复失败，跳过: %v", rec.ID, rerr)
				continue
			}
			sess = sh
		case session.IsGodzillaKind(rec.Kind):
			if godzillaRunner == nil {
				log.Printf("[session] 会话 %d 是 Godzilla 会话（%s），但 Godzilla 驱动未启用/不可用，跳过恢复", rec.ID, rec.Kind)
				continue
			}
			gsh, rerr := session.RestoreGodzillaShell(rec.ID, sec, godzillaRunner)
			if rerr != nil {
				log.Printf("[session] 会话 %d 恢复失败，跳过: %v", rec.ID, rerr)
				continue
			}
			sess = gsh
		case rec.Kind == "reverse":
			// 期 5:reverse 会话活在 penelope 进程内存,MCP 接入参数随平台进程
			// 丢失,不可恢复——initReverse 已统一诚实标 dead,这里静默跳过。
			continue
		default:
			log.Printf("[session] 会话 %d 类型 %s 本期不支持恢复，跳过", rec.ID, rec.Kind)
			continue
		}
		s.sessReg.Add(sess)
		restored++
	}
	if len(recs) > 0 {
		log.Printf("[session] 启动恢复：%d/%d 条存活会话已载入注册表", restored, len(recs))
	}
	// 启动卫生：对陈旧（last_beat 超 24h)alive 会话异步探活，失败诚实标 dead。
	// 异步执行不拖启动；整体预算 60s 内完成。
	go s.startupProbeStale(recs)
}

// startupProbeStale 对陈旧 alive 会话并发探活：成功刷新 last_beat（状态归
// alive),失败诚实标 dead。只探注册表内会话（reverse/恢复失败的行无驱动可探，
// 维持现状）。结束后日志汇报「启动探活：N 活 M 死」。
func (s *Server) startupProbeStale(recs []*db.SessionRecord) {
	ctx, cancel := context.WithTimeout(s.ctx, startupProbeBudget)
	defer cancel()
	sem := make(chan struct{}, startupProbeMaxConc)
	var wg sync.WaitGroup
	var aliveN, deadN atomic.Int64
	probed := 0
	now := time.Now()
	for _, rec := range recs {
		if !sessionNeedsStartupProbe(rec, now, sessionStaleProbeAge) {
			continue
		}
		sess, ok := s.sessReg.Get(rec.ID)
		if !ok {
			continue
		}
		probed++
		wg.Add(1)
		go func(id int64, sess session.Session) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			pctx, pcancel := context.WithTimeout(ctx, startupProbePerTimeout)
			err := sess.Test(pctx)
			pcancel()
			// 状态落库用独立短 ctx：探活 ctx 可能已随预算/超时取消，标死必须落库。
			dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer dcancel()
			if err != nil {
				if uerr := s.sessStore.UpdateStatus(dctx, id, db.SessionDead); uerr != nil {
					log.Printf("[session] 启动探活：会话 %d 标 dead 落库失败： %v", id, uerr)
				}
				deadN.Add(1)
				return
			}
			_ = s.sessStore.UpdateStatus(dctx, id, db.SessionAlive)
			s.sessStore.Touch(dctx, id)
			aliveN.Add(1)
		}(rec.ID, sess)
	}
	wg.Wait()
	if probed > 0 {
		log.Printf("[session] 启动探活：%d 活 %d 死（共探 %d 条陈旧会话）",
			aliveN.Load(), deadN.Load(), probed)
	}
}

// sessionRoECheck 在登记会话前校验目标 URL 的 host 是否在本任务 RoE 范围内：
// strict 拦截、warn 告警放行、范围未登记/范围内直接放行。返回告警文本（可空）
// 与拦截错误（可空）。非任务运行（无 task scope 可查）按未登记范围放行。
func (s *Server) sessionRoECheck(ctx context.Context, rawURL string) (string, error) {
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID <= 0 || s.m.pg == nil {
		return "", nil
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return "", nil // 提取不出目标 = 无目标,不拦截（与 guard RoE 保守取向一致）
	}
	mode, _, _ := s.m.pg.GetSetting(settingRoEEnforcement)
	if strings.EqualFold(strings.TrimSpace(mode), "off") {
		return "", nil
	}
	rows, err := s.m.pg.Assets().ListTaskScope(ri.TaskID)
	if err != nil {
		return "", nil // 读取失败按未登记范围处理（fail-open,与 guard 一致）
	}
	verdict := guard.NewScopeMatcher(scopeRulesFromRows(rows)).Check(u.Hostname())
	if verdict != guard.ScopeOut {
		return "", nil
	}
	msg := fmt.Sprintf("RoE 授权范围检查：webshell 目标 %s 不在本任务(task %d)已登记范围内。"+
		"如需放行：把目标加入任务范围(add_task_scope)，或在系统设置把 roe_enforcement 改为 warn/off。",
		u.Hostname(), ri.TaskID)
	if strings.EqualFold(strings.TrimSpace(mode), "strict") {
		return "", fmt.Errorf("%s", msg)
	}
	return "⚠ " + msg, nil // warn：告警放行
}

// --- host 工具（默认绑 worker;seed 进 tools 表，按 agent 过滤） ---

func sessionPerm(context.Context, json.RawMessage, permission.Context) permission.Decision {
	return permission.Allowed()
}

// sessionTools 返回立足点工具(期 1a 四个 + 加密马生成 + 期 2 被动侦察)。sessReg 为 nil
// (DB 未就绪)时不提供。
func (s *Server) sessionTools() []actool.CoreTool {
	if s.sessReg == nil || s.sessStore == nil {
		return nil
	}
	tools := []actool.CoreTool{
		s.registerSessionTool(),
		s.sessionExecTool(),
		s.sessionReadTool(),
		s.sessionWriteTool(),
		s.generateWebshellTool(), // 自研加密马生成(phpenc/jspenc)
		s.sessionReconTool(),     // 期 2 被动侦察(只读命令包 + recon 解析)
	}
	// B6：Godzilla 官方协议桥工具仅在 webshell 总门 + godzilla 分门同时开启时注册；
	// 关闭态工具列表与既有行为不变。
	if s.godzillaFeaturesOn() {
		tools = append(tools, s.webshellGodzillaTool())
	}
	return tools
}

// registerSessionTool 让 worker 把拿到的 webshell 登记为平台管理的立足点会话：
// 先无害探针探测马型，成功才落库登记；失败返回探针回显摘要，不伪造成功。
func (s *Server) registerSessionTool() actool.CoreTool {
	godzillaOn := s.godzillaFeaturesOn()
	description := "【立足点主通道】把已拿到的 webshell 登记为平台管理的会话。" +
		"马型:PHP eval 一句话(php)、PHP 命令执行马(phpcmd:POST 参数直接是 shell 命令、马体直接 exec 回显,无 eval)、jsp / aspx / auto(自动探测,eval 探针与 cmd 探针分开判型);自研加密马(phpenc/jspenc,由 generate_webshell 生成)," +
		"加密马全密文通信、每会话独立密钥,登记时必须传 secret=generate_webshell 返回的 key_b64。" +
		"先向 URL 发无害探针（明文马 echo 哨兵；加密马 op=probe 加密探针）探测马型与可用执行函数，探测成功才登记，" +
		"返回 session_id、马型（eval/cmd/jsp/aspx/enc)、可用执行函数、disable_functions 指纹与内建 LD_PRELOAD 绕过可用性；" +
		"失败返回明确原因（区分马不可达/探针协议不匹配/疑似被拦，附回显摘要，不伪造）。登记时目标 host 会过 RoE 任务范围校验。" +
		"立足点策略：webshell 优先为主通道；后续 session_exec/session_read/session_write 都经它在目标侧执行，注意 OPSEC。"
	properties := map[string]any{
		"url":      strParam("webshell 完整 URL，含协议（必填）"),
		"password": strParam("连接密码（POST 字段名，默认 cmd；加密马不需要）"),
		"lang":     strParam("马语言：php / phpcmd(PHP 命令执行马,POST 参数直接是 shell 命令) / jsp / aspx / auto（明文马，默认 auto）;phpenc / jspenc（自研加密马）"),
		"secret":   strParam("加密马密钥（仅 phpenc/jspenc 必填：generate_webshell 返回的 key_b64)"),
	}
	if godzillaOn {
		description += " 也可登记 Godzilla 官方协议马：传 driver=\"godzilla\" 与 secret_key（可选 payload/cryptor/encoding/headers/timeout/tls_verify）；" +
			"先经 gsl5.jar 官方协议握手验证（不降级简化马），成功后建立 godzilla_* 会话，session_exec/session_read/session_write、session_recon 与 tunnel_deploy(adapter=suo5) 直接可用；不返回 password/secret_key。"
		properties["driver"] = strParam("驱动类型：省略=既有明文/加密马探测流程；\"godzilla\"=Godzilla 官方协议桥（gsl5.jar）")
		properties["secret_key"] = strParam("Godzilla 通信密钥（driver=godzilla 时必填；不返回/不落日志）")
		properties["payload"] = strParam("可选 gsl5 payload 名（如 JavaDynamicPayload）；省略时按 cryptor 推导")
		properties["cryptor"] = strParam("Godzilla 加密器名或别名（如 JavaAesBase64）；默认 JavaAesBase64；可用 webshell_godzilla operation=list 查看")
		properties["encoding"] = strParam("Godzilla 目标输出编码，默认 UTF-8")
		properties["headers"] = map[string]any{
			"type":                 "object",
			"description":          "Godzilla 可选 HTTP 请求头对象（最多 32 项，禁止 CR/LF）",
			"additionalProperties": map[string]any{"type": "string"},
		}
		properties["timeout"] = map[string]any{
			"type":        "number",
			"description": "Godzilla 目标连接/读取超时秒数，0.5-120；默认取系统设置 godzilla_timeout（默认 10）",
		}
		properties["tls_verify"] = map[string]any{
			"type":        "boolean",
			"description": "Godzilla HTTPS 是否校验证书，默认 true；显式 false 才跳过（校验含证书链与主机名）",
		}
	}
	return actool.Build(actool.Spec{
		Name:        "register_session",
		Description: description,
		Schema: map[string]any{
			"type":       "object",
			"properties": properties,
			"required":   []any{"url"},
		},
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				URL       string            `json:"url"`
				Password  string            `json:"password"`
				Lang      string            `json:"lang"`
				Secret    string            `json:"secret"`
				Driver    string            `json:"driver"`
				SecretKey string            `json:"secret_key"`
				Payload   string            `json:"payload"`
				Cryptor   string            `json:"cryptor"`
				Encoding  string            `json:"encoding"`
				Headers   map[string]string `json:"headers"`
				Timeout   *float64          `json:"timeout"`
				TLSVerify *bool             `json:"tls_verify"`
			}
			_ = json.Unmarshal(in, &a)
			a.URL = strings.TrimSpace(a.URL)
			if a.URL == "" {
				return actool.Errorf("url 为必填参数"), nil
			}
			a.Driver = strings.ToLower(strings.TrimSpace(a.Driver))
			if a.Driver != "" && a.Driver != "godzilla" {
				return actool.Errorf("不支持的 driver: " + a.Driver + "（仅支持 \"godzilla\"，或省略走既有登记流程）"), nil
			}
			if a.Driver == "godzilla" {
				return s.registerGodzillaSession(ctx, godzillaRegisterParams{
					URL: a.URL, Password: a.Password, SecretKey: a.SecretKey,
					Payload: a.Payload, Cryptor: a.Cryptor, Encoding: a.Encoding,
					Headers: a.Headers, Timeout: a.Timeout, TLSVerify: a.TLSVerify,
				})
			}
			warn, roeErr := s.sessionRoECheck(ctx, a.URL)
			if roeErr != nil {
				return actool.Errorf(roeErr.Error()), nil
			}
			var sh *session.HTTPShell
			var info session.ProbeInfo
			var err error
			if a.Lang == "phpenc" || a.Lang == "jspenc" {
				// 模型常把加密马密钥本能地放进 password(一句话马的连接密钥语义),
				// secret 为空时接受 password 作为别名,避免可预期的误用循环。
				if strings.TrimSpace(a.Secret) == "" {
					a.Secret = strings.TrimSpace(a.Password)
				}
				if a.Secret == "" {
					return actool.Errorf("加密马(" + a.Lang + "）登记需要密钥：把 generate_webshell 返回的 key_b64 放进 secret(或 password)参数"), nil
				}
				sh, info, err = session.ProbeEnc(ctx, a.URL, a.Lang, a.Secret)
			} else {
				sh, info, err = session.Probe(ctx, a.URL, a.Password, a.Lang)
			}
			if err != nil {
				return actool.Errorf("探测失败：" + err.Error()), nil
			}
			secret, _ := json.Marshal(sh.Secret())
			ri := agent.RunInfoFrom(ctx)
			rec := &db.SessionRecord{
				Kind: info.Kind, URL: a.URL, Secret: secret, Lang: info.Lang,
				Status: db.SessionAlive, CreatedByTask: ri.TaskID, CreatedByIntent: ri.IntentID,
			}
			id, err := s.sessStore.Create(ctx, rec)
			if err != nil {
				return actool.Errorf("会话落库失败：" + err.Error()), nil
			}
			sh.SetID(id)
			s.sessReg.Add(sh)
			// webshell 本身登记为 endpoint 资产（复用 insert_assets 路径）;best-effort。
			var assetID int64
			if s.m.Assets() != nil {
				if aid, aerr := s.m.Assets().UpsertEndpoint(db.UpsertEndpointReq{
					URL: a.URL, Method: "POST", TaskID: ri.TaskID,
				}); aerr == nil {
					assetID = aid
					s.sessStore.SetHostAsset(ctx, id, aid)
				}
			}
			out := map[string]any{
				"session_id": id, "kind": info.Kind, "lang": info.Lang,
				"variant": info.Variant, "funcs": info.Funcs, "platform": info.Platform,
				"shell_type": shellTypeLabel(info), "message": registerMessage(info),
			}
			if assetID > 0 {
				out["host_asset_id"] = assetID
			}
			// disable_functions 指纹与内建绕过可用性（复盘 R1)：如实上报，不伪造。
			if strings.HasPrefix(info.Lang, "php") && info.Variant != "cmd" {
				out["disable_functions"] = info.DisableFunctions
				out["mail"], out["putenv"] = info.Mail, info.Putenv
				if info.Bypass != "" {
					out["bypass"], out["bypass_lib"] = info.Bypass, info.BypassLib
				}
				if info.BypassNote != "" {
					out["bypass_note"] = info.BypassNote
				}
			}
			if len(info.Funcs) == 0 && strings.HasPrefix(info.Lang, "php") && info.Variant != "cmd" {
				if info.Bypass != "" {
					out["warning"] = "目标 PHP 禁用了全部命令执行函数（disable_functions);session_exec 直执行不可用，文件读写仍可用；" +
						"已登记 LD_PRELOAD 绕过（.so 已投递 " + info.BypassLib + "),session_exec 接通绕过执行是后续项"
				} else {
					out["warning"] = "目标 PHP 禁用了全部命令执行函数（disable_functions);session_exec 不可用，文件读写仍可用"
				}
			}
			if warn != "" {
				out["roe_warning"] = warn
			}
			return jsonResult(out)
		},
	})
}

// shellTypeLabel 给模型的人类可读马型标签。
func shellTypeLabel(info session.ProbeInfo) string {
	switch {
	case strings.HasSuffix(info.Lang, "enc"):
		return "enc"
	case info.Lang == "phpcmd" || info.Variant == "cmd":
		return "cmd"
	case info.Lang == "php":
		return "eval"
	default:
		return info.Lang
	}
}

// registerMessage 是登记结论的明示文案（复盘 R1：命令马登记成功必须明示）。
func registerMessage(info session.ProbeInfo) string {
	switch shellTypeLabel(info) {
	case "cmd":
		return "已登记为命令执行马（cmdshell):session_exec 直接透传 shell 命令（哨兵同步），文件读写走 shell base64 通道"
	case "enc":
		return "已登记为加密会话（" + info.Lang + ")：全密文通信"
	case "eval":
		if info.DisableFunctions {
			if info.Bypass != "" {
				return "已登记为 PHP eval 马；disable_functions 全禁，session_exec 直执行不可用，已确认 LD_PRELOAD 绕过可用"
			}
			return "已登记为 PHP eval 马；disable_functions 全禁，session_exec 不可用，仅文件读写"
		}
		return "已登记为 PHP eval 马（" + info.Variant + " 族）"
	default:
		return "已登记为 " + info.Lang + " 会话"
	}
}

// generateWebshellTool 生成自研加密 webshell 马体（phpenc/jspenc):AES-256-GCM
// 全密文通信 + 随机填充（PHP 无 GCM 时马体运行时降级 CBC+HMAC)，每会话独立随机
// 密钥，变量/函数名每份随机化。工具只在平台侧渲染模板，不触碰目标。
func (s *Server) generateWebshellTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "generate_webshell",
		Description: "生成自研加密 webshell 马体（phpenc/jspenc)：请求/响应全密文（AES-256-GCM,PHP 无 GCM 时马体自动降级 CBC+HMAC)、随机填充杀流量签名、" +
			"每会话独立随机密钥、变量名随机化；可选轻度混淆（字符串拆分/拼接，不用 eval(base64) 高特征形态）。" +
			"返回马体内容 content、建议文件名 filename、密钥 key_b64 与密钥摘要。" +
			"用法：把 content 以上述文件名上传到目标（经已有立足点或文件上传漏洞），然后 register_session(lang=phpenc|jspenc, secret=key_b64) 登记为加密会话。",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"lang":      strParam("马体语言：php / jsp（必填）"),
				"obfuscate": map[string]any{"type": "boolean", "description": "PHP 马体轻度语法变形（字符串拆分/拼接），默认 false"},
				"note":      strParam("备注（随生成结果返回，便于审计对照，可选）"),
			},
			"required": []any{"lang"},
		},
		ReadOnly:    func(json.RawMessage) bool { return true }, // 只读：平台侧渲染，无外部副作用
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				Lang      string `json:"lang"`
				Obfuscate bool   `json:"obfuscate"`
				Note      string `json:"note"`
			}
			_ = json.Unmarshal(in, &a)
			gen, err := session.GenerateShell(a.Lang, a.Obfuscate, a.Note)
			if err != nil {
				return actool.Errorf("马体生成失败：" + err.Error()), nil
			}
			return jsonResult(gen)
		},
	})
}

// sessionExecTool 经会话在目标侧执行命令（目标侧执行 = 网络位置在立足点）。
func (s *Server) sessionExecTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "session_exec",
		Description: "经已登记的立足点会话在【目标侧】执行一条 shell 命令（立足点主通道，webshell 优先）。" +
			"复杂命令（含引号/换行）自动 base64 落盘到目标临时文件再执行，用完清理；临时文件按调用 worker 的" +
			"task_intent 前缀命名空间隔离，同会话执行串行（防多 worker 输出串台）。" +
			"返回 stdout/stderr;stderr 与 stdout 合并（webshell 通道无法分离）;输出超 64KB 截断标注。" +
			"命令在目标机器上运行，注意 OPSEC（日志/进程/网络留痕）。",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "integer", "description": "register_session 返回的会话 id"},
				"command":    strParam("要在目标侧执行的 shell 命令"),
				"timeout":    map[string]any{"type": "integer", "description": "超时秒数（可选，默认 15)"},
			},
			"required": []any{"session_id", "command"},
		},
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				SessionID int64  `json:"session_id"`
				Command   string `json:"command"`
				Timeout   int    `json:"timeout"`
			}
			_ = json.Unmarshal(in, &a)
			sess, err := s.lookupSession(a.SessionID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			timeout := time.Duration(a.Timeout) * time.Second
			// per-worker 命名空间（复盘 R5)：目标侧临时文件按 task_intent 前缀
			// 注入，多 worker 共用同一会话不再互相覆盖落盘脚本；驱动内
			// per-session 锁保证同会话执行串行，防输出串台。
			ri := agent.RunInfoFrom(ctx)
			execCtx := session.WithTmpPrefix(ctx, session.WorkerTmpPrefix(ri.TaskID, ri.IntentID))
			stdout, stderr, err := sess.Exec(execCtx, a.Command, timeout)
			s.sessStore.Touch(ctx, a.SessionID)
			if err != nil {
				return actool.Errorf("执行失败：" + err.Error()), nil
			}
			out := map[string]any{"stdout": truncateOutput(stdout), "stderr": truncateOutput(stderr)}
			if len(stdout) > maxSessionToolOutput || len(stderr) > maxSessionToolOutput {
				out["truncated"] = true
			}
			return jsonResult(out)
		},
	})
}

// sessionReadTool 经会话读目标侧文件（大文件分块）。
func (s *Server) sessionReadTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "session_read",
		Description: "经立足点会话读取目标侧文件（大文件自动 512KB 分块）。" +
			"文本返回 content（超 64KB 截断标注）;二进制返回 content_base64。",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "integer", "description": "会话 id"},
				"path":       strParam("目标侧文件绝对路径"),
			},
			"required": []any{"session_id", "path"},
		},
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				SessionID int64  `json:"session_id"`
				Path      string `json:"path"`
			}
			_ = json.Unmarshal(in, &a)
			sess, err := s.lookupSession(a.SessionID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			data, err := sess.ReadFile(ctx, strings.TrimSpace(a.Path))
			s.sessStore.Touch(ctx, a.SessionID)
			if err != nil {
				return actool.Errorf("读取失败：" + err.Error()), nil
			}
			out := map[string]any{"size": len(data)}
			truncated := false
			if len(data) > maxSessionToolOutput {
				data = data[:maxSessionToolOutput]
				truncated = true
			}
			if utf8.Valid(data) {
				out["content"] = string(data)
			} else {
				out["content_base64"] = base64.StdEncoding.EncodeToString(data)
			}
			if truncated {
				out["truncated"] = true
			}
			return jsonResult(out)
		},
	})
}

// sessionWriteTool 经会话写目标侧文件（大文件分块 append)。
func (s *Server) sessionWriteTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "session_write",
		Description: "经立足点会话向目标侧写文件（二进制安全，大文件自动 512KB 分块 append)。" +
			"写文件是高危写操作，注意 OPSEC（落盘有被查杀引擎发现的检测面）。",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":     map[string]any{"type": "integer", "description": "会话 id"},
				"path":           strParam("目标侧文件绝对路径"),
				"content":        strParam("文本内容（与 content_base64 二选一）"),
				"content_base64": strParam("二进制内容的 base64（与 content 二选一，优先）"),
			},
			"required": []any{"session_id", "path"},
		},
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				SessionID     int64  `json:"session_id"`
				Path          string `json:"path"`
				Content       string `json:"content"`
				ContentBase64 string `json:"content_base64"`
			}
			_ = json.Unmarshal(in, &a)
			sess, err := s.lookupSession(a.SessionID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			data := []byte(a.Content)
			if a.ContentBase64 != "" {
				data, err = base64.StdEncoding.DecodeString(a.ContentBase64)
				if err != nil {
					return actool.Errorf("content_base64 解码失败：" + err.Error()), nil
				}
			}
			if err := sess.WriteFile(ctx, strings.TrimSpace(a.Path), data); err != nil {
				return actool.Errorf("写入失败：" + err.Error()), nil
			}
			s.sessStore.Touch(ctx, a.SessionID)
			return jsonResult(map[string]any{"bytes": len(data), "path": a.Path})
		},
	})
}

// lookupSession 从注册表取会话；查无返回带语义错误。
func (s *Server) lookupSession(id int64) (session.Session, error) {
	if id <= 0 {
		return nil, fmt.Errorf("session_id 必填且 > 0")
	}
	sess, ok := s.sessReg.Get(id)
	if !ok {
		return nil, fmt.Errorf("session %d 不存在（未登记/已删除/进程重启后恢复失败）,请用 register_session 重新登记", id)
	}
	return sess, nil
}

// truncateOutput 截断超长输出并标注。
func truncateOutput(s string) string {
	if len(s) <= maxSessionToolOutput {
		return s
	}
	return s[:maxSessionToolOutput] + fmt.Sprintf("\n…[输出截断：共 %d 字节，仅返回前 %d]", len(s), maxSessionToolOutput)
}

// seedSessionTools 把四个会话工具 seed 进 tools 表、默认绑定 worker
// （与 stage_share 同一套 SeedTool 首插入语义：老库的用户编辑不被覆盖）。
func (s *Server) seedSessionTools() {
	workerAgents, _ := json.Marshal([]string{"worker"})
	for _, t := range s.sessionTools() {
		schema, _ := json.Marshal(t.InputSchema())
		if err := s.m.PG().SeedTool(t.Name(), t.Description(), schema, workerAgents); err != nil {
			log.Printf("[tools] seed %s 失败： %v", t.Name(), err)
		}
	}
	// B6：Godzilla 开关开启时，把 register_session 的可选 driver/Godzilla 参数合并进
	// 已 seed 的旧行（SeedTool 首插 only；保留用户已有编辑，只补缺失属性）。
	if s.godzillaFeaturesOn() {
		s.mergeRegisterSessionGodzillaSchema()
	}
}
