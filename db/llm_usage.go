package db

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
)

// LLMUsage is one lightweight LLM-call metering row — the always-on usage ledger,
// distinct from llm_records (which stores full request/response bodies and is a
// gated debug feature). One row per completion call, written on both success and
// error, so token accounting is complete even for interrupted/failed runs. Carries
// only the dimensions needed to slice token spend (model / profile / task / agent),
// never any prompt or response content.
type LLMUsage struct {
	TaskID        string `json:"task_id"`        // task registry id (matches llm_records.task_id)
	ExplorationID int64  `json:"exploration_id"` // exploration id parsed from the session (0 = unknown/non-task)
	Worker        string `json:"worker"`         // agent lane: worker / planner / mainagent / goals
	Model         string `json:"model"`
	ProfileName   string `json:"profile_name"`
	LatencyMs     int    `json:"latency_ms"`
	InputTokens   int    `json:"input_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	CacheRead     int    `json:"cache_read"`
	CacheWrite    int    `json:"cache_write"`
	Status        string `json:"status"` // ok | error
	// UsageStatus records whether upstream usage fields were actually reported:
	// reported | partial | missing | legacy_unknown. Old rows migrated from the
	// pre-column schema default to legacy_unknown instead of being backfilled
	// as reported.
	UsageStatus string `json:"usage_status"`
	// LogicalCallID identifies one logical model request across retries/failover.
	// AttemptNo is 1-based within that logical request; together they are the
	// idempotency key for ledger imports. Role is the normalized usage role
	// (planner/worker/judge/compactor/reviewer/mainagent/pentest/auto/custom) and
	// ProfileID the llm_profiles row that served the attempt (0/NULL when the
	// call used an environment-only config without a persisted profile).
	LogicalCallID string `json:"logical_call_id"`
	AttemptNo     int    `json:"attempt_no"`
	Role          string `json:"role"`
	ProfileID     int64  `json:"profile_id"`
	// ActualCostMicros is an explicitly billed cost reported by a provider or
	// gateway. Nil means not reported, so the summary must estimate from prices.
	// PriceSnapshot preserves the price table captured with the call; when nil
	// on a historical row the summary estimates using current profile prices and
	// marks the result as such.
	ActualCostMicros *int64            `json:"actual_cost_micros,omitempty"`
	PriceSnapshot    *LLMPriceSnapshot `json:"price_snapshot,omitempty"`
	// Per-request prefix/cache instrumentation. Hashes and the prefix estimate
	// are local request properties; cache_read/cache_write and
	// uncached_input_tokens are provider-usage-derived. Historical rows keep
	// these columns NULL (unknown) rather than a fabricated zero.
	SystemHash                 string `json:"system_hash,omitempty"`
	ToolsHash                  string `json:"tools_hash,omitempty"`
	PrefixStableTokensEstimate int    `json:"prefix_stable_tokens_estimate"`
	UncachedInputTokens        int    `json:"uncached_input_tokens"`
}

// Usage existence states stored in llm_usage.usage_status.
const (
	UsageStatusReported      = "reported"
	UsageStatusPartial       = "partial"
	UsageStatusMissing       = "missing"
	UsageStatusLegacyUnknown = "legacy_unknown"
)

// Usage roles stored in llm_usage.role. All metered calls normalize to one of
// these values; worker/agent lane labels stay in the existing worker column.
const (
	UsageRolePlanner   = "planner"
	UsageRoleWorker    = "worker"
	UsageRoleJudge     = "judge"
	UsageRoleCompactor = "compactor"
	UsageRoleReviewer  = "reviewer"
	UsageRoleMainAgent = "mainagent"
	UsageRolePentest   = "pentest"
	UsageRoleAuto      = "auto"
	UsageRoleCustom    = "custom"
)

// NormalizeUsageRole maps a role/agent lane label onto the fixed llm_usage role
// enum. An empty value stays empty so callers can fall back to the worker lane;
// any other unknown label is attributed to custom rather than dropped.
func NormalizeUsageRole(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	switch r {
	case UsageRolePlanner, UsageRoleWorker, UsageRoleJudge, UsageRoleCompactor,
		UsageRoleReviewer, UsageRoleMainAgent, UsageRolePentest, UsageRoleAuto, UsageRoleCustom:
		return r
	case "goals", "goal":
		return UsageRolePlanner
	case "review", "completion":
		return UsageRoleReviewer
	case "main":
		return UsageRoleMainAgent
	case "":
		return ""
	default:
		return UsageRoleCustom
	}
}

// UsageRoleFromWorker derives the fixed role enum from the existing worker
// column value (the session/agent lane label), preserving legacy callers.
func UsageRoleFromWorker(worker string) string {
	role := NormalizeUsageRole(worker)
	if role == "" {
		return UsageRoleCustom
	}
	return role
}

// normalizedUsageRoleCaseSQL maps the legacy worker lane onto the fixed usage
// role when role is empty, matching NormalizeUsageRole. It is shared by the
// budget spend queries and the cost summary so both use the same role scope.
const normalizedUsageRoleCaseSQL = `CASE
        WHEN COALESCE(role,'') <> '' THEN role
        WHEN lower(COALESCE(worker,'')) IN ('planner','goals','goal') THEN 'planner'
        WHEN lower(COALESCE(worker,'')) = 'worker' THEN 'worker'
        WHEN lower(COALESCE(worker,'')) = 'judge' THEN 'judge'
        WHEN lower(COALESCE(worker,'')) = 'compactor' THEN 'compactor'
        WHEN lower(COALESCE(worker,'')) IN ('reviewer','review','completion') THEN 'reviewer'
        WHEN lower(COALESCE(worker,'')) IN ('mainagent','main') THEN 'mainagent'
        WHEN lower(COALESCE(worker,'')) = 'pentest' THEN 'pentest'
        WHEN lower(COALESCE(worker,'')) = 'auto' THEN 'auto'
        ELSE 'custom'
    END`

const llmUsageSchema = `
CREATE TABLE IF NOT EXISTS llm_usage (
    id             BIGSERIAL PRIMARY KEY,
    ts             TIMESTAMPTZ NOT NULL DEFAULT now(),
    task_id        TEXT,
    exploration_id BIGINT,
    worker         TEXT,
    model          TEXT,
    profile_name   TEXT,
    latency_ms     INTEGER,
    input_tokens   INTEGER NOT NULL DEFAULT 0,
    output_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_read     INTEGER NOT NULL DEFAULT 0,
    cache_write    INTEGER NOT NULL DEFAULT 0,
    status         TEXT,
    usage_status   TEXT NOT NULL DEFAULT 'legacy_unknown',
    logical_call_id TEXT,
    attempt_no     INTEGER NOT NULL DEFAULT 1,
    role           TEXT,
    profile_id     BIGINT,
    actual_cost_micros BIGINT,
    price_snapshot JSONB,
    system_hash TEXT,
    tools_hash TEXT,
    prefix_stable_tokens_estimate INTEGER,
    uncached_input_tokens INTEGER
);
CREATE INDEX IF NOT EXISTS idx_llm_usage_task  ON llm_usage(task_id);
CREATE INDEX IF NOT EXISTS idx_llm_usage_model ON llm_usage(task_id, model);
CREATE INDEX IF NOT EXISTS idx_llm_usage_exp   ON llm_usage(exploration_id);
`

// EnsureLLMUsageTable creates the llm_usage metering table if it does not exist.
func (d *DB) EnsureLLMUsageTable() error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := coordinateWithSchemaMigration(tx); err != nil {
		return err
	}
	if err := ensureLLMUsageTableTx(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ensureLLMUsageTableTx creates the metering table when missing and applies
// the additive G0.2-G0.4 expand columns/indexes idempotently. Existing rows
// keep the legacy_unknown default and are never rewritten to reported.
func ensureLLMUsageTableTx(tx *sql.Tx) error {
	if _, err := tx.Exec(llmUsageSchema); err != nil {
		return err
	}
	for _, stmt := range []string{
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS usage_status TEXT NOT NULL DEFAULT 'legacy_unknown'`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS logical_call_id TEXT`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS attempt_no INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS role TEXT`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS profile_id BIGINT`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS actual_cost_micros BIGINT`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS price_snapshot JSONB`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS system_hash TEXT`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS tools_hash TEXT`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS prefix_stable_tokens_estimate INTEGER`,
		`ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS uncached_input_tokens INTEGER`,
		`CREATE INDEX IF NOT EXISTS idx_llm_usage_task_role ON llm_usage(task_id, role)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_llm_usage_logical_attempt ON llm_usage(logical_call_id, attempt_no)`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

// InsertLLMUsage appends one metering row. Best-effort: callers log and continue on
// error (a lost metering row must never break the LLM call).
func (d *DB) InsertLLMUsage(u *LLMUsage) error {
	var expID, profileID, actualCost, priceSnapshot any
	if u.ExplorationID > 0 {
		expID = u.ExplorationID
	}
	if u.ProfileID > 0 {
		profileID = u.ProfileID
	}
	if u.ActualCostMicros != nil {
		actualCost = *u.ActualCostMicros
	}
	if u.PriceSnapshot != nil {
		raw, err := json.Marshal(u.PriceSnapshot)
		if err != nil {
			return err
		}
		priceSnapshot = string(raw)
	}
	role := NormalizeUsageRole(u.Role)
	if role == "" {
		role = UsageRoleFromWorker(u.Worker)
	}
	attemptNo := u.AttemptNo
	if attemptNo <= 0 {
		attemptNo = 1
	}
	logicalCallID := strings.TrimSpace(u.LogicalCallID)
	uncached := u.UncachedInputTokens
	if derived := u.InputTokens - u.CacheRead - u.CacheWrite; derived > 0 && uncached == 0 {
		uncached = derived
	}
	if uncached < 0 {
		uncached = 0
	}
	_, err := d.Exec(`
INSERT INTO llm_usage(task_id, exploration_id, worker, model, profile_name, latency_ms, input_tokens, output_tokens, cache_read, cache_write, status, usage_status, logical_call_id, attempt_no, role, profile_id, actual_cost_micros, price_snapshot, system_hash, tools_hash, prefix_stable_tokens_estimate, uncached_input_tokens)
VALUES (NULLIF($1,''),$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10,$11,COALESCE(NULLIF($12,''),'legacy_unknown'),NULLIF($13,''),$14,NULLIF($15,''),$16,$17,NULLIF($18,'')::jsonb,NULLIF($19,''),NULLIF($20,''),$21,$22)
ON CONFLICT (logical_call_id, attempt_no) DO NOTHING`,
		u.TaskID, expID, u.Worker, u.Model, u.ProfileName,
		u.LatencyMs, u.InputTokens, u.OutputTokens, u.CacheRead, u.CacheWrite, u.Status, u.UsageStatus,
		logicalCallID, attemptNo, role, profileID, actualCost, priceSnapshot,
		strings.TrimSpace(u.SystemHash), strings.TrimSpace(u.ToolsHash), u.PrefixStableTokensEstimate, uncached)
	return err
}

// TokenByModel aggregates a task's LLM token usage grouped by model, most-used
// first, from the always-on llm_usage ledger. taskID is the task registry id.
// Accurate even with per-agent model bindings, pool rotation/failover, and
// interrupted runs, since every call (success or error) is metered.
func (d *DB) TokenByModel(taskID string) ([]ModelTokenStat, error) {
	rows, err := d.Query(`
SELECT COALESCE(NULLIF(model,''),'(unknown)') AS model, COUNT(*) AS calls,
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage
WHERE COALESCE(task_id,'') = $1
GROUP BY model
ORDER BY SUM(input_tokens) + SUM(output_tokens) DESC, model`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelTokenStat{}
	for rows.Next() {
		var m ModelTokenStat
		if err := rows.Scan(&m.Model, &m.Calls, &m.InputTokens, &m.OutputTokens,
			&m.CacheReadTokens, &m.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RoleUsage is one normalized role's usage summary for a task. Calls counts
// metered attempts (ledger rows), while LogicalCalls counts distinct logical
// requests so retries stay visible without inflating request counts.
type RoleUsage struct {
	Role             string `json:"role"`
	Calls            int    `json:"calls"`
	LogicalCalls     int    `json:"logical_calls"`
	InputTokens      int    `json:"input_tokens"`
	OutputTokens     int    `json:"output_tokens"`
	CacheReadTokens  int    `json:"cache_read_tokens"`
	CacheWriteTokens int    `json:"cache_write_tokens"`
}

// TokenByRole aggregates one task's usage by normalized role. Rows written
// before the role column existed fall back to the existing worker lane label so
// historical spend remains attributable; custom/pentest/auto/reviewer calls
// are included alongside planner/worker/judge/compactor/mainagent.
func (d *DB) TokenByRole(taskID string) ([]RoleUsage, error) {
	rows, err := d.Query(`
WITH normalized AS (
    SELECT `+normalizedUsageRoleCaseSQL+` AS role,
    NULLIF(logical_call_id,'') AS logical_call_id,
    input_tokens, output_tokens, cache_read, cache_write
FROM llm_usage
WHERE COALESCE(task_id,'') = $1
)
SELECT role, COUNT(*) AS calls, COUNT(DISTINCT logical_call_id) AS logical_calls,
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM normalized
GROUP BY role
ORDER BY SUM(input_tokens) + SUM(output_tokens) DESC, role`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleUsage{}
	for rows.Next() {
		var r RoleUsage
		if err := rows.Scan(&r.Role, &r.Calls, &r.LogicalCalls, &r.InputTokens, &r.OutputTokens,
			&r.CacheReadTokens, &r.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ProfileUsage aggregates the whole ledger's token spend for one LLM profile
// (global, all tasks). Powers the dashboard's per-profile token card (new source).
type ProfileUsage struct {
	ProfileName      string `json:"profile_name"`
	Calls            int    `json:"calls"`
	Tasks            int    `json:"tasks"`
	InputTokens      int    `json:"input_tokens"`
	OutputTokens     int    `json:"output_tokens"`
	CacheReadTokens  int    `json:"cache_read_tokens"`
	CacheWriteTokens int    `json:"cache_write_tokens"`
}

// UsageByProfile returns global token spend grouped by profile name, most-used
// first. profile_name may be empty for calls made on env/non-persisted configs.
func (d *DB) UsageByProfile() ([]ProfileUsage, error) {
	rows, err := d.Query(`
SELECT COALESCE(profile_name,'') AS profile_name, COUNT(*) AS calls,
       COUNT(DISTINCT task_id) AS tasks,
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage
GROUP BY profile_name
ORDER BY SUM(input_tokens) + SUM(output_tokens) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileUsage{}
	for rows.Next() {
		var p ProfileUsage
		if err := rows.Scan(&p.ProfileName, &p.Calls, &p.Tasks,
			&p.InputTokens, &p.OutputTokens, &p.CacheReadTokens, &p.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	archived, err := d.archivedTaskAggregates()
	if err != nil {
		return nil, err
	}
	byName := make(map[string]ProfileUsage, len(out))
	for _, current := range out {
		byName[current.ProfileName] = current
	}
	for _, aggregate := range archived {
		for _, cold := range aggregate.TokenProfiles {
			current := byName[cold.ProfileName]
			current.ProfileName = cold.ProfileName
			current.Calls += cold.Calls
			current.Tasks += cold.Tasks
			current.InputTokens += cold.InputTokens
			current.OutputTokens += cold.OutputTokens
			current.CacheReadTokens += cold.CacheReadTokens
			current.CacheWriteTokens += cold.CacheWriteTokens
			byName[cold.ProfileName] = current
		}
	}
	out = out[:0]
	for _, current := range byName {
		out = append(out, current)
	}
	sort.Slice(out, func(i, j int) bool {
		left := out[i].InputTokens + out[i].OutputTokens
		right := out[j].InputTokens + out[j].OutputTokens
		if left != right {
			return left > right
		}
		return out[i].ProfileName < out[j].ProfileName
	})
	return out, nil
}

// ProfileDayUsage is one (profile, UTC calendar day) token bucket for the daily
// chart. Unlike the activity-based chart, ts is the real call time, so this is
// actual per-day consumption rather than tokens bucketed by task creation date.
type ProfileDayUsage struct {
	ProfileName     string `json:"profile_name"`
	Date            string `json:"date"` // YYYY-MM-DD (UTC)
	InputTokens     int    `json:"input_tokens"`
	OutputTokens    int    `json:"output_tokens"`
	CacheReadTokens int    `json:"cache_read_tokens"`
}

// UsageDaily returns per-(profile, day) token buckets for the past `days` days
// (default 365 when days<=0), so the dashboard can slice by profile + range.
func (d *DB) UsageDaily(days int) ([]ProfileDayUsage, error) {
	if days <= 0 {
		days = 365
	}
	rows, err := d.Query(`
SELECT COALESCE(profile_name,'') AS profile_name,
       to_char(ts AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cache_read),0)
FROM llm_usage
WHERE ts >= now() - ($1 * interval '1 day')
GROUP BY profile_name, day
ORDER BY day`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileDayUsage{}
	for rows.Next() {
		var p ProfileDayUsage
		if err := rows.Scan(&p.ProfileName, &p.Date, &p.InputTokens, &p.OutputTokens, &p.CacheReadTokens); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	archived, err := d.archivedTaskAggregates()
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	byKey := make(map[string]ProfileDayUsage, len(out))
	for _, current := range out {
		byKey[current.ProfileName+"\x00"+current.Date] = current
	}
	for _, aggregate := range archived {
		for _, cold := range aggregate.TokenDaily {
			if cold.Date < cutoff {
				continue
			}
			key := cold.ProfileName + "\x00" + cold.Date
			current := byKey[key]
			current.ProfileName = cold.ProfileName
			current.Date = cold.Date
			current.InputTokens += cold.InputTokens
			current.OutputTokens += cold.OutputTokens
			current.CacheReadTokens += cold.CacheReadTokens
			byKey[key] = current
		}
	}
	out = out[:0]
	for _, current := range byKey {
		out = append(out, current)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return out[i].ProfileName < out[j].ProfileName
	})
	return out, nil
}

// JudgeDayUsage is one UTC-day token bucket for the intercept fallback judge,
// for the config page's recent-spend sparkline.
type JudgeDayUsage struct {
	Date         string `json:"date"` // YYYY-MM-DD (UTC)
	Calls        int    `json:"calls"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
}

// JudgeUsage is the cumulative token spend of the intercept fallback judge
// (worker='judge' rows in the always-on ledger), plus a recent daily series.
type JudgeUsage struct {
	Calls            int             `json:"calls"`
	InputTokens      int             `json:"input_tokens"`
	OutputTokens     int             `json:"output_tokens"`
	CacheReadTokens  int             `json:"cache_read_tokens"`
	CacheWriteTokens int             `json:"cache_write_tokens"`
	Daily            []JudgeDayUsage `json:"daily"`
}

// JudgeUsageStats returns the fallback judge's all-time token totals and a
// per-day series over the past `days` days (default 30). Sourced from the
// always-on llm_usage ledger, so it is accurate across pool rotation and
// interrupted/failed judge calls. days only bounds the daily series; totals are
// all-time.
func (d *DB) JudgeUsageStats(days int) (JudgeUsage, error) {
	if days <= 0 {
		days = 30
	}
	var u JudgeUsage
	err := d.QueryRow(`
SELECT COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage
WHERE worker = 'judge'`).Scan(&u.Calls, &u.InputTokens, &u.OutputTokens,
		&u.CacheReadTokens, &u.CacheWriteTokens)
	if err != nil {
		return JudgeUsage{}, err
	}
	rows, err := d.Query(`
SELECT to_char(ts AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
       COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0)
FROM llm_usage
WHERE worker = 'judge' AND ts >= now() - ($1 * interval '1 day')
GROUP BY day
ORDER BY day`, days)
	if err != nil {
		return JudgeUsage{}, err
	}
	defer rows.Close()
	u.Daily = []JudgeDayUsage{}
	for rows.Next() {
		var day JudgeDayUsage
		if err := rows.Scan(&day.Date, &day.Calls, &day.InputTokens, &day.OutputTokens); err != nil {
			return JudgeUsage{}, err
		}
		u.Daily = append(u.Daily, day)
	}
	if err := rows.Err(); err != nil {
		return JudgeUsage{}, err
	}
	return u, nil
}

// ParseExpID turns the exploration-id segment parsed from a session string into an
// int64 (0 when empty/non-numeric, e.g. chat sessions keyed by conversation id).
func ParseExpID(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
