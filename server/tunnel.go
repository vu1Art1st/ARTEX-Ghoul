// tunnel.go 装配多层代理隧道子系统（内网渗透期 3a,INTRANET-PIVOT-DESIGN.md
// §4.3/4.3a):tunnel.Manager（进程看护 + 健康巡检）+ 五个 host 工具
// (tunnel_probe/tunnel_deploy/tunnel_list/tunnel_teardown 默认绑 worker；
// 只读 tunnel_help 额外绑 planner/mainagent/auto)。
// 隧道是长寿命受管资源：平台 server 进程、目标 client 进程、stage 投递条目全部
// 落 tunnels 台账；工具描述明确「用完 teardown，不要用裸 Bash 自起隧道进程」。
// suo5 二进制/模板目录按 env/设置 > 工具注册表 > Catalog 安装 > 默认解析（见
// resolveSuo5），运行期可被 tunnel_deploy 刷新；tunnel_help 只读展示解析状态。
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/config"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/guard"
	"github.com/Autumn-27/artex/internal/envcompat"
	"github.com/Autumn-27/artex/tunnel"
	actool "github.com/Autumn-27/norma/tool"
)

// initTunnels 建隧道运行时：chisel/suo5 二进制与模板目录解析、台账访问层、端口审计
// 挂钩、平台重启孤儿行标 error（诚实，不装活）、健康巡检启动。失败只记日志，
// 不拖垮启动。
func (s *Server) initTunnels(dataDir string) {
	if s.m.pg == nil || s.sessReg == nil {
		return
	}
	chiselPath := strings.TrimSpace(envcompat.Get("GHOUL_CHISEL_PATH", "ARTEX_CHISEL_PATH"))
	if chiselPath == "" {
		chiselPath = filepath.Join(dataDir, "tools", "chisel")
	}
	// suo5：显式 env/设置 > 工具注册表 > Catalog/安装目录 > 默认；模板目录另有
	// 仓库内 packaging/suo5-payloads 兜底。启动时按全局作用域解析；之后
	// tunnel_deploy/tunnel_help 会带任务/会话上下文重解析并刷新 Manager。
	suo5Res := s.resolveSuo5(s.ctx, dataDir)
	mgr, err := tunnel.NewManager(tunnel.Options{
		Store:           db.NewTunnelStore(s.m.pg),
		Stage:           s.stage,
		Sessions:        s.sessReg,
		ChiselPath:      chiselPath,
		Suo5Path:        suo5Res.Path,
		Suo5PayloadsDir: suo5Res.PayloadsDir,
		DataDir:         dataDir,
	})
	if err != nil {
		log.Printf("[tunnel] disabled: %v", err)
		return
	}
	// 隧道 server 监听口登记进端口审计台账（受管资源原则：台账外监听才告警）。
	mgr.OnListenStart = registerManagedPort
	mgr.OnListenStop = unregisterManagedPort
	// 期 3b:隧道状态变化(新增/死亡/重拉/teardown)→ 热切换该任务 MITM 实例上游。
	mgr.OnStateChange = s.m.RefreshTaskProxy
	s.tunnels = mgr
	mgr.MarkOrphansError(s.ctx) // 平台重启 = server 进程全灭，诚实标 error，巡检按 deploy_params 重拉
	mgr.StartHealth(s.ctx)
	log.Printf("[tunnel] 多层代理隧道子系统已就绪（端口池 %s，巡检 %v)", config.TunnelPortRange(), tunnel.HealthInterval)
	log.Printf("[tunnel] suo5 解析：CLI=%s（来源 %s，存在=%v，可执行=%v） 模板=%s（来源 %s，存在=%v）",
		suo5Res.Path, suo5Res.PathSource, suo5Res.PathExists, suo5Res.PathExecutable,
		suo5Res.PayloadsDir, suo5Res.PayloadsSource, suo5Res.PayloadsExists)
}

// --- suo5 CLI / payload 模板解析 ---
//
// CLI 优先级：显式 env/页面设置（非空即胜出）> 工具注册表 suo5 > Catalog/安装目录
// (<dataDir>/tools/suo5、suo5-linux-<arch>、tools/bin/suo5) > 默认 <dataDir>/tools/suo5。
// 模板优先级：显式 env/页面设置 > <dataDir>/tools/suo5-payloads > 默认同路径 >
// 仓库内 packaging/suo5-payloads（相对当前工作目录存在时兜底）。
// 显式路径即使不存在也原样返回并标 exists=false：避免配置笔误被静默回退掩盖。
const (
	suo5SourceExplicit  = "explicit"
	suo5SourceRegistry  = "registry"
	suo5SourceCatalog   = "catalog"
	suo5SourceDefault   = "default"
	suo5SourceDataDir   = "data"
	suo5SourcePackaging = "packaging"
)

// suo5Resolution 是 suo5 CLI 与模板目录的解析结果（tunnel_help 只读展示用）。
type suo5Resolution struct {
	Path           string
	PathSource     string
	PathExists     bool
	PathExecutable bool
	PayloadsDir    string
	PayloadsSource string
	PayloadsExists bool
}

// statSuo5File 返回常规文件是否存在、是否带可执行位。
func statSuo5File(path string) (exists, executable bool) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false, false
	}
	return true, st.Mode()&0o111 != 0
}

// dirExists 判断目录是否存在。
func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// resolveSuo5Path 按优先级解析 suo5 CLI：显式 > 注册表 > 安装目录 > 默认路径。
// registry 由调用方用 s.registeredToolPath(ctx,"suo5") 取好传入，便于纯函数测试。
// 纯函数（仅做文件系统探测）。
func resolveSuo5Path(explicit, registry, dataDir, goarch string) (path, source string, exists, executable bool) {
	if p := strings.TrimSpace(explicit); p != "" {
		ex, x := statSuo5File(p)
		return p, suo5SourceExplicit, ex, x
	}
	if p := strings.TrimSpace(registry); p != "" {
		if ex, x := statSuo5File(p); ex {
			return p, suo5SourceRegistry, ex, x
		}
	}
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "data"
	}
	// Catalog 安装根 <dataDir>/tools：先看标准名 suo5，再看带平台后缀的 release
	// 产物名，最后看源码构建兜底 wrapper（tools/bin/suo5）。
	candidates := []string{filepath.Join(dataDir, "tools", "suo5")}
	if goarch != "" {
		candidates = append(candidates, filepath.Join(dataDir, "tools", "suo5-linux-"+goarch))
	}
	candidates = append(candidates, filepath.Join(dataDir, "tools", "bin", "suo5"))
	for _, c := range candidates {
		if ex, x := statSuo5File(c); ex {
			return c, suo5SourceCatalog, ex, x
		}
	}
	def := filepath.Join(dataDir, "tools", "suo5")
	ex, x := statSuo5File(def)
	return def, suo5SourceDefault, ex, x
}

// resolveSuo5PayloadsDir 解析 payload 模板目录：显式 > <dataDir>/tools/suo5-payloads
// > 默认同路径 > 仓库 packaging/suo5-payloads（cwd 相对存在时）。纯函数。
func resolveSuo5PayloadsDir(explicit, dataDir, cwd string) (dir, source string, exists bool) {
	if p := strings.TrimSpace(explicit); p != "" {
		return p, suo5SourceExplicit, dirExists(p)
	}
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "data"
	}
	dataCandidate := filepath.Join(dataDir, "tools", "suo5-payloads")
	if dirExists(dataCandidate) {
		return dataCandidate, suo5SourceDataDir, true
	}
	if strings.TrimSpace(cwd) != "" {
		pkg := filepath.Join(cwd, "packaging", "suo5-payloads")
		if dirExists(pkg) {
			if abs, err := filepath.Abs(pkg); err == nil {
				pkg = abs
			}
			return pkg, suo5SourcePackaging, true
		}
	}
	return dataCandidate, suo5SourceDefault, false
}

// tunnelDataDir 返回隧道数据根目录（测试/最小 Server 未设 dataDir 时回退 "data"）。
func (s *Server) tunnelDataDir() string {
	if s != nil {
		if d := strings.TrimSpace(s.dataDir); d != "" {
			return d
		}
	}
	return "data"
}

// resolveSuo5 汇总当前生效的 suo5 CLI 与模板目录。ctx 决定注册表作用域
// （session→project→global）；dataDir 为数据根（<dataDir>/tools/...）。
func (s *Server) resolveSuo5(ctx context.Context, dataDir string) suo5Resolution {
	if ctx == nil {
		ctx = context.Background()
	}
	explicitPath, explicitDir := "", ""
	if s != nil {
		explicitPath = s.suo5Path()
		explicitDir = s.suo5PayloadsDir()
	}
	registry := ""
	// helper 自身按开关门控；这里再判一次，保证注册表关闭时完全不参与解析。
	if s != nil && s.agentToolRegistryEnabled() {
		registry = strings.TrimSpace(s.registeredToolPath(ctx, "suo5"))
	}
	cwd, _ := os.Getwd()
	path, psrc, pex, px := resolveSuo5Path(explicitPath, registry, dataDir, runtime.GOARCH)
	dir, dsrc, dex := resolveSuo5PayloadsDir(explicitDir, dataDir, cwd)
	return suo5Resolution{
		Path: path, PathSource: psrc, PathExists: pex, PathExecutable: px,
		PayloadsDir: dir, PayloadsSource: dsrc, PayloadsExists: dex,
	}
}

// callbackHost 取目标回连平台用的主机地址（ARTEX_CALLBACK_ADDR 的 host 部分）。
func callbackHost() (string, error) {
	addr := config.CallbackAddr()
	if addr == "" {
		return "", fmt.Errorf("未配置平台回连地址：设 GHOUL_CALLBACK_ADDR=<目标可达的平台IP:端口> 后重试")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, nil //  bare host（无端口）也接受
	}
	return host, nil
}

// roeCheckHost 校验目标 host 是否在本任务 RoE 范围内（与 register_session 同一套：
// strict 拦截、warn 告警放行、fail-open)。返回告警文本与拦截错误。
func (s *Server) roeCheckHost(ctx context.Context, host string) (string, error) {
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID <= 0 || s.m.pg == nil || host == "" {
		return "", nil
	}
	mode, _, _ := s.m.pg.GetSetting(settingRoEEnforcement)
	if strings.EqualFold(strings.TrimSpace(mode), "off") {
		return "", nil
	}
	rows, err := s.m.pg.Assets().ListTaskScope(ri.TaskID)
	if err != nil {
		return "", nil // 读取失败按未登记范围处理（fail-open，与 guard 一致）
	}
	verdict := guard.NewScopeMatcher(scopeRulesFromRows(rows)).Check(host)
	if verdict != guard.ScopeOut {
		return "", nil
	}
	msg := fmt.Sprintf("RoE 授权范围检查：隧道目标 %s 不在本任务(task %d)已登记范围内。"+
		"如需放行：把目标加入任务范围(add_task_scope)，或在系统设置把 roe_enforcement 改为 warn/off。",
		host, ri.TaskID)
	if strings.EqualFold(strings.TrimSpace(mode), "strict") {
		return "", fmt.Errorf("%s", msg)
	}
	return "⚠ " + msg, nil
}

// sessionVerifyAddr 取立足点会话的 webshell host:port 作为 socks 决定性验证目标
// （目标一定能回连自己的 web 端口——这是「隧道真的通」的最硬证据）。
func (s *Server) sessionVerifyAddr(ctx context.Context, sessionID int64) string {
	if s.sessStore == nil {
		return ""
	}
	rec, err := s.sessStore.Get(ctx, sessionID)
	if err != nil || rec == nil || rec.URL == "" {
		return ""
	}
	u, err := url.Parse(rec.URL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// --- host 工具（默认绑 worker;seed 进 tools 表，按 agent 过滤） ---

// tunnelTools 返回隧道五工具（四件套 + 只读 tunnel_help）。tunnels 为 nil
// （DB 未就绪）时不提供。
func (s *Server) tunnelTools() []actool.CoreTool {
	if s.tunnels == nil {
		return nil
	}
	return []actool.CoreTool{
		s.tunnelProbeTool(),
		s.tunnelDeployTool(),
		s.tunnelListTool(),
		s.tunnelTeardownTool(),
		s.tunnelHelpTool(),
	}
}

// tunnelProbeTool 出网探测 + 选型建议（四件套之 probe)。
func (s *Server) tunnelProbeTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "tunnel_probe",
		Description: "【隧道四件套 1/4·probe】经立足点会话在目标侧实测出网能力：TCP 回连平台常用口(443/80/53)" +
			"与隧道端口池采样口（tunnel_port_range 起始终端）、HTTP 出网、DNS 递归，可选 ICMP。" +
			"TCP 探针三态：连上或 refused 拒连（RST 证明路径通，仅暂无监听）都算通；超时才算被过滤。" +
			"返回每探针证据 + 证据分档选型结论（含 suggested_adapter):" +
			"能 TCP 出→建议 tunnel_deploy adapter=chisel 反向 socks；出网全断但 webshell 可用→" +
			"建议 tunnel_deploy adapter=suo5(HTTP 隧道，不依赖出网）；只 DNS→命令通道级说明。" +
			"起隧道前先跑这个，别盲建。",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "integer", "description": "立足点会话 id(register_session 返回）"},
				"icmp":       map[string]any{"type": "boolean", "description": "是否追加 ICMP 探针（噪声大，默认 false)"},
			},
			"required": []any{"session_id"},
		},
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				SessionID int64 `json:"session_id"`
				ICMP      bool  `json:"icmp"`
			}
			_ = json.Unmarshal(in, &a)
			sess, err := s.lookupSession(a.SessionID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			host, err := callbackHost()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			// 探测目标 = 常用回连口 443/80/53 + 隧道端口池采样（起始终端各 1 个）:
			// 隧道实际要用的监听口必须被探测到，否则「常用口被过滤」会误判 TCP 出不去。
			addrs := tunnel.ProbeAddrs(host, config.TunnelPortRange())
			rep, err := tunnel.Probe(ctx, sess, addrs, a.ICMP)
			if err != nil {
				return actool.Errorf("探测失败：" + err.Error()), nil
			}
			return jsonResult(map[string]any{
				"report":     rep,
				"conclusion": tunnel.Conclude(rep),
			})
		},
	})
}

// tunnelParamDoc 描述 tunnel_deploy 的一个入参。JSON Schema 与 tunnel_help 的
// 只读说明由同一份定义生成，避免两处漂移；Suo5Only 标记仅 adapter=suo5 生效的参数。
type tunnelParamDoc struct {
	Name        string
	Type        string // "object|string" 表示 JSON Schema 联合类型
	Required    bool
	Default     any
	Enum        []string
	Suo5Only    bool
	Description string
}

// tunnelDeployParamDocs 是 tunnel_deploy 的入参说明（顺序即 schema 属性遍历顺序）。
func tunnelDeployParamDocs() []tunnelParamDoc {
	return []tunnelParamDoc{
		{Name: "session_id", Type: "integer", Required: true, Description: "立足点会话 id（register_session 返回）"},
		{Name: "kind", Type: "string", Required: true, Enum: []string{"socks", "portfwd"}, Description: "隧道类型：socks（反向 socks5）/ portfwd（单端口转发，仅 chisel）"},
		{Name: "target", Type: "string", Description: "portfwd 必填：经隧道访问的内网目标 host:port"},
		{Name: "adapter", Type: "string", Default: "auto", Enum: []string{"auto", "chisel", "suo5"}, Description: "适配器：auto（默认，probe 结论驱动）/ chisel（目标能出网）/ suo5（目标无出网，仅 socks）"},
		{Name: "timeout", Type: "integer", Default: tunnel.Suo5DefaultTimeout, Suo5Only: true, Description: "suo5 请求超时秒数，范围 1-300，默认 5；启动等待按 timeout/retry 自适应（15s-60s）"},
		{Name: "retry", Type: "integer", Default: tunnel.Suo5DefaultRetry, Suo5Only: true, Description: "suo5 请求重试次数，范围 0-10，默认 1"},
		{Name: "mode", Type: "string", Default: tunnel.Suo5DefaultMode, Enum: []string{"auto", "full", "half", "classic"}, Suo5Only: true, Description: "suo5 传输模式：auto/full/half/classic，默认 auto"},
		{Name: "method", Type: "string", Default: tunnel.Suo5DefaultMethod, Enum: []string{"GET", "POST"}, Suo5Only: true, Description: "suo5 HTTP 方法：GET 或 POST，默认 POST"},
		{Name: "headers", Type: "object|string", Suo5Only: true, Description: "suo5 额外请求头：对象 {\"Cookie\":\"sid=...\"} 或字符串 \"Cookie: sid=...\"（也接受 JSON 字符串数组）；最多 5 条、每条 ≤1000 字节、禁止 CR/LF"},
		{Name: "ua", Type: "string", Suo5Only: true, Description: "suo5 User-Agent（≤512 字节、禁止 CR/LF）；不给时用 suo5 默认浏览器头"},
		{Name: "no_gzip", Type: "boolean", Default: false, Suo5Only: true, Description: "suo5 禁用 gzip 压缩（兼容老旧服务端）"},
		{Name: "no_browser_headers", Type: "boolean", Default: false, Suo5Only: true, Description: "suo5 不发送 Accept/Accept-Encoding 等浏览器默认头"},
		{Name: "debug", Type: "boolean", Default: false, Suo5Only: true, Description: "suo5 输出调试日志"},
		{Name: "proxy", Type: "string", Suo5Only: true, Description: "suo5 上游代理 URL（http/https/socks5/socks5h）；仅当开启 GHOUL_TUNNEL_ALLOW_PROXY（或页面 tunnel_allow_proxy）时允许，默认关闭"},
	}
}

// tunnelDeploySchema 由参数说明生成 tunnel_deploy 的 input schema。
func tunnelDeploySchema() map[string]any {
	props := make(map[string]any)
	required := make([]any, 0, 2)
	for _, d := range tunnelDeployParamDocs() {
		p := map[string]any{"description": d.Description}
		if d.Type == "object|string" {
			p["type"] = []any{"object", "string"}
		} else {
			p["type"] = d.Type
		}
		if d.Default != nil {
			p["default"] = d.Default
		}
		if len(d.Enum) > 0 {
			p["enum"] = d.Enum
		}
		props[d.Name] = p
		if d.Required {
			required = append(required, d.Name)
		}
	}
	return map[string]any{
		"type":       "object",
		"properties": props,
		"required":   required,
	}
}

// tunnelDeployParamHelp 把参数说明展开成 tunnel_help 里的只读清单（按参数名索引）。
func tunnelDeployParamHelp() map[string]any {
	out := make(map[string]any, len(tunnelDeployParamDocs()))
	for _, d := range tunnelDeployParamDocs() {
		row := map[string]any{
			"type":        d.Type,
			"description": d.Description,
		}
		if d.Required {
			row["required"] = true
		}
		if d.Default != nil {
			row["default"] = d.Default
		}
		if d.Suo5Only {
			row["suo5_only"] = true
		}
		if len(d.Enum) > 0 {
			row["enum"] = d.Enum
		}
		out[d.Name] = row
	}
	return out
}

// tunnelDeployArgs 是 tunnel_deploy 的入参解码结构（旧参数保持原样；新增参数全部
// 可选，零值即默认）。timeout/retry 用指针区分「未传」与「显式 0」。
type tunnelDeployArgs struct {
	SessionID        int64           `json:"session_id"`
	Kind             string          `json:"kind"`
	Target           string          `json:"target"`
	Adapter          string          `json:"adapter"`
	Timeout          *int            `json:"timeout"`
	Retry            *int            `json:"retry"`
	Mode             string          `json:"mode"`
	Method           string          `json:"method"`
	Headers          json.RawMessage `json:"headers"`
	UA               string          `json:"ua"`
	NoGzip           bool            `json:"no_gzip"`
	NoBrowserHeaders bool            `json:"no_browser_headers"`
	Debug            bool            `json:"debug"`
	Proxy            string          `json:"proxy"`
}

// suo5OnlySet 报告是否传了任一 suo5 专属参数（用于对 chisel 选型给出明确报错，
// 而不是静默忽略）。空 headers（""/null/{}/[]）不算传入。
func (a *tunnelDeployArgs) suo5OnlySet() bool {
	if a.Timeout != nil || a.Retry != nil || a.NoGzip || a.NoBrowserHeaders || a.Debug {
		return true
	}
	if strings.TrimSpace(a.Mode) != "" || strings.TrimSpace(a.Method) != "" ||
		strings.TrimSpace(a.UA) != "" || strings.TrimSpace(a.Proxy) != "" {
		return true
	}
	h := strings.TrimSpace(string(a.Headers))
	return h != "" && h != "null" && h != "{}" && h != "[]"
}

// parseTunnelHeadersArg 把 headers 入参（JSON 对象 / 字符串 / 字符串数组）规整成
// PlanSuo5 的 Headers 映射或 HeaderJSON 原始串；具体逐条校验由 tunnel 包完成。
func parseTunnelHeadersArg(raw json.RawMessage) (map[string]string, string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, "", nil
	}
	switch trimmed[0] {
	case '{':
		var obj map[string]string
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, "", fmt.Errorf("headers 为对象时值必须是字符串: %v", err)
		}
		if len(obj) == 0 {
			return nil, "", nil
		}
		return obj, "", nil
	case '[':
		var arr []string
		if err := json.Unmarshal(raw, &arr); err != nil {
			return nil, "", fmt.Errorf("headers 为数组时元素必须是字符串: %v", err)
		}
		if len(arr) == 0 {
			return nil, "", nil
		}
		b, err := json.Marshal(arr)
		if err != nil {
			return nil, "", err
		}
		return nil, string(b), nil
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, "", fmt.Errorf("headers 字符串不合法: %v", err)
		}
		return nil, strings.TrimSpace(s), nil
	default:
		return nil, "", fmt.Errorf("headers 必须是对象或字符串（收到 %s）", trimmed)
	}
}

// tunnelDeployTool 计划+部署+决定性验证（四件套之 plan+deploy)。
func (s *Server) tunnelDeployTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "tunnel_deploy",
		Description: "【隧道四件套 2/4·plan+deploy】经立足点会话部署反向隧道。两个适配器：" +
			"adapter=chisel（默认能力）：目标能 TCP 出网时用，平台起 chisel server、二进制经受管投递到目标回连；" +
			"adapter=suo5（目标无出网场景，红日3 复盘缺口）:HTTP 隧道，payload(suo5.jsp/php/aspx，按会话语言自动选）" +
			"写到 webshell 同目录，平台 suo5 CLI 经入向 HTTP 建 socks5，完全不依赖目标出网，只支持 kind=socks；" +
			"adapter=auto（默认）：现场跑 probe，能 TCP 出网→chisel，否则→suo5。" +
			"kind=socks 建反向 socks5（返回平台回环 socks_addr);kind=portfwd 建单端口转发（仅 chisel,target=host:port 必填）。" +
			"流程：部署 → 隧道内决定性验证（经 socks 真实 CONNECT webshell 宿主），通才标 alive；任一失败逐层回滚。" +
			"【隧道是长寿命受管资源】用完必须 tunnel_teardown 回收；不要用裸 Bash 自己起隧道进程（无台账，会被收割）。" +
			"portfwd 的 target host 会过 RoE 任务范围校验。" +
			"suo5 扩展参数（仅 adapter=suo5）：timeout(1-300 秒，默认 5)、retry(0-10，默认 1)、" +
			"mode(auto|full|half|classic，默认 auto)、method(GET|POST，默认 POST)、" +
			"headers(对象或字符串，最多 5 条、每条 ≤1000 字节、禁 CR/LF)、ua、no_gzip、no_browser_headers、debug；" +
			"proxy(http/https/socks5/socks5h) 受页面开关 GHOUL_TUNNEL_ALLOW_PROXY 门控，默认关闭。" +
			"参数细节与当前 suo5 二进制/模板解析状态见只读工具 tunnel_help（不返回 auth）。",
		Schema:      tunnelDeploySchema(),
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a tunnelDeployArgs
			if uerr := json.Unmarshal(in, &a); uerr != nil {
				return actool.Errorf("参数解析失败：" + uerr.Error()), nil
			}
			// proxy 门控：默认关闭，防止 suo5 经任意外部代理绕过 RoE/出口策略。
			// 在任何会话查找/探测副作用之前拒绝。
			if strings.TrimSpace(a.Proxy) != "" && !s.tunnelAllowProxy() {
				return actool.Errorf("proxy 参数被禁用：未开启 GHOUL_TUNNEL_ALLOW_PROXY（或页面「WebShell 与隧道」的 tunnel_allow_proxy 开关）；关闭时 suo5 直连目标，不允许经外部代理"), nil
			}
			sess, err := s.lookupSession(a.SessionID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			cbHost, err := callbackHost()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			kind := strings.TrimSpace(a.Kind)
			adapter := strings.ToLower(strings.TrimSpace(a.Adapter))
			if adapter == "" {
				adapter = "auto"
			}
			switch adapter {
			case "auto", tunnel.AdapterChisel, tunnel.AdapterSuo5:
			default:
				return actool.Errorf(fmt.Sprintf("adapter 非法： %q(auto|chisel|suo5)", a.Adapter)), nil
			}
			if adapter == tunnel.AdapterSuo5 && kind != tunnel.KindSocks {
				return actool.Errorf("suo5 适配器只支持 kind=socks（无出网场景的 HTTP socks 隧道）;portfwd 请用 chisel"), nil
			}
			if adapter == "auto" {
				// probe 结论驱动：portfwd 只能 chisel;socks 现场跑 probe,
				// 能 TCP 出网→chisel，全 filtered/仅 DNS/仅 ICMP→suo5（不依赖出网）。
				adapter = tunnel.AdapterChisel
				if kind == tunnel.KindSocks {
					rep, perr := tunnel.Probe(ctx, sess, tunnel.ProbeAddrs(cbHost, config.TunnelPortRange()), false)
					if perr != nil {
						return actool.Errorf("auto 选型探测失败（可显式 adapter=chisel|suo5 跳过）：" + perr.Error()), nil
					}
					if concl := tunnel.Conclude(rep); concl.Grade != tunnel.GradeTCPEgress {
						adapter = tunnel.AdapterSuo5
						log.Printf("[tunnel] auto 选型：probe 分档 %s（目标无 TCP 出网）→ adapter=suo5", concl.Grade)
					}
				}
			}
			if adapter != tunnel.AdapterSuo5 && a.suo5OnlySet() {
				return actool.Errorf("timeout/retry/mode/method/headers/ua/no_gzip/no_browser_headers/debug/proxy 仅适用于 adapter=suo5；当前选型为 " + adapter + "（auto 按 probe 结果选型；需要 suo5 请显式 adapter=suo5，或去掉这些参数）"), nil
			}
			ri := agent.RunInfoFrom(ctx)
			opts := &tunnel.PlanOpts{
				TaskID:       ri.TaskID,
				ViaSessionID: a.SessionID,
				CallbackHost: cbHost,
				DataDir:      s.tunnels.PlanDataDir(),
			}
			opts.PortMin, opts.PortMax, err = tunnel.ParsePortRange(config.TunnelPortRange())
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			used, err := s.tunnels.OccupiedPorts(ctx)
			if err != nil {
				return actool.Errorf("端口占用汇总失败：" + err.Error()), nil
			}
			opts.UsedPorts = used
			opts.CanListen = tunnel.CanListen
			var roeWarn string
			var plan *tunnel.Plan
			if adapter == tunnel.AdapterSuo5 {
				shellURL := s.sessionShellURL(ctx, a.SessionID)
				if shellURL == "" {
					return actool.Errorf(fmt.Sprintf("取不到会话 %d 的 webshell URL(suo5 payload 要写同目录），无法部署 suo5", a.SessionID)), nil
				}
				// 注册表/Catalog 可能在服务启动后才登记或安装 suo5：按本次调用的任务/会话
				// 上下文重新解析并刷新 Manager（启动时的解析只覆盖全局作用域）。
				res := s.resolveSuo5(ctx, s.tunnelDataDir())
				s.tunnels.SetSuo5Paths(res.Path, res.PayloadsDir)
				if !res.PathExists {
					return actool.Errorf(fmt.Sprintf("suo5 二进制不可用：解析到 %q（来源 %s）不存在；请放到 %s、设置 GHOUL_SUO5_PATH 或用 tool_register 登记", res.Path, res.PathSource, filepath.Join(s.tunnelDataDir(), "tools", "suo5"))), nil
				}
				if !res.PathExecutable {
					return actool.Errorf(fmt.Sprintf("suo5 二进制不可执行：%s（来源 %s）；请 chmod +x 或检查路径", res.Path, res.PathSource)), nil
				}
				if !res.PayloadsExists {
					return actool.Errorf(fmt.Sprintf("suo5 payload 模板目录不可用：解析到 %q（来源 %s）不存在；请放到 %s 或仓库 packaging/suo5-payloads", res.PayloadsDir, res.PayloadsSource, filepath.Join(s.tunnelDataDir(), "tools", "suo5-payloads"))), nil
				}
				timeoutSec := tunnel.Suo5DefaultTimeout
				if a.Timeout != nil {
					timeoutSec = *a.Timeout
				}
				retry := tunnel.Suo5DefaultRetry
				if a.Retry != nil {
					retry = *a.Retry
				}
				hdrMap, hdrJSON, herr := parseTunnelHeadersArg(a.Headers)
				if herr != nil {
					return actool.Errorf(herr.Error()), nil
				}
				plan, err = tunnel.PlanSuo5(&tunnel.Suo5PlanOpts{
					TaskID:           ri.TaskID,
					ViaSessionID:     a.SessionID,
					ShellURL:         shellURL,
					SessionKind:      sess.Kind(),
					VerifyAddr:       s.sessionVerifyAddr(ctx, a.SessionID),
					PortMin:          opts.PortMin,
					PortMax:          opts.PortMax,
					UsedPorts:        opts.UsedPorts,
					CanListen:        opts.CanListen,
					DataDir:          opts.DataDir,
					TimeoutSec:       timeoutSec,
					Retry:            retry,
					Mode:             strings.TrimSpace(a.Mode),
					Method:           strings.TrimSpace(a.Method),
					Headers:          hdrMap,
					HeaderJSON:       hdrJSON,
					UA:               strings.TrimSpace(a.UA),
					NoGzip:           a.NoGzip,
					NoBrowserHeaders: a.NoBrowserHeaders,
					Debug:            a.Debug,
					Proxy:            strings.TrimSpace(a.Proxy),
				})
			} else {
				switch kind {
				case tunnel.KindSocks:
					opts.VerifyAddr = s.sessionVerifyAddr(ctx, a.SessionID)
					plan, err = tunnel.PlanSocks(opts)
				case tunnel.KindPortfwd:
					host, portStr, perr := net.SplitHostPort(strings.TrimSpace(a.Target))
					if perr != nil || host == "" {
						return actool.Errorf("portfwd 需要 target=host:port（如 10.0.0.8:3306)"), nil
					}
					port, perr := strconv.Atoi(portStr)
					if perr != nil || port <= 0 {
						return actool.Errorf("target 端口非法： " + portStr), nil
					}
					warn, roeErr := s.roeCheckHost(ctx, host)
					if roeErr != nil {
						return actool.Errorf(roeErr.Error()), nil
					}
					roeWarn = warn
					opts.TargetHost, opts.TargetPort = host, port
					plan, err = tunnel.PlanPortfwd(opts)
				default:
					return actool.Errorf("kind 必填：socks | portfwd"), nil
				}
			}
			if err != nil {
				return actool.Errorf("计划生成失败：" + err.Error()), nil
			}
			rec, err := s.tunnels.Deploy(ctx, plan)
			if err != nil {
				return actool.Errorf("部署失败（已逐层回滚）：" + err.Error()), nil
			}
			out := map[string]any{
				"tunnel_id": rec.ID,
				"kind":      rec.Kind,
				"adapter":   rec.Adapter,
				"state":     rec.State,
				"note": "隧道为受管长寿命资源：用完 tunnel_teardown 回收；断链平台自动重拉（上限 3 次）。" +
					"auth token 只存台账 deploy_params。",
			}
			if rec.Kind == tunnel.KindSocks {
				addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(plan.SocksPort))
				out["socks_addr"] = addr
				out["socks_url"] = "socks5://" + addr // 期 3b 按任务 proxyEnv 直接消费此形式
				if rec.Adapter == tunnel.AdapterSuo5 {
					// suo5 入口带 --auth 鉴权：消费方必须带口令（台账 deploy_params 有，平台内部消费用）。
					out["socks_url"] = "socks5://" + plan.AuthUser + ":" + plan.AuthPass + "@" + addr
					out["payload_url"] = plan.PayloadURL
				}
			} else {
				out["forward_addr"] = net.JoinHostPort("127.0.0.1", strconv.Itoa(plan.LocalPort))
				out["forward_to"] = net.JoinHostPort(plan.TargetHost, strconv.Itoa(plan.TargetPort))
			}
			if roeWarn != "" {
				out["roe_warning"] = roeWarn
			}
			return jsonResult(out)
		},
	})
}

// sessionShellURL 取立足点会话的 webshell URL(suo5 payload 定位同目录用）。
func (s *Server) sessionShellURL(ctx context.Context, sessionID int64) string {
	if s.sessStore == nil {
		return ""
	}
	rec, err := s.sessStore.Get(ctx, sessionID)
	if err != nil || rec == nil {
		return ""
	}
	return strings.TrimSpace(rec.URL)
}

// tunnelListTool 列隧道台账（四件套之 health 的可见面）。
func (s *Server) tunnelListTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "tunnel_list",
		Description: "【隧道四件套 3/4】列本平台隧道台账：id/类型/状态（deploying/alive/error/stopped)/" +
			"入口端口/目标/经哪条会话/错误信息/最近探活时间。任务内默认只列本任务的；非任务运行列全部未终结的。",
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		ReadOnly:    func(json.RawMessage) bool { return true },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			ri := agent.RunInfoFrom(ctx)
			var recs []*db.TunnelRecord
			var err error
			if ri.TaskID > 0 {
				recs, err = s.tunnels.TaskRecords(ctx, ri.TaskID)
			} else {
				recs, err = s.tunnels.ActiveRecords(ctx)
			}
			if err != nil {
				return actool.Errorf("台账读取失败：" + err.Error()), nil
			}
			out := []map[string]any{}
			for _, r := range recs {
				var p tunnel.Plan
				_ = json.Unmarshal(r.DeployParams, &p)
				row := map[string]any{
					"tunnel_id":      r.ID,
					"kind":           r.Kind,
					"adapter":        r.Adapter,
					"state":          r.State,
					"listen_port":    r.ListenPort,
					"via_session_id": r.ViaSessionID,
					"last_check":     r.LastCheck.Format("2006-01-02 15:04:05"),
				}
				if r.Kind == tunnel.KindSocks && p.SocksPort > 0 {
					row["socks_addr"] = net.JoinHostPort("127.0.0.1", strconv.Itoa(p.SocksPort))
				}
				if r.Kind == tunnel.KindPortfwd {
					row["forward_addr"] = net.JoinHostPort("127.0.0.1", strconv.Itoa(p.LocalPort))
					row["target"] = net.JoinHostPort(r.TargetHost, strconv.Itoa(r.TargetPort))
				}
				if r.Error != "" {
					row["error"] = r.Error
				}
				out = append(out, row)
			}
			return jsonResult(map[string]any{"tunnels": out, "count": len(out)})
		},
	})
}

// tunnelTeardownTool 回收隧道（四件套之受管回收）。
func (s *Server) tunnelTeardownTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "tunnel_teardown",
		Description: "【隧道四件套 4/4】回收一条隧道：经会话杀目标侧 client 进程（查远端、核对命令行防误杀）→ " +
			"杀平台侧 server → 删 stage 投递条目 → 删 authfile → 台账标 stopped。隧道用完必须调这个；" +
			"不要让隧道裸奔，也不要用裸 Bash 自己杀/起隧道进程。",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tunnel_id": map[string]any{"type": "integer", "description": "tunnel_deploy/tunnel_list 返回的隧道 id"},
			},
			"required": []any{"tunnel_id"},
		},
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				TunnelID int64 `json:"tunnel_id"`
			}
			_ = json.Unmarshal(in, &a)
			if a.TunnelID <= 0 {
				return actool.Errorf("tunnel_id 必填且 > 0"), nil
			}
			if err := s.tunnels.Teardown(ctx, a.TunnelID); err != nil {
				return actool.Errorf("回收失败：" + err.Error()), nil
			}
			return jsonResult(map[string]any{"tunnel_id": a.TunnelID, "state": db.TunnelStopped})
		},
	})
}

// tunnelHelpTool 只读参数/解析状态帮助（不读取隧道台账，不返回任何 auth）。
func (s *Server) tunnelHelpTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "tunnel_help",
		Description: "【隧道参数帮助·只读】返回 tunnel_deploy 全部入参及说明/默认值/约束（含 suo5 扩展参数与 proxy 门控），" +
			"以及当前 suo5 二进制路径（是否存在/可执行/来源）、payload 模板目录与文件清单、allow_proxy 开关状态。" +
			"不读取隧道台账，不返回任何认证口令；部署前想确认参数或排查 suo5 缺失时先看这个。",
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		ReadOnly:    func(json.RawMessage) bool { return true },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, _ json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			return jsonResult(s.tunnelHelpPayload(ctx))
		},
	})
}

// tunnelHelpPayload 生成 tunnel_help 的只读 JSON 正文。只包含参数说明、suo5/
// 模板解析结果与 proxy 开关；绝不读取 tunnels 台账，也不包含 auth/口令/proxy 值。
func (s *Server) tunnelHelpPayload(ctx context.Context) map[string]any {
	res := s.resolveSuo5(ctx, s.tunnelDataDir())
	files := make([]string, 0, 6)
	if res.PayloadsExists {
		if entries, err := os.ReadDir(res.PayloadsDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					files = append(files, e.Name())
				}
			}
			sort.Strings(files)
		}
	}
	return map[string]any{
		"params":          tunnelDeployParamHelp(),
		"suo5_path":       res.Path,
		"suo5_exists":     res.PathExists,
		"suo5_executable": res.PathExecutable,
		"suo5_source":     res.PathSource,
		"payloads_dir":    res.PayloadsDir,
		"payloads_exists": res.PayloadsExists,
		"payloads_source": res.PayloadsSource,
		"payload_files":   files,
		"allow_proxy":     s.tunnelAllowProxy(),
		"proxy_env":       "GHOUL_TUNNEL_ALLOW_PROXY",
		"defaults": map[string]any{
			"timeout": tunnel.Suo5DefaultTimeout,
			"retry":   tunnel.Suo5DefaultRetry,
			"mode":    tunnel.Suo5DefaultMode,
			"method":  tunnel.Suo5DefaultMethod,
		},
		"notes": []string{
			"tunnel_deploy 的认证口令由平台随机生成，只写入隧道台账 deploy_params 与 tunnel_deploy 返回值；本帮助不读取台账，也不返回任何认证口令。",
			"suo5 扩展参数只在 adapter=suo5 时生效；adapter=chisel（或 auto 选到 chisel）时传入这些参数会报错。",
			"proxy 仅在 allow_proxy=true（GHOUL_TUNNEL_ALLOW_PROXY=on 或页面开关）时允许；默认关闭以防绕过 RoE/出口策略。",
			"suo5 解析顺序：显式 env/设置 > 工具注册表 > <dataDir>/tools/suo5 > 默认；模板：显式 env/设置 > <dataDir>/tools/suo5-payloads > packaging/suo5-payloads。",
		},
	}
}

// seedTunnelTools 把隧道工具 seed 进 tools 表：四个操作工具沿用既有默认——只绑
// worker；只读的 tunnel_help 额外绑 planner/mainagent/auto，便于各角色在部署前
// 查询参数与 suo5/模板解析状态（不返回 auth）。每个工具只 seed 一次（同名 key
// 由 SeedTool 首插入语义保护，老库的用户编辑与绑定不被覆盖）。
func (s *Server) seedTunnelTools() {
	if s.tunnels == nil {
		return
	}
	workerAgents, _ := json.Marshal([]string{"worker"})
	helpAgents, _ := json.Marshal([]string{"worker", "planner", "mainagent", "auto"})
	for _, t := range s.tunnelTools() {
		agents := workerAgents
		if t.Name() == "tunnel_help" {
			agents = helpAgents
		}
		schema, _ := json.Marshal(t.InputSchema())
		if err := s.m.PG().SeedTool(t.Name(), t.Description(), schema, agents); err != nil {
			log.Printf("[tools] seed %s 失败： %v", t.Name(), err)
		}
	}
}
