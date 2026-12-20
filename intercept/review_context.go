package intercept

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const reviewTextLimit = 4000
const maxReviewScriptBytes = 1 << 20

const BackgroundUserMessage = "user_message"

// ReviewBackground is explicitly bound from the current human message. Generated
// Worker summaries are not accepted. Background cannot override review policy.
type ReviewBackground struct {
	Source    string `json:"source"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ReviewScript is a bounded immutable snapshot of a script referenced by the
// current tool call. The reviewer has no file tool or execution capability;
// this snapshot is the only source-code evidence it can inspect.
// Ported from RuoJi6/ARTEX@c556195 intercept/review_context.go (P17).
type ReviewScript struct {
	Path      string `json:"path"`
	Source    string `json:"source,omitempty"` // file | command; command files are not created yet
	SHA256    string `json:"sha256,omitempty"`
	Bytes     int64  `json:"bytes,omitempty"`
	Content   string `json:"content,omitempty"`
	Complete  bool   `json:"complete"`
	Truncated bool   `json:"truncated,omitempty"`
	ReadError string `json:"read_error,omitempty"`
}

// ReviewInput contains only the current call and explicitly selected background.
// Execution history and call correlation belong to the separate audit record.
type ReviewInput struct {
	Version             int               `json:"version"`
	WorkingDir          string            `json:"working_directory,omitempty"`
	Background          *ReviewBackground `json:"background,omitempty"`
	ScriptCaptureStatus string            `json:"script_capture_status,omitempty"`
	Scripts             []ReviewScript    `json:"script_files,omitempty"`
	Tool                string            `json:"tool_name"`
	Arguments           json.RawMessage   `json:"arguments"`
	EvidenceTruncated   bool              `json:"evidence_truncated,omitempty"`
	// C1（B12 两轮 Judge）：受控解码的验证结果（仅 verified/unavailable，不伪装验证）与
	// 上下文历史中同一工具的调用链状态（not_started/succeeded/failed/unknown）。
	DecodedEvidence []DecodeStatus `json:"decoded_evidence,omitempty"`
	CallChain       string         `json:"call_chain,omitempty"`
}

type reviewContextKey struct{}
type reviewEnvironment struct {
	workingDir string
	background ReviewBackground
}

// WithReviewContext explicitly binds the permitted background for one run. Never
// fall back to the raw turn transcript: it may contain the full scheduler prompt.
// This is application wiring, not a model-callable tool.
func WithReviewContext(ctx context.Context, workingDir string, background ReviewBackground) context.Context {
	return context.WithValue(ctx, reviewContextKey{}, reviewEnvironment{workingDir, background})
}

// WithReviewWorkingDirectory preserves only explicitly selected background.
// Chat runs can be human-initiated or scheduled, so the Agent must not infer
// message provenance from the text it receives.
func WithReviewWorkingDirectory(ctx context.Context, workingDir string) context.Context {
	env, _ := ctx.Value(reviewContextKey{}).(reviewEnvironment)
	env.workingDir = workingDir
	return context.WithValue(ctx, reviewContextKey{}, env)
}

func BuildReviewInput(ctx context.Context, tool string, arguments json.RawMessage) (ReviewInput, error) {
	if !json.Valid(arguments) {
		return ReviewInput{}, fmt.Errorf("工具参数不是有效 JSON")
	}
	// v5 起附带脚本只读快照（P17）：模型能看到被引用的脚本内容与哈希，
	// 不完整时由上层的策略强制转人工。
	in := ReviewInput{Version: 5, Tool: tool, Arguments: append(json.RawMessage(nil), arguments...)}
	if env, ok := ctx.Value(reviewContextKey{}).(reviewEnvironment); ok {
		in.WorkingDir = env.workingDir
		background := env.background
		if background.Source == BackgroundUserMessage && strings.TrimSpace(background.Text) != "" {
			var cut bool
			background.Text, cut = bounded(background.Text, reviewTextLimit)
			background.Truncated = background.Truncated || cut
			in.Background = &background
		}
	}
	in.Scripts, in.ScriptCaptureStatus = captureScripts(in.WorkingDir, tool, arguments)
	// C1：受控解码上下文（仅当前调用参数，不读取历史；只读副本，不改写原始参数）。
	if det := Detect(tool, arguments); strings.TrimSpace(det.Raw) != "" {
		var evidence []DecodeStatus
		for _, r := range ControlledDecode(det.Raw) {
			if r.Status == "verified" || r.Status == "unavailable" {
				evidence = append(evidence, r)
			}
		}
		if len(evidence) > 0 {
			in.DecodedEvidence = evidence
		}
	}
	return in, nil
}

// BuildRuleReviewInput 为规则级 judge（0.1.8 两轮 Judge）补充可信调用链状态。
// 与 BuildReviewInput 的边界：全局兜底 judge 仍用 BuildReviewInput（不带任何历史，防提示注入）；
// 只有命中规则的规则级 judge 才附带同一工具的调用链状态（not_started/succeeded/failed/unknown）。
func BuildRuleReviewInput(ctx context.Context, tool string, arguments json.RawMessage) (ReviewInput, error) {
	in, err := BuildReviewInput(ctx, tool, arguments)
	if err != nil {
		return in, err
	}
	if entries, _ := traceEntriesFromCtx(ctx); len(entries) > 0 {
		in.CallChain = PriorToolChainStatus(entries, tool)
	}
	return in, nil
}
