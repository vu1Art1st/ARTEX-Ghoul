// C1（B12 反蜜罐处置闭环）：内建 worker 反蜜罐规则命中 deny 后的处置回调。
// 仅在 seed_key 以 "ah.worker." 开头且上下文含任务+意图身份时触发；由 Server 注入
// 回调执行：资产排除 + 系统安全事实 + KillWork（host 模式只阻断当前调用，无 Sandbox 可冻结）。
package intercept

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// HoneypotEvent 是一次反蜜罐 deny 命中后交给处置回调的事件。
type HoneypotEvent struct {
	TaskID   int64
	IntentID int64
	// AgentName 是 WithTaskContext 绑定的完整身份（如 "work#1 · #42"）。
	AgentName string
	SeedKey   string
	RuleName  string
	ToolName  string
	Message   string
	Source    string
	Input     []byte
	// Emit 是任务活动流发射器（可能为 nil）；处置回调可据此写入可观测事件。
	Emit func(db.Activity)
}

var workerIntentSuffixRe = regexp.MustCompile(`·\s*#(\d+)\s*$`)

// IntentIDFromAgentName 从 worker 身份标签（"<name> · #<intentID>"）解析意图 id；解析失败返回 0。
func IntentIDFromAgentName(agentName string) int64 {
	m := workerIntentSuffixRe.FindStringSubmatch(strings.TrimSpace(agentName))
	if len(m) != 2 {
		return 0
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// SetOnHoneypot 注入反蜜罐 deny 处置回调（传 nil 关闭）。回调在 worker 工具执行线程同步调用，
// 实现方应自行处理错误且不得阻塞过久。
func (i *Interceptor) SetOnHoneypot(fn func(context.Context, HoneypotEvent)) {
	i.mu.Lock()
	i.onHoneypot = fn
	i.mu.Unlock()
}

// NotifyHoneypotDeny 在 Guard 命中最终 deny 后调用：只对 ah.worker.* 内建规则、
// 且能解析出任务与意图 ID 的调用触发回调；重复调用由处置实现保证幂等。
func (i *Interceptor) NotifyHoneypotDeny(ctx context.Context, dec Decision, toolName string, input []byte) bool {
	if i == nil || !strings.HasPrefix(dec.SeedKey, "ah.worker.") {
		return false
	}
	taskIDStr, agentName := taskInfoFromCtx(ctx)
	taskID, err := strconv.ParseInt(strings.TrimSpace(taskIDStr), 10, 64)
	if err != nil || taskID <= 0 {
		return false
	}
	intentID := IntentIDFromAgentName(agentName)
	if intentID <= 0 {
		return false
	}
	i.mu.RLock()
	fn := i.onHoneypot
	i.mu.RUnlock()
	if fn == nil {
		return false
	}
	fn(ctx, HoneypotEvent{
		TaskID: taskID, IntentID: intentID, AgentName: agentName,
		SeedKey: dec.SeedKey, RuleName: dec.RuleName, ToolName: toolName,
		Message: dec.Message, Source: dec.Source, Input: append([]byte(nil), input...),
		Emit: taskEmitFromCtx(ctx),
	})
	return true
}
