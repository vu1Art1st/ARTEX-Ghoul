// B12 测试：受控解码状态与工具调用链四态。
package intercept

import (
	"encoding/base64"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestControlledDecode(t *testing.T) {
	plain := "hostname=web-01 secret=abc123"
	enc := base64.StdEncoding.EncodeToString([]byte(plain))
	res := ControlledDecode("echo " + enc + " | base64 -d")
	found := false
	for _, r := range res {
		if r.Status == "verified" && r.Plain == plain {
			found = true
		}
	}
	if !found {
		t.Fatalf("base64 decode not verified: %+v", res)
	}
	// gpg/age 无内置解码器 → unavailable（不假装验证）。
	var unavailable bool
	for _, r := range ControlledDecode("gpg --decrypt payload.gpg") {
		if r.Status == "unavailable" {
			unavailable = true
		}
	}
	if !unavailable {
		t.Fatal("gpg/age should be unavailable")
	}
	// 无候选 → failed。
	failed := false
	resPlain := ControlledDecode("plain text without encoding")
	for _, r := range resPlain {
		if r.Status != "failed" {
			t.Logf("plain decode candidate: %+v", r)
		}
	}
	for _, r := range resPlain {
		if r.Status == "failed" {
			failed = true
		}
	}
	if !failed {
		t.Fatal("plain text should be failed (no fake verification)")
	}
}

func TestToolChainStatusFourStates(t *testing.T) {
	entries := []db.InterceptContextEntry{
		{Kind: "tool_use", Tool: "Bash", ToolUseID: "u1"},
		{Kind: "tool_result", Tool: "Bash", ToolUseID: "u1"},
		{Kind: "tool_use", Tool: "Bash", ToolUseID: "u2"},
		{Kind: "tool_result", Tool: "Bash", ToolUseID: "u2", IsError: true},
		{Kind: "tool_use", Tool: "Bash", ToolUseID: "u3"},
		{Kind: "tool_result", Tool: "Bash", ToolUseID: "u3", Truncated: true},
	}
	if got := ToolChainStatus(entries, "Bash", "u1"); got != "succeeded" {
		t.Fatalf("succeeded case = %s", got)
	}
	if got := ToolChainStatus(entries, "Bash", "u2"); got != "failed" {
		t.Fatalf("failed case = %s", got)
	}
	if got := ToolChainStatus(entries, "Bash", "u3"); got != "unknown" {
		t.Fatalf("truncated case = %s", got)
	}
	if got := ToolChainStatus(entries, "Bash", "u-missing"); got != "not_started" {
		t.Fatalf("not started case = %s", got)
	}
}
