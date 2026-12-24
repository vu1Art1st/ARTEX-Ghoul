// webshell_payload.go exposes the native payload_factory agent tool: the agent
// entry point for the Payload Factory (Godzilla + suo5 deliverable bundles).
//
// The tool is gated by GHOUL_WEBSHELL_ENABLED (master webshell switch) AND
// GHOUL_WEBSHELL_PAYLOAD_FACTORY; when either is off no tool is returned at all.
// Bundles are written under the caller workspace (ToolContext.WorkingDir, falling
// back to dataDir), files are 0600 inside a 0700 directory, and plaintext
// credentials are hidden from tool output unless include_plaintext_secrets is
// requested AND the server-side plaintext switch is explicitly enabled.
//
// The Godzilla family delegates generation through payloadGodzillaGenerator (a
// lead-wired bridge to the godzilla package) and the suo5 family copies the
// pinned MIT templates directly, so suo5 bundles work without Java or the JAR.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/payloadfactory"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

const payloadFactoryToolName = "payload_factory"

// payloadGodzillaGenerator bridges the Godzilla family to the Godzilla package.
// It is nil until wired; when nil, Godzilla requests fail with a structured
// missing_dependency error while suo5 requests keep working.
//
// Wiring (lead): assign in server initialisation, for example an adapter around
// s.godzillaBridge().Generate that maps *godzilla.Error to *payloadfactory.Error
// (or returns it directly; payloadfactory wraps unknown errors).
//
// var payloadGodzillaGenerator func(ctx context.Context, req payloadfactory.GodzillaGenerateRequest) (payloadfactory.GodzillaGenerateResult, error)
var payloadGodzillaGenerator func(ctx context.Context, req payloadfactory.GodzillaGenerateRequest) (payloadfactory.GodzillaGenerateResult, error)

// payloadArtifactHook registers one generated deliverable through the host
// artifact layer. The tool calls it only for the shell file, metadata.json and
// report.md (never for client-config.json). When nil, registration is skipped and
// a note is added to the result; the files still stay in the task workspace.
//
// Wiring (lead): payloadArtifactHook = func(ctx, tc, taskID, name, kind, path) (int64, error) { ... RecordArtifact ... }
var payloadArtifactHook func(ctx context.Context, tc *actool.ToolContext, taskID int64, name, kind, path string) (int64, error)

// agentPayloadTools returns the payload_factory tool for hostTools(), or nil when
// the feature is disabled (webshell master switch or payload factory switch off).
func (s *Server) agentPayloadTools() []actool.CoreTool {
	if s == nil || !s.payloadFactoryEnabled() || !s.webShellEnabled() {
		return nil
	}
	return []actool.CoreTool{s.payloadFactoryTool()}
}

// payloadToolBindings maps the payload tool to the agent roles that may call it.
func (s *Server) payloadToolBindings() map[string][]string {
	return map[string][]string{
		payloadFactoryToolName: {"worker", "planner", "mainagent", "auto"},
	}
}

// seedPayloadTools seeds payload_factory into the tools table and returns the
// tool plus its default bindings. It is safe when the feature is disabled
// (ok=false, nil tool) or when no database is attached (tool is still returned so
// the caller can seed later; nothing is written). First-insert-only seeding, like
// the other host tools, so operator edits in the tools table are preserved.
func (s *Server) seedPayloadTools(ctx context.Context) (actool.CoreTool, map[string][]string, bool) {
	if ctx != nil && ctx.Err() != nil {
		return nil, nil, false
	}
	tools := s.agentPayloadTools()
	if len(tools) == 0 {
		return nil, nil, false
	}
	tool := tools[0]
	bindings := s.payloadToolBindings()
	if len(bindings[tool.Name()]) == 0 {
		bindings = map[string][]string{tool.Name(): {"worker"}}
	}
	if pg := s.pgOrNil(); pg != nil {
		schema, err := json.Marshal(tool.InputSchema())
		if err != nil {
			log.Printf("[payload-factory] marshal schema for %s failed: %v", tool.Name(), err)
		} else {
			rawBindings, _ := json.Marshal(bindings[tool.Name()])
			if seedErr := pg.SeedTool(tool.Name(), tool.Description(), schema, rawBindings); seedErr != nil {
				log.Printf("[tools] seed %s 失败: %v", tool.Name(), seedErr)
			}
		}
	}
	return tool, bindings, true
}

// payloadFactoryTool builds the payload_factory CoreTool. Generation writes
// artifacts into the workspace, so the tool asks the user for approval and is
// not marked read-only.
func (s *Server) payloadFactoryTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: payloadFactoryToolName,
		Description: "【Payload Factory】生成 WebShell/隧道服务端交付物包（不连接目标、不上传、不伪造验证结果）。" +
			"family=suo5：拷贝固定版本的 suo5 服务端模板（jsp/aspx/php/js）；family=godzilla：调用官方生成器生成 Godzilla Shell（jsp/jspx/aspx/ashx/php/asp，需服务端启用 Godzilla bridge + gsl5.jar）。" +
			"产物写入工作区 artifacts/payload-factory/<id>/（目录 0700、文件 0600）：Shell 文件、client-config.json（含实际凭据，仅服务端/操作者可见）、verify.py（仅 HTTP GET 可达性检查，不验证协议）、start_tunnel.py、request.http（参数化参考模板，非上传包）、metadata.json、report.md。" +
			"默认不把明文 password/secret_key 返回给 Agent；仅当 include_plaintext_secrets=true 且服务端开启明文开关时才返回凭据。" +
			"需要人工审批。本工具不替代 generate_webshell（自研加密马）。",
		Schema: objSchema(map[string]any{
			"family": map[string]any{
				"type":        "string",
				"enum":        []string{payloadfactory.FamilyGodzilla, payloadfactory.FamilySuo5},
				"description": "交付物家族：godzilla 或 suo5",
			},
			"container": map[string]any{
				"type":        "string",
				"enum":        []string{"jsp", "jspx", "aspx", "ashx", "php", "asp", "js"},
				"description": "Shell 文件类型。godzilla: jsp/jspx/aspx/ashx/php/asp；suo5: jsp/aspx/php/js",
			},
			"password":                  strParam("Godzilla 必填：连接密码/请求参数名；suo5 可选：本地 SOCKS5 认证口令（留空自动生成强随机值，用户名固定 ghoul）"),
			"secret_key":                strParam("Godzilla 可选通信密钥（留空自动生成 16 字节随机 hex）；suo5 不使用"),
			"payload":                   strParam("Godzilla 可选 payload（默认按 container：JavaDynamicPayload/CSharpDynamicPayload/PhpDynamicPayload/AspDynamicPayload）；suo5 不可传"),
			"cryptor":                   strParam("Godzilla 可选加密器（如 JavaAesBase64、CSharpEvalAesBase64、PhpXor、AspXorBase64 或 gsl5 规范名 JAVA_AES_BASE64 等；默认按 container 选择）；suo5 不可传"),
			"encoding":                  strParam("Godzilla 可选字符集（默认 UTF-8）；suo5 忽略"),
			"target_url":                strParam("可选：上传后 Shell 的完整 http/https URL（用于预填 verify/start_tunnel 与 metadata）"),
			"port":                      map[string]any{"type": "integer", "minimum": 1024, "maximum": 65535, "description": "suo5 本地 SOCKS5 监听端口（默认 1111，仅绑定 127.0.0.1）"},
			"output_name":               strParam("可选：Shell 文件名（仅安全文件名，禁止路径分隔符/..；缺扩展名时自动追加）"),
			"include_plaintext_secrets": map[string]any{"type": "boolean", "description": "可选：请求在工具结果中返回明文凭据（仅当服务端也开启明文开关时生效；默认 false）"},
		}, "family", "container"),
		ReadOnly: func(json.RawMessage) bool { return false },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.AskUser("payload_factory 将在工作区生成 webshell/隧道交付物并写入产物文件（含 0600 凭据配置），确认执行？")
		},
		Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			if ctx == nil {
				ctx = context.Background()
			}
			var in struct {
				Family                  string `json:"family"`
				Container               string `json:"container"`
				Password                string `json:"password"`
				SecretKey               string `json:"secret_key"`
				Payload                 string `json:"payload"`
				Cryptor                 string `json:"cryptor"`
				Encoding                string `json:"encoding"`
				TargetURL               string `json:"target_url"`
				Port                    int    `json:"port"`
				OutputName              string `json:"output_name"`
				IncludePlaintextSecrets bool   `json:"include_plaintext_secrets"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return payloadErrorResult(&payloadfactory.Error{
					Code: payloadfactory.CodeInvalidOptions, Phase: "validate", Message: "参数解析失败: " + err.Error(),
				}), nil
			}

			workspace := ""
			if tc != nil {
				workspace = strings.TrimSpace(tc.WorkingDir)
			}
			if workspace == "" {
				workspace = strings.TrimSpace(s.dataDir)
			}
			if workspace == "" {
				return payloadErrorResult(&payloadfactory.Error{
					Code: payloadfactory.CodeInvalidOptions, Phase: "validate",
					Message: "无法确定产物工作区：ToolContext.WorkingDir 与服务端 dataDir 均为空",
				}), nil
			}

			family := strings.ToLower(strings.TrimSpace(in.Family))
			if family == payloadfactory.FamilyGodzilla {
				if !s.godzillaEnabled() {
					return payloadErrorResult(&payloadfactory.Error{
						Code: payloadfactory.CodeMissingDependency, Phase: "configure",
						Message: "Godzilla 家族未启用：需要开启 GHOUL_WEBSHELL_GODZILLA 并配置 JDK17 与 gsl5.jar；suo5 家族不受影响",
					}), nil
				}
				// Call-time injection so the hook reflects the lead-wired generator and
				// tests can exercise the package seam.
				payloadfactory.GodzillaGenerateHook = payloadGodzillaGenerator
			}

			templateDir := payloadfactory.FindSuo5TemplateDir(s.suo5PayloadsDir(), s.dataDir)
			opts := payloadfactory.Options{Workspace: workspace, TemplateDir: templateDir}
			req := payloadfactory.Request{
				Family:                  in.Family,
				Container:               in.Container,
				Password:                in.Password,
				SecretKey:               in.SecretKey,
				Payload:                 in.Payload,
				Cryptor:                 in.Cryptor,
				Encoding:                in.Encoding,
				TargetURL:               in.TargetURL,
				LocalPort:               in.Port,
				OutputName:              in.OutputName,
				IncludePlaintextSecrets: in.IncludePlaintextSecrets && s.payloadPlaintextSecrets(),
				MaxBytes:                s.payloadMaxBytes(),
			}

			res, err := payloadfactory.Generate(ctx, opts, req)
			if err != nil {
				return payloadErrorResult(err), nil
			}

			// Register only the shareable deliverables (Shell, metadata, report). The
			// client-config.json holds real credentials and is never registered.
			if payloadArtifactHook == nil {
				res.ArtifactRegistrationNote = "artifact registration hook not wired; generated files remain in the workspace only"
			} else if taskID := agent.RunInfoFrom(ctx).TaskID; taskID <= 0 {
				res.ArtifactRegistrationNote = "no task context; generated files remain in the workspace and were not registered as artifacts"
			} else {
				type artifactSpec struct {
					name string
					kind string
					path string
				}
				specs := []artifactSpec{
					{name: res.ShellFile, kind: "webshell", path: res.ShellPath},
					{name: payloadfactory.MetadataFile, kind: "metadata", path: res.MetadataPath},
					{name: payloadfactory.ReportFile, kind: "report", path: res.ReportPath},
				}
				var failures []string
				for _, spec := range specs {
					id, regErr := payloadArtifactHook(ctx, tc, taskID, spec.name, spec.kind, spec.path)
					if regErr != nil {
						failures = append(failures, spec.name+": "+regErr.Error())
						continue
					}
					if id > 0 {
						res.RegisteredArtifacts = append(res.RegisteredArtifacts, id)
					}
				}
				if len(failures) > 0 {
					res.ArtifactRegistrationNote = "some artifacts were not registered (" + strings.Join(failures, "; ") + "); the generated files remain in the workspace"
				}
			}
			return jsonResult(res)
		},
	})
}

// payloadErrorResult formats errors from the payload factory as JSON so callers
// (and tests) can read the structured code/phase without parsing prose. Messages
// are secret-free: payloadfactory redacts credentials before returning errors.
func payloadErrorResult(err error) actool.Result {
	if err == nil {
		return actool.Errorf(`{"ok":false,"error":{"code":"error","message":"unknown error"}}`)
	}
	var pe *payloadfactory.Error
	if errors.As(err, &pe) {
		if raw, mErr := json.Marshal(map[string]any{"ok": false, "error": pe}); mErr == nil {
			return actool.Errorf(string(raw))
		}
	}
	if raw, mErr := json.Marshal(map[string]any{
		"ok":    false,
		"error": map[string]any{"code": "error", "message": err.Error()},
	}); mErr == nil {
		return actool.Errorf(string(raw))
	}
	return actool.Errorf(err.Error())
}
