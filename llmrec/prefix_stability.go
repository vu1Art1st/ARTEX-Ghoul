package llmrec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/Autumn-27/norma/llm"
)

// PrefixStableEstimateBasis documents how prefix_stable_tokens_estimate is
// computed. It is deliberately a local byte-prefix estimate, not a server-side
// prompt-cache measurement; cache_read_tokens/cache_write_tokens recorded on
// the same row are the provider-reported values and must be reported separately.
const PrefixStableEstimateBasis = "canonical_request_common_prefix_bytes_div_4"

const (
	// Keep only a bounded number of recent requests per Recorder so a long-lived
	// process does not retain every session's prompt forever. LRU eviction is
	// based on observation order; evicted sessions start a new baseline.
	maxPrefixTrackerSessions = 64
	maxPrefixTrackerBytes    = 32 << 20
)

// RequestMetrics are the per-request cache-instrumentation fields recorded by
// llmrec. CacheReadTokens/CacheWriteTokens/UncachedInputTokens come from the
// provider usage report (or its normalized input-cache arithmetic); the prefix
// estimate is derived locally from request bytes vs the previous request.
type RequestMetrics struct {
	SystemHash                 string `json:"system_hash"`
	ToolsHash                  string `json:"tools_hash"`
	PrefixStableBytes          int    `json:"prefix_stable_bytes"`
	PrefixStableTokensEstimate int    `json:"prefix_stable_tokens_estimate"`
	CacheReadTokens            int    `json:"cache_read_tokens"`
	CacheWriteTokens           int    `json:"cache_write_tokens"`
	UncachedInputTokens        int    `json:"uncached_input_tokens"`
}

type requestMetricsSinkKey struct{}

// WithRequestMetricsSink attaches a callback receiving per-request metrics at
// the same terminal point the usage ledger row is written. It is useful for
// offline/synthetic observers and tests; no callback is required in production.
func WithRequestMetricsSink(ctx context.Context, sink func(RequestMetrics)) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestMetricsSinkKey{}, sink)
}

func reportRequestMetrics(ctx context.Context, metrics RequestMetrics) {
	if ctx == nil {
		return
	}
	if sink, _ := ctx.Value(requestMetricsSinkKey{}).(func(RequestMetrics)); sink != nil {
		sink(metrics)
	}
}

func effectiveSystemText(segments []string) string {
	parts := make([]string, 0, len(segments))
	for _, s := range segments {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// HashSystem returns the SHA-256 of the effective system prompt text (system
// segments joined exactly as the provider adapters join them).
func HashSystem(segments []string) string {
	return sha256Hex(effectiveSystemText(segments))
}

// HashTools returns the SHA-256 of the canonical JSON tool schema list. Map
// keys are sorted by encoding/json, so identical schemas hash identically.
func HashTools(tools []llm.ToolSchema) string {
	if len(tools) == 0 {
		return sha256Hex("[]")
	}
	payload := make([]llm.ToolSchema, len(tools))
	copy(payload, tools)
	b, err := json.Marshal(payload)
	if err != nil {
		return sha256Hex(fmt.Sprintf("marshal_error:%s|%v", err, payload))
	}
	return sha256Hex(string(b))
}

func appendCanonicalPart(dst, part []byte) []byte {
	dst = strconv.AppendInt(dst, int64(len(part)), 10)
	dst = append(dst, ':')
	dst = append(dst, part...)
	dst = append(dst, '\n')
	return dst
}

// canonicalRequestPrefixBytes builds a length-delimited canonical byte stream:
// system, tools, then each message in order. Appending a new message leaves the
// previous stream as an exact prefix, while an in-place edit of any old message
// truncates the common prefix at that message block.
func canonicalRequestPrefixBytes(req llm.CompletionRequest) []byte {
	tools := req.Tools
	if tools == nil {
		tools = []llm.ToolSchema{}
	}
	var out []byte
	out = appendCanonicalPart(out, []byte(effectiveSystemText(req.System)))
	toolsJSON, err := json.Marshal(tools)
	if err != nil {
		toolsJSON = []byte(fmt.Sprintf("marshal_error:%s|%v", err, tools))
	}
	out = appendCanonicalPart(out, toolsJSON)
	for _, msg := range req.Messages {
		msgJSON, err := json.Marshal(msg)
		if err != nil {
			msgJSON = []byte(fmt.Sprintf("marshal_error:%s|%v", err, msg))
		}
		out = appendCanonicalPart(out, msgJSON)
	}
	return out
}

func commonPrefixLen(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

// PrefixStableEstimate compares the current request to the previous request
// for the same session and returns the common canonical prefix length in bytes
// and a local token estimate (bytes / 4). prev may be nil for the first request.
func PrefixStableEstimate(prev, current llm.CompletionRequest) (commonBytes, tokenEstimate int) {
	a := canonicalRequestPrefixBytes(prev)
	b := canonicalRequestPrefixBytes(current)
	commonBytes = commonPrefixLen(a, b)
	tokenEstimate = commonBytes / 4
	return commonBytes, tokenEstimate
}

// UncachedInputTokens computes non-cached prompt tokens. norma normalizes
// input_tokens to include both cache_read and cache_write, so uncached input is
// max(input - cache_read - cache_write, 0), matching G0.4 cost accounting.
func UncachedInputTokens(usage llm.Usage) int {
	v := usage.InputTokens - usage.CacheReadTokens - usage.CacheWriteTokens
	if v < 0 {
		return 0
	}
	return v
}

type prefixTracker struct {
	mu         sync.Mutex
	entries    map[string][]byte
	order      []string
	totalBytes int
}

func newPrefixTracker() *prefixTracker {
	return &prefixTracker{entries: make(map[string][]byte)}
}

func (t *prefixTracker) observe(session string, req llm.CompletionRequest) (systemHash, toolsHash string, stableBytes, stableTokens int) {
	systemHash = HashSystem(req.System)
	toolsHash = HashTools(req.Tools)
	payload := canonicalRequestPrefixBytes(req)

	t.mu.Lock()
	defer t.mu.Unlock()
	if prev, ok := t.entries[session]; ok {
		stableBytes = commonPrefixLen(prev, payload)
		stableTokens = stableBytes / 4
		t.totalBytes -= len(prev)
		delete(t.entries, session)
		for i, key := range t.order {
			if key == session {
				t.order = append(t.order[:i], t.order[i+1:]...)
				break
			}
		}
	}
	t.entries[session] = payload
	t.order = append(t.order, session)
	t.totalBytes += len(payload)
	for len(t.order) > maxPrefixTrackerSessions ||
		(t.totalBytes > maxPrefixTrackerBytes && len(t.order) > 1) {
		oldest := t.order[0]
		t.order = t.order[1:]
		if old, ok := t.entries[oldest]; ok {
			delete(t.entries, oldest)
			t.totalBytes -= len(old)
		}
	}
	return systemHash, toolsHash, stableBytes, stableTokens
}

func (r *Recorder) observeRequest(session string, req llm.CompletionRequest) RequestMetrics {
	tracker := r.prefix
	if tracker == nil {
		tracker = newPrefixTracker()
	}
	systemHash, toolsHash, stableBytes, stableTokens := tracker.observe(session, req)
	return RequestMetrics{
		SystemHash:                 systemHash,
		ToolsHash:                  toolsHash,
		PrefixStableBytes:          stableBytes,
		PrefixStableTokensEstimate: stableTokens,
	}
}
