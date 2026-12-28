package db

import (
	"database/sql"
	"encoding/json"
	"math"
	"strings"
)

// TaskLLMSpend returns token and turn totals for run-budget restore.
func (d *DB) TaskLLMSpend(taskID string) (tokens, turns int64, err error) {
	if d == nil || taskID == "" {
		return 0, 0, nil
	}
	err = d.QueryRow(`WITH rows AS (
 SELECT `+normalizedUsageRoleCaseSQL+` AS role, input_tokens, output_tokens
 FROM llm_usage WHERE task_id=$1
)
SELECT COALESCE(SUM(input_tokens + output_tokens), 0), COUNT(*)
FROM rows WHERE role IN ('planner', 'worker', 'judge', 'compactor')`, taskID).Scan(&tokens, &turns)
	return tokens, turns, err
}

func (d *DB) TaskLLMSpendWithCost(taskID string) (tokens, turns, costMicros int64, err error) {
	tokens, turns, err = d.TaskLLMSpend(taskID)
	if err != nil {
		return 0, 0, 0, err
	}
	costMicros, err = d.TaskLLMSpendCostMicros(taskID)
	return tokens, turns, costMicros, err
}

// TaskLLMSpendRestore is the complete budget-restore accounting for one task.
// Missing-usage calls are counted separately from known calls; Total tokens,
// turns, and cost still match the budget-role ledger scope, while the average
// fields let a conservative policy estimate missing calls without inventing 0.
type TaskLLMSpendRestore struct {
	Tokens                   int64
	Turns                    int64
	CostMicros               int64
	MissingUsageCalls        int64
	UnpricedCalls            int64
	ReportedCalls            int64
	AverageTokensPerCall     int64
	AverageCostMicrosPerCall int64
}

// TaskLLMUsageRestore restores the budget-role spend from llm_usage with the
// same planner/worker/judge/compactor scope as TaskLLMSpend and G0.4 budget_cost.
// Missing usage rows are counted in MissingUsageCalls; when withCost is active,
// an unpriced row increments UnpricedCalls so a restricted budget can fail closed.
func (d *DB) TaskLLMUsageRestore(taskID string, withCost bool) (TaskLLMSpendRestore, error) {
	var out TaskLLMSpendRestore
	if d == nil || taskID == "" {
		return out, nil
	}
	rows, err := d.Query(`SELECT COALESCE(profile_name,''), COALESCE(profile_id,0),
       input_tokens, output_tokens, cache_read, cache_write,
       COALESCE(usage_status,'legacy_unknown'), actual_cost_micros, COALESCE(price_snapshot::text,'')
FROM llm_usage
WHERE task_id=$1 AND (`+normalizedUsageRoleCaseSQL+`) IN ('planner','worker','judge','compactor')`, taskID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	byName := map[string]*LLMProfile{}
	byID := map[int64]*LLMProfile{}
	if withCost {
		profiles, err := d.ListProfiles()
		if err != nil {
			return out, err
		}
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
	}
	var knownCalls, knownTokens, pricedCalls, pricedCost int64
	for rows.Next() {
		var (
			profileName   string
			profileID     int64
			inTok, outTok int64
			cr, cw        int64
			status        string
			actual        sql.NullInt64
			snapshotRaw   string
		)
		if err := rows.Scan(&profileName, &profileID, &inTok, &outTok, &cr, &cw, &status, &actual, &snapshotRaw); err != nil {
			return out, err
		}
		tokens := max(inTok, 0) + max(outTok, 0)
		out.Tokens += tokens
		out.Turns++
		if status == UsageStatusMissing {
			out.MissingUsageCalls++
			continue
		}
		out.ReportedCalls++
		knownCalls++
		knownTokens += tokens
		if !withCost {
			continue
		}
		var cost int64
		priced := false
		if actual.Valid {
			cost = max(actual.Int64, 0)
			priced = true
		} else {
			var p *LLMProfile
			if strings.TrimSpace(snapshotRaw) != "" {
				var snap LLMPriceSnapshot
				if err := json.Unmarshal([]byte(snapshotRaw), &snap); err != nil {
					return out, err
				}
				p = profileFromSnapshot(&snap)
			} else {
				p = byID[profileID]
				if p == nil {
					p = byName[profileName]
				}
			}
			if p != nil {
				if parts, ok := usageCostPartsFor(inTok, outTok, cr, cw, p); ok {
					cost = parts.total
					priced = true
				}
			}
		}
		if !priced {
			out.UnpricedCalls++
			continue
		}
		out.CostMicros += cost
		pricedCalls++
		pricedCost += cost
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if knownCalls > 0 {
		out.AverageTokensPerCall = knownTokens / knownCalls
	}
	if pricedCalls > 0 {
		out.AverageCostMicrosPerCall = pricedCost / pricedCalls
	}
	return out, nil
}

func (d *DB) TaskLLMSpendCostMicros(taskID string) (int64, error) {
	if d == nil || taskID == "" {
		return 0, nil
	}
	rows, err := d.Query(`SELECT COALESCE(profile_name,''), input_tokens, output_tokens, cache_read, cache_write
FROM llm_usage WHERE task_id=$1 AND (`+normalizedUsageRoleCaseSQL+`) IN ('planner','worker','judge','compactor')`, taskID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	profiles, err := d.ListProfiles()
	if err != nil {
		return 0, err
	}
	byName := map[string]*LLMProfile{}
	for _, p := range profiles {
		if p != nil {
			if _, ok := byName[p.Name]; !ok {
				byName[p.Name] = p
			}
		}
	}
	var total int64
	for rows.Next() {
		var name string
		var in, out, cr, cw int64
		if err := rows.Scan(&name, &in, &out, &cr, &cw); err != nil {
			return 0, err
		}
		if m, ok := UsageCostMicros(in, out, cr, cw, byName[name]); ok {
			total += m
		}
	}
	return total, rows.Err()
}

// UsageCostMicros computes one call's cost from profile prices per 1M tokens.
func UsageCostMicros(inputTokens, outputTokens, cacheRead, cacheWrite int64, p *LLMProfile) (micros int64, priced bool) {
	if p == nil {
		return 0, false
	}
	inP, outP, crP, cwP := usagePriceValues(p)
	if inP == 0 && outP == 0 && crP == 0 && cwP == 0 {
		return 0, false
	}
	inTok, outTok, crTok, cwTok := max(inputTokens, 0), max(outputTokens, 0), max(cacheRead, 0), max(cacheWrite, 0)
	fresh := max(inTok-crTok-cwTok, 0)
	cost := float64(fresh)*inP + float64(outTok)*outP + float64(crTok)*crP + float64(cwTok)*cwP
	return int64(math.Round(cost)), true
}

func usagePriceValues(p *LLMProfile) (inP, outP, crP, cwP float64) {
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
