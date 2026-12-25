package llm

import "testing"

func TestAnthropicUsagePresenceFromFrames(t *testing.T) {
	start, ok, err := parseAnthropicFrame(`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":2,"cache_creation_input_tokens":3}}}`)
	if err != nil || !ok {
		t.Fatalf("message_start parse: ok=%v err=%v", ok, err)
	}
	delta, ok, err := parseAnthropicFrame(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`)
	if err != nil || !ok {
		t.Fatalf("message_delta parse: ok=%v err=%v", ok, err)
	}
	var usage Usage
	usage.Add(start.Usage)
	usage.Add(delta.Usage)
	if usage.InputTokens != 15 || usage.OutputTokens != 5 || usage.CacheReadTokens != 2 || usage.CacheWriteTokens != 3 {
		t.Fatalf("usage=%+v", usage)
	}
	if !usage.HasPresent(UsageFieldAll) {
		t.Fatalf("expected all fields present, got Present=%b Expected=%b", usage.Present, usage.Expected)
	}

	// Explicit all-zero usage is still reported (not missing).
	zeroStart, _, err := parseAnthropicFrame(`{"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`)
	if err != nil {
		t.Fatal(err)
	}
	zeroDelta, _, err := parseAnthropicFrame(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`)
	if err != nil {
		t.Fatal(err)
	}
	var zeroUsage Usage
	zeroUsage.Add(zeroStart.Usage)
	zeroUsage.Add(zeroDelta.Usage)
	if zeroUsage.InputTokens != 0 || zeroUsage.OutputTokens != 0 || !zeroUsage.HasPresent(UsageFieldAll) {
		t.Fatalf("zero usage=%+v Present=%b", zeroUsage, zeroUsage.Present)
	}

	// Input only, no cache fields: partial rather than reported.
	partialStart, _, err := parseAnthropicFrame(`{"type":"message_start","message":{"usage":{"input_tokens":7}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if partialStart.Usage.HasPresent(UsageFieldAll) {
		t.Fatalf("partial usage must not be complete: %+v", partialStart.Usage)
	}
	if partialStart.Usage.Present&UsageFieldCacheRead != 0 || partialStart.Usage.Present&UsageFieldCacheWrite != 0 {
		t.Fatalf("missing cache fields marked present: %b", partialStart.Usage.Present)
	}

	// No usage object at all.
	noUsage, ok, err := parseAnthropicFrame(`{"type":"message_stop"}`)
	if err != nil || !ok {
		t.Fatalf("message_stop parse: ok=%v err=%v", ok, err)
	}
	if noUsage.Usage.Present != 0 {
		t.Fatalf("no usage should have zero presence: %+v", noUsage.Usage)
	}
}

func TestOpenAIUsagePresence(t *testing.T) {
	_, _, usage, hasUsage := parseOpenAIFrame(`{"choices":[{"delta":{"content":"x"}}],"usage":{"prompt_tokens":0,"completion_tokens":0,"prompt_tokens_details":{"cached_tokens":0}}}`, map[int]bool{})
	if !hasUsage {
		t.Fatal("expected usage object")
	}
	if !usage.HasPresent(usage.Expected) || usage.Expected == 0 {
		t.Fatalf("explicit zero usage should be complete: %+v Present=%b Expected=%b", usage, usage.Present, usage.Expected)
	}

	// prompt/completion present but cached_tokens detail omitted -> partial.
	_, _, partial, hasUsage := parseOpenAIFrame(`{"choices":[{"delta":{"content":"x"}}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`, map[int]bool{})
	if !hasUsage {
		t.Fatal("expected usage object")
	}
	if partial.HasPresent(partial.Expected) {
		t.Fatalf("missing cache field must be partial: %+v Present=%b Expected=%b", partial, partial.Present, partial.Expected)
	}

	// Non-streaming response with no usage object has no present fields.
	_, _, noUsage, err := parseOpenAIResponse([]byte(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if noUsage.Present != 0 {
		t.Fatalf("missing usage marked present: %+v", noUsage)
	}
}

func TestResponsesUsagePresence(t *testing.T) {
	ev, ok, err := parseResponsesFrame("response.completed", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0,"input_tokens_details":{"cached_tokens":0}}}}`)
	if err != nil || !ok {
		t.Fatalf("parse: ok=%v err=%v", ok, err)
	}
	if !ev.Usage.HasPresent(ev.Usage.Expected) || ev.Usage.Expected == 0 {
		t.Fatalf("explicit zero responses usage should be complete: %+v", ev.Usage)
	}
	ev, ok, err = parseResponsesFrame("response.completed", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":3}}}`)
	if err != nil || !ok {
		t.Fatalf("parse: ok=%v err=%v", ok, err)
	}
	if ev.Usage.HasPresent(ev.Usage.Expected) {
		t.Fatalf("input-only responses usage should be partial: %+v", ev.Usage)
	}
}
