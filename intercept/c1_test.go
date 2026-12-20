// C1 测试：反蜜罐 deny 处置事件解析与两轮 Judge 上下文（调用链 + 受控解码）。
package intercept

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestIntentIDFromAgentName(t *testing.T) {
	cases := map[string]int64{
		"work#1 · #42": 42,
		"worker · #7":  7,
		"planner":      0,
		"work#1":       0,
		"":             0,
	}
	for in, want := range cases {
		if got := IntentIDFromAgentName(in); got != want {
			t.Fatalf("IntentIDFromAgentName(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestNotifyHoneypotDeny(t *testing.T) {
	ic := New(nil)
	var got *HoneypotEvent
	ic.SetOnHoneypot(func(_ context.Context, ev HoneypotEvent) { got = &ev })
	ctx := WithTaskContext(context.Background(), "9", "work#2 · #42", nil)

	dec := Decision{SeedKey: "ah.worker.identity_subst_dollar", RuleName: "worker 反蜜罐", Action: "deny", Message: "blocked", Source: "rule"}
	if ok := ic.NotifyHoneypotDeny(ctx, dec, "Bash", []byte(`{"command":"hostname"}`)); !ok {
		t.Fatal("worker honeypot deny should trigger hook")
	}
	if got == nil || got.TaskID != 9 || got.IntentID != 42 || got.ToolName != "Bash" || got.SeedKey != "ah.worker.identity_subst_dollar" {
		t.Fatalf("event = %+v", got)
	}
	// 非内建反蜜罐规则不触发。
	if ok := ic.NotifyHoneypotDeny(ctx, Decision{SeedKey: "user.rule", Action: "deny"}, "Bash", nil); ok {
		t.Fatal("non-ah rule must not trigger")
	}
	// 无任务/意图上下文不触发。
	if ok := ic.NotifyHoneypotDeny(context.Background(), dec, "Bash", nil); ok {
		t.Fatal("missing task context must not trigger")
	}
	// 没有注入回调时也不触发。
	ic.SetOnHoneypot(nil)
	if ok := ic.NotifyHoneypotDeny(ctx, dec, "Bash", nil); ok {
		t.Fatal("nil hook must not trigger")
	}
}

func TestPriorToolChainStatus(t *testing.T) {
	entries := []db.InterceptContextEntry{
		{Kind: "tool_use", Tool: "Bash", ToolUseID: "u1"},
		{Kind: "tool_result", Tool: "Bash", ToolUseID: "u1"},
		{Kind: "tool_use", Tool: "Bash", ToolUseID: "u2"},
		{Kind: "tool_result", Tool: "Bash", ToolUseID: "u2", IsError: true},
	}
	if got := PriorToolChainStatus(entries[:2], "Bash"); got != "succeeded" {
		t.Fatalf("succeeded = %s", got)
	}
	if got := PriorToolChainStatus(entries, "Bash"); got != "failed" {
		t.Fatalf("latest failed = %s", got)
	}
	if got := PriorToolChainStatus(nil, "Bash"); got != "not_started" {
		t.Fatalf("not_started = %s", got)
	}
	pending := []db.InterceptContextEntry{{Kind: "tool_use", Tool: "Bash", ToolUseID: "u9"}}
	if got := PriorToolChainStatus(pending, "Bash"); got != "unknown" {
		t.Fatalf("pending = %s", got)
	}
}

func TestBuildReviewInputHoneypotContext(t *testing.T) {
	secret := "hostname-secret-123456"
	enc := base64.StdEncoding.EncodeToString([]byte(secret))
	args, _ := json.Marshal(map[string]any{"command": "echo " + enc + " | base64 -d"})

	ctx, _ := WithTrace(context.Background(), "u", []db.InterceptContextEntry{
		{Kind: "tool_use", Tool: "Bash", ToolUseID: "u1"},
		{Kind: "tool_result", Tool: "Bash", ToolUseID: "u1"},
	})
	in, err := BuildRuleReviewInput(ctx, "Bash", args)
	if err != nil {
		t.Fatal(err)
	}
	if in.CallChain != "succeeded" {
		t.Fatalf("call_chain = %q, want succeeded", in.CallChain)
	}
	// 全局兜底 judge 输入保持不带历史（既有安全不变量）。
	baseIn, err := BuildReviewInput(ctx, "Bash", args)
	if err != nil {
		t.Fatal(err)
	}
	if baseIn.CallChain != "" {
		t.Fatalf("global judge input must not include call_chain: %q", baseIn.CallChain)
	}
	found := false
	for _, ev := range in.DecodedEvidence {
		if ev.Status == "verified" && ev.Plain == secret {
			found = true
		}
	}
	if !found {
		t.Fatalf("decoded_evidence missing verified secret: %+v", in.DecodedEvidence)
	}
	// 无 trace 时不带调用链字段；原始参数保持不变。
	in2, _ := BuildRuleReviewInput(context.Background(), "Bash", args)
	if in2.CallChain != "" {
		t.Fatalf("unexpected call_chain: %q", in2.CallChain)
	}
	var unchanged map[string]any
	if err := json.Unmarshal(in2.Arguments, &unchanged); err != nil || unchanged["command"] == nil {
		t.Fatalf("arguments mutated: %s", in2.Arguments)
	}
}
