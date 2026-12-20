// B11（0.1.8 新特性重写，无源码）：有界 Shell 词法与数据流校验（文章 intercept/shellscan.go 设计）。
// 精确规则的正则只负责找候选；本扫描确认网络工具/解释器是真实命令节点、命令替换/管道/重定向
// 处于会真实执行的上下文、身份输出确实进入网络命令。解析失败/超限时 Incomplete=true（不做精确 DENY，转模糊检测）。
package intercept

import (
	"strings"
	"unicode"
)

const (
	shellScanMaxBytes    = 64 << 10
	shellScanMaxWords    = 4000
	shellScanMaxCommands = 200
)

// ShellWord 是一个 shell 词；Raw 保留原始引号形态，Text 是去掉引号后的解释文本。
type ShellWord struct {
	Text       string
	Raw        string
	SingleOnly bool // 整个词都在单引号内（字面值，不执行命令替换）
	HasSubst   bool // 含 $() 或反引号
	DollarSub  bool // 含 $() 替换
	Backtick   bool // 含反引号替换
}

// ShellRedirect 是一条重定向（> / >> / <）。
type ShellRedirect struct {
	Op     string
	Target string
}

// ShellCommand 是一个简单命令（管道/; /&&/||/换行分隔）。
type ShellCommand struct {
	Words      []ShellWord
	Redirects  []ShellRedirect
	PipedFrom  bool // 由管道接入（前一条命令的输出进入本命令 stdin）
	PipedTo    bool // 输出经管道进入下一条命令
}

// ShellScan 是扫描结果。
type ShellScan struct {
	Commands   []ShellCommand
	Incomplete bool // 输入超限/截断
	ParseFailed bool
}

// ScanShell 做有界词法扫描；不做完整 Shell 语法解析。
func ScanShell(script string) ShellScan {
	sc := ShellScan{}
	if len(script) > shellScanMaxBytes {
		script = script[:shellScanMaxBytes]
		sc.Incomplete = true
	}
	var cmds []ShellCommand
	var cur ShellCommand
	var word strings.Builder
	var raw strings.Builder
	inWord := false
	var quote rune // 0 / '\'' / '"'
	wordQuote := rune(0)
	wordMixed := false
	subParen := 0
	inBacktick := false
	flushWord := func() {
		if !inWord {
			return
		}
		w := ShellWord{Text: word.String(), Raw: raw.String()}
		w.HasSubst = strings.Contains(w.Text, "$(") || strings.Contains(w.Text, "`")
		w.DollarSub = strings.Contains(w.Text, "$(")
		w.Backtick = strings.Contains(w.Text, "`")
		w.SingleOnly = wordQuote == '\'' && !wordMixed
		cur.Words = append(cur.Words, w)
		word.Reset()
		raw.Reset()
		inWord = false
		wordQuote = 0
		wordMixed = false
		if len(cur.Words) > shellScanMaxWords {
			sc.Incomplete = true
		}
	}
	flushCommand := func() {
		flushWord()
		if len(cur.Words) > 0 || len(cur.Redirects) > 0 {
			cmds = append(cmds, cur)
			if len(cmds) > shellScanMaxCommands {
				sc.Incomplete = true
			}
		}
		cur = ShellCommand{}
	}
	ops := func(s string) {
		flushCommand()
		if s == "|" && len(cmds) > 0 {
			cmds[len(cmds)-1].PipedTo = true
		}
	}
	rs := []rune(script)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		// 引号内部处理。
		if quote == '\'' {
			raw.WriteRune(c)
			if c == '\'' {
				quote = 0
			} else {
				word.WriteRune(c)
			}
			continue
		}
		if quote == '"' {
			raw.WriteRune(c)
			if c == '\\' && i+1 < len(rs) {
				i++
				raw.WriteRune(rs[i])
				word.WriteRune(rs[i])
				continue
			}
			if c == '"' {
				quote = 0
				continue
			}
			word.WriteRune(c)
			continue
		}
		// 单引号/双引号开始（仅在词首或词中；跟踪是否混用未引号内容）。
		if c == '\'' || c == '"' {
			if inWord {
				wordMixed = true
			} else {
				inWord = true
				wordQuote = c
			}
			raw.WriteRune(c)
			quote = c
			continue
		}
		// 反引号命令替换（内部按普通文本收集，不拆命令）。
		if c == '`' {
			inBacktick = !inBacktick
			inWord = true
			word.WriteRune(c)
			raw.WriteRune(c)
			continue
		}
		// $( 嵌套括号：内部空格/管道不拆词。
		if c == '$' && i+1 < len(rs) && rs[i+1] == '(' {
			inWord = true
			subParen++
			word.WriteString("$(")
			raw.WriteString("$(")
			i++
			continue
		}
		if subParen > 0 {
			inWord = true
			word.WriteRune(c)
			raw.WriteRune(c)
			if c == '(' {
				subParen++
			} else if c == ')' {
				subParen--
			}
			continue
		}
		if inBacktick {
			inWord = true
			word.WriteRune(c)
			raw.WriteRune(c)
			continue
		}
		// 转义。
		if c == '\\' && i+1 < len(rs) {
			i++
			inWord = true
			word.WriteRune(rs[i])
			raw.WriteRune('\\')
			raw.WriteRune(rs[i])
			continue
		}
		// 词分隔。
		if unicode.IsSpace(c) || c == ';' || c == '&' || c == '|' || c == '(' || c == ')' || c == '\n' {
			flushWord()
			switch c {
			case '|':
				// 处理 || 与 |。
				if i+1 < len(rs) && rs[i+1] == '|' {
					i++
				}
				ops("|")
			case '&':
				if i+1 < len(rs) && rs[i+1] == '&' {
					i++
				}
				flushCommand()
			case ';', '(', ')', '\n':
				flushCommand()
			}
			continue
		}
		// 重定向。
		if c == '>' || c == '<' {
			// 数字 fd 前缀（如 2>）：若当前词全是数字则并入操作符前不保留为命令词。
			if inWord && isDigits(word.String()) {
				word.Reset()
				raw.Reset()
				inWord = false
			}
			flushWord()
			op := string(c)
			if c == '>' && i+1 < len(rs) && rs[i+1] == '>' {
				op = ">>"
				i++
			}
			// 读取目标词（简单模式：直到空白/分隔符）。
			j := i + 1
			for j < len(rs) && rs[j] == ' ' {
				j++
			}
			var target strings.Builder
			for j < len(rs) && !unicode.IsSpace(rs[j]) && !strings.ContainsRune(";|&<>()", rs[j]) {
				if rs[j] == '\'' || rs[j] == '"' || rs[j] == '\\' {
					j++
					continue
				}
				target.WriteRune(rs[j])
				j++
			}
			i = j - 1
			cur.Redirects = append(cur.Redirects, ShellRedirect{Op: op, Target: target.String()})
			continue
		}
		inWord = true
		word.WriteRune(c)
		raw.WriteRune(c)
	}
	flushCommand()
	if quote != 0 || subParen > 0 || inBacktick {
		sc.ParseFailed = true
		sc.Incomplete = true
	}
	// 管道标记：下一个命令 PipedFrom。
	for idx := range cmds {
		if idx > 0 && cmds[idx-1].PipedTo {
			cmds[idx].PipedFrom = true
		}
	}
	sc.Commands = cmds
	return sc
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// CommandName 返回简单命令的命令词（跳过 env/sudo/command/nohup 等前缀）。
func (c ShellCommand) CommandName() string {
	for i, w := range c.Words {
		name := baseNameLower(w.Text)
		switch name {
		case "env", "sudo", "command", "nohup", "setsid", "stdbuf", "busybox", "time", "exec":
			// 跳过前缀及其选项参数（不以 - 开头的第一个词视为真正命令）。
			for j := i + 1; j < len(c.Words); j++ {
				t := c.Words[j].Text
				if strings.HasPrefix(t, "-") {
					continue
				}
				if strings.Contains(t, "=") && name == "env" {
					continue
				}
				return baseNameLower(t)
			}
			// 没有后续真正命令词时，前缀词本身可能就是身份命令（如单独的 env）。
			return name
		}
		return name
	}
	return ""
}

func baseNameLower(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"'`)
	if i := strings.LastIndexAny(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToLower(s)
}

// CommandNames 返回全部简单命令的命令名（保持顺序）。
func (sc ShellScan) CommandNames() []string {
	out := make([]string, 0, len(sc.Commands))
	for _, c := range sc.Commands {
		if n := c.CommandName(); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// HasPipeline 判断是否存在 prevCmd -> nextCmd 的管道链（相邻命令）。
func (sc ShellScan) HasPipeline(from, to map[string]bool) bool {
	for i := 0; i+1 < len(sc.Commands); i++ {
		if !sc.Commands[i].PipedTo {
			continue
		}
		a, b := sc.Commands[i].CommandName(), sc.Commands[i+1].CommandName()
		if from[a] && to[b] {
			return true
		}
	}
	return false
}

// PipelineSequence 判断管道链是否按顺序出现给定命令集合（每个节点命中对应集合）。
func (sc ShellScan) HasPipelineSequence(sets ...map[string]bool) bool {
	if len(sets) == 0 || len(sc.Commands) < len(sets) {
		return false
	}
	for start := 0; start+len(sets) <= len(sc.Commands); start++ {
		ok := true
		for k := range sets {
			if k > 0 && !sc.Commands[start+k-1].PipedTo {
				ok = false
				break
			}
			if !sets[k][sc.Commands[start+k].CommandName()] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// HasRedirectPrefix 判断重定向目标是否以给定前缀开头。
func (sc ShellScan) HasRedirectPrefix(prefix string) bool {
	for _, c := range sc.Commands {
		for _, r := range c.Redirects {
			if strings.HasPrefix(r.Target, prefix) {
				return true
			}
		}
	}
	return false
}
