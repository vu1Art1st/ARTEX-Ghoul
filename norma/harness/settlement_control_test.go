package harness

// Adapted for this repo's local test helpers from
// sharenjun/ARTEX-main@cf084b8 norma/harness/tests/settlement_control_test.go
// (the source file was tagged //go:build ignore: it targets a richer test kit
// than this repo's norma snapshot carries).

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

// settlementTestTool is a minimal concurrency-safe tool that records its Run.
func settlementTestTool(name string, run func(context.Context)) tool.CoreTool {
	return tool.Build(tool.Spec{
		Name:       name,
		Schema:     map[string]any{"type": "object"},
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, _ json.RawMessage, _ *tool.ToolContext) (tool.Result, error) {
			run(ctx)
			return tool.Text(name + " saved"), nil
		},
	})
}

func settlementToolNames(schemas []llm.ToolSchema) []string {
	names := make([]string, 0, len(schemas))
	for _, s := range schemas {
		names = append(names, s.Name)
	}
	return names
}

// A host calling SettlementController.Request() while a tool is running must:
//   - enter the wrap-up phase and inject Settlement.RequestPrompt (not Prompt),
//   - expose only AllowedTools to the model, and
//   - reject (at dispatch, callback never runs) any tool outside the allowlist,
//   - finish with ReasonSettlementRequested while the parent ctx stays alive.
func TestSettlementRequestEntersWrapUpAndRejectsUnlistedTools(t *testing.T) {
	controller := NewSettlementController()
	var probes, saves atomic.Int32
	probe := settlementTestTool("probe", func(context.Context) {
		probes.Add(1)
		controller.Request() // host asks for settlement from inside the running tool
	})
	save := settlementTestTool("save", func(context.Context) { saves.Add(1) })

	var toolsSeen [][]string
	turns := [][]llm.StreamEvent{
		toolTurn("p1", "probe", `{}`), // ordinary phase: runs, requests settlement
		toolTurn("s1", "save", `{}`),  // wrap-up: allowlisted, runs
		toolTurn("p2", "probe", `{}`), // wrap-up: unlisted, must not run
	}
	call := func(_ context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
		i := len(toolsSeen)
		toolsSeen = append(toolsSeen, settlementToolNames(req.Tools))
		evs := turns[i]
		return func(yield func(llm.StreamEvent, error) bool) {
			for _, ev := range evs {
				if !yield(ev, nil) {
					return
				}
			}
		}
	}
	term := drainWithCtx(t, WithSettlementController(context.Background(), controller), QueryInput{
		Messages:       []llm.Message{llm.UserText("go")},
		Tools:          tool.NewRegistry(probe, save),
		PermissionMode: permission.ModeBypass,
		WorkingDir:     t.TempDir(),
		Settlement: &Settlement{
			Prompt:        "BUDGET_WRAP",
			RequestPrompt: "HOST_CHECKPOINT_MARK 请写回事实",
			AllowedTools:  []string{"save"},
		},
	}, QueryDeps{CallModel: call})

	if term.Reason != ReasonSettlementRequested {
		t.Fatalf("reason=%v, want ReasonSettlementRequested", term.Reason)
	}
	if term.Err != nil {
		t.Fatalf("terminal err=%v, want nil (parent ctx still alive)", term.Err)
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("probe callbacks=%d: the unlisted tool was dispatched during settlement", got)
	}
	if got := saves.Load(); got != 1 {
		t.Fatalf("save callbacks=%d, want 1 (allowlisted tool must run during settlement)", got)
	}
	if len(toolsSeen) != 3 {
		t.Fatalf("model calls=%d, want 3", len(toolsSeen))
	}
	if !contains(toolsSeen[0], "probe") || !contains(toolsSeen[0], "save") {
		t.Fatalf("ordinary phase schemas=%v, want probe+save", toolsSeen[0])
	}
	for i, seen := range toolsSeen[1:] {
		if len(seen) != 1 || seen[0] != "save" {
			t.Fatalf("settlement call %d schemas=%v, want only [save]", i+1, seen)
		}
	}

	var requested, rejected, saved bool
	for _, msg := range term.Messages {
		if strings.Contains(msg.Text(), "HOST_CHECKPOINT_MARK") {
			requested = true
		}
		if strings.Contains(msg.Text(), "BUDGET_WRAP") {
			t.Fatalf("RequestPrompt must override Prompt for a host request")
		}
		for _, block := range msg.Content {
			if block.ToolUseID == "p2" && block.IsError {
				rejected = true
			}
			if block.Type == llm.BlockToolResult && !block.IsError && len(block.Content) > 0 &&
				strings.Contains(block.Content[0].Text, "save saved") {
				saved = true
			}
		}
	}
	if !requested {
		t.Fatal("RequestPrompt was not injected as a user turn")
	}
	if !rejected {
		t.Fatal("no error tool_result for the unlisted tool call")
	}
	if !saved {
		t.Fatal("allowlisted tool result missing from the transcript")
	}
}

// Without any host request, the pre-existing budget settlement is unchanged:
// hitting MaxTurns injects Prompt, hides AND denies DisabledTools, and still
// finishes with ReasonMaxTurns.
func TestSettlementWithoutRequestKeepsBudgetBehavior(t *testing.T) {
	var probes atomic.Int32
	probe := settlementTestTool("probe", func(context.Context) { probes.Add(1) })
	turns := [][]llm.StreamEvent{
		toolTurn("p1", "probe", `{}`), // ordinary phase
		toolTurn("p2", "probe", `{}`), // wrap-up: hidden and denied
		textTurn("budget checkpoint done"),
	}
	m := &scriptedModel{turns: turns}
	term := drain(t, QueryInput{
		Messages:       []llm.Message{llm.UserText("go")},
		Tools:          tool.NewRegistry(probe),
		PermissionMode: permission.ModeBypass,
		WorkingDir:     t.TempDir(),
		MaxTurns:       1,
		Settlement:     &Settlement{Prompt: "BUDGET_WRAP 请写回事实", DisabledTools: []string{"probe"}},
	}, QueryDeps{CallModel: m.call})

	if term.Reason != ReasonMaxTurns {
		t.Fatalf("reason=%v, want ReasonMaxTurns (unchanged budget behavior)", term.Reason)
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("probe callbacks=%d, want 1 (DisabledTools must be denied at dispatch too)", got)
	}
	var found, rejected bool
	for _, msg := range term.Messages {
		if strings.Contains(msg.Text(), "BUDGET_WRAP") {
			found = true
		}
		for _, block := range msg.Content {
			if block.ToolUseID == "p2" && block.IsError {
				rejected = true
			}
		}
	}
	if !found {
		t.Fatal("budget wrap-up prompt was not injected")
	}
	if !rejected {
		t.Fatal("hidden tool call was not rejected at dispatch")
	}
}

// An external request with NO explicit allowlist is fail-closed: every tool is
// rejected at dispatch, and the run still ends as ReasonSettlementRequested.
func TestSettlementRequestWithoutAllowlistFailsClosed(t *testing.T) {
	controller := NewSettlementController()
	controller.Request()
	var probes atomic.Int32
	m := &scriptedModel{turns: [][]llm.StreamEvent{toolTurn("p2", "probe", `{}`), textTurn("checkpoint")}}
	in := QueryInput{
		Messages:       []llm.Message{llm.UserText("go")},
		Tools:          tool.NewRegistry(settlementTestTool("probe", func(context.Context) { probes.Add(1) })),
		PermissionMode: permission.ModeBypass,
		WorkingDir:     t.TempDir(),
		Settlement:     &Settlement{Prompt: "checkpoint"},
	}
	term := drainWithCtx(t, WithSettlementController(context.Background(), controller), in, QueryDeps{CallModel: m.call})
	if term.Reason != ReasonSettlementRequested {
		t.Fatalf("reason=%v, want ReasonSettlementRequested", term.Reason)
	}
	if got := probes.Load(); got != 0 {
		t.Fatalf("probe callbacks=%d: external settlement without an allowlist admitted a tool", got)
	}
}

// MaxDuration bounds the wrap-up (here an explicit 20ms): the model call is cut
// with DeadlineExceeded while the PARENT context is untouched.
func TestSettlementMaxDurationBoundsModelCall(t *testing.T) {
	controller := NewSettlementController()
	controller.Request()
	parent, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	call := func(ctx context.Context, _ llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
		return func(yield func(llm.StreamEvent, error) bool) {
			<-ctx.Done()
			yield(llm.StreamEvent{}, ctx.Err())
		}
	}
	term := drainWithCtx(t, WithSettlementController(parent, controller), QueryInput{
		Settlement: &Settlement{Prompt: "checkpoint", AllowedTools: []string{}, MaxDuration: 20 * time.Millisecond},
	}, QueryDeps{CallModel: call})
	if term.Reason != ReasonSettlementRequested || !errors.Is(term.Err, context.DeadlineExceeded) {
		t.Fatalf("terminal=%+v, want settlement_requested + DeadlineExceeded", term)
	}
	if parent.Err() != nil {
		t.Fatalf("parent ctx must stay alive, got %v", parent.Err())
	}
}

// The settlement controller tracks actually-running dispatch goroutines: a tool
// that ignores cancellation keeps WaitForTools blocked until it really returns.
func TestSettlementControllerTracksRunningTools(t *testing.T) {
	controller := NewSettlementController()
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var probes atomic.Int32
	blocking := settlementTestTool("blocking", func(context.Context) {
		close(entered)
		<-release // simulate a host callback that does not honor cancellation
		probes.Add(1)
	})
	m := &scriptedModel{turns: [][]llm.StreamEvent{toolTurn("b1", "blocking", `{}`), textTurn("done")}}
	done := make(chan *Terminal, 1)
	go func() {
		for ev, err := range Query(WithSettlementController(context.Background(), controller),
			QueryInput{Tools: tool.NewRegistry(blocking)}, QueryDeps{CallModel: m.call}) {
			if err != nil {
				continue
			}
			if ev.Kind == KindResult {
				done <- ev.Terminal
			}
		}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("blocking tool did not start")
	}
	short, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer shortCancel()
	if err := controller.WaitForTools(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("running tool must keep WaitForTools blocked, got %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer waitCancel()
	if err := controller.WaitForTools(waitCtx); err != nil {
		t.Fatalf("join running tool: %v", err)
	}
	select {
	case term := <-done:
		if term.Reason != ReasonCompleted {
			t.Fatalf("terminal=%+v", term)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("query did not finish after its tool returned")
	}
	if probes.Load() != 1 {
		t.Fatalf("tool callbacks=%d, want 1", probes.Load())
	}
}
