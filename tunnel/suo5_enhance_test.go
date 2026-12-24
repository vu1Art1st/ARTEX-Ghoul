package tunnel

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/session"
)

func TestSuo5StartupWait(t *testing.T) {
	cases := []struct {
		timeout, retry int
		want           time.Duration
	}{
		{5, 1, 15 * time.Second},    // 默认：5*(1+1)+5=15
		{5, 0, 15 * time.Second},    // 10s 估算被 15s 下限托底
		{1, 0, 15 * time.Second},    // 6s 估算被 15s 下限托底
		{10, 1, 25 * time.Second},   // 10*2+5
		{10, 0, 15 * time.Second},   // 10*1+5=15
		{20, 2, 60 * time.Second},   // 20*3+5=65 被 60s 上限截断
		{30, 1, 60 * time.Second},   // 30*2+5=65 被 60s 上限截断
		{300, 10, 60 * time.Second}, // 3305s 被上限截断
		{0, 0, 15 * time.Second},    // 旧计划缺字段：按默认 5/1
		{-1, -2, 15 * time.Second},  // 非法入参收敛到默认
		{0, 10, 60 * time.Second},   // timeout 缺省 5，retry=10：5*11+5=60
	}
	for _, c := range cases {
		if got := suo5StartupWait(c.timeout, c.retry); got != c.want {
			t.Errorf("suo5StartupWait(%d,%d)=%v, want %v", c.timeout, c.retry, got, c.want)
		}
	}
	// 公式边界：任意合法组合都落在 [15s, 60s]。
	for timeout := 1; timeout <= 300; timeout += 17 {
		for retry := 0; retry <= 10; retry++ {
			if got := suo5StartupWait(timeout, retry); got < 15*time.Second || got > 60*time.Second {
				t.Fatalf("suo5StartupWait(%d,%d)=%v out of [15s,60s]", timeout, retry, got)
			}
		}
	}
	// 旧常量保留（兼容参考），不再用于部署等待。
	if suo5UpWait != 30*time.Second {
		t.Errorf("suo5UpWait=%v, want legacy 30s", suo5UpWait)
	}
}

func TestSuo5ArgsDefaultCompatibility(t *testing.T) {
	args := Suo5Args("http://10.0.0.5/u/a1b2c3d4.php", 20123, "artex", "deadbeef")
	if len(args) < 6 {
		t.Fatalf("args too short: %v", args)
	}
	// 旧基础参数顺序保持不变。
	base := []string{"-t", "http://10.0.0.5/u/a1b2c3d4.php", "-l", "127.0.0.1:20123", "--auth", "artex:deadbeef"}
	for i, want := range base {
		if args[i] != want {
			t.Fatalf("args[%d]=%q, want %q (args=%v)", i, args[i], want, args)
		}
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--mode auto", "--method POST", "--timeout 5", "--retry 1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("默认参数缺 %q: %v", want, args)
		}
	}
	for _, unwanted := range []string{"--proxy", "--header", "--ua", "--debug", "--no-gzip", "--no-browser-headers"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("默认参数不应含 %q: %v", unwanted, args)
		}
	}
}

func TestSuo5ArgsExtended(t *testing.T) {
	opts := Suo5Options{
		TimeoutSec:       20,
		Retry:            2,
		Mode:             " FULL ",
		Method:           "get",
		Headers:          map[string]string{"X-Test": "1", "Cookie": "sid=abc"},
		HeaderJSON:       "X-Raw: yes",
		UA:               "ghoul-test/1.0",
		NoGzip:           true,
		NoBrowserHeaders: true,
		Debug:            true,
		Proxy:            "socks5h://127.0.0.1:1080",
	}
	args, err := Suo5ArgsWith("https://t.example/u/a.jsp", 20001, "artex", "deadbeef", opts)
	if err != nil {
		t.Fatalf("Suo5ArgsWith: %v", err)
	}
	want := []string{
		"-t", "https://t.example/u/a.jsp",
		"-l", "127.0.0.1:20001",
		"--auth", "artex:deadbeef",
		"--mode", "full",
		"--method", "GET",
		"--timeout", "20",
		"--retry", "2",
		"--proxy", "socks5h://127.0.0.1:1080",
		"--header", "Cookie: sid=abc",
		"--header", "X-Test: 1",
		"--header", "X-Raw: yes",
		"--ua", "ghoul-test/1.0",
		"--debug",
		"--no-gzip",
		"--no-browser-headers",
	}
	if len(args) != len(want) {
		t.Fatalf("args len=%d, want %d; got=%v; want=%v", len(args), len(want), args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Errorf("args[%d]=%q, want %q", i, args[i], want[i])
		}
	}
	// retry=0 是显式合法值（配合非零 timeout 表达）。
	args0, err := Suo5ArgsWith("http://t/a.jsp", 20002, "artex", "x", Suo5Options{TimeoutSec: 7, Retry: 0})
	if err != nil {
		t.Fatalf("retry=0: %v", err)
	}
	if !strings.Contains(strings.Join(args0, " "), "--retry 0") {
		t.Errorf("retry=0 未保留: %v", args0)
	}
	// HeaderJSON 的各种形态：JSON 数组、JSON 字符串、JSON 对象。
	for _, hdr := range []string{
		`["X-A: 1","X-B: 2"]`,
		`"X-A: 1"`,
		`{"X-A":"1"}`,
	} {
		a, err := Suo5ArgsWith("http://t/a.jsp", 20003, "artex", "x", Suo5Options{TimeoutSec: 5, Retry: 1, HeaderJSON: hdr})
		if err != nil {
			t.Errorf("HeaderJSON %q: %v", hdr, err)
			continue
		}
		if !strings.Contains(strings.Join(a, " "), "--header X-A: 1") {
			t.Errorf("HeaderJSON %q -> %v", hdr, a)
		}
	}
	// proxy 四种合法 scheme。
	for _, proxy := range []string{"http://127.0.0.1:8080", "https://proxy.example:8443", "socks5://127.0.0.1:1080", "socks5h://127.0.0.1:1080"} {
		if _, err := Suo5ArgsWith("http://t/a.jsp", 20004, "artex", "x", Suo5Options{TimeoutSec: 5, Retry: 1, Proxy: proxy}); err != nil {
			t.Errorf("proxy %q 应合法: %v", proxy, err)
		}
	}
}

func TestSuo5ArgsValidation(t *testing.T) {
	base := "http://10.0.0.5/u/a.php"
	manyHeaders := map[string]string{}
	for i := 0; i < 6; i++ {
		manyHeaders[string(rune('A'+i))] = "v"
	}
	cases := []struct {
		name string
		opts Suo5Options
		url  string
		port int
	}{
		{"mode 非法", Suo5Options{TimeoutSec: 5, Retry: 1, Mode: "fast"}, base, 1000},
		{"method 非法", Suo5Options{TimeoutSec: 5, Retry: 1, Method: "PUT"}, base, 1000},
		{"timeout 过小", Suo5Options{TimeoutSec: -1, Retry: 1}, base, 1000},
		{"timeout 过大", Suo5Options{TimeoutSec: 301, Retry: 1}, base, 1000},
		{"retry 过小", Suo5Options{TimeoutSec: 5, Retry: -1}, base, 1000},
		{"retry 过大", Suo5Options{TimeoutSec: 5, Retry: 11}, base, 1000},
		{"proxy ftp", Suo5Options{TimeoutSec: 5, Retry: 1, Proxy: "ftp://127.0.0.1:21"}, base, 1000},
		{"proxy 无主机", Suo5Options{TimeoutSec: 5, Retry: 1, Proxy: "socks5://"}, base, 1000},
		{"proxy CRLF", Suo5Options{TimeoutSec: 5, Retry: 1, Proxy: "http://127.0.0.1:8080\r\nX: y"}, base, 1000},
		{"proxy 过长", Suo5Options{TimeoutSec: 5, Retry: 1, Proxy: "http://127.0.0.1:8080/" + strings.Repeat("a", Suo5MaxProxyBytes)}, base, 1000},
		{"header 值 CRLF", Suo5Options{TimeoutSec: 5, Retry: 1, Headers: map[string]string{"X-A": "1\r\nX-B: 2"}}, base, 1000},
		{"header 名非法", Suo5Options{TimeoutSec: 5, Retry: 1, Headers: map[string]string{"Bad Name": "1"}}, base, 1000},
		{"header 名含冒号", Suo5Options{TimeoutSec: 5, Retry: 1, Headers: map[string]string{"X:A": "1"}}, base, 1000},
		{"header 为空名", Suo5Options{TimeoutSec: 5, Retry: 1, Headers: map[string]string{"": "1"}}, base, 1000},
		{"header 过长", Suo5Options{TimeoutSec: 5, Retry: 1, HeaderJSON: "X-A: " + strings.Repeat("a", Suo5MaxHeaderBytes)}, base, 1000},
		{"header 缺冒号", Suo5Options{TimeoutSec: 5, Retry: 1, HeaderJSON: "X-A 1"}, base, 1000},
		{"header 超过 5 条", Suo5Options{TimeoutSec: 5, Retry: 1, Headers: manyHeaders}, base, 1000},
		{"HeaderJSON 非法 JSON", Suo5Options{TimeoutSec: 5, Retry: 1, HeaderJSON: "{bad"}, base, 1000},
		{"HeaderJSON 数组元素非字符串", Suo5Options{TimeoutSec: 5, Retry: 1, HeaderJSON: `[1,2]`}, base, 1000},
		{"ua CRLF", Suo5Options{TimeoutSec: 5, Retry: 1, UA: "a\r\nb"}, base, 1000},
		{"ua 过长", Suo5Options{TimeoutSec: 5, Retry: 1, UA: strings.Repeat("u", Suo5MaxUABytes+1)}, base, 1000},
		{"target 非 http", Suo5Options{TimeoutSec: 5, Retry: 1}, "ftp://10.0.0.5/a.php", 1000},
		{"target 无主机", Suo5Options{TimeoutSec: 5, Retry: 1}, "http:///a.php", 1000},
		{"端口非法", Suo5Options{TimeoutSec: 5, Retry: 1}, base, 0},
	}
	for _, c := range cases {
		if _, err := Suo5ArgsWith(c.url, c.port, "artex", "deadbeef", c.opts); err == nil {
			t.Errorf("%s: 应报错但通过", c.name)
		}
	}
	// 边界值应通过：timeout 1/300，retry 0/10，5 条 header，1000 字节 header，512 字节 UA。
	for _, ok := range []Suo5Options{
		{TimeoutSec: 1, Retry: 0},
		{TimeoutSec: 300, Retry: 10},
		{TimeoutSec: 5, Retry: 1, Headers: map[string]string{"A": "1", "B": "2", "C": "3", "D": "4", "E": "5"}},
		{TimeoutSec: 5, Retry: 1, HeaderJSON: "X-A: " + strings.Repeat("a", Suo5MaxHeaderBytes-5)},
		{TimeoutSec: 5, Retry: 1, UA: strings.Repeat("u", Suo5MaxUABytes)},
	} {
		if _, err := Suo5ArgsWith(base, 1000, "artex", "deadbeef", ok); err != nil {
			t.Errorf("边界值应合法: %+v -> %v", ok, err)
		}
	}
}

func TestPlanSuo5DefaultsAndExtended(t *testing.T) {
	// 不传任何新选项：默认 mode/method/timeout/retry 写入计划与参数，旧行为等价。
	p, err := PlanSuo5(&Suo5PlanOpts{
		TaskID: 7, ViaSessionID: 3,
		ShellURL:    "http://10.0.0.5:8082/upload/shell.jsp",
		SessionKind: "http_jsp",
		VerifyAddr:  "10.0.0.5:8082",
		PortMin:     20000, PortMax: 20010,
		UsedPorts: map[int]bool{20000: true},
		CanListen: func(int) bool { return true },
		DataDir:   "/tmp/x",
	})
	if err != nil {
		t.Fatalf("PlanSuo5: %v", err)
	}
	if p.TimeoutSec != Suo5DefaultTimeout || p.Retry != Suo5DefaultRetry || p.Mode != "auto" || p.Method != "POST" {
		t.Errorf("默认扩展字段 = %d/%d/%q/%q", p.TimeoutSec, p.Retry, p.Mode, p.Method)
	}
	joined := strings.Join(p.ServerArgs, " ")
	for _, want := range []string{"--mode auto", "--method POST", "--timeout 5", "--retry 1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("默认 ServerArgs 缺 %q: %v", want, p.ServerArgs)
		}
	}

	// 扩展选项全量传入。
	p2, err := PlanSuo5(&Suo5PlanOpts{
		TaskID: 8, ViaSessionID: 4,
		ShellURL:    "https://web.example/app/shell.jsp",
		SessionKind: "http_jsp",
		VerifyAddr:  "web.example:443",
		PortMin:     20020, PortMax: 20030,
		CanListen:  func(int) bool { return true },
		DataDir:    "/tmp/x",
		TimeoutSec: 20, Retry: 2, Mode: "full", Method: "GET",
		Headers: map[string]string{"Cookie": "sid=abc"},
		UA:      "ghoul/1.0", NoGzip: true, NoBrowserHeaders: true, Debug: true,
		Proxy: "socks5://127.0.0.1:1080",
	})
	if err != nil {
		t.Fatalf("PlanSuo5 extended: %v", err)
	}
	if p2.TimeoutSec != 20 || p2.Retry != 2 || p2.Mode != "full" || p2.Method != "GET" ||
		p2.UA != "ghoul/1.0" || !p2.NoGzip || !p2.NoBrowserHeaders || !p2.Debug ||
		p2.Proxy != "socks5://127.0.0.1:1080" || p2.Headers["Cookie"] != "sid=abc" {
		t.Errorf("扩展字段未写入 Plan: %+v", p2)
	}
	if got := suo5StartupWait(p2.TimeoutSec, p2.Retry); got != 60*time.Second {
		t.Errorf("扩展计划等待 = %v, want 60s", got)
	}
	// JSON 往返：新字段保留。
	raw, err := json.Marshal(p2)
	if err != nil {
		t.Fatal(err)
	}
	var back Plan
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.TimeoutSec != 20 || back.Retry != 2 || back.Mode != "full" || back.Method != "GET" ||
		back.Headers["Cookie"] != "sid=abc" || back.Proxy != "socks5://127.0.0.1:1080" {
		t.Errorf("JSON 往返丢字段: %+v", back)
	}
}

func TestPlanSuo5LegacyDeployParams(t *testing.T) {
	// 旧 deploy_params（无任何新字段）必须能解析，缺省值等价于 mode=auto/
	// method=POST/timeout=5/retry=1，且旧 ServerArgs 原样保留。
	legacy := `{"kind":"socks","adapter":"suo5","task_id":7,"via_session_id":3,
		"listen_host":"127.0.0.1","listen_port":20001,"socks_port":20001,
		"auth_user":"artex","auth_pass":"deadbeef","server_args":["-t","http://10.0.0.5:8082/u/a.jsp","-l","127.0.0.1:20001","--auth","artex:deadbeef"],
		"server_log":"/tmp/x/suo5-tag.log","verify_addr":"10.0.0.5:8082",
		"payload_file":"suo5.jsp","payload_name":"a1b2c3d4.jsp",
		"payload_path":"/var/www/html/a1b2c3d4.jsp","payload_url":"http://10.0.0.5:8082/u/a1b2c3d4.jsp"}`
	var p Plan
	if err := json.Unmarshal([]byte(legacy), &p); err != nil {
		t.Fatalf("旧 deploy_params 解析失败: %v", err)
	}
	if p.Mode != "" || p.Method != "" || p.TimeoutSec != 0 || p.Retry != 0 {
		t.Errorf("旧计划不应凭空出现新字段: %+v", p)
	}
	if got := suo5StartupWait(p.TimeoutSec, p.Retry); got != 15*time.Second {
		t.Errorf("旧计划等待 = %v, want 15s（默认 timeout=5 retry=1）", got)
	}
	if got := strings.Join(p.ServerArgs, " "); got != "-t http://10.0.0.5:8082/u/a.jsp -l 127.0.0.1:20001 --auth artex:deadbeef" {
		t.Errorf("旧 ServerArgs 被改动: %q", got)
	}
	// 旧计划重新序列化时不应注入新字段（omitempty 生效）。
	raw, err := json.Marshal(&p)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"timeout"`, `"retry"`, `"mode"`, `"method"`, `"headers"`, `"header_json"`, `"ua"`, `"no_gzip"`, `"no_browser_headers"`, `"debug"`, `"proxy"`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("旧计划序列化不应含 %s: %s", key, raw)
		}
	}
	// 旧计划（无新字段）用旧 ServerArgs 仍能算出旧行为的默认参数集合。
	if got := Suo5Args(p.PayloadURL, 20001, p.AuthUser, p.AuthPass); !strings.Contains(strings.Join(got, " "), "--mode auto --method POST --timeout 5 --retry 1") {
		t.Errorf("默认参数集合异常: %v", got)
	}
}

func TestSetSuo5PathsRuntimeRefresh(t *testing.T) {
	dir := t.TempDir()
	payloads := t.TempDir()
	script := dir + "/suo5"
	if err := writeFileMode(script, "#!/bin/sh\nexit 0\n", 0o755); err != nil {
		t.Fatal(err)
	}
	sum, _ := fileSHA256(script)
	m, err := NewManager(Options{
		Store:           db.NewTunnelStore(nil),
		Sessions:        session.NewRegistry(),
		Suo5Path:        script,
		Suo5PayloadsDir: payloads,
		DataDir:         t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if m.Suo5Path() != script || m.Suo5PayloadsDir() != payloads {
		t.Fatalf("初始解析 = %q/%q", m.Suo5Path(), m.Suo5PayloadsDir())
	}
	// 运行期刷新为另一份可执行文件与目录（模拟 Registry/Catalog 后到）。
	script2 := dir + "/suo5-new"
	if err := writeFileMode(script2, "#!/bin/sh\nexit 0\n", 0o755); err != nil {
		t.Fatal(err)
	}
	payloads2 := t.TempDir()
	m.SetSuo5Paths(script2, payloads2)
	if m.Suo5Path() != script2 || m.Suo5PayloadsDir() != payloads2 {
		t.Fatalf("刷新后解析 = %q/%q", m.Suo5Path(), m.Suo5PayloadsDir())
	}
	// 不可读/缺失路径被清空，不残留旧值误导 Deploy。
	m.SetSuo5Paths(dir+"/missing", dir+"/missing-dir")
	if m.Suo5Path() != "" || m.Suo5PayloadsDir() != "" {
		t.Fatalf("缺失路径应清空，得到 %q/%q", m.Suo5Path(), m.Suo5PayloadsDir())
	}
	// 同内容脚本 sha 不变（仅用于确认 helper 无误）。
	if s2, _ := fileSHA256(script2); s2 == sum {
		t.Log("identical content hashes as expected")
	}
}
