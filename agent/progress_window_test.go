package agent

import (
	"strings"
	"testing"
	"time"
)

func TestProgressWindowCheckerWarnThenEscalate(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c := NewProgressWindowChecker(DefaultProgressWindowConfig(), start, 0)
	if c.EffectiveWindow() != 25*time.Minute {
		t.Fatalf("effective window=%v want 25m", c.EffectiveWindow())
	}
	if d := c.Check(start.Add(24*time.Minute), ProgressCheckState{}); d.Action != "none" {
		t.Fatalf("early decision=%+v", d)
	}
	d := c.Check(start.Add(25*time.Minute), ProgressCheckState{})
	if d.Action != "warn" || !strings.Contains(d.Message, "5m0s") || !strings.Contains(d.Message, "新 Fact") {
		t.Fatalf("warn decision wrong: %+v", d)
	}
	if d := c.Check(start.Add(29*time.Minute), ProgressCheckState{}); d.Action != "none" {
		t.Fatalf("grace decision should be none: %+v", d)
	}
	d = c.Check(start.Add(30*time.Minute), ProgressCheckState{})
	if d.Action != "escalate" || d.SuggestedTool != "kill_work" || !strings.Contains(d.ResumeCondition, "保留已写回") {
		t.Fatalf("escalate decision wrong: %+v", d)
	}
	if d := c.Check(start.Add(40*time.Minute), ProgressCheckState{}); d.Action != "none" {
		t.Fatalf("escalation must fire once: %+v", d)
	}
}

func TestProgressWindowCheckerIntentBudgetAndEvidence(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c := NewProgressWindowChecker(DefaultProgressWindowConfig(), start, 10*time.Minute)
	if c.EffectiveWindow() != 6*time.Minute {
		t.Fatalf("budget window=%v want 6m", c.EffectiveWindow())
	}
	if d := c.Check(start.Add(5*time.Minute), ProgressCheckState{}); d.Action != "none" {
		t.Fatalf("early=%+v", d)
	}
	if d := c.Check(start.Add(6*time.Minute), ProgressCheckState{}); d.Action != "warn" {
		t.Fatalf("budget window warn=%+v", d)
	}
	// 长耗时命令白名单豁免，或子进程心跳新鲜时不得误报。
	c2 := NewProgressWindowChecker(DefaultProgressWindowConfig(), start, 0)
	if d := c2.Check(start.Add(30*time.Minute), ProgressCheckState{LongCommandActive: true, CommandWhitelisted: true}); d.Action != "none" {
		t.Fatalf("whitelisted long command warned: %+v", d)
	}
	if d := c2.Check(start.Add(30*time.Minute), ProgressCheckState{LongCommandActive: true, ChildHeartbeatFresh: true}); d.Action != "none" {
		t.Fatalf("fresh child heartbeat warned: %+v", d)
	}

	// 持续有新证据的 work 不应被误杀/误警告。
	c3 := NewProgressWindowChecker(DefaultProgressWindowConfig(), start, 0)
	for i := 1; i <= 12; i++ {
		at := start.Add(time.Duration(i) * 5 * time.Minute)
		c3.ObserveProgress(at, "fact", "new fact")
		if d := c3.Check(at, ProgressCheckState{}); d.Action != "none" {
			t.Fatalf("continuous progress triggered at %v: %+v", at, d)
		}
	}
	if c3.ProgressCount() != 12 {
		t.Fatalf("progress count=%d", c3.ProgressCount())
	}

	// 警告后出现新进展 -> 清除警告，后续重新累计。
	c4 := NewProgressWindowChecker(DefaultProgressWindowConfig(), start, 0)
	if d := c4.Check(start.Add(25*time.Minute), ProgressCheckState{}); d.Action != "warn" {
		t.Fatalf("expected warn: %+v", d)
	}
	c4.ObserveProgress(start.Add(26*time.Minute), "credential", "new credential")
	if d := c4.Check(start.Add(51*time.Minute), ProgressCheckState{}); d.Action != "warn" {
		t.Fatalf("after progress new window should warn again: %+v", d)
	}
}

func TestProgressActivityKind(t *testing.T) {
	cases := map[string]string{
		"record_fact":              "fact",
		"record_credential":        "credential",
		"mark_credential_verified": "credential",
		"record_coverage":          "stage_evidence",
		"Write":                    "file_version",
		"Read":                     "",
	}
	for tool, want := range cases {
		if got := ProgressActivityKind(tool, "tool_result", false); got != want {
			t.Fatalf("tool %s => %q want %q", tool, got, want)
		}
	}
	if got := ProgressActivityKind("record_fact", "tool_result", true); got != "" {
		t.Fatalf("error activity must not count as progress: %q", got)
	}
}
