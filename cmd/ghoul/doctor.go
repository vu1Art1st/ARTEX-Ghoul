// Ported from vu1Art1st/artex-ymh@48adc7f cmd/artex/doctor.go.
// Adapted: Ghoul naming, GHOUL_* env with ARTEX_* fallback, /etc/ghoul.env.
//
// doctor.go —— `ghoul doctor` 部署预检子命令（期 6 部署链加固）。
// 只读检查：不启动服务、不写 DB;data 目录可写性用临时文件探测（随测随删）。
// 每项打印 OK/WARN/FAIL/SKIP + 一行说明，结尾汇总；有 FAIL 退出码 1。
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Autumn-27/artex/config"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/envcompat"
	"github.com/Autumn-27/artex/localtools"
	"github.com/Autumn-27/artex/toolcatalog"
	"github.com/Autumn-27/artex/tools"
)

// doctorStatus 是单项预检结论。SKIP 用于前置条件不满足（如 DB 不可达时查不了
// LLM profile)。
type doctorStatus int

const (
	docOK doctorStatus = iota
	docWarn
	docFail
	docSkip
)

func (s doctorStatus) String() string {
	switch s {
	case docOK:
		return "OK  "
	case docWarn:
		return "WARN"
	case docFail:
		return "FAIL"
	case docSkip:
		return "SKIP"
	}
	return "?"
}

type doctorItem struct {
	status doctorStatus
	name   string
	note   string
}

// runDoctor 跑全部预检并打印报告；返回进程退出码（有 FAIL → 1)。
func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8787", "HTTP listen address（门控判定用，与主程序 -addr 同义）")
	dataDir := fs.String("data", filepath.Join(config.BaseDir(), "data"), "data directory（与主程序 -data 同义）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	fmt.Printf("Ghoul doctor —— 部署预检（只读，不启动服务、不写 DB）\n\n")
	var items []doctorItem
	check := func(status doctorStatus, name, note string) {
		items = append(items, doctorItem{status, name, note})
		fmt.Printf("[%s] %s: %s\n", status, name, note)
	}

	// 1. PostgreSQL 可连接（复用现有配置解析；轻量 ping，不走 Open 的迁移/seed)
	dsn, source, dsnErr := db.DSN()
	profiles, dbOK := -1, false
	if dsnErr != nil {
		check(docFail, "PostgreSQL", dsnErr.Error())
	} else if n, err := db.Probe(dsn); err != nil {
		check(docFail, "PostgreSQL", fmt.Sprintf("连接失败（来源: %s): %v", source, err))
	} else {
		dbOK, profiles = true, n
		check(docOK, "PostgreSQL", fmt.Sprintf("可连接（来源: %s; %s)", source, config.Redact(dsn)))
	}

	// 2. LLM profile 已配置（DB 不可达则 SKIP)
	if !dbOK {
		check(docSkip, "LLM profile", "DB 不可达，跳过（请先在 UI / llm_profiles 配置）")
	} else if profiles < 0 {
		check(docWarn, "LLM profile", "库未初始化（llm_profiles 表不存在），启动后请在 UI 配置")
	} else if profiles == 0 {
		check(docWarn, "LLM profile", "未配置任何 LLM profile，探索无法运行；请在 UI「LLM」页添加")
	} else {
		check(docOK, "LLM profile", fmt.Sprintf("已配置 %d 个", profiles))
	}

	// 3. data 目录可写（临时文件探测，随测随删）
	if st, err := os.Stat(*dataDir); err != nil {
		check(docWarn, "data 目录", fmt.Sprintf("%s 不存在（启动时会自动创建）", *dataDir))
	} else if !st.IsDir() {
		check(docFail, "data 目录", fmt.Sprintf("%s 不是目录", *dataDir))
	} else if f, err := os.CreateTemp(*dataDir, ".doctor-*"); err != nil {
		check(docFail, "data 目录", fmt.Sprintf("%s 不可写: %v", *dataDir, err))
	} else {
		_ = f.Close()
		_ = os.Remove(f.Name())
		check(docOK, "data 目录", *dataDir+" 可写")
	}

	// 4/5. 外部工具清单：隧道工具逐项 + 军火库存在性汇总
	manifest, mErr := tools.Load(tools.ManifestPath())
	if mErr != nil && !os.IsNotExist(mErr) {
		check(docWarn, "工具清单", "解析失败（跳过工具检查）: "+mErr.Error())
	}
	var results []tools.CheckResult
	if manifest != nil {
		results = tools.Check(manifest, *dataDir)
	} else if os.IsNotExist(mErr) {
		// 清单缺失（开发态/裁剪部署）:隧道工具按运行时同一套解析（env > data/tools）兜底查存在性。
		for _, name := range []string{"suo5", "chisel"} {
			env := "ARTEX_" + strings.ToUpper(name) + "_PATH" // lookupEntryEnv maps to GHOUL_* first
			results = append(results, tools.CheckEntry(tools.Entry{
				Name: name, Path: "tools/" + name, Env: env, Category: "tunnel",
			}, *dataDir))
		}
		results = append(results, tools.CheckEntry(tools.Entry{
			Name: "suo5-payloads", Path: "tools/suo5-payloads", Env: "ARTEX_SUO5_PAYLOADS_DIR", Category: "tunnel",
		}, *dataDir))
		check(docWarn, "工具清单", "packaging/tools-manifest.json 缺失——隧道工具按默认路径检查，军火库无法汇总")
	}

	// 4. 隧道工具（suo5/chisel/payloads):存在性 + （清单钉了哈希时）sha256
	{
		var parts []string
		worst := docOK
		for _, r := range results {
			if r.Entry.Category != "tunnel" {
				continue
			}
			parts = append(parts, doctorToolNote(r))
			if r.Status == tools.StatusMissing || r.Status == tools.StatusMismatch {
				worst = docWarn // 缺隧道工具只影响隧道功能，不阻断平台
			}
		}
		check(worst, "隧道工具", strings.Join(parts, ";"))
	}

	// 5. 军火库工具存在性汇总（存在 X/Y)
	{
		var present, missing []string
		for _, r := range results {
			if r.Entry.Category != "arsenal" {
				continue
			}
			if r.Status == tools.StatusMissing {
				missing = append(missing, r.Entry.Name)
			} else {
				present = append(present, r.Entry.Name)
			}
		}
		total := len(present) + len(missing)
		switch {
		case total == 0:
			check(docSkip, "军火库工具", "清单缺失，无法汇总")
		case len(missing) == 0:
			check(docOK, "军火库工具", fmt.Sprintf("存在 %d/%d", len(present), total))
		default:
			check(docWarn, "军火库工具", fmt.Sprintf("存在 %d/%d（缺失: %s)——按需补齐到 %s",
				len(present), total, strings.Join(missing, ", "), filepath.Join(*dataDir, "tools")))
		}
	}

	// 5b. suo5 payload 模板文件（清单带 files 的目录条目）:存在性 + sha256
	{
		var notes []string
		filesChecked := 0
		for _, r := range results {
			if len(r.Entry.Files) == 0 {
				continue
			}
			bad := 0
			for name, want := range r.Entry.Files {
				filesChecked++
				p := filepath.Join(r.Path, filepath.FromSlash(name))
				info, err := os.Stat(p)
				if err != nil || info.IsDir() {
					bad++
					continue
				}
				if want = strings.ToLower(strings.TrimSpace(want)); want != "" {
					if sum, err := doctorFileSHA256(p); err != nil || sum != want {
						bad++
					}
				}
			}
			if bad == 0 {
				notes = append(notes, fmt.Sprintf("%s 完整(%d 文件)", r.Entry.Name, len(r.Entry.Files)))
			} else {
				notes = append(notes, fmt.Sprintf("%s 有 %d/%d 个文件缺失或哈希不符", r.Entry.Name, bad, len(r.Entry.Files)))
			}
		}
		switch {
		case filesChecked == 0:
			// 旧清单没有 files 字段：不增加噪音
		case strings.Contains(strings.Join(notes, ";"), "缺失或哈希不符"):
			check(docWarn, "suo5 模板", strings.Join(notes, "; ")+"（可从 packaging/suo5-payloads 复制到 "+filepath.Join(*dataDir, "tools", "suo5-payloads")+"）")
		default:
			check(docOK, "suo5 模板", strings.Join(notes, "; "))
		}
	}

	// 5c. Godzilla 桥运行物料：gsl5.jar + JDK17
	{
		jarPath, jarSrc := doctorFirstFile([]string{
			envcompat.Get("GHOUL_GODZILLA_JAR", "ARTEX_GODZILLA_JAR"),
			filepath.Join(*dataDir, "tools", "godzilla", "gsl5.jar"),
			filepath.Join(*dataDir, "tools", "gsl5.jar"),
			filepath.Join(config.BaseDir(), "packaging", "godzilla", "gsl5.jar"),
		})
		if jarPath == "" {
			check(docWarn, "Godzilla JAR", "未找到 gsl5.jar（Godzilla 桥/Payload Factory Godzilla 家族不可用；可设置 GHOUL_GODZILLA_JAR 或在页面指定）")
		} else {
			sum, err := doctorFileSHA256(jarPath)
			switch {
			case err != nil:
				check(docWarn, "Godzilla JAR", "读取失败: "+err.Error())
			case strings.EqualFold(sum, doctorGodzillaJarSHA256):
				check(docOK, "Godzilla JAR", fmt.Sprintf("%s (3.1.9.2 sha256 一致%s)", jarPath, jarSrc))
			default:
				check(docWarn, "Godzilla JAR", fmt.Sprintf("%s 存在但 sha256=%s 非钉版 3.1.9.2（若为自备 jar 请确认来源/许可）", jarPath, sum))
			}
		}
		java, javac := "", ""
		for _, dir := range []string{envcompat.Get("GHOUL_JDK17_DIR", "ARTEX_JDK17_DIR"), envcompat.Get("GHOUL_JAVA_HOME", "ARTEX_JAVA_HOME"), filepath.Join(*dataDir, "tools", "jdk17")} {
			if strings.TrimSpace(dir) == "" {
				continue
			}
			if j := filepath.Join(dir, "bin", "java"); doctorExecutable(j) {
				java = j
			}
			if c := filepath.Join(dir, "bin", "javac"); doctorExecutable(c) {
				javac = c
			}
			if java != "" && javac != "" {
				break
			}
		}
		if java == "" || javac == "" {
			java, _ = exec.LookPath("java")
			javac, _ = exec.LookPath("javac")
		}
		switch {
		case java != "" && javac != "":
			check(docOK, "JDK17 (Godzilla 桥)", fmt.Sprintf("java=%s javac=%s", java, javac))
		case java != "":
			check(docWarn, "JDK17 (Godzilla 桥)", "只有 java 没有 javac——无法编译自写桥 helper；请运行 scripts/install-jdk17.sh 或设置 GHOUL_JDK17_DIR")
		default:
			check(docWarn, "JDK17 (Godzilla 桥)", "未找到 java/javac——Godzilla 桥不可用；请运行 scripts/install-jdk17.sh（离线 Temurin 17）")
		}
	}

	// 5d. Tool Catalog（manifest 可读 + 已安装状态汇总；只读）
	{
		catalogDir := strings.TrimSpace(envcompat.Get("GHOUL_TOOL_CATALOG_DIR", "ARTEX_TOOL_CATALOG_DIR"))
		if catalogDir == "" {
			catalogDir = filepath.Join(config.BaseDir(), "packaging", "tool-catalog")
		}
		if info, err := os.Stat(catalogDir); err != nil || !info.IsDir() {
			check(docWarn, "Tool Catalog", fmt.Sprintf("manifest 目录不存在: %s（可设置 GHOUL_TOOL_CATALOG_DIR；不影响自行下载工具）", catalogDir))
		} else {
			cat := toolcatalog.New(toolcatalog.Options{
				CatalogDir:  catalogDir,
				InstallRoot: filepath.Join(*dataDir, "tools"),
				StateDir:    filepath.Join(*dataDir, ".catalog"),
				CacheDir:    filepath.Join(*dataDir, "tool-catalog-cache"),
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			items, err := cat.List(ctx)
			cancel()
			if err != nil {
				check(docWarn, "Tool Catalog", "manifest 读取失败: "+err.Error())
			} else {
				installed := []string{}
				for _, it := range items {
					if it.Installed {
						installed = append(installed, it.Name)
					}
				}
				note := fmt.Sprintf("%d 个 manifest，已安装 %d 个（%s）", len(items), len(installed), strings.Join(installed, ", "))
				if len(installed) == 0 {
					note += "——按需在 hostenv 页安装/校验"
				}
				check(docOK, "Tool Catalog", note)
			}
		}
	}

	// 5e. YAML 工具定义（首启需 GHOUL_TOOLS_DIR 指向定义目录；缺工具二进制仅提示）
	{
		yamlDir := strings.TrimSpace(envcompat.Get("GHOUL_TOOLS_DIR", "ARTEX_TOOLS_DIR"))
		if yamlDir == "" {
			candidate := filepath.Join(config.BaseDir(), "tools", "definitions")
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				yamlDir = candidate
			}
		}
		switch {
		case yamlDir == "":
			check(docSkip, "YAML 工具", "未设置 GHOUL_TOOLS_DIR（YAML 工具默认关闭；启用时指向 tools/definitions）")
		default:
			defs, err := localtools.LoadDir(yamlDir)
			if err != nil {
				check(docWarn, "YAML 工具", "定义加载失败: "+err.Error())
			} else {
				enabled := 0
				for _, d := range defs {
					if d.Enabled {
						enabled++
					}
				}
				check(docOK, "YAML 工具", fmt.Sprintf("%s 下 %d 个定义（启用 %d；依赖缺失会在首次调用/自检提示）", yamlDir, len(defs), enabled))
			}
		}
	}

	// 6. 门控状态：监听地址非 loopback 时 ARTEX_GATE 是否生效（与 server.NewGate 同规则）
	{
		gateEnv := strings.ToLower(strings.TrimSpace(envcompat.Get("GHOUL_GATE", "ARTEX_GATE")))
		off := gateEnv == "off" || gateEnv == "0" || gateEnv == "false"
		on := gateEnv == "on" || gateEnv == "1" || gateEnv == "true"
		switch {
		case doctorLoopback(*addr):
			check(docOK, "伪装门控", fmt.Sprintf("监听 %s 为 loopback，门控按需（非 loopback 时默认开启）", *addr))
		case off:
			check(docWarn, "伪装门控", fmt.Sprintf("监听 %s 非 loopback 但 GHOUL_GATE=off——界面/API 直接暴露，确认有前置防护", *addr))
		case on:
			check(docOK, "伪装门控", fmt.Sprintf("监听 %s 非 loopback,GHOUL_GATE 显式开启", *addr))
		default:
			check(docOK, "伪装门控", fmt.Sprintf("监听 %s 非 loopback，门控将默认开启（启动日志会打入口路径）", *addr))
		}
	}

	// 7. ARTEX_CALLBACK_ADDR：反弹 shell / 隧道回连平台用
	// 注意 systemd 部署常用 EnvironmentFile 注入（packaging/artex.service 约定
	// /etc/artex.env），doctor 从 shell 直跑时读不到进程环境，需兜底解析该文件。
	cb := config.CallbackAddr()
	cbSrc := ""
	if cb == "" {
		if v, ok := readEnvFileValue("/etc/ghoul.env", "GHOUL_CALLBACK_ADDR"); ok {
			cb, cbSrc = v, "（来自 /etc/ghoul.env）"
		} else if v, ok := readEnvFileValue("/etc/artex.env", "ARTEX_CALLBACK_ADDR"); ok {
			cb, cbSrc = v, "（来自 /etc/artex.env）"
		}
	}
	if cb != "" {
		check(docOK, "回连地址", "GHOUL_CALLBACK_ADDR = "+cb+cbSrc)
	} else {
		check(docWarn, "回连地址", "GHOUL_CALLBACK_ADDR 未设置——反弹 shell / 隧道（期 3/5）回连平台不可用；立足点（webshell）功能不受影响")
	}

	// 汇总：有 FAIL 退出码 1
	var nOK, nWarn, nFail, nSkip int
	for _, it := range items {
		switch it.status {
		case docOK:
			nOK++
		case docWarn:
			nWarn++
		case docFail:
			nFail++
		case docSkip:
			nSkip++
		}
	}
	fmt.Printf("\n汇总：OK %d · WARN %d · FAIL %d · SKIP %d\n", nOK, nWarn, nFail, nSkip)
	if nFail > 0 {
		fmt.Println("存在 FAIL 项，请先修复再启动。")
		return 1
	}
	return 0
}

const doctorGodzillaJarSHA256 = "b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31"

func doctorFirstFile(candidates []string) (string, string) {
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, ""
		}
	}
	return "", ""
}

func doctorExecutable(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func doctorFileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// doctorToolNote 渲染单个工具的自检片段（doctor 报告用）。
func doctorToolNote(r tools.CheckResult) string {
	switch r.Status {
	case tools.StatusOK:
		return fmt.Sprintf("%s OK(sha256 一致, %s)", r.Entry.Name, r.Path)
	case tools.StatusUnpinned:
		return fmt.Sprintf("%s 存在（未钉 sha256, %s)", r.Entry.Name, r.Path)
	case tools.StatusMismatch:
		return fmt.Sprintf("%s 哈希不匹配（期望 %s 实际 %s；可能自编译，仅警告）", r.Entry.Name, r.Entry.SHA256, r.Actual)
	default:
		return fmt.Sprintf("%s 缺失（期望 %s)", r.Entry.Name, r.Path)
	}
}

// doctorLoopback 判定监听地址是否只绑回环（与 server.isLoopbackAddr 同规则；
// 那边未导出，这里复制一份小逻辑，避免为预检改 server 的公开面）。空 host(:8787)
// = 全网卡，不算回环。
func doctorLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// readEnvFileValue 解析 systemd EnvironmentFile 风格的 KEY=VALUE 文件，返回指定
// 键的值。文件不存在或键缺失返回 ok=false；# 开头为注释，忽略行内引号差异（按
// systemd 语义的常见子集处理，仅用于 doctor 兜底提示，不影响运行时）。
func readEnvFileValue(path, key string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		return v, v != ""
	}
	return "", false
}
