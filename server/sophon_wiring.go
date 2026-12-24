package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/godzilla"
	"github.com/Autumn-27/artex/payloadfactory"
	actool "github.com/Autumn-27/norma/tool"
)

// wirePayloadArtifactHook connects Payload Factory deliverables to Ghoul's task
// artifact store. Only Shell/metadata/report are registered (never
// client-config.json). Registration is best-effort: when task artifacts are off
// or the path is outside the task dir, the tool reports a note and files remain
// in the task workspace.
func (s *Server) wirePayloadArtifactHook() {
	payloadArtifactHook = func(ctx context.Context, tc *actool.ToolContext, taskID int64, name, kind, path string) (int64, error) {
		if s == nil || s.m == nil || s.m.pg == nil {
			return 0, fmt.Errorf("PG 不可用")
		}
		if taskID <= 0 {
			return 0, fmt.Errorf("缺少任务上下文")
		}
		if !s.m.pg.GetBool(settingTaskArtifactsEnabled, false) {
			return 0, fmt.Errorf("task_artifacts 未开启")
		}
		if tc == nil || strings.TrimSpace(tc.WorkingDir) == "" {
			return 0, fmt.Errorf("缺少工作目录")
		}
		wd := filepath.Clean(tc.WorkingDir)
		taskRoot := filepath.Join(s.m.dir, "tasks", fmt.Sprintf("%d", taskID))
		taskRootAbs, err := filepath.Abs(taskRoot)
		if err != nil {
			return 0, err
		}
		wdAbs, err := filepath.Abs(wd)
		if err != nil {
			return 0, err
		}
		relToTask, err := filepath.Rel(taskRootAbs, wdAbs)
		if err != nil || relToTask == ".." || strings.HasPrefix(relToTask, ".."+string(filepath.Separator)) {
			return 0, fmt.Errorf("工作目录不在任务目录内")
		}
		relPath, err := filepath.Rel(wdAbs, path)
		if err != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
			return 0, fmt.Errorf("产物不在工作目录内")
		}
		a, err := s.RecordArtifact(taskID, 0, wdAbs, filepath.ToSlash(relPath), name, kind, "", "payload-factory 产物"+func() string {
			if strings.TrimSpace(relToTask) != "" && relToTask != "." {
				return "（run " + filepath.ToSlash(relToTask) + "）"
			}
			return ""
		}())
		if err != nil {
			return 0, err
		}
		if a == nil {
			return 0, fmt.Errorf("artifact 返回为空")
		}
		return a.ID, nil
	}
}

// taskIDFromContext is a tiny helper kept for hook wiring/tests.
func taskIDFromContext(ctx context.Context) int64 {
	ri := agent.RunInfoFrom(ctx)
	return ri.TaskID
}

// yamlInterceptExecTools are the execution-class YAML tools that must also enter
// the intercept rule system so user rules can gate them like Bash. Read-only
// YAML tools stay out of the default intercept set.
var yamlInterceptExecTools = []string{"exec", "execute-python-script", "install-python-package"}

// ensureYAMLInterceptTools appends the execution-class YAML tool names to the
// interceptor's enabled-tool set (idempotent). It runs at startup when YAML tools
// are enabled and after the settings toggle switches them on; when YAML tools are
// off it does nothing, so the enabled list is untouched in the default state.
func (s *Server) ensureYAMLInterceptTools() {
	if s == nil || s.m == nil || s.m.interceptor == nil || !s.yamlToolsEnabled() {
		return
	}
	enabled, err := s.m.interceptor.GetEnabledTools()
	if err != nil {
		return
	}
	seen := make(map[string]bool, len(enabled))
	for _, n := range enabled {
		seen[n] = true
	}
	changed := false
	for _, n := range yamlInterceptExecTools {
		if !seen[n] {
			enabled = append(enabled, n)
			seen[n] = true
			changed = true
		}
	}
	if changed {
		_ = s.m.interceptor.SetEnabledTools(enabled)
	}
}

// wirePayloadGodzillaGenerator bridges Payload Factory's Godzilla family to the
// official gsl5.jar generator. The Bridge is cheap to construct and caches its
// compiled Java helper internally, so a fresh Bridge per call respects settings
// changes (JAR path / JDK17 dir / TLS default) without stale config.
func (s *Server) wirePayloadGodzillaGenerator() {
	payloadGodzillaGenerator = func(ctx context.Context, req payloadfactory.GodzillaGenerateRequest) (payloadfactory.GodzillaGenerateResult, error) {
		cfg := godzilla.DefaultConfig(s.dataDir)
		cfg.JarPath = s.godzillaJarPath()
		cfg.JDK17Dir = s.jdk17Dir()
		cfg.TLSVerifyDefault = s.godzillaTLSVerify()
		b := godzilla.New(cfg)
		res, err := b.Generate(ctx, godzilla.GenerateRequest{
			Container: req.Container, Password: req.Password, SecretKey: req.SecretKey,
			Payload: req.Payload, Cryptor: req.Cryptor, Encoding: req.Encoding, OutputName: req.OutputName,
		})
		if err != nil {
			var ge *godzilla.Error
			if errors.As(err, &ge) && ge != nil {
				return payloadfactory.GodzillaGenerateResult{}, &payloadfactory.Error{Code: ge.Code, Phase: ge.Phase, Message: ge.Message, Supported: ge.Supported}
			}
			return payloadfactory.GodzillaGenerateResult{}, &payloadfactory.Error{Code: "generator_failed", Phase: "generate", Message: "Godzilla 生成失败（详情已脱敏）"}
		}
		content := res.Content
		if len(content) == 0 && strings.TrimSpace(res.ContentBase64) != "" {
			if decoded, dErr := base64.StdEncoding.DecodeString(res.ContentBase64); dErr == nil {
				content = decoded
			}
		}
		if len(content) == 0 {
			return payloadfactory.GodzillaGenerateResult{}, &payloadfactory.Error{Code: "generator_failed", Phase: "generate", Message: "Godzilla 生成器返回空内容"}
		}
		return payloadfactory.GodzillaGenerateResult{
			Content: content, Payload: res.Payload, Cryptor: res.Cryptor, KeyFingerprint: res.KeyFingerprint,
			Version: res.Version, JARPath: res.JARPath, JARSHA256: res.JARSHA256,
		}, nil
	}
}
