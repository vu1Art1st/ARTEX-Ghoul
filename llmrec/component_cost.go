package llmrec

// G1.5 component-cost primary classification and communication/retransmission
// accounting. This file is a read-only analysis side: it never changes a
// completion request, model routing, production prompts or Planner/Worker
// policy. Cost is derived with the same db.UsageCostMicros price table and
// rounding contract introduced by G0.4.

import (
	"context"
	"math"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

const (
	ComponentSystemPrefix      = "system_prefix"
	ComponentToolDefinitions   = "tool_definitions"
	ComponentUserGoalAndRules  = "user_goal_and_rules"
	ComponentGraphOrContextRef = "graph_or_context_ref"
	ComponentRepeatedHistory   = "repeated_history"
	ComponentHandoff           = "handoff"
	ComponentReviewOutput      = "review_output"
	ComponentUnknown           = "unknown"

	ComponentCostSchemaVersion = 1
	ComponentCostTokenizerNote = "input segment token counts are supplied by the synthetic record; no local tokenizer is required"
)

// ComponentPrimaryCategories is the closed set of primary token buckets. Every
// input token is assigned to exactly one bucket; unknown is the conservative
// bucket when a request has no segmentation information. Re-read is a slice
// flag on a segment, never an extra total bucket.
var ComponentPrimaryCategories = []string{
	ComponentSystemPrefix,
	ComponentToolDefinitions,
	ComponentUserGoalAndRules,
	ComponentGraphOrContextRef,
	ComponentRepeatedHistory,
	ComponentHandoff,
	ComponentReviewOutput,
	ComponentUnknown,
}

var componentPrimaryCategorySet = func() map[string]bool {
	out := make(map[string]bool, len(ComponentPrimaryCategories))
	for _, c := range ComponentPrimaryCategories {
		out[c] = true
	}
	return out
}()

// ComponentSegment is one synthetic input-token segment. Tokens include cache
// read and cache write tokens (matching provider input_tokens normalization);
// CacheReadTokens/CacheWriteTokens are subsets of Tokens. Reread marks a segment
// that repeats an earlier readback; it is reported as a slice only and is never
// added to primary totals a second time.
type ComponentSegment struct {
	SegmentID        string `json:"segment_id,omitempty"`
	PrimaryCategory  string `json:"primary_category"`
	Tokens           int    `json:"tokens"`
	CacheReadTokens  int    `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int    `json:"cache_write_tokens,omitempty"`
	Reread           bool   `json:"reread,omitempty"`
	SourceID         string `json:"source_id,omitempty"`
	ContentSHA256    string `json:"content_sha256,omitempty"`
}

// ComponentCostRecord is one model request in the synthetic/read-only observer
// format. Segments are optional: when absent, the whole input token count is
// reported as unknown instead of being guessed from text heuristics.
type ComponentCostRecord struct {
	RequestID        string               `json:"request_id,omitempty"`
	LogicalCallID    string               `json:"logical_call_id,omitempty"`
	AttemptNo        int                  `json:"attempt_no,omitempty"`
	Role             string               `json:"role,omitempty"`
	Worker           string               `json:"worker,omitempty"`
	Model            string               `json:"model,omitempty"`
	ProfileName      string               `json:"profile_name,omitempty"`
	InputTokens      int                  `json:"input_tokens"`
	OutputTokens     int                  `json:"output_tokens"`
	CacheReadTokens  int                  `json:"cache_read_tokens"`
	CacheWriteTokens int                  `json:"cache_write_tokens"`
	UsageStatus      string               `json:"usage_status,omitempty"`
	Segments         []ComponentSegment   `json:"segments,omitempty"`
	PriceSnapshot    *db.LLMPriceSnapshot `json:"price_snapshot,omitempty"`
}

// ComponentCostInput is a synthetic batch consumed by AnalyzeComponentCost.
// Profiles uses the same profile name resolution as llm_usage. When a record
// carries PriceSnapshot it takes precedence, matching G0.4 historical pricing.
type ComponentCostInput struct {
	Records  []ComponentCostRecord
	Profiles []*db.LLMProfile
}

// ComponentCostRecordReport is the per-request primary breakdown. Sum of
// PrimaryTokensByCategory always equals InputTokens (or the residual unknown
// bucket), and re-read slice buckets are subsets of the same tokens.
type ComponentCostRecordReport struct {
	RequestID                   string           `json:"request_id"`
	LogicalCallID               string           `json:"logical_call_id,omitempty"`
	AttemptNo                   int              `json:"attempt_no,omitempty"`
	Role                        string           `json:"role,omitempty"`
	Worker                      string           `json:"worker,omitempty"`
	Model                       string           `json:"model,omitempty"`
	ProfileName                 string           `json:"profile_name,omitempty"`
	InputTokens                 int              `json:"input_tokens"`
	OutputTokens                int              `json:"output_tokens"`
	CacheReadTokens             int              `json:"cache_read_tokens"`
	CacheWriteTokens            int              `json:"cache_write_tokens"`
	UncachedInputTokens         int              `json:"uncached_input_tokens"`
	UsageStatus                 string           `json:"usage_status"`
	Segmented                   bool             `json:"segmented"`
	SegmentCount                int              `json:"segment_count"`
	PrimaryTokensByCategory     map[string]int   `json:"primary_tokens_by_category"`
	PrimaryCostMicrosByCategory map[string]int64 `json:"primary_cost_micros_by_category"`
	RereadTokensByCategory      map[string]int   `json:"reread_tokens_by_category"`
	RereadTokensTotal           int              `json:"reread_tokens_total"`
	SumPrimaryTokens            int              `json:"sum_primary_tokens"`
	PrimaryTokensMatchTotal     bool             `json:"primary_tokens_match_total"`
	ResidualUnknownTokens       int              `json:"residual_unknown_tokens"`
	CacheSplitMismatch          bool             `json:"cache_split_mismatch"`
	Priced                      bool             `json:"priced"`
	InputCostMicros             int64            `json:"input_cost_micros"`
	OutputCostMicros            int64            `json:"output_cost_micros"`
	TotalCallCostMicros         int64            `json:"total_call_cost_micros"`
	RetransmissionTokens        int              `json:"retransmission_tokens"`
	RetransmissionOccurrences   int              `json:"retransmission_occurrences"`
}

// ComponentCostBatchReport is the offline batch summary. Retransmission and
// handoff/review call counts are listed separately from primary category
// totals; they are measured observations, never evidence of quality.
type ComponentCostBatchReport struct {
	SchemaVersion                 int                         `json:"schema_version"`
	TokenizerNote                 string                      `json:"tokenizer_note"`
	RequestCount                  int                         `json:"request_count"`
	CallCount                     int                         `json:"call_count"`
	PrimaryTokensByCategory       map[string]int              `json:"primary_tokens_by_category"`
	PrimaryCostMicrosByCategory   map[string]int64            `json:"primary_cost_micros_by_category"`
	RereadTokensByCategory        map[string]int              `json:"reread_tokens_by_category"`
	RereadTokensTotal             int                         `json:"reread_tokens_total"`
	TotalInputTokens              int                         `json:"total_input_tokens"`
	TotalOutputTokens             int                         `json:"total_output_tokens"`
	TotalCacheReadTokens          int                         `json:"total_cache_read_tokens"`
	TotalCacheWriteTokens         int                         `json:"total_cache_write_tokens"`
	TotalUncachedInputTokens      int                         `json:"total_uncached_input_tokens"`
	SumPrimaryTokens              int                         `json:"sum_primary_tokens"`
	PrimaryTokensMatchTotal       bool                        `json:"primary_tokens_match_total"`
	UnknownTokens                 int                         `json:"unknown_tokens"`
	RetransmissionTokens          int                         `json:"retransmission_tokens"`
	RetransmissionOccurrences     int                         `json:"retransmission_occurrences"`
	RetransmissionTokensByRole    map[string]int              `json:"retransmission_tokens_by_role"`
	MultiRoleSourceTokens         int                         `json:"multi_role_source_tokens"`
	CommunicationCallCountByRole  map[string]int              `json:"communication_call_count_by_role"`
	HandoffCallCount              int                         `json:"handoff_call_count"`
	ReviewCallCount               int                         `json:"review_call_count"`
	HandoffOrReviewExtraCallCount int                         `json:"handoff_or_review_extra_call_count"`
	PricedCallCount               int                         `json:"priced_call_count"`
	UnpricedCallCount             int                         `json:"unpriced_call_count"`
	UsageStatusCounts             map[string]int              `json:"usage_status_counts"`
	TotalInputCostMicros          int64                       `json:"total_input_cost_micros"`
	TotalOutputCostMicros         int64                       `json:"total_output_cost_micros"`
	TotalCallCostMicros           int64                       `json:"total_call_cost_micros"`
	QualityCaveat                 string                      `json:"quality_caveat"`
	Records                       []ComponentCostRecordReport `json:"records"`
}

type componentCostObserverKey struct{}

type componentCostObserver struct {
	sink     func(ComponentCostRecord)
	segments []ComponentSegment
}

// WithComponentCostSink attaches a read-only observer callback receiving one
// synthetic record at the same terminal point as usage metering. When no sink is
// attached, Recorder performs no classification work and sends no extra context
// to the provider. WithComponentCostSegments is optional synthetic metadata for
// offline/observer tests; production requests without it classify as unknown.
func WithComponentCostSink(ctx context.Context, sink func(ComponentCostRecord)) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	obs, _ := ctx.Value(componentCostObserverKey{}).(*componentCostObserver)
	if obs == nil {
		obs = &componentCostObserver{}
	} else {
		cp := *obs
		obs = &cp
	}
	obs.sink = sink
	return context.WithValue(ctx, componentCostObserverKey{}, obs)
}

// WithComponentCostSegments attaches optional synthetic segment metadata for
// the observer. It does not alter the completion request or provider payload.
func WithComponentCostSegments(ctx context.Context, segments []ComponentSegment) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	obs, _ := ctx.Value(componentCostObserverKey{}).(*componentCostObserver)
	if obs == nil {
		obs = &componentCostObserver{}
		ctx = context.WithValue(ctx, componentCostObserverKey{}, obs)
	}
	cp := append([]ComponentSegment(nil), segments...)
	obs.segments = cp
	return ctx
}

func componentCostObserverFrom(ctx context.Context) *componentCostObserver {
	if ctx == nil {
		return nil
	}
	obs, _ := ctx.Value(componentCostObserverKey{}).(*componentCostObserver)
	if obs == nil || obs.sink == nil {
		return nil
	}
	return obs
}

func (r *Recorder) reportComponentCost(ctx context.Context, worker, role, logicalCallID string, attemptNo int, usage llm.Usage) {
	obs := componentCostObserverFrom(ctx)
	if obs == nil {
		return
	}
	record := ComponentCostRecord{
		RequestID:        logicalCallID,
		LogicalCallID:    logicalCallID,
		AttemptNo:        attemptNo,
		Role:             role,
		Worker:           worker,
		Model:            r.model,
		ProfileName:      r.prof,
		InputTokens:      usage.InputTokens,
		OutputTokens:     usage.OutputTokens,
		CacheReadTokens:  usage.CacheReadTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		UsageStatus:      usageExistenceStatus(usage),
		Segments:         append([]ComponentSegment(nil), obs.segments...),
	}
	if attemptNo > 0 {
		record.RequestID = logicalCallID + "#" + itoa(attemptNo)
	}
	obs.sink(record)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func componentCatalog(dst map[string]int) {
	for _, c := range ComponentPrimaryCategories {
		if _, ok := dst[c]; !ok {
			dst[c] = 0
		}
	}
}

func componentCostCatalog(dst map[string]int64) {
	for _, c := range ComponentPrimaryCategories {
		if _, ok := dst[c]; !ok {
			dst[c] = 0
		}
	}
}

func componentProfileForRecord(rec ComponentCostRecord, byName map[string]*db.LLMProfile) *db.LLMProfile {
	if rec.PriceSnapshot != nil {
		s := rec.PriceSnapshot
		return &db.LLMProfile{
			Name:                rec.ProfileName,
			PriceInputPerM:      s.InputPerM,
			PriceOutputPerM:     s.OutputPerM,
			PriceCacheReadPerM:  s.CacheReadPerM,
			PriceCacheWritePerM: s.CacheWritePerM,
			PriceCurrency:       s.Currency,
			PriceVersion:        s.Version,
		}
	}
	if rec.ProfileName == "" {
		return nil
	}
	return byName[rec.ProfileName]
}

func componentPriceValues(p *db.LLMProfile) (inP, outP, crP, cwP float64) {
	if p == nil {
		return 0, 0, 0, 0
	}
	price := func(v float64) float64 {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return 0
		}
		return v
	}
	return price(p.PriceInputPerM), price(p.PriceOutputPerM), price(p.PriceCacheReadPerM), price(p.PriceCacheWritePerM)
}

// allocateComponentMicros distributes the exact G0.4 input-side total across
// categories with largest-remainder rounding, matching db.usageCostPartsFor so
// category costs sum to the call's priced input cost.
func allocateComponentMicros(total int64, categories []string, weights map[string]float64) map[string]int64 {
	out := make(map[string]int64, len(categories))
	if total <= 0 {
		for _, c := range categories {
			out[c] = 0
		}
		return out
	}
	var weightSum float64
	for _, c := range categories {
		w := weights[c]
		if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
			w = 0
		}
		weights[c] = w
		weightSum += w
	}
	if weightSum <= 0 {
		return out
	}
	type frac struct {
		cat string
		f   float64
	}
	var floorSum int64
	fracs := make([]frac, 0, len(categories))
	for _, c := range categories {
		exact := float64(total) * weights[c] / weightSum
		fl := math.Floor(exact)
		out[c] = int64(fl)
		floorSum += int64(fl)
		fracs = append(fracs, frac{cat: c, f: exact - fl})
	}
	residual := total - floorSum
	sort.SliceStable(fracs, func(i, j int) bool {
		if fracs[i].f == fracs[j].f {
			return fracs[i].cat < fracs[j].cat
		}
		return fracs[i].f > fracs[j].f
	})
	for i := 0; residual > 0 && i < len(fracs); i++ {
		out[fracs[i].cat]++
		residual--
	}
	if residual > 0 && len(fracs) > 0 {
		out[fracs[0].cat] += residual
	}
	return out
}

// AnalyzeComponentCost classifies synthetic/recorded requests into exactly one
// primary token category per input token, computes G0.4-priced input cost per
// category, and reports retransmission and handoff/review call observations.
func AnalyzeComponentCost(input ComponentCostInput) (*ComponentCostBatchReport, error) {
	byName := map[string]*db.LLMProfile{}
	for _, p := range input.Profiles {
		if p == nil {
			continue
		}
		if _, ok := byName[p.Name]; !ok {
			byName[p.Name] = p
		}
	}
	report := &ComponentCostBatchReport{
		SchemaVersion:                ComponentCostSchemaVersion,
		TokenizerNote:                ComponentCostTokenizerNote,
		PrimaryTokensByCategory:      map[string]int{},
		PrimaryCostMicrosByCategory:  map[string]int64{},
		RereadTokensByCategory:       map[string]int{},
		RetransmissionTokensByRole:   map[string]int{},
		CommunicationCallCountByRole: map[string]int{},
		UsageStatusCounts:            map[string]int{},
		QualityCaveat:                "more components, a higher cache hit rate or fewer tokens do not by themselves prove a quality improvement",
	}
	componentCatalog(report.PrimaryTokensByCategory)
	componentCostCatalog(report.PrimaryCostMicrosByCategory)
	componentCatalog(report.RereadTokensByCategory)

	type sourceObs struct {
		firstRole string
		roles     map[string]bool
		tokens    int
	}
	sourceKeys := map[string]*sourceObs{}

	for idx, rec := range input.Records {
		if rec.InputTokens < 0 || rec.OutputTokens < 0 || rec.CacheReadTokens < 0 || rec.CacheWriteTokens < 0 {
			return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "negative token usage"}
		}
		if rec.CacheReadTokens+rec.CacheWriteTokens > rec.InputTokens {
			return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "cache tokens exceed input tokens"}
		}
		if rec.UsageStatus == "" {
			rec.UsageStatus = db.UsageStatusLegacyUnknown
		}
		role := normalizeComponentRole(rec.Role)
		if role == "" {
			role = normalizeComponentRole(rec.Worker)
		}
		if role == "" {
			role = "unknown"
		}

		segTokens := map[string]int{}
		segCostWeights := map[string]float64{}
		rereadTokens := map[string]int{}
		var (
			segmented           = len(rec.Segments) > 0
			segmentTokensTotal  = 0
			segmentCacheRead    = 0
			segmentCacheWrite   = 0
			rereadTotal         = 0
			recordRetransTokens = 0
			recordRetransOcc    = 0
		)
		profile := componentProfileForRecord(rec, byName)
		inP, _, crP, cwP := componentPriceValues(profile)

		if segmented {
			for segIdx, seg := range rec.Segments {
				if !componentPrimaryCategorySet[seg.PrimaryCategory] || seg.PrimaryCategory == ComponentUnknown {
					return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "segment " + itoa(segIdx) + " has invalid primary_category " + seg.PrimaryCategory}
				}
				if seg.Tokens < 0 || seg.CacheReadTokens < 0 || seg.CacheWriteTokens < 0 {
					return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "segment " + itoa(segIdx) + " has negative tokens"}
				}
				if seg.CacheReadTokens+seg.CacheWriteTokens > seg.Tokens {
					return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "segment " + itoa(segIdx) + " cache tokens exceed segment tokens"}
				}
				segmentTokensTotal += seg.Tokens
				segmentCacheRead += seg.CacheReadTokens
				segmentCacheWrite += seg.CacheWriteTokens
				if segmentTokensTotal > rec.InputTokens {
					return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "segment tokens exceed request input tokens"}
				}
				if segmentCacheRead > rec.CacheReadTokens || segmentCacheWrite > rec.CacheWriteTokens {
					return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "segment cache tokens exceed request cache tokens"}
				}
				segTokens[seg.PrimaryCategory] += seg.Tokens
				fresh := float64(maxInt(seg.Tokens-seg.CacheReadTokens-seg.CacheWriteTokens, 0))
				segCostWeights[seg.PrimaryCategory] += fresh*inP + float64(seg.CacheReadTokens)*crP + float64(seg.CacheWriteTokens)*cwP
				if seg.Reread {
					rereadTokens[seg.PrimaryCategory] += seg.Tokens
					rereadTotal += seg.Tokens
				}
				if key := componentSourceKey(seg.SourceID, seg.ContentSHA256); key != "" {
					src := sourceKeys[key]
					if src == nil {
						src = &sourceObs{firstRole: role, roles: map[string]bool{role: true}}
						sourceKeys[key] = src
					} else {
						recordRetransTokens += seg.Tokens
						recordRetransOcc++
					}
					src.roles[role] = true
					src.tokens += seg.Tokens
				}
			}
		}
		residual := rec.InputTokens - segmentTokensTotal
		residualCR := rec.CacheReadTokens - segmentCacheRead
		residualCW := rec.CacheWriteTokens - segmentCacheWrite
		cacheSplitMismatch := segmented && (residualCR != 0 || residualCW != 0)
		if segmented && residual > 0 {
			segTokens[ComponentUnknown] += residual
			fresh := float64(maxInt(residual-residualCR-residualCW, 0))
			segCostWeights[ComponentUnknown] += fresh*inP + float64(residualCR)*crP + float64(residualCW)*cwP
		} else if !segmented {
			// No segmentation information: report unknown, never guess from text.
			segTokens[ComponentUnknown] = rec.InputTokens
			if rec.InputTokens > 0 {
				segCostWeights[ComponentUnknown] = float64(maxInt(rec.InputTokens-rec.CacheReadTokens-rec.CacheWriteTokens, 0))*inP +
					float64(rec.CacheReadTokens)*crP + float64(rec.CacheWriteTokens)*cwP
			}
		} else if residual == 0 && cacheSplitMismatch {
			// Tokens fully segmented but cache split incomplete. Keep the token
			// classification exact and price at the request level; the weight map
			// already reflects each segment's supplied split.
		}

		categories := make([]string, 0, len(ComponentPrimaryCategories))
		for _, c := range ComponentPrimaryCategories {
			categories = append(categories, c)
		}
		inputCost, priced := db.UsageCostMicros(int64(rec.InputTokens), 0, int64(rec.CacheReadTokens), int64(rec.CacheWriteTokens), profile)
		categoryCosts := map[string]int64{}
		if priced {
			// If the segment cache split is complete but all price weights are
			// zero only when no price is configured; priced implies some price.
			if !segmented {
				segCostWeights[ComponentUnknown] = float64(maxInt(rec.InputTokens-rec.CacheReadTokens-rec.CacheWriteTokens, 0))*inP +
					float64(rec.CacheReadTokens)*crP + float64(rec.CacheWriteTokens)*cwP
			}
			if cacheSplitMismatch {
				// Preserve exact token totals; price distribution uses supplied
				// segment cache split plus residual unknown tokens. If a weight is
				// still zero (e.g. cache-only price with no supplied cache), fall
				// back to token-proportional allocation so category costs sum to
				// the G0.4 call input cost.
				weightSum := 0.0
				for _, w := range segCostWeights {
					weightSum += w
				}
				if weightSum == 0 {
					segCostWeights = map[string]float64{}
					for c, t := range segTokens {
						segCostWeights[c] = float64(t)
					}
				}
			}
			categoryCosts = allocateComponentMicros(inputCost, categories, segCostWeights)
		}
		outputCost := int64(0)
		if priced {
			if pOut, ok := db.UsageCostMicros(0, int64(rec.OutputTokens), 0, 0, profile); ok {
				outputCost = pOut
			}
		}
		totalCallCost := int64(0)
		if priced {
			if pTot, ok := db.UsageCostMicros(int64(rec.InputTokens), int64(rec.OutputTokens), int64(rec.CacheReadTokens), int64(rec.CacheWriteTokens), profile); ok {
				totalCallCost = pTot
			}
		}

		recRep := ComponentCostRecordReport{
			RequestID: rec.RequestID, LogicalCallID: rec.LogicalCallID, AttemptNo: rec.AttemptNo,
			Role: role, Worker: rec.Worker, Model: rec.Model, ProfileName: rec.ProfileName,
			InputTokens: rec.InputTokens, OutputTokens: rec.OutputTokens,
			CacheReadTokens: rec.CacheReadTokens, CacheWriteTokens: rec.CacheWriteTokens,
			UncachedInputTokens: UncachedInputTokens(llm.Usage{InputTokens: rec.InputTokens, CacheReadTokens: rec.CacheReadTokens, CacheWriteTokens: rec.CacheWriteTokens}),
			UsageStatus:         rec.UsageStatus,
			Segmented:           segmented, SegmentCount: len(rec.Segments),
			PrimaryTokensByCategory:     segTokens,
			PrimaryCostMicrosByCategory: categoryCosts,
			RereadTokensByCategory:      rereadTokens,
			RereadTokensTotal:           rereadTotal,
			CacheSplitMismatch:          cacheSplitMismatch,
			Priced:                      priced,
			InputCostMicros:             inputCost,
			OutputCostMicros:            outputCost,
			TotalCallCostMicros:         totalCallCost,
			RetransmissionTokens:        recordRetransTokens,
			RetransmissionOccurrences:   recordRetransOcc,
		}
		componentCatalog(recRep.PrimaryTokensByCategory)
		componentCostCatalog(recRep.PrimaryCostMicrosByCategory)
		componentCatalog(recRep.RereadTokensByCategory)
		sumPrimary := 0
		for _, c := range ComponentPrimaryCategories {
			sumPrimary += recRep.PrimaryTokensByCategory[c]
		}
		recRep.SumPrimaryTokens = sumPrimary
		recRep.PrimaryTokensMatchTotal = sumPrimary == rec.InputTokens
		recRep.ResidualUnknownTokens = recRep.PrimaryTokensByCategory[ComponentUnknown]
		if !recRep.PrimaryTokensMatchTotal {
			return nil, &ComponentCostError{Index: idx, RequestID: rec.RequestID, Reason: "primary token sum does not equal input tokens"}
		}

		// Aggregate without double counting re-reads: primary totals come only
		// from PrimaryTokensByCategory.
		report.RequestCount++
		report.CallCount++
		report.TotalInputTokens += rec.InputTokens
		report.TotalOutputTokens += rec.OutputTokens
		report.TotalCacheReadTokens += rec.CacheReadTokens
		report.TotalCacheWriteTokens += rec.CacheWriteTokens
		report.TotalUncachedInputTokens += recRep.UncachedInputTokens
		report.UsageStatusCounts[rec.UsageStatus]++
		report.CommunicationCallCountByRole[role]++
		if priced {
			report.PricedCallCount++
			report.TotalInputCostMicros += inputCost
			report.TotalOutputCostMicros += outputCost
			report.TotalCallCostMicros += totalCallCost
		} else {
			report.UnpricedCallCount++
		}
		handoffCall := false
		reviewCall := false
		for _, c := range ComponentPrimaryCategories {
			report.PrimaryTokensByCategory[c] += recRep.PrimaryTokensByCategory[c]
			report.PrimaryCostMicrosByCategory[c] += recRep.PrimaryCostMicrosByCategory[c]
			report.RereadTokensByCategory[c] += recRep.RereadTokensByCategory[c]
		}
		report.RereadTokensTotal += recRep.RereadTokensTotal
		report.RetransmissionTokens += recordRetransTokens
		report.RetransmissionOccurrences += recordRetransOcc
		if recordRetransTokens > 0 {
			report.RetransmissionTokensByRole[role] += recordRetransTokens
		}
		for _, seg := range rec.Segments {
			if seg.PrimaryCategory == ComponentHandoff {
				handoffCall = true
			}
			if seg.PrimaryCategory == ComponentReviewOutput {
				reviewCall = true
			}
		}
		if strings.Contains(role, "handoff") || strings.Contains(role, "hand_off") {
			handoffCall = true
		}
		if strings.Contains(role, "review") {
			reviewCall = true
		}
		if handoffCall {
			report.HandoffCallCount++
		}
		if reviewCall {
			report.ReviewCallCount++
		}
		if handoffCall || reviewCall {
			report.HandoffOrReviewExtraCallCount++
		}
		report.Records = append(report.Records, recRep)
	}

	for _, src := range sourceKeys {
		if len(src.roles) > 1 {
			report.MultiRoleSourceTokens += src.tokens
		}
	}
	for _, c := range ComponentPrimaryCategories {
		report.SumPrimaryTokens += report.PrimaryTokensByCategory[c]
	}
	report.UnknownTokens = report.PrimaryTokensByCategory[ComponentUnknown]
	report.PrimaryTokensMatchTotal = report.SumPrimaryTokens == report.TotalInputTokens
	if !report.PrimaryTokensMatchTotal {
		return nil, &ComponentCostError{Reason: "batch primary token sum does not equal total input tokens"}
	}
	return report, nil
}

// ComponentCostError reports invalid synthetic classification input.
type ComponentCostError struct {
	Index     int
	RequestID string
	Reason    string
}

func (e *ComponentCostError) Error() string {
	prefix := "component_cost"
	if e.RequestID != "" {
		prefix += " request=" + e.RequestID
	} else if e.Index >= 0 {
		prefix += " index=" + itoa(e.Index)
	}
	if e.Reason != "" {
		return prefix + ": " + e.Reason
	}
	return prefix + ": invalid input"
}

func normalizeComponentRole(role string) string {
	return strings.ToLower(strings.TrimSpace(role))
}

func componentSourceKey(sourceID, contentSHA string) string {
	sourceID = strings.TrimSpace(sourceID)
	if sourceID == "" {
		return ""
	}
	contentSHA = strings.ToLower(strings.TrimSpace(contentSHA))
	return sourceID + "|" + contentSHA
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
