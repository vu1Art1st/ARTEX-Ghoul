package db

import "math"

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
