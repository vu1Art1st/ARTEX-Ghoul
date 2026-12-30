package llmrec

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"strings"
	"sync"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/compaction"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/google/uuid"
)

func TestRequestHashesStableAndSensitive(t *testing.T) {
	sysA := HashSystem([]string{" worker system ", "stable rules"})
	sysB := HashSystem([]string{"worker system", "stable rules  "})
	if sysA == "" || sysA != sysB {
		t.Fatalf("system hash should ignore surrounding whitespace: %q vs %q", sysA, sysB)
	}
	if HashSystem([]string{"worker system", "changed rules"}) == sysA {
		t.Fatal("system change must alter system_hash")
	}

	toolA := []llm.ToolSchema{{Name: "Read", Description: "read", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}}
	toolB := []llm.ToolSchema{{Name: "Read", Description: "read", InputSchema: map[string]any{"properties": map[string]any{"path": map[string]any{"type": "string"}}, "type": "object"}}}
	if HashTools(toolA) == "" || HashTools(toolA) != HashTools(toolB) {
		t.Fatal("tool schema hash must be deterministic regardless of map literal order")
	}
	changed := append([]llm.ToolSchema(nil), toolA...)
	changed[0].Description = "changed description"
	if HashTools(changed) == HashTools(toolA) {
		t.Fatal("tool schema change must alter tools_hash")
	}
	if HashTools(nil) != HashTools([]llm.ToolSchema{}) {
		t.Fatal("nil and empty tool lists must hash the same")
	}
}

func TestPrefixStableEstimateBytesAndMessageBlocks(t *testing.T) {
	system := []string{"synthetic worker system"}
	tools := []llm.ToolSchema{{Name: "Read", Description: "read", InputSchema: map[string]any{"type": "object"}}}
	base := llm.CompletionRequest{
		System: system,
		Tools:  tools,
		Messages: []llm.Message{
			llm.UserText("synthetic goal"),
			{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "t0", Name: "Read", Input: json.RawMessage(`{"path":"a"}`)}}},
			{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText("t0", strings.Repeat("a", 400), false)}},
		},
	}
	next := base
	next.Messages = append(append([]llm.Message(nil), base.Messages...),
		llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "t1", Name: "Read", Input: json.RawMessage(`{"path":"b"}`)}}},
		llm.Message{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText("t1", strings.Repeat("b", 400), false)}},
	)
	bytesN, tokens := PrefixStableEstimate(base, next)
	if bytesN != len(canonicalRequestPrefixBytes(base)) {
		t.Fatalf("append-only request common prefix bytes=%d want previous stream len=%d", bytesN, len(canonicalRequestPrefixBytes(base)))
	}
	if tokens != bytesN/4 {
		t.Fatalf("token estimate=%d want bytes/4=%d", tokens, bytesN/4)
	}

	folded := base
	folded.Messages = append([]llm.Message(nil), base.Messages...)
	folded.Messages[2].Content = []llm.ContentBlock{llm.ToolResultText("t0", "[folded]", false)}
	foldBytes, _ := PrefixStableEstimate(base, folded)
	if foldBytes >= bytesN {
		t.Fatalf("in-place old block fold must truncate common prefix: fold=%d append=%d", foldBytes, bytesN)
	}
}

func TestUncachedInputTokens(t *testing.T) {
	if got := UncachedInputTokens(llm.Usage{InputTokens: 100, CacheReadTokens: 30, CacheWriteTokens: 10}); got != 60 {
		t.Fatalf("uncached=%d want 60", got)
	}
	if got := UncachedInputTokens(llm.Usage{InputTokens: 10, CacheReadTokens: 8, CacheWriteTokens: 8}); got != 0 {
		t.Fatalf("uncached underflow=%d want 0", got)
	}
}

type prefixSyntheticProvider struct {
	mu    sync.Mutex
	calls int
}

func syntheticTurnUsage(turn int) llm.Usage {
	all := llm.UsageFieldAll
	input := 2000 + turn*100
	cacheRead := 0
	if turn > 1 {
		cacheRead = 800 + turn*20
	}
	cacheWrite := 120
	if turn == 1 {
		cacheWrite = 600
	}
	return llm.Usage{
		InputTokens:      input,
		OutputTokens:     40 + turn,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
		Present:          all,
		Expected:         all,
	}
}

func (p *prefixSyntheticProvider) nextUsage() llm.Usage {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return syntheticTurnUsage(p.calls)
}

func (p *prefixSyntheticProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		usage := p.nextUsage()
		if !yield(llm.StreamEvent{Type: llm.SEMessageStart, Usage: usage}, nil) {
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: "synthetic assistant output"}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func (p *prefixSyntheticProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("synthetic")}}, "stop", p.nextUsage(), nil
}

type simTurn struct {
	Turn              int            `json:"turn"`
	Event             string         `json:"event"`
	RequestTokensEst  int            `json:"request_tokens_estimate"`
	PreviousTokensEst int            `json:"previous_request_tokens_estimate"`
	StableRatio       float64        `json:"prefix_stable_ratio_vs_previous"`
	PrefixRegressed   bool           `json:"prefix_regressed"`
	Metrics           RequestMetrics `json:"metrics"`
}

func syntheticToolPayload(turn, size int) string {
	prefix := fmt.Sprintf("synthetic non-security response segment=%d ", turn)
	if len(prefix) >= size {
		return prefix[:size]
	}
	return prefix + strings.Repeat("x", size-len(prefix))
}

func run20TurnWorkerSimulation(t *testing.T, recorder *Recorder, baseCtx context.Context) ([]simTurn, []llm.CompletionRequest) {
	return run20TurnWorkerSimulationWithConfig(t, recorder, baseCtx, compaction.Config{ContextWindow: 60000, MaxOutputTokens: 8000})
}

func run20TurnWorkerSimulationWithConfig(t *testing.T, recorder *Recorder, baseCtx context.Context, compactionCfg compaction.Config) ([]simTurn, []llm.CompletionRequest) {
	t.Helper()
	system := []string{"synthetic worker system prefix", "stable worker rules; no production prompt text"}
	tools := []llm.ToolSchema{{
		Name:        "Read",
		Description: "read a synthetic file",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
	}}
	history := []llm.Message{
		llm.UserText("synthetic worker goal: inspect synthetic fixture only"),
		{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "tool-0", Name: "Read", Input: json.RawMessage(`{"path":"synthetic/0.txt"}`)}}},
		{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText("tool-0", syntheticToolPayload(0, 16000), false)}},
	}
	// Small synthetic window: the legacy 60% micro threshold is first crossed at
	// turn 6 (6 x 16KB results), so turn 6 is the first in-place fold.
	compactor := compaction.New(compactionCfg, nil)

	var captured []RequestMetrics
	ctx := WithRequestMetricsSink(baseCtx, func(m RequestMetrics) { captured = append(captured, m) })
	ctx = transcript.WithSessionID(ctx, "exp0-worker-g13")

	provider := &prefixSyntheticProvider{}
	recorder.inner = provider

	var turns []simTurn
	var requests []llm.CompletionRequest
	prevTokens := 0
	for turn := 1; turn <= 20; turn++ {
		event := ""
		if turn == 10 {
			event = "readback_tail_append"
			history = append(history,
				llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "read-history-10", Name: "read_history", Input: json.RawMessage(`{"ref":"tool-0"}`)}}},
				llm.Message{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText("read-history-10", syntheticToolPayload(100, 400), false)}},
			)
		}
		history = compactor.Pre(context.Background(), history, 0)
		req := llm.CompletionRequest{System: system, Tools: tools, Messages: append([]llm.Message(nil), history...), MaxTokens: 1024}
		before := len(captured)
		for range recorder.Stream(ctx, req) {
		}
		if len(captured) != before+1 {
			t.Fatalf("turn %d: captured %d metrics rows want 1", turn, len(captured)-before)
		}
		m := captured[len(captured)-1]
		requestTokens := len(canonicalRequestPrefixBytes(req)) / 4
		if turn == 6 && !(m.PrefixStableTokensEstimate < prevTokens) {
			t.Fatalf("turn 6 fold did not reduce common prefix: stable=%d prev=%d", m.PrefixStableTokensEstimate, prevTokens)
		}
		regressed := prevTokens > 0 && m.PrefixStableTokensEstimate < prevTokens
		ratio := 0.0
		if prevTokens > 0 {
			ratio = float64(m.PrefixStableTokensEstimate) / float64(prevTokens)
		}
		effectiveEvent := event
		if turn == 6 {
			if compactionCfg.MicroMode == compaction.MicroModeFreezeAppend {
				effectiveEvent = "fold_triggered_freeze_append"
			} else {
				effectiveEvent = "fold_triggered_legacy_micro"
			}
		} else if regressed && effectiveEvent == "" {
			effectiveEvent = "legacy_in_place_fold"
		}
		turns = append(turns, simTurn{
			Turn: turn, Event: effectiveEvent, RequestTokensEst: requestTokens,
			PreviousTokensEst: prevTokens, StableRatio: ratio, PrefixRegressed: regressed, Metrics: m,
		})
		requests = append(requests, req)
		prevTokens = requestTokens

		id := fmt.Sprintf("tool-%d", turn)
		history = append(history,
			llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: id, Name: "Read", Input: json.RawMessage(fmt.Sprintf(`{"path":"synthetic/%d.txt"}`, turn))}}},
			llm.Message{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText(id, syntheticToolPayload(turn, 16000), false)}},
		)
	}
	return turns, requests
}

// TestPrefixStable20TurnWorkerConversationBaseline covers the switch-independent
// measurement path with the legacy compaction mode (CTX_APPEND_MICRO off).
func TestPrefixStable20TurnWorkerConversationBaseline(t *testing.T) {
	recorder := Wrap(nil, nil, "synthetic", "profile", "", "", func() bool { return false })
	turns, requests := run20TurnWorkerSimulation(t, recorder, context.Background())
	if len(turns) != 20 || len(requests) != 20 {
		t.Fatalf("turns=%d requests=%d want 20/20", len(turns), len(requests))
	}
	firstSys, firstTools := turns[0].Metrics.SystemHash, turns[0].Metrics.ToolsHash
	if firstSys == "" || firstTools == "" {
		t.Fatal("system_hash and tools_hash must be recorded")
	}
	if turns[0].Metrics.PrefixStableTokensEstimate != 0 {
		t.Fatalf("first turn stable prefix=%d want 0", turns[0].Metrics.PrefixStableTokensEstimate)
	}
	for _, turn := range turns {
		if turn.Metrics.SystemHash != firstSys || turn.Metrics.ToolsHash != firstTools {
			t.Fatalf("turn %d hashes changed: %+v", turn.Turn, turn.Metrics)
		}
		want := syntheticTurnUsage(turn.Turn)
		if turn.Metrics.CacheReadTokens != want.CacheReadTokens || turn.Metrics.CacheWriteTokens != want.CacheWriteTokens {
			t.Fatalf("turn %d synthetic provider cache fields mismatch: %+v want %+v", turn.Turn, turn.Metrics, want)
		}
		if turn.Metrics.UncachedInputTokens != UncachedInputTokens(want) {
			t.Fatalf("turn %d uncached=%d want %d", turn.Turn, turn.Metrics.UncachedInputTokens, UncachedInputTokens(want))
		}
	}
	for _, turn := range turns[1:5] {
		if turn.Metrics.PrefixStableTokensEstimate != turn.PreviousTokensEst {
			t.Fatalf("pre-fold turn %d stable=%d want append-stable previous=%d", turn.Turn, turn.Metrics.PrefixStableTokensEstimate, turn.PreviousTokensEst)
		}
	}
	for _, turn := range turns[5:] {
		if !turn.PrefixRegressed {
			t.Fatalf("turn %d expected legacy fold regression: stable=%d previous=%d", turn.Turn, turn.Metrics.PrefixStableTokensEstimate, turn.PreviousTokensEst)
		}
	}
	if len(requests[9].Messages) == 0 || requests[9].Messages[len(requests[9].Messages)-1].Content[0].ToolUseID != "read-history-10" {
		t.Fatal("turn 10 readback tail result missing from request")
	}
	for _, turn := range turns {
		b, _ := json.Marshal(turn)
		t.Logf("prefix_stability %s", b)
	}
}

// TestPrefixStable20TurnWorkerConversationFreezeAppend covers the G1.3/G5.1
// switch-on path: with CTX_APPEND_MICRO wired to freeze_append, turn 6 folds
// eligible old results once, and from turn 7 onward the public request prefix
// no longer regresses. Local prefix_stable_tokens_estimate and provider cache_read
// remain separate fields in every metrics row and in the emitted report log.
func TestPrefixStable20TurnWorkerConversationFreezeAppend(t *testing.T) {
	recorder := Wrap(nil, nil, "synthetic", "profile", "", "", func() bool { return false })
	cfg := compaction.Config{
		ContextWindow:    60000,
		MaxOutputTokens:  8000,
		MicroMode:        compaction.MicroModeFreezeAppend,
		MicroMinAgeTurns: 2,
	}
	turns, requests := run20TurnWorkerSimulationWithConfig(t, recorder, context.Background(), cfg)
	if len(turns) != 20 || len(requests) != 20 {
		t.Fatalf("turns=%d requests=%d want 20/20", len(turns), len(requests))
	}
	firstSys, firstTools := turns[0].Metrics.SystemHash, turns[0].Metrics.ToolsHash
	if firstSys == "" || firstTools == "" {
		t.Fatal("system_hash and tools_hash must be recorded")
	}
	for _, turn := range turns {
		if turn.Metrics.SystemHash != firstSys || turn.Metrics.ToolsHash != firstTools {
			t.Fatalf("turn %d hashes changed: %+v", turn.Turn, turn.Metrics)
		}
		want := syntheticTurnUsage(turn.Turn)
		if turn.Metrics.CacheReadTokens != want.CacheReadTokens || turn.Metrics.CacheWriteTokens != want.CacheWriteTokens {
			t.Fatalf("turn %d provider cache fields mismatch: %+v want %+v", turn.Turn, turn.Metrics, want)
		}
		if turn.Metrics.UncachedInputTokens != UncachedInputTokens(want) {
			t.Fatalf("turn %d uncached=%d want %d", turn.Turn, turn.Metrics.UncachedInputTokens, UncachedInputTokens(want))
		}
	}
	if turns[5].Event != "fold_triggered_freeze_append" || !turns[5].PrefixRegressed {
		t.Fatalf("turn 6 should be the one-time freeze fold and may regress once: %+v", turns[5])
	}
	for _, turn := range turns[6:] {
		if turn.PrefixRegressed {
			t.Fatalf("turn %d regressed after freeze fold: stable=%d previous=%d", turn.Turn, turn.Metrics.PrefixStableTokensEstimate, turn.PreviousTokensEst)
		}
		if turn.Metrics.PrefixStableTokensEstimate != turn.PreviousTokensEst {
			t.Fatalf("turn %d stable=%d want strict append to previous request=%d", turn.Turn, turn.Metrics.PrefixStableTokensEstimate, turn.PreviousTokensEst)
		}
	}
	if len(requests[9].Messages) == 0 || requests[9].Messages[len(requests[9].Messages)-1].Content[0].ToolUseID != "read-history-10" {
		t.Fatal("turn 10 readback tail result missing from request")
	}
	var folded, directories int
	for _, m := range requests[5].Messages {
		for _, b := range m.Content {
			if b.Type == llm.BlockToolResult {
				var text strings.Builder
				for _, cb := range b.Content {
					text.WriteString(cb.Text)
				}
				if strings.HasPrefix(text.String(), "[Result folded: ref=") {
					folded++
				}
			}
		}
		if strings.HasPrefix(m.Text(), "[History archive: folded tool results available by ref: ") {
			directories++
		}
	}
	if folded != 4 || directories != 1 {
		t.Fatalf("turn 6 freeze fold markers=%d directories=%d want 4/1", folded, directories)
	}
	for _, turn := range turns {
		b, _ := json.Marshal(turn)
		t.Logf("prefix_stability_switch_on %s", b)
		t.Logf("cache_fields turn=%d local_prefix_stable_tokens_estimate=%d provider_cache_read_tokens=%d provider_cache_write_tokens=%d uncached_input_tokens=%d",
			turn.Turn, turn.Metrics.PrefixStableTokensEstimate, turn.Metrics.CacheReadTokens, turn.Metrics.CacheWriteTokens, turn.Metrics.UncachedInputTokens)
	}
}

func TestCompletePathRecordsRequestMetrics(t *testing.T) {
	system := []string{"synthetic complete system"}
	tools := []llm.ToolSchema{{Name: "Read", Description: "read", InputSchema: map[string]any{"type": "object"}}}
	recorder := Wrap(&prefixSyntheticProvider{}, nil, "synthetic", "profile", "", "", func() bool { return false })
	var metrics []RequestMetrics
	ctx := WithRequestMetricsSink(transcript.WithSessionID(context.Background(), "exp0-worker-complete"), func(m RequestMetrics) {
		metrics = append(metrics, m)
	})
	req := llm.CompletionRequest{System: system, Tools: tools, Messages: []llm.Message{llm.UserText("synthetic")}}
	for i := 0; i < 2; i++ {
		if _, _, _, err := recorder.Complete(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if len(metrics) != 2 {
		t.Fatalf("metrics=%d want 2", len(metrics))
	}
	if metrics[0].PrefixStableTokensEstimate != 0 {
		t.Fatalf("first Complete stable=%d want 0", metrics[0].PrefixStableTokensEstimate)
	}
	if metrics[1].PrefixStableTokensEstimate != len(canonicalRequestPrefixBytes(req))/4 {
		t.Fatalf("identical repeated Complete stable=%d want full request=%d", metrics[1].PrefixStableTokensEstimate, len(canonicalRequestPrefixBytes(req))/4)
	}
	if metrics[1].CacheReadTokens != syntheticTurnUsage(2).CacheReadTokens || metrics[1].UncachedInputTokens != UncachedInputTokens(syntheticTurnUsage(2)) {
		t.Fatalf("Complete cache metrics=%+v", metrics[1])
	}
}

func TestPrefixStableLedgerPersists20Turns(t *testing.T) {
	pg := openUsageTestPG(t)
	profile := "g13-prefix-" + uuid.NewString()
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })
	recorder := Wrap(nil, pg, "synthetic", profile, "", "", func() bool { return false })
	turns, _ := run20TurnWorkerSimulation(t, recorder, context.Background())

	rows, err := pg.Query(`SELECT COALESCE(system_hash,''), COALESCE(tools_hash,''), COALESCE(prefix_stable_tokens_estimate,-1), cache_read, cache_write, COALESCE(uncached_input_tokens,-1), input_tokens
FROM llm_usage WHERE profile_name=$1 ORDER BY id`, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got int
	for rows.Next() {
		if got >= len(turns) {
			t.Fatal("more ledger rows than simulated turns")
		}
		var sysHash, toolsHash string
		var stable, cacheRead, cacheWrite, uncached, input int
		if err := rows.Scan(&sysHash, &toolsHash, &stable, &cacheRead, &cacheWrite, &uncached, &input); err != nil {
			t.Fatal(err)
		}
		want := turns[got].Metrics
		if sysHash != want.SystemHash || toolsHash != want.ToolsHash {
			t.Fatalf("row %d hashes=%q/%q want %q/%q", got+1, sysHash, toolsHash, want.SystemHash, want.ToolsHash)
		}
		if stable != want.PrefixStableTokensEstimate || cacheRead != want.CacheReadTokens || cacheWrite != want.CacheWriteTokens || uncached != want.UncachedInputTokens {
			t.Fatalf("row %d stable/cache=%d/%d/%d/%d want %d/%d/%d/%d", got+1, stable, cacheRead, cacheWrite, uncached, want.PrefixStableTokensEstimate, want.CacheReadTokens, want.CacheWriteTokens, want.UncachedInputTokens)
		}
		if input != syntheticTurnUsage(got+1).InputTokens {
			t.Fatalf("row %d input=%d want synthetic input", got+1, input)
		}
		got++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if got != 20 {
		t.Fatalf("ledger rows=%d want 20", got)
	}
	var legacyStatus string
	if err := pg.QueryRow(`SELECT COALESCE(usage_status,'') FROM llm_usage WHERE profile_name=$1 LIMIT 1`, profile).Scan(&legacyStatus); err != nil {
		t.Fatal(err)
	}
	if legacyStatus != db.UsageStatusReported {
		t.Fatalf("usage_status=%q want reported from synthetic provider", legacyStatus)
	}
}
