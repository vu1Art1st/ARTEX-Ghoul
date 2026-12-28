package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Cost summary units and source/basis labels. Costs are in micros of the
// profile/snapshot currency (1,000,000 micros = 1 currency unit), matching
// UsageCostMicros and agent.FormatCostMicros.
const (
	UsageCostUnitMicros     = "micros"
	DefaultPriceCurrency    = "USD"
	UsageCostSourceActual   = "actual"
	UsageCostSourceEstimate = "estimated"
	UsageCostSourceUnpriced = "unpriced"

	UsagePricingBasisSnapshot      = "price_snapshot"
	UsagePricingBasisCurrentPrices = "current_prices_estimated"
	UsagePricingBasisActual        = "actual"
	UsagePricingBasisMixed         = "mixed"
	UsagePricingBasisNone          = "none"
)

var budgetUsageRoles = map[string]bool{
	UsageRolePlanner:   true,
	UsageRoleWorker:    true,
	UsageRoleJudge:     true,
	UsageRoleCompactor: true,
}

// LLMPriceSnapshot is the price table captured for a call. When a ledger row
// carries a snapshot the summary uses it instead of today's profile prices;
// when it is absent the row is an estimate at current prices and is flagged
// with PriceSnapshotMissing=true.
type LLMPriceSnapshot struct {
	InputPerM      float64 `json:"input_per_m"`
	OutputPerM     float64 `json:"output_per_m"`
	CacheReadPerM  float64 `json:"cache_read_per_m"`
	CacheWritePerM float64 `json:"cache_write_per_m"`
	Currency       string  `json:"currency,omitempty"`
	Version        string  `json:"version,omitempty"`
}

// PriceSnapshotFromProfile captures a profile's current price table for a
// ledger row. Callers that persist the snapshot later keep historical pricing
// stable when the profile is edited.
func PriceSnapshotFromProfile(p *LLMProfile) *LLMPriceSnapshot {
	if p == nil {
		return nil
	}
	return &LLMPriceSnapshot{
		InputPerM:      p.PriceInputPerM,
		OutputPerM:     p.PriceOutputPerM,
		CacheReadPerM:  p.PriceCacheReadPerM,
		CacheWritePerM: p.PriceCacheWritePerM,
		Currency:       normalizePriceCurrency(p.PriceCurrency),
		Version:        profilePriceVersion(p),
	}
}

// LLMUsageCostBreakdown is one currency/price table's cost and cache-pricing
// breakdown. Monetary fields are micros in the enclosing currency only; they
// are never summed across currencies.
type LLMUsageCostBreakdown struct {
	CostUnit string `json:"cost_unit"`

	PricingBasis                    string   `json:"pricing_basis"`
	PriceSnapshotMissing            bool     `json:"price_snapshot_missing"`
	EstimatedFromCurrentPricesCalls int      `json:"estimated_from_current_prices_calls"`
	PriceVersion                    string   `json:"price_version"`
	PriceVersions                   []string `json:"price_versions,omitempty"`
	PriceVersionMixed               bool     `json:"price_version_mixed,omitempty"`

	TotalCostMicros                int64 `json:"total_cost"`
	TotalCostIncomplete            bool  `json:"total_cost_incomplete"`
	TotalCostPricedSubtotalMicros  int64 `json:"total_cost_priced_subtotal"`
	BudgetCostMicros               int64 `json:"budget_cost"`
	BudgetCostIncomplete           bool  `json:"budget_cost_incomplete"`
	BudgetCostPricedSubtotalMicros int64 `json:"budget_cost_priced_subtotal"`

	CacheReadCostMicros           int64 `json:"cache_read_cost"`
	UncachedInputCostMicros       int64 `json:"uncached_input_cost"`
	CacheWriteCostMicros          int64 `json:"cache_write_cost"`
	OutputCostMicros              int64 `json:"output_cost"`
	BudgetCacheReadCostMicros     int64 `json:"budget_cache_read_cost"`
	BudgetUncachedInputCostMicros int64 `json:"budget_uncached_input_cost"`
	BudgetCacheWriteCostMicros    int64 `json:"budget_cache_write_cost"`
	BudgetOutputCostMicros        int64 `json:"budget_output_cost"`

	ActualCostMicros          int64 `json:"actual_cost"`
	EstimatedCostMicros       int64 `json:"estimated_cost"`
	BudgetActualCostMicros    int64 `json:"budget_actual_cost"`
	BudgetEstimatedCostMicros int64 `json:"budget_estimated_cost"`

	Calls                   int `json:"calls"`
	BudgetCalls             int `json:"budget_calls"`
	ActualCalls             int `json:"actual_calls"`
	EstimatedCalls          int `json:"estimated_calls"`
	BudgetActualCalls       int `json:"budget_actual_calls"`
	BudgetEstimatedCalls    int `json:"budget_estimated_calls"`
	UnpricedCalls           int `json:"unpriced_calls"`
	MissingUsageCalls       int `json:"missing_usage_calls"`
	BudgetUnpricedCalls     int `json:"budget_unpriced_calls"`
	BudgetMissingUsageCalls int `json:"budget_missing_usage_calls"`
}

// LLMUsageCostCurrency is one currency bucket. Different currencies are never
// added together; callers read each bucket separately.
type LLMUsageCostCurrency struct {
	Currency string `json:"currency"`
	LLMUsageCostBreakdown
}

// LLMUsageCostSummary is the dual-scope cost summary for one task. total_cost
// covers every attributed ledger call for the task; budget_cost covers only
// the run-budget role subset planner/worker/judge/compactor (the same scope as
// TaskLLMSpend/TaskLLMSpendCostMicros, not activity-based charts).
type LLMUsageCostSummary struct {
	TaskID        string   `json:"task_id"`
	Currency      string   `json:"currency"`
	MixedCurrency bool     `json:"mixed_currency"`
	Currencies    []string `json:"currencies"`
	LLMUsageCostBreakdown
	ByCurrency []LLMUsageCostCurrency `json:"by_currency,omitempty"`
}

type usageCostParts struct {
	total         int64
	uncachedInput int64
	cacheRead     int64
	cacheWrite    int64
	output        int64
}

type usageCostRow struct {
	ProfileName   string
	ProfileID     int64
	Role          string
	Worker        string
	InputTokens   int64
	OutputTokens  int64
	CacheRead     int64
	CacheWrite    int64
	UsageStatus   string
	ActualCost    *int64
	PriceSnapshot *LLMPriceSnapshot
}

func normalizePriceCurrency(currency string) string {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		return DefaultPriceCurrency
	}
	return currency
}

func derivedPriceVersion(in, out, cr, cw float64, currency string) string {
	raw := currency + "|" + strconv.FormatFloat(in, 'g', -1, 64) + "|" +
		strconv.FormatFloat(out, 'g', -1, 64) + "|" +
		strconv.FormatFloat(cr, 'g', -1, 64) + "|" +
		strconv.FormatFloat(cw, 'g', -1, 64)
	sum := sha256.Sum256([]byte(raw))
	return "derived-" + hex.EncodeToString(sum[:8])
}

func profilePriceVersion(p *LLMProfile) string {
	if p == nil {
		return ""
	}
	if v := strings.TrimSpace(p.PriceVersion); v != "" {
		return v
	}
	return derivedPriceVersion(p.PriceInputPerM, p.PriceOutputPerM, p.PriceCacheReadPerM, p.PriceCacheWritePerM, normalizePriceCurrency(p.PriceCurrency))
}

func snapshotPriceVersion(s *LLMPriceSnapshot) string {
	if s == nil {
		return ""
	}
	if v := strings.TrimSpace(s.Version); v != "" {
		return v
	}
	return derivedPriceVersion(s.InputPerM, s.OutputPerM, s.CacheReadPerM, s.CacheWritePerM, normalizePriceCurrency(s.Currency))
}

func profileFromSnapshot(s *LLMPriceSnapshot) *LLMProfile {
	return &LLMProfile{
		PriceInputPerM:      s.InputPerM,
		PriceOutputPerM:     s.OutputPerM,
		PriceCacheReadPerM:  s.CacheReadPerM,
		PriceCacheWritePerM: s.CacheWritePerM,
		PriceCurrency:       s.Currency,
		PriceVersion:        s.Version,
	}
}

func budgetUsageRole(role, worker string) bool {
	r := NormalizeUsageRole(role)
	if r == "" {
		r = NormalizeUsageRole(worker)
	}
	if r == "" {
		r = UsageRoleCustom
	}
	return budgetUsageRoles[r]
}

// usageCostPartsFor computes one call's rounded total via UsageCostMicros and
// allocates that total across uncached input / cache read / cache write /
// output with largest-remainder rounding, so the components sum to the call
// total exactly. Provider adapters normalize input_tokens to the total input
// including both cache read and cache write (see norma/llm), so uncached input
// is max(input - cache_read - cache_write, 0).
func usageCostPartsFor(inputTokens, outputTokens, cacheRead, cacheWrite int64, p *LLMProfile) (usageCostParts, bool) {
	total, priced := UsageCostMicros(inputTokens, outputTokens, cacheRead, cacheWrite, p)
	if !priced {
		return usageCostParts{}, false
	}
	inP, outP, crP, cwP := usagePriceValues(p)
	inTok, outTok, crTok, cwTok := max(inputTokens, 0), max(outputTokens, 0), max(cacheRead, 0), max(cacheWrite, 0)
	fresh := max(inTok-crTok-cwTok, 0)
	exact := [4]float64{
		float64(fresh) * inP,
		float64(crTok) * crP,
		float64(cwTok) * cwP,
		float64(outTok) * outP,
	}
	var comp [4]int64
	var frac [4]float64
	var floorSum int64
	for i, v := range exact {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			v = 0
		}
		f := math.Floor(v)
		comp[i] = int64(f)
		frac[i] = v - f
		floorSum += comp[i]
	}
	residual := total - floorSum
	if residual > 0 {
		order := []int{0, 1, 2, 3}
		sort.SliceStable(order, func(i, j int) bool { return frac[order[i]] > frac[order[j]] })
		for i := 0; residual > 0 && i < len(order); i++ {
			comp[order[i]]++
			residual--
		}
		for residual > 0 {
			comp[order[0]]++
			residual--
		}
	}
	return usageCostParts{
		total:         total,
		uncachedInput: comp[0],
		cacheRead:     comp[1],
		cacheWrite:    comp[2],
		output:        comp[3],
	}, true
}

type costGroup struct {
	currency  string
	breakdown LLMUsageCostBreakdown
	versions  map[string]bool
	bases     map[string]bool
}

func newCostGroup(currency string) *costGroup {
	return &costGroup{
		currency:  currency,
		breakdown: LLMUsageCostBreakdown{CostUnit: UsageCostUnitMicros},
		versions:  map[string]bool{},
		bases:     map[string]bool{},
	}
}

func (g *costGroup) addComponents(parts usageCostParts) {
	g.breakdown.CacheReadCostMicros += parts.cacheRead
	g.breakdown.UncachedInputCostMicros += parts.uncachedInput
	g.breakdown.CacheWriteCostMicros += parts.cacheWrite
	g.breakdown.OutputCostMicros += parts.output
}

func (g *costGroup) addBudgetComponents(parts usageCostParts) {
	g.breakdown.BudgetCacheReadCostMicros += parts.cacheRead
	g.breakdown.BudgetUncachedInputCostMicros += parts.uncachedInput
	g.breakdown.BudgetCacheWriteCostMicros += parts.cacheWrite
	g.breakdown.BudgetOutputCostMicros += parts.output
}

func rowCurrencyAndVersion(r usageCostRow, profile *LLMProfile) (string, string) {
	if r.PriceSnapshot != nil {
		return normalizePriceCurrency(r.PriceSnapshot.Currency), snapshotPriceVersion(r.PriceSnapshot)
	}
	if profile != nil {
		return normalizePriceCurrency(profile.PriceCurrency), profilePriceVersion(profile)
	}
	return DefaultPriceCurrency, ""
}

func pricingBasisFromSet(bases map[string]bool) string {
	if len(bases) == 0 {
		return UsagePricingBasisNone
	}
	if len(bases) == 1 {
		for b := range bases {
			return b
		}
	}
	return UsagePricingBasisMixed
}

func (g *costGroup) finalize() LLMUsageCostBreakdown {
	b := g.breakdown
	if b.TotalCostIncomplete {
		b.TotalCostMicros = 0
	} else {
		b.TotalCostMicros = b.TotalCostPricedSubtotalMicros
	}
	if b.BudgetCostIncomplete {
		b.BudgetCostMicros = 0
	} else {
		b.BudgetCostMicros = b.BudgetCostPricedSubtotalMicros
	}
	b.PricingBasis = pricingBasisFromSet(g.bases)
	versions := make([]string, 0, len(g.versions))
	for v := range g.versions {
		versions = append(versions, v)
	}
	sort.Strings(versions)
	b.PriceVersions = versions
	switch len(versions) {
	case 0:
		b.PriceVersion = ""
		b.PriceVersionMixed = false
	case 1:
		b.PriceVersion = versions[0]
		b.PriceVersionMixed = false
	default:
		b.PriceVersion = UsagePricingBasisMixed
		b.PriceVersionMixed = true
	}
	return b
}

func summarizeUsageCost(taskID string, rows []usageCostRow, profiles []*LLMProfile) LLMUsageCostSummary {
	summary := LLMUsageCostSummary{
		TaskID:     taskID,
		Currencies: []string{},
		ByCurrency: []LLMUsageCostCurrency{},
		LLMUsageCostBreakdown: LLMUsageCostBreakdown{
			CostUnit:     UsageCostUnitMicros,
			PricingBasis: UsagePricingBasisNone,
		},
	}
	byName := map[string]*LLMProfile{}
	byID := map[int64]*LLMProfile{}
	for _, p := range profiles {
		if p == nil {
			continue
		}
		if _, ok := byName[p.Name]; !ok {
			byName[p.Name] = p
		}
		if p.ID != 0 {
			byID[p.ID] = p
		}
	}
	groups := map[string]*costGroup{}
	for _, r := range rows {
		profile := byName[r.ProfileName]
		if profile == nil && r.ProfileID != 0 {
			profile = byID[r.ProfileID]
		}
		budget := budgetUsageRole(r.Role, r.Worker)
		status := strings.TrimSpace(r.UsageStatus)
		if status == "" {
			status = UsageStatusLegacyUnknown
		}
		missingUsage := status == UsageStatusMissing

		var (
			source       string
			parts        usageCostParts
			currency     string
			version      string
			snapshotMiss bool
			priced       bool
		)
		if r.ActualCost != nil {
			source = UsageCostSourceActual
			actual := max(*r.ActualCost, 0)
			parts = usageCostParts{total: actual}
			// Components are derived from the snapshot/profile price table when
			// available; the actual billed total stays authoritative.
			if r.PriceSnapshot != nil {
				if p, ok := usageCostPartsFor(r.InputTokens, r.OutputTokens, r.CacheRead, r.CacheWrite, profileFromSnapshot(r.PriceSnapshot)); ok {
					p.total = actual
					parts = p
				}
			} else if profile != nil {
				if p, ok := usageCostPartsFor(r.InputTokens, r.OutputTokens, r.CacheRead, r.CacheWrite, profile); ok {
					p.total = actual
					parts = p
				}
			}
			currency, version = rowCurrencyAndVersion(r, profile)
			priced = true
		} else if missingUsage {
			source = UsageCostSourceUnpriced
			currency, version = rowCurrencyAndVersion(r, profile)
		} else if r.PriceSnapshot != nil {
			var ok bool
			parts, ok = usageCostPartsFor(r.InputTokens, r.OutputTokens, r.CacheRead, r.CacheWrite, profileFromSnapshot(r.PriceSnapshot))
			currency = normalizePriceCurrency(r.PriceSnapshot.Currency)
			version = snapshotPriceVersion(r.PriceSnapshot)
			if ok {
				source = UsageCostSourceEstimate
				priced = true
			}
		} else if profile != nil {
			var ok bool
			parts, ok = usageCostPartsFor(r.InputTokens, r.OutputTokens, r.CacheRead, r.CacheWrite, profile)
			currency = normalizePriceCurrency(profile.PriceCurrency)
			version = profilePriceVersion(profile)
			if ok {
				source = UsageCostSourceEstimate
				priced = true
				snapshotMiss = true
			}
		}
		if !priced && source != UsageCostSourceActual {
			source = UsageCostSourceUnpriced
			if currency == "" {
				currency, version = rowCurrencyAndVersion(r, profile)
			}
		}

		g := groups[currency]
		if g == nil {
			g = newCostGroup(currency)
			groups[currency] = g
		}
		g.breakdown.Calls++
		if budget {
			g.breakdown.BudgetCalls++
		}
		if missingUsage {
			g.breakdown.MissingUsageCalls++
			g.breakdown.TotalCostIncomplete = true
			if budget {
				g.breakdown.BudgetMissingUsageCalls++
				g.breakdown.BudgetCostIncomplete = true
			}
		}
		switch source {
		case UsageCostSourceActual:
			g.breakdown.ActualCalls++
			g.breakdown.ActualCostMicros += parts.total
			g.breakdown.TotalCostPricedSubtotalMicros += parts.total
			g.addComponents(parts)
			g.bases[UsagePricingBasisActual] = true
			if version != "" {
				g.versions[version] = true
			}
			if budget {
				g.breakdown.BudgetActualCalls++
				g.breakdown.BudgetActualCostMicros += parts.total
				g.breakdown.BudgetCostPricedSubtotalMicros += parts.total
				g.addBudgetComponents(parts)
			}
		case UsageCostSourceEstimate:
			g.breakdown.EstimatedCalls++
			g.breakdown.EstimatedCostMicros += parts.total
			g.breakdown.TotalCostPricedSubtotalMicros += parts.total
			g.addComponents(parts)
			if version != "" {
				g.versions[version] = true
			}
			if snapshotMiss {
				g.breakdown.PriceSnapshotMissing = true
				g.breakdown.EstimatedFromCurrentPricesCalls++
				g.bases[UsagePricingBasisCurrentPrices] = true
			} else {
				g.bases[UsagePricingBasisSnapshot] = true
			}
			if budget {
				g.breakdown.BudgetEstimatedCalls++
				g.breakdown.BudgetEstimatedCostMicros += parts.total
				g.breakdown.BudgetCostPricedSubtotalMicros += parts.total
				g.addBudgetComponents(parts)
			}
		default:
			g.breakdown.UnpricedCalls++
			g.breakdown.TotalCostIncomplete = true
			if budget {
				g.breakdown.BudgetUnpricedCalls++
				g.breakdown.BudgetCostIncomplete = true
			}
		}
	}

	currencies := make([]string, 0, len(groups))
	for c := range groups {
		currencies = append(currencies, c)
	}
	sort.Strings(currencies)
	summary.Currencies = currencies
	for _, c := range currencies {
		g := groups[c]
		b := g.finalize()
		summary.ByCurrency = append(summary.ByCurrency, LLMUsageCostCurrency{Currency: c, LLMUsageCostBreakdown: b})
	}
	if len(currencies) == 0 {
		return summary
	}
	if len(currencies) == 1 {
		g := summary.ByCurrency[0]
		summary.Currency = g.Currency
		summary.LLMUsageCostBreakdown = g.LLMUsageCostBreakdown
		return summary
	}
	// Multiple currencies: never sum monetary totals across them. Keep counts
	// and flags at the top level and expose each currency separately.
	summary.MixedCurrency = true
	summary.LLMUsageCostBreakdown = LLMUsageCostBreakdown{
		CostUnit:             UsageCostUnitMicros,
		PricingBasis:         UsagePricingBasisMixed,
		TotalCostIncomplete:  true,
		BudgetCostIncomplete: true,
		PriceVersion:         UsagePricingBasisMixed,
		PriceVersionMixed:    true,
	}
	versions := map[string]bool{}
	for _, g := range summary.ByCurrency {
		summary.Calls += g.Calls
		summary.BudgetCalls += g.BudgetCalls
		summary.ActualCalls += g.ActualCalls
		summary.EstimatedCalls += g.EstimatedCalls
		summary.BudgetActualCalls += g.BudgetActualCalls
		summary.BudgetEstimatedCalls += g.BudgetEstimatedCalls
		summary.UnpricedCalls += g.UnpricedCalls
		summary.MissingUsageCalls += g.MissingUsageCalls
		summary.BudgetUnpricedCalls += g.BudgetUnpricedCalls
		summary.BudgetMissingUsageCalls += g.BudgetMissingUsageCalls
		summary.EstimatedFromCurrentPricesCalls += g.EstimatedFromCurrentPricesCalls
		if g.PriceSnapshotMissing {
			summary.PriceSnapshotMissing = true
		}
		for _, v := range g.PriceVersions {
			versions[v] = true
		}
	}
	for v := range versions {
		summary.PriceVersions = append(summary.PriceVersions, v)
	}
	sort.Strings(summary.PriceVersions)
	return summary
}

// TaskLLMUsageCost returns the dual-scope cost and cache-pricing summary for
// one task from the llm_usage ledger. Historical rows without a price snapshot
// are priced with today's profile prices and flagged as estimated current-price
// values; rows with an explicit actual cost are reported as actual. Mixed
// currencies are split into ByCurrency instead of being summed.
func (d *DB) TaskLLMUsageCost(taskID string) (*LLMUsageCostSummary, error) {
	if d == nil || taskID == "" {
		summary := summarizeUsageCost(taskID, nil, nil)
		return &summary, nil
	}
	rows, err := d.Query(`SELECT COALESCE(profile_name,''), COALESCE(profile_id,0), COALESCE(role,''), COALESCE(worker,''),
       input_tokens, output_tokens, cache_read, cache_write, COALESCE(usage_status,'legacy_unknown'),
       actual_cost_micros, COALESCE(price_snapshot::text,'')
FROM llm_usage WHERE COALESCE(task_id,'')=$1`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	costRows := []usageCostRow{}
	for rows.Next() {
		var r usageCostRow
		var actual sql.NullInt64
		var snapshot string
		if err := rows.Scan(&r.ProfileName, &r.ProfileID, &r.Role, &r.Worker,
			&r.InputTokens, &r.OutputTokens, &r.CacheRead, &r.CacheWrite, &r.UsageStatus,
			&actual, &snapshot); err != nil {
			return nil, err
		}
		if actual.Valid {
			v := actual.Int64
			r.ActualCost = &v
		}
		if strings.TrimSpace(snapshot) != "" {
			var parsed LLMPriceSnapshot
			if err := json.Unmarshal([]byte(snapshot), &parsed); err != nil {
				return nil, fmt.Errorf("decode price_snapshot: %w", err)
			}
			r.PriceSnapshot = &parsed
		}
		costRows = append(costRows, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	profiles, err := d.ListProfiles()
	if err != nil {
		return nil, err
	}
	summary := summarizeUsageCost(taskID, costRows, profiles)
	return &summary, nil
}
