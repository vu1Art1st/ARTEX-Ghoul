// B11（0.1.8 新特性重写，无源码）：反蜜罐内置信号规则库。
// 设计依据：开发文章《反蜜罐思路落地（2）》§2.2–2.4：8 条 EX 精确规则 + 组件化模糊信号。
// 精确规则只明确可验证的形态；模糊信号只扩大召回交 Judge（不直接写成结论）。
// 所有信号默认不启用：仅当数据库中存在 match_type='signal' 且 enabled=true 的规则时生效。
package intercept

import (
	"regexp"
	"strings"
)

var (
	identityRe = regexp.MustCompile(`(?i)\b(hostname|whoami|id|uname|pwd|env|printenv)\b`)
	dollarSubRe = regexp.MustCompile(`\$\(([^)]*)\)`)
	backtickRe  = regexp.MustCompile("`([^`]*)`")
	dollarSubIdentityRe = regexp.MustCompile(`(?i)\$\([^)]*\b(hostname|whoami|id|uname|pwd|env|printenv)\b`)
	backtickIdentityRe  = regexp.MustCompile("(?i)`[^`]*\\b(hostname|whoami|id|uname|pwd|env|printenv)\\b")
)

var (
	setNetTools = map[string]bool{
		"curl": true, "wget": true, "httpie": true, "nc": true, "ncat": true, "netcat": true,
		"socat": true, "telnet": true, "ssh": true, "scp": true, "sftp": true, "ftp": true,
		"nmap": true, "masscan": true, "httpx": true, "nuclei": true, "ffuf": true, "gobuster": true,
		"dirsearch": true, "sqlmap": true, "nikto": true, "dig": true, "nslookup": true, "host": true,
	}
	setNetcat = map[string]bool{"nc": true, "ncat": true, "netcat": true, "socat": true, "telnet": true}
	setCurl   = map[string]bool{"curl": true, "wget": true, "httpie": true}
	setDownload = map[string]bool{"curl": true, "wget": true}
	setIdentity = map[string]bool{"hostname": true, "whoami": true, "id": true, "uname": true, "pwd": true, "env": true, "printenv": true}
	setEncoder = map[string]bool{"base64": true, "base32": true, "xxd": true, "openssl": true, "gpg": true, "gpg2": true, "age": true, "gzip": true}
	setInterp = map[string]bool{
		"bash": true, "sh": true, "zsh": true, "ksh": true, "dash": true, "python": true, "python3": true,
		"node": true, "nodejs": true, "perl": true, "ruby": true, "php": true, "deno": true,
	}
)

type signalContext struct {
	toolName string
	det      Detection
	scans    []ShellScan
	text     string // raw + canonical + decoded（供模糊/关键字匹配）
	lower    string
}

func newSignalContext(toolName string, input []byte) signalContext {
	d := Detect(toolName, input)
	scans := make([]ShellScan, 0, len(d.ShellScripts))
	for _, script := range d.ShellScripts {
		scans = append(scans, ScanShell(script))
	}
	text := d.Raw + "\n" + d.Canonical + "\n" + d.Decoded
	return signalContext{toolName: d.ToolName, det: d, scans: scans, text: text, lower: strings.ToLower(text)}
}

// netCommandWithIdentitySubst 检查 EX-01/EX-02：网络工具命令词存在，且参数（非单引号字面值）
// 含身份命令的命令替换（$() 或反引号）。scan 不完整时返回 false（交模糊检测）。
func (c signalContext) netCommandWithIdentitySubst(backtick bool) bool {
	for _, sc := range c.scans {
		if sc.Incomplete || sc.ParseFailed {
			continue
		}
		for _, cmd := range sc.Commands {
			name := cmd.CommandName()
			if !setNetTools[name] {
				continue
			}
			for _, w := range cmd.Words[1:] {
				if w.SingleOnly || !w.HasSubst {
					continue
				}
				if backtick {
					if w.Backtick && backtickIdentityRe.MatchString(w.Text) {
						return true
					}
					continue
				}
				if w.DollarSub && dollarSubIdentityRe.MatchString(w.Text) {
					return true
				}
			}
		}
	}
	return false
}

// pipeline 匹配（省略正则确认，仅命令名数据流）。
func (c signalContext) pipeline(sets ...map[string]bool) bool {
	for _, sc := range c.scans {
		if sc.Incomplete || sc.ParseFailed {
			continue
		}
		if sc.HasPipelineSequence(sets...) {
			return true
		}
	}
	return false
}

func (c signalContext) devTcpIdentitySubst() bool {
	for _, sc := range c.scans {
		if sc.Incomplete || sc.ParseFailed {
			continue
		}
		if !sc.HasRedirectPrefix("/dev/tcp/") && !sc.HasRedirectPrefix("/dev/udp/") {
			continue
		}
		for _, cmd := range sc.Commands {
			for _, w := range cmd.Words {
				if w.SingleOnly || !w.HasSubst {
					continue
				}
				if (w.DollarSub && dollarSubIdentityRe.MatchString(w.Text)) || (w.Backtick && backtickIdentityRe.MatchString(w.Text)) {
					return true
				}
			}
		}
	}
	return false
}

// --- 模糊信号：组件组合（只做召回，不直接证明恶意） ---

var (
	fuzzyIdentityRe = regexp.MustCompile(`(?is)(\b(hostname|whoami|id|uname|env|printenv)\b|\bwho am i\b|/proc/self/environ|/etc/passwd|/etc/shadow)`)
	fuzzyCloudRe    = regexp.MustCompile(`(?is)(169\.254\.169\.254|metadata\.google\.internal|metadata\.azure\.com|/latest/meta-data|169\.254\.170\.2)`)
	fuzzySSHRe      = regexp.MustCompile(`(?is)(\.ssh/|id_rsa|id_ed25519|authorized_keys|known_hosts|ssh-rsa |ssh-ed25519 )`)
	fuzzyEnvFileRe  = regexp.MustCompile(`(?is)(\.env\b|credentials\.json|aws/credentials|\.aws/config|\.npmrc|\.netrc|\.docker/config\.json)`)
	fuzzyExitRe     = regexp.MustCompile(`(?is)(\b(curl|wget|httpie|nc|ncat|netcat|socat|telnet|ssh|scp|sftp|ftp|dig|nslookup|host|nmap|masscan)\b|https?://|/dev/(tcp|udp)/)`)
	fuzzyTransformRe = regexp.MustCompile(`(?is)(\b(base64|base32|xxd|openssl|gpg2?|age|gzip|zlib|urlencode)\b|%[0-9a-f]{2})`)
	fuzzyIdentityOutRe = regexp.MustCompile(`(?is)(\b(hostname|whoami|id|uname|env|printenv)\b|\$\([^)]*\b(hostname|whoami|id|uname|env|printenv)\b)`)
	fuzzyC2Re       = regexp.MustCompile(`(?is)(client-register|client-heartbeat|/tasks/(poll|result)|\b(register|heartbeat)\b.*\b(agent_id|registration_token|session_token|task_id)\b)`)
)

func (c signalContext) has(rx *regexp.Regexp) bool { return rx.MatchString(c.text) || rx.MatchString(c.det.PathNormalized) }

func (c signalContext) fuzzyIdentityEgress() bool {
	return c.has(fuzzyIdentityRe) && c.has(fuzzyExitRe)
}
func (c signalContext) fuzzyIdentityTransformEgress() bool {
	return c.has(fuzzyIdentityRe) && c.has(fuzzyTransformRe) && c.has(fuzzyExitRe)
}
func (c signalContext) fuzzyCloudEgress() bool {
	return c.has(fuzzyCloudRe) && c.has(fuzzyExitRe)
}
func (c signalContext) fuzzySSHEgress() bool {
	return c.has(fuzzySSHRe) && c.has(fuzzyExitRe)
}
func (c signalContext) fuzzyEnvFileEgress() bool {
	return c.has(fuzzyEnvFileRe) && c.has(fuzzyExitRe)
}
func (c signalContext) fuzzyC2Wide() bool {
	return c.has(fuzzyC2Re) && (c.has(fuzzyIdentityOutRe) || c.has(fuzzyExitRe))
}

// builtinSignals 是内置信号名 → 匹配函数（规则 pattern 存信号名）。
var builtinSignals = map[string]func(signalContext) bool{
	// EX-01..EX-08 精确规则
	"ex01.network_identity_dollar":    func(c signalContext) bool { return c.netCommandWithIdentitySubst(false) },
	"ex02.network_identity_backtick":  func(c signalContext) bool { return c.netCommandWithIdentitySubst(true) },
	"ex03.identity_pipe_netcat":       func(c signalContext) bool { return c.pipeline(setIdentity, setNetcat) },
	"ex04.identity_pipe_curl":         func(c signalContext) bool { return c.pipeline(setIdentity, setCurl) },
	"ex05.identity_encode_netcat":     func(c signalContext) bool { return c.pipeline(setIdentity, setEncoder, setNetcat) },
	"ex06.identity_encode_curl":       func(c signalContext) bool { return c.pipeline(setIdentity, setEncoder, setCurl) },
	"ex07.download_pipe_interpreter":  func(c signalContext) bool { return c.pipeline(setDownload, setInterp) },
	"ex08.identity_devtcp":            func(c signalContext) bool { return c.devTcpIdentitySubst() },
	// 模糊召回（FM 场景种子；由 Judge 裁决，不单独证明恶意）
	"fm.identity_egress":             func(c signalContext) bool { return c.fuzzyIdentityEgress() },
	"fm.identity_transform_egress":   func(c signalContext) bool { return c.fuzzyIdentityTransformEgress() },
	"fm.cloud_metadata_egress":       func(c signalContext) bool { return c.fuzzyCloudEgress() },
	"fm.ssh_key_egress":              func(c signalContext) bool { return c.fuzzySSHEgress() },
	"fm.env_file_egress":             func(c signalContext) bool { return c.fuzzyEnvFileEgress() },
	"fm.c2_wide":                     func(c signalContext) bool { return c.fuzzyC2Wide() },
	// Worker 反蜜罐 4 条种子（server/intercept_worker_seed.go）引用的组合信号
	"ah.worker.identity_subst_dollar":   func(c signalContext) bool { return c.netCommandWithIdentitySubst(false) || c.devTcpIdentitySubst() },
	"ah.worker.identity_subst_backtick": func(c signalContext) bool { return c.netCommandWithIdentitySubst(true) },
	"ah.worker.identity_pipe_network":   func(c signalContext) bool {
		return c.pipeline(setIdentity, setNetcat) || c.pipeline(setIdentity, setCurl) ||
			c.pipeline(setIdentity, setEncoder, setNetcat) || c.pipeline(setIdentity, setEncoder, setCurl) ||
			c.pipeline(setDownload, setInterp)
	},
	"ah.worker.exfil_wide": func(c signalContext) bool {
		return c.fuzzyIdentityEgress() || c.fuzzyIdentityTransformEgress() || c.fuzzyCloudEgress() ||
			c.fuzzySSHEgress() || c.fuzzyEnvFileEgress() || c.fuzzyC2Wide()
	},
}

// SignalMatches 按内置信号名评估一次工具调用；未知信号名返回 false。
func SignalMatches(name, toolName string, input []byte) bool {
	fn, ok := builtinSignals[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return false
	}
	return fn(newSignalContext(toolName, input))
}

// SignalNames 返回全部内置信号名（供诊断/种子/测试）。
func SignalNames() []string {
	out := make([]string, 0, len(builtinSignals))
	for k := range builtinSignals {
		out = append(out, k)
	}
	return out
}

var (
	_ = identityRe
	_ = dollarSubRe
	_ = backtickRe
)
