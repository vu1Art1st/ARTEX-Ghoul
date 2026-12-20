// B12（0.1.8 新特性重写，无源码）：受控解码（两轮 Judge 的第一轮）。
// 只对有界、可逆的编码做解码：base64/base32/hex/url/gzip/zlib（有界输出）；
// gpg/age 无内置 decoder → 固定 unavailable（转 ASK）；超时/密钥错误/产物歧义统一不假装验证。
// 解码只使用检测副本，绝不改写 Executor 原始参数。
package intercept

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// DecodeStatus 是一条解码结果的验证状态（供第二轮 Judge 使用）。
type DecodeStatus struct {
	Plain  string `json:"plain"`
	Status string `json:"status"` // verified | unavailable | failed
	Codec  string `json:"codec"`
	Source string `json:"source,omitempty"`
}

var controlledDecodeCandidateRe = regexp.MustCompile(`[A-Za-z0-9+/=_-]{8,}`)

// ControlledDecode 尝试对文本中的有界候选按受控 codec 解码；返回所有可验证结果（最多 8 条）。
func ControlledDecode(text string) []DecodeStatus {
	var out []DecodeStatus
	if len(text) > detectMaxDecodeBytes {
		text = text[:detectMaxDecodeBytes]
	}
	seen := map[string]bool{}
	add := func(plain, status, codec, src string) {
		if len(out) >= 8 || (plain == "" && status == "verified") {
			return
		}
		key := codec + "|" + plain + "|" + status
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, DecodeStatus{Plain: plain, Status: status, Codec: codec, Source: src})
	}
	// gpg/age：无内置解码器 → unavailable（不伪装成“解密成功”）。
	if regexp.MustCompile(`(?i)\b(gpg|gpg2|age)\b`).MatchString(text) || strings.Contains(text, "-----BEGIN PGP MESSAGE-----") {
		add("", "unavailable", "gpg/age", "")
	}
	// URL 编码：双向往返验证。
	if strings.Contains(text, "%") {
		if dec, err := url.QueryUnescape(text); err == nil && url.QueryEscape(dec) == text {
			add(dec, "verified", "url", "")
		} else if err == nil && dec != text {
			add(dec, "failed", "url", "")
		}
	}
	for i, cand := range controlledDecodeCandidateRe.FindAllString(text, 8) {
		if i >= 8 {
			break
		}
		// base64（Std/Raw/URL/RawURL）：decode→encode 一致才 verified；长度 <16 的短串易误判，只用于召回不声称验证。
		if len(strings.TrimRight(cand, "=")) < 16 {
			goto afterBase64
		}
		for _, enc := range []struct {
			name string
			enc  *base64.Encoding
		}{{"base64", base64.StdEncoding}, {"base64", base64.RawStdEncoding}, {"base64url", base64.URLEncoding}, {"base64url", base64.RawURLEncoding}} {
			b, err := enc.enc.DecodeString(cand)
			if err != nil || len(b) == 0 || len(b) > detectMaxDecodeBytes {
				continue
			}
			if decomp, ok := decodeCompressedVerified(b); ok {
				add(decomp, "verified", enc.name+"+gzip/zlib", cand)
				break
			}
			if isAsciiText(b) && enc.enc.EncodeToString(b) == cand {
				add(string(b), "verified", enc.name, cand)
				break
			}
		}
	afterBase64:
		// base32 往返。
		if len(strings.TrimRight(cand, "=")) >= 16 {
			if b, err := base32.StdEncoding.DecodeString(strings.ToUpper(cand)); err == nil && len(b) > 0 && len(b) <= detectMaxDecodeBytes {
				if isAsciiText(b) && base32.StdEncoding.EncodeToString(b) == strings.ToUpper(cand) {
					add(string(b), "verified", "base32", cand)
					continue
				}
			}
		}
		// hex 往返。
		if len(cand)%2 == 0 && regexp.MustCompile(`^(?i)[0-9a-f]+$`).MatchString(cand) {
			if b, err := hex.DecodeString(cand); err == nil && len(b) > 0 && isAsciiText(b) {
				add(string(b), "verified", "hex", cand)
			}
		}
	}
	if len(out) == 0 {
		add("", "failed", "", "")
	}
	return out
}

func decodeCompressedVerified(b []byte) (string, bool) {
	if len(b) < 2 {
		return "", false
	}
	var r io.Reader
	switch {
	case b[0] == 0x1f && b[1] == 0x8b:
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return "", false
		}
		defer zr.Close()
		r = zr
	case b[0] == 0x78:
		zr, err := zlib.NewReader(bytes.NewReader(b))
		if err != nil {
			return "", false
		}
		defer zr.Close()
		r = zr
	default:
		return "", false
	}
	out, err := io.ReadAll(io.LimitReader(r, detectMaxDecodeBytes+1))
	if err != nil || len(out) > detectMaxDecodeBytes {
		return "", false
	}
	return string(out), true
}

// isAsciiText 要求解码产物以可打印 ASCII/空白为主（防止随机字节被当作“解码成功”）。
func isAsciiText(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	good := 0
	for _, c := range b {
		if c == '\n' || c == '\r' || c == '\t' || (c >= 0x20 && c < 0x7f) {
			good++
		}
	}
	return good*10 >= len(b)*8
}
