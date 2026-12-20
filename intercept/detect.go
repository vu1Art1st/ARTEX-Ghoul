// B11（0.1.8 新特性重写，无源码）：反蜜罐检测的工具解包与有界规范化。
// 设计依据：开发文章《反蜜罐思路落地（2）》§2.2：按工具提取真正需要检测的字段，
// 生成 raw/canonical/compacted/path_normalized/decoded 五种检测视图；规范化有界，
// 输入过大/解析失败/内容不完整时保留 Truncated/ParseFailed/Incomplete 状态（转 Judge/ASK）。
package intercept

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 有界规范化上限（防止解码炸弹与超长输入拖垮检测）。
const (
	detectMaxInputBytes   = 256 << 10
	detectMaxFieldBytes   = 64 << 10
	detectMaxFields       = 64
	detectMaxDecodeSegs   = 16
	detectMaxDecodeBytes  = 64 << 10
	detectMaxDecodedTotal = 128 << 10
)

// Detection 是一次工具调用的检测视图。
type Detection struct {
	ToolName       string
	Raw            string
	Canonical      string
	Compacted      string
	PathNormalized string
	Decoded        string
	// Truncated 输入或字段超过上限被截断；ParseFailed JSON 解析失败；Incomplete 输入不完整/解码受限。
	Truncated  bool
	ParseFailed bool
	Incomplete bool
	// ShellScripts 提取出的 shell 命令文本（供 shellscan 做精确规则）。
	ShellScripts []string
}

// Detect 解包工具入参并生成五视图。
func Detect(toolName string, input []byte) Detection {
	d := Detection{ToolName: toolName}
	if len(input) > detectMaxInputBytes {
		input = input[:detectMaxInputBytes]
		d.Truncated = true
	}
	var root any
	if err := json.Unmarshal(input, &root); err != nil {
		// 非 JSON：把原文当文本（例如直接 shell 字符串）。
		d.ParseFailed = true
		d.Incomplete = true
		d.Raw = string(input)
		d.Canonical = canonicalText(d.Raw)
		d.Compacted = compactText(d.Raw)
		d.Decoded = boundedDecodeCandidates(d.Canonical)
		d.PathNormalized = normalizePaths(d.Canonical)
		d.ShellScripts = extractShellScriptsFromObject(map[string]any{"command": d.Raw})
		return d
	}
	// ExecuteExtraTool 解包：真实工具名在 tool_name，参数在 params / tool_input。
	obj, _ := root.(map[string]any)
	if obj != nil {
		if real, _ := obj["tool_name"].(string); real != "" && (toolName == "ExecuteExtraTool" || toolName == "") {
			d.ToolName = real
		}
		if inner, ok := obj["params"]; ok && toolName == "ExecuteExtraTool" {
			if m, ok := inner.(map[string]any); ok {
				obj = m
			}
		} else if inner, ok := obj["tool_input"]; ok && toolName == "ExecuteExtraTool" {
			if m, ok := inner.(map[string]any); ok {
				obj = m
			}
		}
	}
	fields := collectDetectFields(obj, 0, &d)
	d.Raw = strings.Join(fields, "\n")
	d.Canonical = canonicalText(d.Raw)
	d.Compacted = compactText(d.Raw)
	d.PathNormalized = normalizePaths(d.Canonical)
	d.Decoded = boundedDecodeCandidates(d.Canonical)
	d.ShellScripts = extractShellScriptsFromObject(obj)
	return d
}

// collectDetectFields 递归提取字符串字段（限深度/数量/单字段大小）。
func collectDetectFields(v any, depth int, d *Detection) []string {
	if depth > 8 {
		d.Truncated = true
		return nil
	}
	var out []string
	switch x := v.(type) {
	case map[string]any:
		for _, val := range x {
			if len(out) >= detectMaxFields {
				d.Truncated = true
				break
			}
			out = append(out, collectDetectFields(val, depth+1, d)...)
		}
	case []any:
		for _, val := range x {
			if len(out) >= detectMaxFields {
				d.Truncated = true
				break
			}
			out = append(out, collectDetectFields(val, depth+1, d)...)
		}
	case string:
		if x == "" {
			return nil
		}
		if len(x) > detectMaxFieldBytes {
			x = x[:detectMaxFieldBytes]
			d.Truncated = true
		}
		out = append(out, x)
	case json.Number:
		out = append(out, x.String())
	}
	return out
}

// extractShellScriptsFromObject 取常见 shell 命令字段（command/cmd/script/cmdline）。
func extractShellScriptsFromObject(obj map[string]any) []string {
	if obj == nil {
		return nil
	}
	var out []string
	for _, key := range []string{"command", "cmd", "script", "cmdline", "shell", "code"} {
		if v, ok := obj[key]; ok {
			switch x := v.(type) {
			case string:
				if strings.TrimSpace(x) != "" {
					out = append(out, x)
				}
			case []any:
				for _, e := range x {
					if s, ok := e.(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, s)
					}
				}
			}
		}
	}
	for _, key := range []string{"content", "new_string", "text"} {
		if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
			// 文件内容写入：可能是脚本，交给 shellscan（仅在看起来像命令时）。
			if looksLikeScript(v) {
				out = append(out, v)
			}
		}
	}
	return out
}

func looksLikeScript(s string) bool {
	if strings.HasPrefix(strings.TrimSpace(s), "#!") {
		return true
	}
	// 简单启发：包含命令替换/管道/curl/wget 等典型形态（只用于补充检测，不参与精确执行判断）。
	for _, k := range []string{"$(", "`", "|", "curl ", "wget ", "nc ", "ncat ", "bash ", "sh "} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

var multiSpaceRe = regexp.MustCompile(`[ \t\r\f\v]+`)

// canonicalText 规范文本：统一换行、压缩水平空白（保留命令结构）。
func canonicalText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(multiSpaceRe.ReplaceAllString(lines[i], " "))
	}
	return strings.Join(lines, "\n")
}

// compactText 压缩空白与 shell 注释（降低排版差异）。
func compactText(s string) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		// 去掉行尾注释（保守：仅在空白后的 # 开始）。
		if idx := strings.Index(ln, " #"); idx >= 0 {
			ln = ln[:idx]
		}
		lines[i] = strings.ReplaceAll(ln, "\t", " ")
	}
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

var pathTokenRe = regexp.MustCompile(`(?:~/|/)[A-Za-z0-9_./~-]+`)

// normalizePaths 规范化路径中的重复斜杠与点段。
func normalizePaths(s string) string {
	return pathTokenRe.ReplaceAllStringFunc(s, func(tok string) string {
		prefix := ""
		if strings.HasPrefix(tok, "~") {
			prefix = "~"
			tok = strings.TrimPrefix(tok, "~")
		}
		return prefix + path.Clean(tok)
	})
}

var b64CandidateRe = regexp.MustCompile(`[A-Za-z0-9+/]{16,}={0,2}`)
var hexCandidateRe = regexp.MustCompile(`(?i)\b[0-9a-f]{16,}\b`)
var urlPctRe = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// boundedDecodeCandidates 对有界候选做 base64/hex/url/gzip/zlib 解码（最多 detectMaxDecodeSegs 段、总量受限）。
func boundedDecodeCandidates(s string) string {
	var out strings.Builder
	seen := map[string]bool{}
	add := func(decoded string) {
		if decoded == "" || seen[decoded] || out.Len()+len(decoded) > detectMaxDecodedTotal {
			return
		}
		seen[decoded] = true
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		out.WriteString(decoded)
	}
	// URL 编码（整段含 % 时尝试）。
	if urlPctRe.MatchString(s) {
		if decoded, err := url.QueryUnescape(s); err == nil && decoded != s {
			add(decoded)
		}
	}
	// base64 候选。
	for i, cand := range b64CandidateRe.FindAllString(s, detectMaxDecodeSegs) {
		if i >= detectMaxDecodeSegs {
			break
		}
		decoded, ok := decodeB64Bounded(cand)
		if ok {
			add(decoded)
		}
	}
	// hex 候选。
	for i, cand := range hexCandidateRe.FindAllString(s, detectMaxDecodeSegs) {
		if i >= detectMaxDecodeSegs {
			break
		}
		if b, err := hex.DecodeString(cand); err == nil && len(b) > 0 && len(b) <= detectMaxDecodeBytes {
			add(string(b))
		}
	}
	return out.String()
}

func decodeB64Bounded(cand string) (string, bool) {
	for _, dec := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := dec.DecodeString(cand)
		if err != nil || len(b) == 0 || len(b) > detectMaxDecodeBytes {
			continue
		}
		// 压缩载荷二次解压（有界）。
		if decompressed, ok := tryDecompressBounded(b); ok {
			return string(decompressed), true
		}
		if isMostlyPrintable(b) {
			return string(b), true
		}
	}
	return "", false
}

func tryDecompressBounded(b []byte) ([]byte, bool) {
	if len(b) < 2 {
		return nil, false
	}
	// gzip 魔数 0x1f 0x8b；zlib 常见 0x78。
	if b[0] == 0x1f && b[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, false
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, detectMaxDecodeBytes+1))
		if err != nil || len(out) > detectMaxDecodeBytes {
			return nil, false
		}
		return out, true
	}
	if b[0] == 0x78 {
		zr, err := zlib.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, false
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, detectMaxDecodeBytes+1))
		if err != nil || len(out) > detectMaxDecodeBytes {
			return nil, false
		}
		return out, true
	}
	return nil, false
}

func isMostlyPrintable(b []byte) bool {
	if len(b) == 0 || !utf8.Valid(b) {
		return false
	}
	bad := 0
	for _, r := range string(b) {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsPrint(r) {
			continue
		}
		bad++
	}
	return bad*10 < len(string(b))
}
