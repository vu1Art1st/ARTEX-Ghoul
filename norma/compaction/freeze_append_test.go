package compaction

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

func freezePayload(turn, size int) string {
	prefix := fmt.Sprintf("synthetic freeze tool result turn=%d ", turn)
	if len(prefix) >= size {
		return prefix[:size]
	}
	return prefix + strings.Repeat("z", size-len(prefix))
}

func buildFreezeHistory(turns int, payloadSize int) []llm.Message {
	history := []llm.Message{
		llm.UserText("synthetic task: run synthetic tools only"),
		{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "tool-0", Name: "Read", Input: json.RawMessage(`{"path":"synthetic/0.txt"}`)}}},
		{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText("tool-0", freezePayload(0, payloadSize), false)}},
	}
	return history
}

func appendFreezeTurn(history []llm.Message, turn, payloadSize int) []llm.Message {
	id := fmt.Sprintf("tool-%d", turn)
	return append(history,
		llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: id, Name: "Read", Input: json.RawMessage(fmt.Sprintf(`{"path":"synthetic/%d.txt"}`, turn))}}},
		llm.Message{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText(id, freezePayload(turn, payloadSize), false)}},
	)
}

func canonicalMessages(t *testing.T, msgs []llm.Message) []byte {
	t.Helper()
	b, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// canonicalMessageStream length-delimits each message like the request-prefix
// instrumentation, so appending a message preserves the previous stream exactly.
func canonicalMessageStream(t *testing.T, msgs []llm.Message) []byte {
	t.Helper()
	var out []byte
	for _, m := range msgs {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, []byte(fmt.Sprintf("%d:", len(b)))...)
		out = append(out, b...)
		out = append(out, '\n')
	}
	return out
}

func containsMarkerPrefix(msgs []llm.Message) bool {
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Type == llm.BlockToolResult && strings.Contains(resultText(b), freezeMarkerPrefix) {
				return true
			}
		}
	}
	return false
}

func markerFor(t *testing.T, msgs []llm.Message, toolUseID string) string {
	t.Helper()
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Type == llm.BlockToolResult && b.ToolUseID == toolUseID {
				return resultText(b)
			}
		}
	}
	t.Fatalf("tool result %s not found", toolUseID)
	return ""
}

func directoryRefs(msgs []llm.Message) []string {
	for i := len(msgs) - 1; i >= 0; i-- {
		text := msgs[i].Text()
		if strings.HasPrefix(text, freezeDirectoryPrefix) {
			inner := strings.TrimPrefix(text, freezeDirectoryPrefix)
			if idx := strings.Index(inner, ". Use the history read tool"); idx >= 0 {
				inner = inner[:idx]
			}
			if inner == "" {
				return nil
			}
			return strings.Split(inner, ", ")
		}
	}
	return nil
}

// TestFreezeAppend20TurnPrefixStable verifies G5.1: on turn 8 the first
// freeze_append fold replaces only results aged >= MicroMinAgeTurns with a
// deterministic marker and appends one incremental archive directory. Turns
// 9..20 must be strict byte-prefix extensions of turn 8 (the cacheable prefix
// never regresses). The legacy mode control below changes middle blocks again
// on turns 9 and 10.
func TestFreezeAppend20TurnPrefixStable(t *testing.T) {
	const payloadSize = 12000
	cfg := Config{ContextWindow: 60000, MaxOutputTokens: 8000, MicroMode: MicroModeFreezeAppend, MicroMinAgeTurns: 2}
	c := New(cfg, nil)
	history := buildFreezeHistory(8, payloadSize)
	var requests [][]llm.Message
	firstFoldTurn := 0
	for turn := 1; turn <= 20; turn++ {
		before := len(history)
		out := c.Pre(context.Background(), history, 0)
		if containsMarkerPrefix(out) && firstFoldTurn == 0 {
			firstFoldTurn = turn
			if len(out) != before+1 {
				t.Fatalf("turn %d fold should append exactly one directory message: before=%d after=%d", turn, before, len(out))
			}
		}
		history = out
		requests = append(requests, append([]llm.Message(nil), history...))
		if turn < 20 {
			history = appendFreezeTurn(history, turn, payloadSize)
		}
	}
	if firstFoldTurn != 8 {
		t.Fatalf("first freeze fold at turn %d, want 8", firstFoldTurn)
	}

	// Marker is byte-exact and its bytes/sha256 describe the original content.
	turn8 := requests[7]
	original := freezePayload(0, payloadSize)
	wantMarker := fmt.Sprintf("[Result folded: ref=tool-0 bytes=%d sha256=%x]", len(original), sha256.Sum256([]byte(original)))
	if got := markerFor(t, turn8, "tool-0"); got != wantMarker {
		t.Fatalf("tool-0 marker = %q, want %q", got, wantMarker)
	}
	refs := directoryRefs(turn8)
	if strings.Join(refs, ",") != "tool-0,tool-1,tool-2,tool-3,tool-4,tool-5" {
		t.Fatalf("turn 8 archive directory refs = %v, want tool-0..tool-5 (min age 2)", refs)
	}
	for _, id := range []string{"tool-6", "tool-7"} {
		if got := markerFor(t, turn8, id); !strings.HasPrefix(got, "synthetic freeze tool result") {
			t.Fatalf("%s must not be folded at turn 8 (too new), got %q", id, got)
		}
	}

	base := canonicalMessageStream(t, turn8)
	for i := 8; i < 20; i++ {
		cur := canonicalMessageStream(t, requests[i])
		if len(cur) < len(base) || string(cur[:len(base)]) != string(base) {
			common := 0
			for common < len(base) && common < len(cur) && base[common] == cur[common] {
				common++
			}
			t.Fatalf("turn %d request is not a byte-prefix extension of turn 8 (cache prefix regressed): base=%d cur=%d common=%d baseMsgs=%d curMsgs=%d baseAt=%q curAt=%q", i+1, len(base), len(cur), common, len(turn8), len(requests[i]), string(base[common:min(common+80, len(base))]), string(cur[common:min(common+80, len(cur))]))
		}
		if got := markerFor(t, requests[i], "tool-0"); got != wantMarker {
			t.Fatalf("turn %d changed tool-0 marker: %q", i+1, got)
		}
	}

	// The archive directory lists only incremental new refs and is appended once.
	dirCount := 0
	for _, m := range requests[19] {
		if strings.HasPrefix(m.Text(), freezeDirectoryPrefix) {
			dirCount++
		}
	}
	if dirCount != 1 {
		t.Fatalf("turn 20 archive directory count=%d, want 1", dirCount)
	}
	if directoryText := "tool-0, tool-1, tool-2, tool-3, tool-4, tool-5"; strings.Join(directoryRefs(requests[19]), ", ") != directoryText {
		t.Fatalf("turn 20 directory refs=%v, want %s", directoryRefs(requests[19]), directoryText)
	}

	// Pre idempotence and no nested fold markers.
	beforeJSON := canonicalMessages(t, requests[19])
	again, changed := c.microCompact(requests[19])
	if changed {
		t.Fatal("repeat microCompact must be a no-op after freeze")
	}
	if string(canonicalMessages(t, again)) != string(beforeJSON) {
		t.Fatal("repeat microCompact changed messages")
	}
	forced := c.Pre(context.Background(), requests[19], 1_000_000)
	if string(canonicalMessages(t, forced)) != string(beforeJSON) {
		t.Fatal("forced repeat Pre changed frozen messages")
	}
	if strings.Count(string(beforeJSON), freezeMarkerPrefix) != 6 {
		t.Fatalf("nested/duplicate fold markers detected: %d", strings.Count(string(beforeJSON), freezeMarkerPrefix))
	}
}

func TestFreezeAppendPreservesOriginalInput(t *testing.T) {
	const payloadSize = 12000
	c := New(Config{ContextWindow: 60000, MaxOutputTokens: 8000, MicroMode: MicroModeFreezeAppend, MicroMinAgeTurns: 2}, nil)
	history := buildFreezeHistory(8, payloadSize)
	for turn := 1; turn <= 7; turn++ {
		history = appendFreezeTurn(history, turn, payloadSize)
	}
	original := freezePayload(0, payloadSize)
	out, changed := c.microCompact(history)
	if !changed {
		t.Fatal("expected freeze fold to change history")
	}
	// The caller's input slice/block content must remain intact for the
	// persistent transcript / original store to read back.
	if got := resultText(history[2].Content[0]); got != original {
		t.Fatal("microCompact mutated the passed-in original message content")
	}
	if !strings.HasPrefix(resultText(out[2].Content[0]), freezeMarkerPrefix) {
		t.Fatal("folded output missing marker")
	}
}

func TestFreezeAppendLegacyRemainsDefault(t *testing.T) {
	c := New(Config{ContextWindow: 60000, MaxOutputTokens: 8000}, nil)
	if c.cfg.MicroMode != "" && c.cfg.MicroMode != MicroModeLegacy {
		t.Fatalf("default MicroMode=%q want legacy", c.cfg.MicroMode)
	}
	if c.cfg.MicroMinAgeTurns < 2 {
		t.Fatalf("default MicroMinAgeTurns=%d want >=2", c.cfg.MicroMinAgeTurns)
	}
	history := buildFreezeHistory(8, 12000)
	for turn := 1; turn <= 7; turn++ {
		history = appendFreezeTurn(history, turn, 12000)
	}
	out, changed := c.microCompact(history)
	if !changed {
		t.Fatal("legacy mode must still clear old results")
	}
	if containsMarkerPrefix(out) {
		t.Fatal("legacy mode must not emit freeze markers")
	}
	if !strings.Contains(resultText(out[2].Content[0]), microClearedMessage) {
		t.Fatal("legacy mode must keep the historical cleared marker")
	}
}

func TestFreezeAppendLegacyControlChangesMiddleBlocks(t *testing.T) {
	const payloadSize = 16000
	c := New(Config{ContextWindow: 60000, MaxOutputTokens: 8000}, nil)
	history := buildFreezeHistory(8, payloadSize)
	var requests [][]llm.Message
	for turn := 1; turn <= 10; turn++ {
		history = c.Pre(context.Background(), history, 0)
		requests = append(requests, append([]llm.Message(nil), history...))
		// Turns 1-2 carry only non-compactable text, so the 6th compactable
		// result arrives on turn 8 (first legacy fold). After that each turn adds
		// one result and legacy clears one more old block in place.
		if turn <= 2 {
			history = append(history, llm.UserText("synthetic filler without tool results"))
		} else {
			history = appendFreezeTurn(history, turn, payloadSize)
		}
	}
	// Legacy folds at turn 8 and again changes earlier blocks on turns 9 and 10.
	for _, turn := range []int{8, 9} {
		base := canonicalMessageStream(t, requests[turn-1])
		next := canonicalMessageStream(t, requests[turn])
		common := 0
		for common < len(base) && common < len(next) && base[common] == next[common] {
			common++
		}
		if common >= len(base) {
			t.Fatalf("legacy turn %d did not rewrite an earlier block (prefix stayed intact)", turn+1)
		}
	}
}

// TestFreezeAppendLegacyOffByteEqual verifies that leaving MicroMode unset (the
// default when CTX_APPEND_MICRO is off) produces byte-identical output to the
// explicit legacy mode, and neither emits freeze markers.
func TestFreezeAppendLegacyOffByteEqual(t *testing.T) {
	history := buildFreezeHistory(8, 12000)
	for turn := 1; turn <= 7; turn++ {
		history = appendFreezeTurn(history, turn, 12000)
	}
	run := func(cfg Config) []byte {
		c := New(cfg, nil)
		out := c.Pre(context.Background(), history, 0)
		if containsMarkerPrefix(out) {
			t.Fatal("legacy-equivalent mode emitted a freeze marker")
		}
		return canonicalMessages(t, out)
	}
	off := run(Config{ContextWindow: 60000, MaxOutputTokens: 8000})
	legacy := run(Config{ContextWindow: 60000, MaxOutputTokens: 8000, MicroMode: MicroModeLegacy, MicroMinAgeTurns: 2})
	if !bytes.Equal(off, legacy) {
		t.Fatal("flag-off default Config differs from explicit legacy Config")
	}
}

// TestFreezeAppendRespectsAgeAndCompactableTools exercises the eligibility
// rules: only compactableTools results older than MicroMinAgeTurns fold, and an
// ordinary result that resembles a marker prefix is not mistaken for one.
func TestFreezeAppendRespectsAgeAndCompactableTools(t *testing.T) {
	use := func(id, name string) llm.Message {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: id, Name: name, Input: json.RawMessage(`{"path":"synthetic"}`)}}}
	}
	result := func(id, body string) llm.Message {
		return llm.Message{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText(id, body, false)}}
	}
	markerLike := "[Result folded: ref=older-read bytes=1 sha256=deadbeef]"
	history := []llm.Message{
		llm.UserText("synthetic task"),
		use("old-ls", "LS"), result("old-ls", "non-compactable old result"),
		use("old-read", "Read"), result("old-read", markerLike),
		use("recent-read", "Read"), result("recent-read", "recent result"),
		use("newest-read", "Read"), result("newest-read", "newest result"),
	}
	c := New(Config{ContextWindow: 60000, MaxOutputTokens: 8000, MicroMode: MicroModeFreezeAppend, MicroMinAgeTurns: 2}, nil)
	out, changed := c.microCompact(history)
	if !changed {
		t.Fatal("expected at least one eligible old compactable result to fold")
	}
	if got := markerFor(t, out, "old-ls"); got != "non-compactable old result" {
		t.Fatalf("non-compactable LS result was folded/changed: %q", got)
	}
	for _, id := range []string{"recent-read", "newest-read"} {
		if got := markerFor(t, out, id); !strings.HasPrefix(got, "recent") && !strings.HasPrefix(got, "newest") {
			t.Fatalf("%s younger than MicroMinAgeTurns was folded: %q", id, got)
		}
	}
	want := fmt.Sprintf("[Result folded: ref=old-read bytes=%d sha256=%x]", len(markerLike), sha256.Sum256([]byte(markerLike)))
	if got := markerFor(t, out, "old-read"); got != want {
		t.Fatalf("marker-like original text should be hashed and folded: got %q want %q", got, want)
	}
	if refs := directoryRefs(out); strings.Join(refs, ",") != "old-read" {
		t.Fatalf("archive directory refs = %v, want [old-read]", refs)
	}
	// Re-running must keep the marker and not nest a second marker.
	again, changed := c.microCompact(out)
	if changed || !bytes.Equal(canonicalMessages(t, again), canonicalMessages(t, out)) {
		t.Fatal("repeat microCompact changed frozen output")
	}
	if strings.Count(canonicalMessagesString(t, out), freezeMarkerPrefix) != 1 {
		t.Fatalf("expected exactly one folded marker, got %s", canonicalMessagesString(t, out))
	}
}

func canonicalMessagesString(t *testing.T, msgs []llm.Message) string {
	t.Helper()
	b, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestFreezeAppendOriginalReadableFromTranscript verifies that folding never
// destroys the raw history persisted before the fold: the transcript store still
// reconstructs every original tool result in full after 20 turns.
func TestFreezeAppendOriginalReadableFromTranscript(t *testing.T) {
	const payloadSize = 12000
	store := transcript.NewStore(t.TempDir())
	sessionID := transcript.NewSessionID()
	writer := store.NewWriter(sessionID, "")
	c := New(Config{ContextWindow: 60000, MaxOutputTokens: 8000, MicroMode: MicroModeFreezeAppend, MicroMinAgeTurns: 2}, nil)
	history := buildFreezeHistory(8, payloadSize)
	for _, m := range history {
		writer.RecordMessage(m, llm.Usage{})
	}
	for turn := 1; turn <= 20; turn++ {
		history = c.Pre(context.Background(), history, 0)
		if turn < 20 {
			before := len(history)
			history = appendFreezeTurn(history, turn, payloadSize)
			for _, m := range history[before:] {
				writer.RecordMessage(m, llm.Usage{})
			}
		}
	}
	if !containsMarkerPrefix(history) {
		t.Fatal("expected folded markers in the model-facing history")
	}
	if err := writer.Err(); err != nil {
		t.Fatalf("transcript writer error: %v", err)
	}
	recs, err := store.Load(store.MainPath(sessionID))
	if err != nil {
		t.Fatalf("load transcript: %v", err)
	}
	msgs, _ := transcript.Messages(recs)
	if containsMarkerPrefix(msgs) {
		t.Fatal("raw transcript must not contain folded markers")
	}
	seen := make(map[string]string)
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Type == llm.BlockToolResult {
				seen[b.ToolUseID] = resultText(b)
			}
		}
	}
	for turn := 0; turn < 20; turn++ {
		id := fmt.Sprintf("tool-%d", turn)
		if seen[id] != freezePayload(turn, payloadSize) {
			t.Fatalf("transcript original for %s missing or altered (len=%d)", id, len(seen[id]))
		}
	}
}
