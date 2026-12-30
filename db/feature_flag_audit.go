package db

import (
	"database/sql"
	"time"
)

// FeatureFlagAudit is one append-only row in feature_flag_audit. Action values
// used by the server are "update", "denied" and "resolve" (startup snapshot).
type FeatureFlagAudit struct {
	ID             int64     `json:"id"`
	FlagKey        string    `json:"flag_key"`
	SettingKey     string    `json:"setting_key"`
	Action         string    `json:"action"`
	Source         string    `json:"source"`
	EffectiveValue bool      `json:"effective_value"`
	PreviousValue  string    `json:"previous_value"`
	NewValue       string    `json:"new_value"`
	Actor          string    `json:"actor"`
	RemoteAddr     string    `json:"remote_addr"`
	Reason         string    `json:"reason"`
	CreatedAt      time.Time `json:"created_at"`
}

const featureFlagAuditCols = `id, flag_key, setting_key, action, source, effective_value,
	previous_value, new_value, actor, remote_addr, reason, created_at`

// RecordFeatureFlagAudit appends an audit row. There is intentionally no
// update/delete API: history is append-only.
func (d *DB) RecordFeatureFlagAudit(a FeatureFlagAudit) (*FeatureFlagAudit, error) {
	err := d.QueryRow(`
INSERT INTO feature_flag_audit(flag_key, setting_key, action, source, effective_value,
	previous_value, new_value, actor, remote_addr, reason)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
RETURNING `+featureFlagAuditCols,
		a.FlagKey, a.SettingKey, a.Action, a.Source, a.EffectiveValue,
		a.PreviousValue, a.NewValue, a.Actor, a.RemoteAddr, a.Reason,
	).Scan(&a.ID, &a.FlagKey, &a.SettingKey, &a.Action, &a.Source, &a.EffectiveValue,
		&a.PreviousValue, &a.NewValue, &a.Actor, &a.RemoteAddr, &a.Reason, &a.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ListFeatureFlagAudit returns newest-first audit rows, optionally filtered by
// flag key (empty means all flags).
func (d *DB) ListFeatureFlagAudit(flagKey string, limit int) ([]FeatureFlagAudit, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := d.Query(`
SELECT `+featureFlagAuditCols+` FROM feature_flag_audit
WHERE ($1 = '' OR flag_key = $1) ORDER BY id DESC LIMIT $2`, flagKey, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FeatureFlagAudit, 0, limit)
	for rows.Next() {
		var a FeatureFlagAudit
		if err := rows.Scan(&a.ID, &a.FlagKey, &a.SettingKey, &a.Action, &a.Source, &a.EffectiveValue,
			&a.PreviousValue, &a.NewValue, &a.Actor, &a.RemoteAddr, &a.Reason, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LatestFeatureFlagAudit returns the newest audit row for one flag key, or nil
// when the flag has no audit history yet.
func (d *DB) LatestFeatureFlagAudit(flagKey string) (*FeatureFlagAudit, error) {
	var a FeatureFlagAudit
	err := d.QueryRow(`SELECT `+featureFlagAuditCols+` FROM feature_flag_audit
WHERE flag_key = $1 ORDER BY id DESC LIMIT 1`, flagKey).Scan(
		&a.ID, &a.FlagKey, &a.SettingKey, &a.Action, &a.Source, &a.EffectiveValue,
		&a.PreviousValue, &a.NewValue, &a.Actor, &a.RemoteAddr, &a.Reason, &a.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}
