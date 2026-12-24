package session

// Godzilla 官方协议桥会话（B6）：把 Ghoul 的 session.Session 契约接到 godzilla 包
// （自写 Java helper + gsl5.jar 官方 payload/cryptor）。与 HTTPShell 的区别仅在于
// 通道：Test/Exec/ReadFile/WriteFile 都经官方协议完成，既有 session_* 工具、
// tunnel_deploy(adapter=suo5) 与 taskproxy 无需改动即可复用。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/godzilla"
)

// Godzilla 会话 kind（按 payload 家族区分；恢复时由 payload 推导）。
const (
	KindGodzillaJSP     = "godzilla_jsp"
	KindGodzillaASPX    = "godzilla_aspx"
	KindGodzillaASHX    = "godzilla_ashx" // 兼容显式记录；payload 无法区分 aspx/ashx
	KindGodzillaPHP     = "godzilla_php"
	KindGodzillaASP     = "godzilla_asp"
	KindGodzillaNetCore = "godzilla_netcore"
	KindGodzillaNodeJS  = "godzilla_nodejs"
)

// GodzillaBridge 是 GodzillaShell 对 godzilla.Bridge 的最小依赖面；*godzilla.Bridge
// 直接满足，测试可注入 fake。
type GodzillaBridge interface {
	Probe(ctx context.Context, req godzilla.ProbeRequest) (*godzilla.ProbeResult, error)
	Exec(ctx context.Context, req godzilla.ExecRequest) (*godzilla.ExecResult, error)
	ReadFile(ctx context.Context, req godzilla.ReadRequest) (*godzilla.ReadResult, error)
	WriteFile(ctx context.Context, req godzilla.WriteRequest) (*godzilla.WriteResult, error)
}

// GodzillaRunner 抽象会话驱动：生产实现走 godzilla.Bridge，单测注入 fake。
type GodzillaRunner interface {
	Test(ctx context.Context, target godzilla.Target) error
	Exec(ctx context.Context, target godzilla.Target, command string) (string, error)
	ReadFile(ctx context.Context, target godzilla.Target, path string) ([]byte, error)
	WriteFile(ctx context.Context, target godzilla.Target, path string, data []byte) error
}

type godzillaBridgeRunner struct {
	bridge GodzillaBridge
}

// NewGodzillaRunner 把 bridge 适配成 GodzillaShell 的 runner。
func NewGodzillaRunner(bridge GodzillaBridge) GodzillaRunner {
	return &godzillaBridgeRunner{bridge: bridge}
}

// NewGodzillaBridgeRunner 用配置构造 bridge 并返回 runner（恢复路径/独立使用）。
func NewGodzillaBridgeRunner(cfg godzilla.Config) GodzillaRunner {
	return NewGodzillaRunner(godzilla.New(cfg))
}

func targetToProbeRequest(target godzilla.Target) godzilla.ProbeRequest {
	return godzilla.ProbeRequest{
		URL: target.URL, Password: target.Password, SecretKey: target.SecretKey,
		Payload: target.Payload, Cryptor: target.Cryptor, Encoding: target.Encoding,
		Headers: target.Headers, TimeoutSeconds: target.TimeoutSeconds,
		VerifyTLS: target.VerifyTLS, Protocol: target.Protocol,
	}
}

func (r *godzillaBridgeRunner) Test(ctx context.Context, target godzilla.Target) error {
	res, err := r.bridge.Probe(ctx, targetToProbeRequest(target))
	if err != nil {
		return err
	}
	if res == nil {
		return fmt.Errorf("Godzilla 探测返回空结果")
	}
	if !res.OK {
		if res.Phase != "" {
			return fmt.Errorf("Godzilla 探测失败（阶段 %s）：%s", res.Phase, res.Error)
		}
		return fmt.Errorf("Godzilla 探测失败：%s", res.Error)
	}
	return nil
}

func (r *godzillaBridgeRunner) Exec(ctx context.Context, target godzilla.Target, command string) (string, error) {
	res, err := r.bridge.Exec(ctx, godzilla.ExecRequest{Target: target, Command: command})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", fmt.Errorf("Godzilla 执行返回空结果")
	}
	return res.Stdout, nil
}

func (r *godzillaBridgeRunner) ReadFile(ctx context.Context, target godzilla.Target, path string) ([]byte, error) {
	res, err := r.bridge.ReadFile(ctx, godzilla.ReadRequest{Target: target, Path: path})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("Godzilla 读取返回空结果")
	}
	return res.Content, nil
}

func (r *godzillaBridgeRunner) WriteFile(ctx context.Context, target godzilla.Target, path string, data []byte) error {
	res, err := r.bridge.WriteFile(ctx, godzilla.WriteRequest{Target: target, Path: path, Data: data})
	if err != nil {
		return err
	}
	if res == nil {
		return fmt.Errorf("Godzilla 写入返回空结果")
	}
	return nil
}

func canonicalKindPart(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	var out strings.Builder
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			out.WriteByte(c)
		}
	}
	return out.String()
}

// GodzillaKindForPayload 把 gsl5 payload 名映射到会话 kind。
func GodzillaKindForPayload(payload string) string {
	switch canonicalKindPart(payload) {
	case "javadynamicpayload":
		return KindGodzillaJSP
	case "csharpdynamicpayload":
		return KindGodzillaASPX
	case "phpdynamicpayload":
		return KindGodzillaPHP
	case "aspdynamicpayload":
		return KindGodzillaASP
	case "netcoredynamicpayload":
		return KindGodzillaNetCore
	case "nodejsdynamicpayload":
		return KindGodzillaNodeJS
	default:
		part := canonicalKindPart(payload)
		if part == "" {
			part = "unknown"
		}
		return "godzilla_" + part
	}
}

// GodzillaLangForKind 返回会话语言标签（php/jsp/aspx/ashx/asp/...）。
func GodzillaLangForKind(kind string) string {
	switch kind {
	case KindGodzillaJSP:
		return "jsp"
	case KindGodzillaASPX:
		return "aspx"
	case KindGodzillaASHX:
		return "ashx"
	case KindGodzillaPHP:
		return "php"
	case KindGodzillaASP:
		return "asp"
	case KindGodzillaNetCore:
		return "netcore"
	case KindGodzillaNodeJS:
		return "nodejs"
	}
	if strings.HasPrefix(kind, "godzilla_") {
		return strings.TrimPrefix(kind, "godzilla_")
	}
	return kind
}

// IsGodzillaKind 报告 kind 是否属于 Godzilla 会话分支（initSessions/恢复用）。
func IsGodzillaKind(kind string) bool {
	switch kind {
	case KindGodzillaJSP, KindGodzillaASPX, KindGodzillaASHX, KindGodzillaPHP, KindGodzillaASP, KindGodzillaNetCore, KindGodzillaNodeJS:
		return true
	}
	return strings.HasPrefix(kind, "godzilla_") && len(kind) > len("godzilla_")
}

// GodzillaShell 是 session.Session 的 Godzilla 官方协议实现。
type GodzillaShell struct {
	mu     sync.Mutex // 同会话操作串行，避免多 worker 同时压目标
	id     int64
	kind   string
	lang   string
	target godzilla.Target
	runner GodzillaRunner
}

// NewGodzillaShell 构造未落库会话；kind 传 GodzillaKindForPayload(payload) 的结果。
func NewGodzillaShell(kind string, target godzilla.Target, runner GodzillaRunner) (*GodzillaShell, error) {
	if runner == nil {
		return nil, fmt.Errorf("Godzilla runner 不能为空")
	}
	if !IsGodzillaKind(kind) {
		return nil, fmt.Errorf("不支持的 Godzilla 会话类型: %s", kind)
	}
	normalized, err := godzilla.NormalizeTarget(target)
	if err != nil {
		return nil, err
	}
	return &GodzillaShell{kind: kind, lang: GodzillaLangForKind(kind), target: normalized, runner: runner}, nil
}

// RestoreGodzillaShell 由 DB secret 重建会话（启动恢复，不重探）。kind/lang 由
// secret.payload 推导；payload 缺失视为损坏行。
func RestoreGodzillaShell(id int64, sec Secret, runner GodzillaRunner) (*GodzillaShell, error) {
	if strings.TrimSpace(sec.Payload) == "" {
		return nil, fmt.Errorf("Godzilla 会话 secret 缺少 payload")
	}
	target := godzilla.Target{
		URL: sec.URL, Password: sec.Password, SecretKey: sec.SecretKey,
		Payload: sec.Payload, Cryptor: sec.Cryptor, Encoding: sec.Encoding,
		Headers: sec.Headers, TimeoutSeconds: sec.Timeout, VerifyTLS: sec.TLSVerify, Protocol: "auto",
	}
	kind := GodzillaKindForPayload(sec.Payload)
	sh, err := NewGodzillaShell(kind, target, runner)
	if err != nil {
		return nil, err
	}
	sh.id = id
	return sh, nil
}

// GodzillaSecret 把连接目标转成落库 secret JSON 形态（由 SessionStore 加密存储）。
func GodzillaSecret(target godzilla.Target, lang string) Secret {
	var tls *bool
	if target.VerifyTLS != nil {
		v := *target.VerifyTLS
		tls = &v
	}
	return Secret{
		URL: target.URL, Password: target.Password, Lang: lang,
		SecretKey: target.SecretKey, Payload: target.Payload, Cryptor: target.Cryptor,
		Encoding: target.Encoding, Headers: target.Headers, Timeout: target.TimeoutSeconds, TLSVerify: tls,
	}
}

func (s *GodzillaShell) ID() int64                   { return s.id }
func (s *GodzillaShell) SetID(id int64)              { s.id = id }
func (s *GodzillaShell) Kind() string                { return s.kind }
func (s *GodzillaShell) Lang() string                { return s.lang }
func (s *GodzillaShell) Target() godzilla.Target     { return s.target }
func (s *GodzillaShell) Close(context.Context) error { return nil }

// Test 做一次官方协议握手（startupProbeStale / 手动探活复用）。
func (s *GodzillaShell) Test(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.runner.Test(ctx, s.target); err != nil {
		return &Error{Op: "test", Err: err.Error()}
	}
	return nil
}

// Exec 经官方 payload 在目标侧执行命令。timeout<=0 用 secret 里的超时；否则同时
// 作为目标 HTTP 超时与进程预算（附 JVM 启动/握手余量）。
func (s *GodzillaShell) Exec(ctx context.Context, cmd string, timeout time.Duration) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := s.target
	wait := 2*time.Duration(target.TimeoutSeconds*float64(time.Second)) + 20*time.Second
	if timeout > 0 {
		secs := timeout.Seconds()
		if secs < godzilla.MinTimeoutSeconds {
			secs = godzilla.MinTimeoutSeconds
		}
		if secs > godzilla.MaxTimeoutSeconds {
			secs = godzilla.MaxTimeoutSeconds
		}
		target.TimeoutSeconds = secs
		wait = timeout + 20*time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	stdout, err := s.runner.Exec(cctx, target, cmd)
	if err != nil {
		return "", "", &Error{Op: "exec", Err: err.Error()}
	}
	return stdout, "", nil
}

// ReadFile 经官方 payload 读取目标文件（大文件在 helper 内走 bigFileDownload 分块）。
func (s *GodzillaShell) ReadFile(ctx context.Context, path string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(path) == "" {
		return nil, &Error{Op: "read", Err: "path 不能为空"}
	}
	data, err := s.runner.ReadFile(ctx, s.target, path)
	if err != nil {
		return nil, &Error{Op: "read", Err: err.Error()}
	}
	return data, nil
}

// WriteFile 经官方 payload 写目标文件（大文件走 bigFileUpload 分块）。
func (s *GodzillaShell) WriteFile(ctx context.Context, path string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(path) == "" {
		return &Error{Op: "write", Err: "path 不能为空"}
	}
	if err := s.runner.WriteFile(ctx, s.target, path, data); err != nil {
		return &Error{Op: "write", Err: err.Error()}
	}
	return nil
}
