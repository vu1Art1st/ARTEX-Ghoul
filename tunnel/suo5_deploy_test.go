package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
	"github.com/Autumn-27/artex/session"
)

// TestSuo5FakeCLI is not a regular test: it is the fake suo5 CLI process spawned
// by TestSuo5DeployWithFakeCLI (the test binary re-executes itself with
// -test.run=TestSuo5FakeCLI). It speaks enough SOCKS5 (RFC 1928/1929 user/pass +
// CONNECT relay) for the tunnel manager's decisive verification to pass, and
// records the argv it was started with so tests can assert the generated flags.
func TestSuo5FakeCLI(t *testing.T) {
	if os.Getenv("GHOUL_TEST_FAKE_SUO5") != "1" {
		t.Skip("fake suo5 CLI helper: spawned only by TestSuo5DeployWithFakeCLI")
	}
	var listen, auth, target string
	args := os.Args
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "-l":
			listen = args[i+1]
		case "--auth":
			auth = args[i+1]
		case "-t":
			target = args[i+1]
		}
	}
	if listen == "" || auth == "" || target == "" {
		fmt.Fprintln(os.Stderr, "fake suo5: missing -t/-l/--auth")
		os.Exit(2)
	}
	if f := os.Getenv("GHOUL_TEST_FAKE_SUO5_ARGS_FILE"); f != "" {
		start := 0
		for i, a := range args {
			if a == "-t" {
				start = i
				break
			}
		}
		if err := os.WriteFile(f, []byte(strings.Join(args[start:], "\x00")), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "fake suo5: write args:", err)
			os.Exit(2)
		}
	}
	// Simulate a CLI that dies during the initial handshake.
	if os.Getenv("GHOUL_TEST_FAKE_SUO5_EXIT") != "" {
		os.Exit(3)
	}
	if ms, err := strconv.Atoi(os.Getenv("GHOUL_TEST_FAKE_SUO5_DELAY_MS")); err == nil && ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake suo5: listen:", err)
		os.Exit(4)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go serveFakeSuo5Conn(conn, auth)
	}
}

// serveFakeSuo5Conn implements the server side of a user/pass-authenticated
// SOCKS5 CONNECT for the fake CLI.
func serveFakeSuo5Conn(conn net.Conn, auth string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(conn, hdr); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	userPass := false
	for _, m := range methods {
		if m == 0x02 {
			userPass = true
		}
	}
	if !userPass {
		_, _ = conn.Write([]byte{0x05, 0xff})
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x02}); err != nil {
		return
	}
	b := make([]byte, 2)
	if _, err := io.ReadFull(conn, b); err != nil || b[0] != 0x01 {
		return
	}
	user := make([]byte, int(b[1]))
	if _, err := io.ReadFull(conn, user); err != nil {
		return
	}
	plen := make([]byte, 1)
	if _, err := io.ReadFull(conn, plen); err != nil {
		return
	}
	pass := make([]byte, int(plen[0]))
	if _, err := io.ReadFull(conn, pass); err != nil {
		return
	}
	if string(user)+":"+string(pass) != auth {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return
	}
	if _, err := conn.Write([]byte{0x01, 0x00}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil || req[0] != 0x05 || req[1] != 0x01 {
		return
	}
	var host string
	switch req[3] {
	case 0x01:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(conn, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 0x03:
		l := make([]byte, 1)
		if _, err := io.ReadFull(conn, l); err != nil {
			return
		}
		name := make([]byte, int(l[0]))
		if _, err := io.ReadFull(conn, name); err != nil {
			return
		}
		host = string(name)
	case 0x04:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(conn, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		return
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(conn, pb); err != nil {
		return
	}
	port := int(pb[0])<<8 | int(pb[1])
	target, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer target.Close()
	if _, err := conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(target, conn); done <- struct{}{} }()
	go func() { _, _ = io.Copy(conn, target); done <- struct{}{} }()
	<-done
}

// fakeSuo5Session is an in-memory session.Session for driving the suo5 adapter
// without a real webshell: pwd returns a fixed directory, WriteFile records the
// uploaded payload, and rm -f removes it.
type fakeSuo5Session struct {
	id    int64
	kind  string
	dir   string
	mu    sync.Mutex
	files map[string][]byte
	cmds  []string
}

func newFakeSuo5Session(id int64, kind, dir string) *fakeSuo5Session {
	return &fakeSuo5Session{id: id, kind: kind, dir: dir, files: map[string][]byte{}}
}

func (f *fakeSuo5Session) ID() int64                   { return f.id }
func (f *fakeSuo5Session) Kind() string                { return f.kind }
func (f *fakeSuo5Session) Test(context.Context) error  { return nil }
func (f *fakeSuo5Session) Close(context.Context) error { return nil }

func (f *fakeSuo5Session) Exec(_ context.Context, cmd string, _ time.Duration) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	if cmd == "pwd" {
		return f.dir + "\n", "", nil
	}
	if strings.HasPrefix(cmd, "rm -f '") && strings.HasSuffix(cmd, "'") {
		path := strings.TrimSuffix(strings.TrimPrefix(cmd, "rm -f '"), "'")
		delete(f.files, path)
	}
	return "", "", nil
}

func (f *fakeSuo5Session) ReadFile(_ context.Context, path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}

func (f *fakeSuo5Session) WriteFile(_ context.Context, path string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = append([]byte(nil), data...)
	return nil
}

func (f *fakeSuo5Session) snapshot() (files map[string][]byte, cmds []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	files = make(map[string][]byte, len(f.files))
	for k, v := range f.files {
		files[k] = append([]byte(nil), v...)
	}
	return files, append([]string(nil), f.cmds...)
}

func openTunnelTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn, err := testdb.ConfiguredDSN()
	if errors.Is(err, testdb.ErrNotConfigured) {
		t.Skip("GHOUL_TEST_PG_DSN is required for tunnel deploy integration tests")
	}
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatalf("open isolated test db: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func freeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// writeFakeSuo5CLI writes a shell wrapper that re-execs the test binary as the
// fake suo5 CLI (TestSuo5FakeCLI).
func writeFakeSuo5CLI(t *testing.T) string {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quoted := "'" + strings.ReplaceAll(bin, "'", "'\\''") + "'"
	body := "#!/bin/sh\nexec " + quoted + " -test.run=TestSuo5FakeCLI -- \"$@\"\n"
	path := filepath.Join(t.TempDir(), "suo5")
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func readArgsFile(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fake suo5 args: %v", err)
	}
	return strings.Split(string(b), "\x00")
}

// waitForProcessExit reports whether pid has disappeared. On Linux it watches
// /proc/<pid> (same probe as tunnel/health.go's processAlive); other platforms
// are treated as exited to keep the test portable.
func waitForProcessExit(pid int, timeout time.Duration) bool {
	if runtime.GOOS != "linux" {
		return true
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); err != nil {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func TestSuo5DeployWithFakeCLI(t *testing.T) {
	if os.Getenv("GHOUL_TEST_FAKE_SUO5") == "1" {
		t.Skip("helper process")
	}
	d := openTunnelTestDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("payload-ok"))
	}))
	t.Cleanup(srv.Close)
	verifyAddr := strings.TrimPrefix(srv.URL, "http://")
	payloadDir := t.TempDir()
	const templateBody = "<%-- ghoul fake suo5 template --%>"
	if err := os.WriteFile(filepath.Join(payloadDir, "suo5.jsp"), []byte(templateBody), 0o600); err != nil {
		t.Fatal(err)
	}
	script := writeFakeSuo5CLI(t)
	t.Setenv("GHOUL_TEST_FAKE_SUO5", "1")

	// --- 1) new extended options: deploy, args, adaptive wait, teardown 无残留 ---
	t.Run("extended-options-and-teardown", func(t *testing.T) {
		const taskID = int64(910001)
		sessID := int64(9101)
		argsFile := filepath.Join(t.TempDir(), "args.bin")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_ARGS_FILE", argsFile)
		t.Setenv("GHOUL_TEST_FAKE_SUO5_DELAY_MS", "600")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_EXIT", "")
		t.Cleanup(func() { _, _ = d.Exec("DELETE FROM tunnels WHERE task_id=$1", taskID) })

		reg := session.NewRegistry()
		fsess := newFakeSuo5Session(sessID, "http_jsp", "/var/www/html")
		reg.Add(fsess)
		dataDir := t.TempDir()
		m, err := NewManager(Options{
			Store: db.NewTunnelStore(d), Sessions: reg,
			Suo5Path: script, Suo5PayloadsDir: payloadDir, DataDir: dataDir,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		var mu sync.Mutex
		var started, stopped []int
		m.OnListenStart = func(port int) { mu.Lock(); started = append(started, port); mu.Unlock() }
		m.OnListenStop = func(port int) { mu.Lock(); stopped = append(stopped, port); mu.Unlock() }
		var waitT, waitR int
		m.suo5Wait = func(t, r int) time.Duration {
			waitT, waitR = t, r
			return suo5StartupWait(t, r)
		}
		port := freeLocalPort(t)
		plan, err := PlanSuo5(&Suo5PlanOpts{
			TaskID: taskID, ViaSessionID: sessID,
			ShellURL:    srv.URL + "/upload/shell.jsp",
			SessionKind: "http_jsp",
			VerifyAddr:  verifyAddr,
			PortMin:     port, PortMax: port,
			UsedPorts:        map[int]bool{},
			CanListen:        func(int) bool { return true },
			DataDir:          dataDir,
			TimeoutSec:       7,
			Retry:            2,
			Mode:             "full",
			Method:           "GET",
			Headers:          map[string]string{"X-Test": "1", "Cookie": "sid=abc"},
			UA:               "ghoul-test/1.0",
			NoGzip:           true,
			NoBrowserHeaders: true,
			Debug:            true,
			Proxy:            "socks5h://127.0.0.1:1080",
		})
		if err != nil {
			t.Fatalf("PlanSuo5: %v", err)
		}
		ctx := context.Background()
		start := time.Now()
		rec, err := m.Deploy(ctx, plan)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Deploy: %v", err)
		}
		if rec.State != db.TunnelAlive || rec.Adapter != AdapterSuo5 {
			t.Fatalf("rec state/adapter = %q/%q", rec.State, rec.Adapter)
		}
		// 自适应等待函数按计划里的 timeout/retry 调用（7/2 → 60s 上限）。
		if waitT != 7 || waitR != 2 {
			t.Errorf("suo5 wait budget fn called with (%d,%d), want (7,2)", waitT, waitR)
		}
		// 自适应等待：fake CLI 延迟 600ms 才监听，Deploy 必须等到监听起来才返回。
		if elapsed < 500*time.Millisecond {
			t.Errorf("Deploy returned after %v, before the fake CLI startup delay", elapsed)
		}
		if elapsed > 5*time.Second {
			t.Errorf("Deploy took %v; unexpected slow", elapsed)
		}
		// fake CLI argv 断言（含扩展参数；header 按 key 字典序）。
		gotArgs := readArgsFile(t, argsFile)
		joined := strings.Join(gotArgs, " ")
		for _, want := range []string{
			"-t " + plan.PayloadURL,
			"-l 127.0.0.1:" + strconv.Itoa(port),
			"--auth " + plan.AuthUser + ":" + plan.AuthPass,
			"--mode full", "--method GET", "--timeout 7", "--retry 2",
			"--proxy socks5h://127.0.0.1:1080",
			"--header Cookie: sid=abc --header X-Test: 1",
			"--ua ghoul-test/1.0", "--debug", "--no-gzip", "--no-browser-headers",
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("fake suo5 args missing %q (args=%v)", want, gotArgs)
			}
		}
		// payload 写入同目录随机名，内容与模板一致。
		files, _ := fsess.snapshot()
		payloadPath := "/var/www/html/" + plan.PayloadName
		if string(files[payloadPath]) != templateBody {
			t.Errorf("payload not written to %s (files=%v)", payloadPath, files)
		}
		// deploy_params 持久化了扩展字段（断链重拉仍用同一套参数）。
		var stored Plan
		if err := json.Unmarshal(rec.DeployParams, &stored); err != nil {
			t.Fatalf("unmarshal deploy_params: %v", err)
		}
		if stored.TimeoutSec != 7 || stored.Retry != 2 || stored.Mode != "full" || stored.Method != "GET" || stored.Proxy != "socks5h://127.0.0.1:1080" {
			t.Errorf("deploy_params lost extension fields: %+v", stored)
		}
		if len(m.procs) != 1 {
			t.Errorf("procs after deploy = %d, want 1", len(m.procs))
		}
		// teardown：杀 CLI、删目标 payload、台账 stopped，无残留。
		if err := m.Teardown(ctx, rec.ID); err != nil {
			t.Fatalf("Teardown: %v", err)
		}
		if len(m.procs) != 0 {
			t.Errorf("procs after teardown = %d, want 0", len(m.procs))
		}
		if !waitForProcessExit(stored.ServerPID, 3*time.Second) {
			t.Errorf("fake suo5 process %d still alive after teardown", stored.ServerPID)
		}
		files, cmds := fsess.snapshot()
		if _, still := files[payloadPath]; still {
			t.Errorf("payload %s not removed on teardown", payloadPath)
		}
		wantRemove := "rm -f '" + payloadPath + "'"
		foundRemove := false
		for _, c := range cmds {
			if c == wantRemove {
				foundRemove = true
			}
		}
		if !foundRemove {
			t.Errorf("teardown did not run %q (cmds=%v)", wantRemove, cmds)
		}
		rec2, err := m.store.Get(ctx, rec.ID)
		if err != nil || rec2 == nil || rec2.State != db.TunnelStopped {
			t.Errorf("ledger state after teardown = %+v, err=%v", rec2, err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(started) != 1 || started[0] != port {
			t.Errorf("OnListenStart = %v, want [%d]", started, port)
		}
		if len(stopped) != 1 || stopped[0] != port {
			t.Errorf("OnListenStop = %v, want [%d]", stopped, port)
		}
	})

	// --- 2) legacy deploy_params (no new fields) redeploy: old flags only, 15s wait ---
	t.Run("legacy-deploy-params-redeploy", func(t *testing.T) {
		const taskID = int64(910002)
		sessID := int64(9102)
		argsFile := filepath.Join(t.TempDir(), "args.bin")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_ARGS_FILE", argsFile)
		t.Setenv("GHOUL_TEST_FAKE_SUO5_DELAY_MS", "300")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_EXIT", "")
		t.Cleanup(func() { _, _ = d.Exec("DELETE FROM tunnels WHERE task_id=$1", taskID) })

		reg := session.NewRegistry()
		fsess := newFakeSuo5Session(sessID, "http_jsp", "/var/www/html")
		reg.Add(fsess)
		dataDir := t.TempDir()
		m, err := NewManager(Options{
			Store: db.NewTunnelStore(d), Sessions: reg,
			Suo5Path: script, Suo5PayloadsDir: payloadDir, DataDir: dataDir,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		port := freeLocalPort(t)
		plan, err := PlanSuo5(&Suo5PlanOpts{
			TaskID: taskID, ViaSessionID: sessID,
			ShellURL: srv.URL + "/up/shell.jsp", SessionKind: "http_jsp",
			VerifyAddr: verifyAddr, PortMin: port, PortMax: port,
			UsedPorts: map[int]bool{}, CanListen: func(int) bool { return true }, DataDir: dataDir,
		})
		if err != nil {
			t.Fatalf("PlanSuo5: %v", err)
		}
		// 把计划降级成旧版 deploy_params：删掉全部新键，ServerArgs 只保留旧的
		// -t/-l/--auth 三对。
		rawNew, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(rawNew, &obj); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"timeout", "retry", "mode", "method", "headers", "header_json", "ua", "no_gzip", "no_browser_headers", "debug", "proxy"} {
			delete(obj, k)
		}
		oldArgs := []string{"-t", plan.PayloadURL, "-l", "127.0.0.1:" + strconv.Itoa(port), "--auth", plan.AuthUser + ":" + plan.AuthPass}
		obj["server_args"], _ = json.Marshal(oldArgs)
		rawOld, _ := json.Marshal(obj)
		var oldPlan Plan
		if err := json.Unmarshal(rawOld, &oldPlan); err != nil {
			t.Fatalf("unmarshal legacy plan: %v", err)
		}
		if oldPlan.Mode != "" || oldPlan.TimeoutSec != 0 || oldPlan.Retry != 0 {
			t.Fatalf("legacy plan unexpectedly has new fields: %+v", oldPlan)
		}
		if got := suo5StartupWait(oldPlan.TimeoutSec, oldPlan.Retry); got != 15*time.Second {
			t.Errorf("legacy wait = %v, want 15s", got)
		}
		ctx := context.Background()
		rec, err := m.Deploy(ctx, &oldPlan)
		if err != nil {
			t.Fatalf("legacy Deploy: %v", err)
		}
		if rec.State != db.TunnelAlive {
			t.Fatalf("legacy rec state = %q", rec.State)
		}
		gotArgs := readArgsFile(t, argsFile)
		if strings.Join(gotArgs, " ") != strings.Join(oldArgs, " ") {
			t.Errorf("legacy plan argv changed: got=%v want=%v", gotArgs, oldArgs)
		}
		t.Cleanup(func() { _ = m.Teardown(ctx, rec.ID) })
	})

	// --- 3) handshake failure: rollback removes process, payload and ledger row ---
	t.Run("handshake-failure-rollback", func(t *testing.T) {
		const taskID = int64(910003)
		sessID := int64(9103)
		t.Setenv("GHOUL_TEST_FAKE_SUO5_ARGS_FILE", "")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_DELAY_MS", "0")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_EXIT", "1")
		t.Cleanup(func() { _, _ = d.Exec("DELETE FROM tunnels WHERE task_id=$1", taskID) })

		reg := session.NewRegistry()
		fsess := newFakeSuo5Session(sessID, "http_jsp", "/var/www/html")
		reg.Add(fsess)
		dataDir := t.TempDir()
		m, err := NewManager(Options{
			Store: db.NewTunnelStore(d), Sessions: reg,
			Suo5Path: script, Suo5PayloadsDir: payloadDir, DataDir: dataDir,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		port := freeLocalPort(t)
		plan, err := PlanSuo5(&Suo5PlanOpts{
			TaskID: taskID, ViaSessionID: sessID,
			ShellURL: srv.URL + "/up/shell.jsp", SessionKind: "http_jsp",
			VerifyAddr: verifyAddr, PortMin: port, PortMax: port,
			UsedPorts: map[int]bool{}, CanListen: func(int) bool { return true }, DataDir: dataDir,
		})
		if err != nil {
			t.Fatalf("PlanSuo5: %v", err)
		}
		ctx := context.Background()
		start := time.Now()
		rec, err := m.Deploy(ctx, plan)
		if err == nil || rec != nil {
			t.Fatalf("Deploy should fail on fake CLI exit, got rec=%+v err=%v", rec, err)
		}
		if !strings.Contains(err.Error(), "cli_process") {
			t.Errorf("error should name cli_process layer: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 8*time.Second {
			t.Errorf("fast-failing CLI rollback took %v", elapsed)
		}
		if len(m.procs) != 0 {
			t.Errorf("procs after rollback = %d, want 0", len(m.procs))
		}
		rows, lerr := m.store.ListByTask(ctx, taskID)
		if lerr != nil {
			t.Fatalf("ListByTask: %v", lerr)
		}
		if len(rows) != 0 {
			t.Errorf("ledger rows after rollback = %d, want 0", len(rows))
		}
		files, cmds := fsess.snapshot()
		if len(files) != 0 {
			t.Errorf("payload files left after rollback: %v", files)
		}
		payloadPath := "/var/www/html/" + plan.PayloadName
		foundRemove := false
		for _, c := range cmds {
			if c == "rm -f '"+payloadPath+"'" {
				foundRemove = true
			}
		}
		if !foundRemove {
			t.Errorf("rollback did not remove payload %s (cmds=%v)", payloadPath, cmds)
		}
	})

	// --- 4) adaptive wait timeout: deploy waits the computed budget, then rolls back ---
	t.Run("adaptive-wait-timeout-rollback", func(t *testing.T) {
		const taskID = int64(910004)
		sessID := int64(9104)
		t.Setenv("GHOUL_TEST_FAKE_SUO5_ARGS_FILE", "")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_DELAY_MS", "2000")
		t.Setenv("GHOUL_TEST_FAKE_SUO5_EXIT", "")
		t.Cleanup(func() { _, _ = d.Exec("DELETE FROM tunnels WHERE task_id=$1", taskID) })

		reg := session.NewRegistry()
		fsess := newFakeSuo5Session(sessID, "http_jsp", "/var/www/html")
		reg.Add(fsess)
		dataDir := t.TempDir()
		m, err := NewManager(Options{
			Store: db.NewTunnelStore(d), Sessions: reg,
			Suo5Path: script, Suo5PayloadsDir: payloadDir, DataDir: dataDir,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		// 注入短等待预算（200ms）并记录入参：fake CLI 要 2s 才监听，部署应快速
		// 报「未起」并按层回滚；若误用固定 30s 或忽略计划里的 timeout/retry，
		// 这里会拿到错误的入参或超时。
		var waitT, waitR int
		const budget = 200 * time.Millisecond
		m.suo5Wait = func(t, r int) time.Duration {
			waitT, waitR = t, r
			return budget
		}
		port := freeLocalPort(t)
		plan, err := PlanSuo5(&Suo5PlanOpts{
			TaskID: taskID, ViaSessionID: sessID,
			ShellURL:    srv.URL + "/up/shell.jsp",
			SessionKind: "http_jsp",
			VerifyAddr:  verifyAddr,
			PortMin:     port, PortMax: port,
			UsedPorts: map[int]bool{}, CanListen: func(int) bool { return true },
			DataDir: dataDir, TimeoutSec: 11, Retry: 3,
		})
		if err != nil {
			t.Fatalf("PlanSuo5: %v", err)
		}
		ctx := context.Background()
		start := time.Now()
		rec, err := m.Deploy(ctx, plan)
		elapsed := time.Since(start)
		if err == nil || rec != nil {
			t.Fatalf("Deploy should time out waiting for socks entry, got rec=%+v err=%v", rec, err)
		}
		if waitT != 11 || waitR != 3 {
			t.Errorf("wait budget fn called with (%d,%d), want (11,3)", waitT, waitR)
		}
		if !strings.Contains(err.Error(), "未起") || !strings.Contains(err.Error(), budget.String()) {
			t.Errorf("error should report budget %v and missing entry: %v", budget, err)
		}
		if elapsed > 4*time.Second {
			t.Errorf("budgeted timeout took %v, expected fast (<4s)", elapsed)
		}
		if len(m.procs) != 0 {
			t.Errorf("procs after timeout rollback = %d, want 0", len(m.procs))
		}
		rows, lerr := m.store.ListByTask(ctx, taskID)
		if lerr != nil {
			t.Fatalf("ListByTask: %v", lerr)
		}
		if len(rows) != 0 {
			t.Errorf("ledger rows after timeout rollback = %d, want 0", len(rows))
		}
		files, cmds := fsess.snapshot()
		if len(files) != 0 {
			t.Errorf("payload files left after timeout rollback: %v", files)
		}
		payloadPath := "/var/www/html/" + plan.PayloadName
		foundRemove := false
		for _, c := range cmds {
			if c == "rm -f '"+payloadPath+"'" {
				foundRemove = true
			}
		}
		if !foundRemove {
			t.Errorf("timeout rollback did not remove payload %s (cmds=%v)", payloadPath, cmds)
		}
	})
}
