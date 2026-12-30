package llmrec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"iter"
	"sync"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

func g15Profile() *db.LLMProfile {
	return &db.LLMProfile{
		Name:                "g15-synthetic",
		PriceInputPerM:      2,
		PriceOutputPerM:     1,
		PriceCacheReadPerM:  4,
		PriceCacheWritePerM: 3,
		PriceCurrency:       "USD",
		PriceVersion:        "g15-price-v1",
	}
}

func TestComponentCostPrimaryCategoriesSumAndPricing(t *testing.T) {
	profile := g15Profile()
	record := ComponentCostRecord{
		RequestID:        "req-1",
		Role:             "worker",
		ProfileName:      profile.Name,
		InputTokens:      100,
		OutputTokens:     10,
		CacheReadTokens:  30,
		CacheWriteTokens: 10,
		UsageStatus:      db.UsageStatusReported,
		Segments: []ComponentSegment{
			{SegmentID: "s1", PrimaryCategory: ComponentSystemPrefix, Tokens: 20, CacheReadTokens: 10, CacheWriteTokens: 5},
			{SegmentID: "s2", PrimaryCategory: ComponentToolDefinitions, Tokens: 10, CacheReadTokens: 5},
			{SegmentID: "s3", PrimaryCategory: ComponentUserGoalAndRules, Tokens: 10},
			{SegmentID: "s4", PrimaryCategory: ComponentGraphOrContextRef, Tokens: 10},
			{SegmentID: "s5", PrimaryCategory: ComponentRepeatedHistory, Tokens: 20, CacheReadTokens: 15, CacheWriteTokens: 5, Reread: true},
			{SegmentID: "s6", PrimaryCategory: ComponentHandoff, Tokens: 10, Reread: true},
			{SegmentID: "s7", PrimaryCategory: ComponentReviewOutput, Tokens: 20},
		},
	}
	report, err := AnalyzeComponentCost(ComponentCostInput{
		Records:  []ComponentCostRecord{record},
		Profiles: []*db.LLMProfile{profile},
	})
	if err != nil {
		t.Fatalf("AnalyzeComponentCost() error: %v", err)
	}
	if !report.PrimaryTokensMatchTotal || report.SumPrimaryTokens != 100 || report.TotalInputTokens != 100 {
		t.Fatalf("primary sum=%d total=%d match=%v want 100/100/true", report.SumPrimaryTokens, report.TotalInputTokens, report.PrimaryTokensMatchTotal)
	}
	rr := report.Records[0]
	if !rr.PrimaryTokensMatchTotal || rr.ResidualUnknownTokens != 0 || !rr.Segmented {
		t.Fatalf("record match=%v residual=%d segmented=%v", rr.PrimaryTokensMatchTotal, rr.ResidualUnknownTokens, rr.Segmented)
	}
	for _, c := range ComponentPrimaryCategories {
		if got := rr.PrimaryTokensByCategory[c]; got < 0 {
			t.Fatalf("negative category %s=%d", c, got)
		}
	}
	if rr.PrimaryTokensByCategory[ComponentRepeatedHistory] != 20 {
		t.Fatalf("reread must not double count repeated_history: %d", rr.PrimaryTokensByCategory[ComponentRepeatedHistory])
	}
	if rr.RereadTokensTotal != 30 || rr.RereadTokensByCategory[ComponentRepeatedHistory] != 20 || rr.RereadTokensByCategory[ComponentHandoff] != 10 {
		t.Fatalf("reread slice=%+v total=%d want slice 20+10 total 30", rr.RereadTokensByCategory, rr.RereadTokensTotal)
	}
	wantInputCost, _ := db.UsageCostMicros(100, 0, 30, 10, profile)
	wantTotalCost, _ := db.UsageCostMicros(100, 10, 30, 10, profile)
	if !rr.Priced || rr.InputCostMicros != wantInputCost {
		t.Fatalf("input cost=%d priced=%v want=%d", rr.InputCostMicros, rr.Priced, wantInputCost)
	}
	if rr.TotalCallCostMicros != wantTotalCost {
		t.Fatalf("total call cost=%d want=%d", rr.TotalCallCostMicros, wantTotalCost)
	}
	var categoryCostSum int64
	for _, c := range ComponentPrimaryCategories {
		categoryCostSum += rr.PrimaryCostMicrosByCategory[c]
	}
	if categoryCostSum != wantInputCost {
		t.Fatalf("category cost sum=%d want call input cost=%d", categoryCostSum, wantInputCost)
	}
	var tokenSum int
	for _, c := range ComponentPrimaryCategories {
		tokenSum += report.PrimaryTokensByCategory[c]
	}
	if tokenSum != report.TotalInputTokens {
		t.Fatalf("batch category sum=%d total=%d", tokenSum, report.TotalInputTokens)
	}
	if report.RetransmissionTokens != 0 {
		t.Fatalf("no source key should yield zero retransmission, got %d", report.RetransmissionTokens)
	}
}

func TestComponentCostUnknownWithoutSegmentationAndValidation(t *testing.T) {
	profile := g15Profile()
	report, err := AnalyzeComponentCost(ComponentCostInput{
		Profiles: []*db.LLMProfile{profile},
		Records: []ComponentCostRecord{
			{RequestID: "no-segments", Role: "worker", ProfileName: profile.Name, InputTokens: 50, OutputTokens: 5, CacheReadTokens: 20, CacheWriteTokens: 5},
			{RequestID: "partial-segments", Role: "planner", ProfileName: profile.Name, InputTokens: 50, Segments: []ComponentSegment{
				{PrimaryCategory: ComponentSystemPrefix, Tokens: 30},
			}},
			{RequestID: "unpriced", Role: "custom", InputTokens: 20, OutputTokens: 2, UsageStatus: db.UsageStatusReported},
		},
	})
	if err != nil {
		t.Fatalf("AnalyzeComponentCost() error: %v", err)
	}
	if report.PrimaryTokensMatchTotal != true || report.TotalInputTokens != 120 {
		t.Fatalf("total=%d sum=%d match=%v", report.TotalInputTokens, report.SumPrimaryTokens, report.PrimaryTokensMatchTotal)
	}
	noSeg := report.Records[0]
	if noSeg.Segmented || noSeg.PrimaryTokensByCategory[ComponentUnknown] != 50 || noSeg.SumPrimaryTokens != 50 {
		t.Fatalf("no-segment record=%+v want all 50 unknown", noSeg)
	}
	partial := report.Records[1]
	if !partial.Segmented || partial.PrimaryTokensByCategory[ComponentSystemPrefix] != 30 || partial.PrimaryTokensByCategory[ComponentUnknown] != 20 {
		t.Fatalf("partial record categories=%+v", partial.PrimaryTokensByCategory)
	}
	unpriced := report.Records[2]
	if unpriced.Priced || report.UnpricedCallCount != 1 || report.PricedCallCount != 2 {
		t.Fatalf("unpriced priced=%v counts=%d/%d", unpriced.Priced, report.PricedCallCount, report.UnpricedCallCount)
	}

	_, err = AnalyzeComponentCost(ComponentCostInput{Records: []ComponentCostRecord{{
		RequestID: "too-many", InputTokens: 10,
		Segments: []ComponentSegment{{PrimaryCategory: ComponentSystemPrefix, Tokens: 11}},
	}}})
	if err == nil {
		t.Fatal("segment tokens exceeding input must error rather than double count")
	}
	_, err = AnalyzeComponentCost(ComponentCostInput{Records: []ComponentCostRecord{{
		RequestID: "bad-category", InputTokens: 10,
		Segments: []ComponentSegment{{PrimaryCategory: "invented_category", Tokens: 10}},
	}}})
	if err == nil {
		t.Fatal("invalid primary category must error")
	}
}

func TestComponentCostRetransmissionAndHandoffReviewCalls(t *testing.T) {
	profile := g15Profile()
	fixedSource := "meeting-notes-g15"
	fixedHash := "sha256-synthetic-meeting-notes"
	records := []ComponentCostRecord{
		{RequestID: "planner-1", Role: "planner", ProfileName: profile.Name, InputTokens: 100, OutputTokens: 10,
			Segments: []ComponentSegment{{PrimaryCategory: ComponentGraphOrContextRef, Tokens: 100, SourceID: fixedSource, ContentSHA256: fixedHash}}},
		{RequestID: "worker-1", Role: "worker", ProfileName: profile.Name, InputTokens: 100, OutputTokens: 10,
			Segments: []ComponentSegment{{PrimaryCategory: ComponentRepeatedHistory, Tokens: 100, SourceID: fixedSource, ContentSHA256: fixedHash}}},
		{RequestID: "reviewer-1", Role: "reviewer", ProfileName: profile.Name, InputTokens: 80, OutputTokens: 10,
			Segments: []ComponentSegment{{PrimaryCategory: ComponentReviewOutput, Tokens: 80, SourceID: fixedSource, ContentSHA256: fixedHash}}},
		{RequestID: "handoff-1", Role: "handoff", ProfileName: profile.Name, InputTokens: 60, OutputTokens: 10,
			Segments: []ComponentSegment{{PrimaryCategory: ComponentHandoff, Tokens: 60, SourceID: fixedSource, ContentSHA256: fixedHash}}},
		{RequestID: "worker-2", Role: "worker", ProfileName: profile.Name, InputTokens: 40, OutputTokens: 10,
			Segments: []ComponentSegment{{PrimaryCategory: ComponentRepeatedHistory, Tokens: 40, SourceID: fixedSource, ContentSHA256: fixedHash}}},
		{RequestID: "handoff-2", Role: "planner", ProfileName: profile.Name, InputTokens: 30, OutputTokens: 10,
			Segments: []ComponentSegment{{PrimaryCategory: ComponentHandoff, Tokens: 30}}},
	}
	report, err := AnalyzeComponentCost(ComponentCostInput{Records: records, Profiles: []*db.LLMProfile{profile}})
	if err != nil {
		t.Fatalf("AnalyzeComponentCost() error: %v", err)
	}
	if report.RetransmissionOccurrences != 4 || report.RetransmissionTokens != 100+80+60+40 {
		t.Fatalf("retransmission occurrences=%d tokens=%d want 4/%d", report.RetransmissionOccurrences, report.RetransmissionTokens, 100+80+60+40)
	}
	if report.RetransmissionTokensByRole["reviewer"] != 80 || report.RetransmissionTokensByRole["handoff"] != 60 || report.RetransmissionTokensByRole["worker"] != 140 {
		t.Fatalf("retransmission by role=%+v", report.RetransmissionTokensByRole)
	}
	if report.MultiRoleSourceTokens != 100+100+80+60+40 {
		t.Fatalf("multi-role source tokens=%d want 380", report.MultiRoleSourceTokens)
	}
	if report.HandoffCallCount != 2 || report.ReviewCallCount != 1 || report.HandoffOrReviewExtraCallCount != 3 {
		t.Fatalf("handoff=%d review=%d combined=%d want 2/1/3", report.HandoffCallCount, report.ReviewCallCount, report.HandoffOrReviewExtraCallCount)
	}
	if report.CommunicationCallCountByRole["planner"] != 2 || report.CommunicationCallCountByRole["worker"] != 2 || report.CommunicationCallCountByRole["reviewer"] != 1 || report.CommunicationCallCountByRole["handoff"] != 1 {
		t.Fatalf("communication call counts=%+v", report.CommunicationCallCountByRole)
	}
	if report.PrimaryTokensByCategory[ComponentRepeatedHistory] != 140 {
		t.Fatalf("retransmission must not be added to primary total: repeated_history=%d", report.PrimaryTokensByCategory[ComponentRepeatedHistory])
	}
	if report.SumPrimaryTokens != report.TotalInputTokens || report.TotalInputTokens != 410 {
		t.Fatalf("primary=%d total=%d", report.SumPrimaryTokens, report.TotalInputTokens)
	}
}

type g15CaptureProvider struct {
	mu      sync.Mutex
	calls   int
	digests []string
	usage   llm.Usage
}

func (p *g15CaptureProvider) record(req llm.CompletionRequest) llm.Usage {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	sum := sha256.Sum256(canonicalRequestPrefixBytes(req))
	p.digests = append(p.digests, hex.EncodeToString(sum[:]))
	return p.usage
}

func (p *g15CaptureProvider) Stream(_ context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		u := p.record(req)
		if !yield(llm.StreamEvent{Type: llm.SEMessageStart, Usage: u}, nil) {
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: "synthetic g15 response"}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func (p *g15CaptureProvider) Complete(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	u := p.record(req)
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("synthetic g15 complete")}}, "stop", u, nil
}

func g15SyntheticRequests() []llm.CompletionRequest {
	tools := []llm.ToolSchema{{Name: "Read", Description: "synthetic read", InputSchema: map[string]any{"type": "object"}}}
	return []llm.CompletionRequest{
		{
			System: []string{"synthetic system prefix for g15"},
			Tools:  tools,
			Messages: []llm.Message{
				llm.UserText("synthetic goal and rules"),
			},
		},
		{
			System: []string{"synthetic system prefix for g15"},
			Tools:  tools,
			Messages: []llm.Message{
				llm.UserText("synthetic goal and rules"),
				{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "t1", Name: "Read", Input: json.RawMessage(`{"path":"synthetic/notes.txt"}`)}}},
				{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText("t1", "synthetic shared meeting note", false)}},
			},
		},
	}
}

func TestComponentCostObserverDisabledMatchesFakeProvider(t *testing.T) {
	reqs := g15SyntheticRequests()
	usage := llm.Usage{InputTokens: 100, OutputTokens: 10, CacheReadTokens: 30, CacheWriteTokens: 10, Present: llm.UsageFieldAll, Expected: llm.UsageFieldAll}

	run := func(withObserver bool) (digests []string, calls int, completions []string, observed []ComponentCostRecord) {
		provider := &g15CaptureProvider{usage: usage}
		var sinkRecords []ComponentCostRecord
		ctx := transcript.WithSessionID(context.Background(), "exp0-worker-g15")
		if withObserver {
			ctx = WithComponentCostSink(ctx, func(rec ComponentCostRecord) {
				sinkRecords = append(sinkRecords, rec)
			})
			ctx = WithComponentCostSegments(ctx, []ComponentSegment{
				{PrimaryCategory: ComponentSystemPrefix, Tokens: 20, CacheReadTokens: 5, CacheWriteTokens: 2},
				{PrimaryCategory: ComponentToolDefinitions, Tokens: 10, CacheReadTokens: 5, CacheWriteTokens: 2},
				{PrimaryCategory: ComponentUserGoalAndRules, Tokens: 70, CacheReadTokens: 20, CacheWriteTokens: 6},
			})
		}
		recorder := Wrap(provider, nil, "g15-synthetic-model", "g15-synthetic", "", "", func() bool { return false })
		var out []string
		for _, req := range reqs {
			var text string
			for ev, err := range recorder.Stream(ctx, req) {
				if err != nil {
					t.Fatal(err)
				}
				if ev.Type == llm.SETextDelta {
					text += ev.Text
				}
			}
			out = append(out, text)
		}
		msg, _, _, err := recorder.Complete(ctx, reqs[0])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, msg.Text())
		return provider.digests, provider.calls, out, sinkRecords
	}

	offDigests, offCalls, offOut, offObserved := run(false)
	onDigests, onCalls, onOut, onObserved := run(true)
	if offCalls != onCalls || offCalls != len(reqs)+1 {
		t.Fatalf("calls off=%d on=%d want=%d", offCalls, onCalls, len(reqs)+1)
	}
	if len(offDigests) != len(onDigests) {
		t.Fatalf("digest count off=%d on=%d", len(offDigests), len(onDigests))
	}
	for i := range offDigests {
		if offDigests[i] != onDigests[i] {
			t.Fatalf("request digest %d changed: off=%s on=%s", i, offDigests[i], onDigests[i])
		}
	}
	if fmt.Sprint(offOut) != fmt.Sprint(onOut) {
		t.Fatalf("recorder output changed: off=%v on=%v", offOut, onOut)
	}
	if len(offObserved) != 0 {
		t.Fatalf("observer must be silent when disabled, got %d records", len(offObserved))
	}
	if len(onObserved) != len(reqs)+1 {
		t.Fatalf("observer records=%d want %d", len(onObserved), len(reqs)+1)
	}
	for _, rec := range onObserved {
		if rec.Role != "worker" || rec.ProfileName != "g15-synthetic" || rec.InputTokens != 100 {
			t.Fatalf("observer record=%+v", rec)
		}
		if len(rec.Segments) != 3 {
			t.Fatalf("observer segments=%d want 3", len(rec.Segments))
		}
	}
	// The same observer records must also classify cleanly offline with G0.4 prices.
	report, err := AnalyzeComponentCost(ComponentCostInput{Records: onObserved, Profiles: []*db.LLMProfile{g15Profile()}})
	if err != nil {
		t.Fatalf("AnalyzeComponentCost(observed) error: %v", err)
	}
	if !report.PrimaryTokensMatchTotal || report.TotalInputTokens != 300 {
		t.Fatalf("observed report sum=%d total=%d", report.SumPrimaryTokens, report.TotalInputTokens)
	}
	if report.PrimaryTokensByCategory[ComponentUnknown] != 0 {
		t.Fatalf("segmented observer records unexpectedly unknown=%d", report.PrimaryTokensByCategory[ComponentUnknown])
	}
}
