// Compact adaptation of BaaRai/ARTEX@95c5cea traffic_tamper_hooks, extended with
// the source-script fields for the constrained Go hook VM.
package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"
)

type TrafficTamperHook struct {
	ID           int64           `json:"id"`
	Name         string          `json:"name"`
	Phase        string          `json:"phase"`
	Enabled      bool            `json:"enabled"`
	Priority     int             `json:"priority"`
	Actions      json.RawMessage `json:"actions"`
	Matchers     json.RawMessage `json:"matchers"`
	Source       string          `json:"source"`
	SourceSHA256 string          `json:"source_sha256"`
	Note         string          `json:"note"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	Version      int             `json:"version"`
}

type TrafficTamperHookVersion struct {
	ID           int64           `json:"id"`
	HookID       int64           `json:"hook_id"`
	Version      int             `json:"version"`
	Name         string          `json:"name"`
	Phase        string          `json:"phase"`
	Priority     int             `json:"priority"`
	Enabled      bool            `json:"enabled"`
	Actions      json.RawMessage `json:"actions"`
	Matchers     json.RawMessage `json:"matchers"`
	Source       string          `json:"source"`
	SourceSHA256 string          `json:"source_sha256"`
	Note         string          `json:"note"`
	CreatedAt    time.Time       `json:"created_at"`
}

func hookSourceSHA(src string) string {
	sum := sha256.Sum256([]byte(src))
	return hex.EncodeToString(sum[:])
}

const tamperHookCols = `id,name,phase,enabled,priority,actions,matchers,source,source_sha256,note,created_at,updated_at,version`

func scanTamperHook(row interface{ Scan(...any) error }) (TrafficTamperHook, error) {
	var h TrafficTamperHook
	err := row.Scan(&h.ID, &h.Name, &h.Phase, &h.Enabled, &h.Priority, &h.Actions, &h.Matchers, &h.Source, &h.SourceSHA256, &h.Note, &h.CreatedAt, &h.UpdatedAt, &h.Version)
	if err == nil && h.SourceSHA256 == "" {
		h.SourceSHA256 = hookSourceSHA(h.Source)
	}
	return h, err
}

func (d *DB) ListTrafficTamperHooks() ([]TrafficTamperHook, error) {
	rows, err := d.Query(`SELECT ` + tamperHookCols + ` FROM traffic_tamper_hooks ORDER BY priority, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrafficTamperHook{}
	for rows.Next() {
		h, err := scanTamperHook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (d *DB) CreateTrafficTamperHook(h TrafficTamperHook) (TrafficTamperHook, error) {
	h.SourceSHA256 = hookSourceSHA(h.Source)
	out, err := scanTamperHook(d.QueryRow(`INSERT INTO traffic_tamper_hooks(name,phase,enabled,priority,actions,matchers,source,source_sha256,note,version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1) RETURNING `+tamperHookCols, h.Name, h.Phase, h.Enabled, h.Priority, nonNilJSON(h.Actions), nonNilJSON(h.Matchers), h.Source, h.SourceSHA256, h.Note))
	if err == nil {
		_ = d.snapshotTamperHook(out)
	}
	return out, err
}

func (d *DB) GetTrafficTamperHook(id int64) (TrafficTamperHook, error) {
	return scanTamperHook(d.QueryRow(`SELECT `+tamperHookCols+` FROM traffic_tamper_hooks WHERE id=$1`, id))
}

func (d *DB) snapshotTamperHook(h TrafficTamperHook) error {
	_, err := d.Exec(`INSERT INTO traffic_tamper_hook_versions(hook_id,version,name,phase,priority,enabled,actions,matchers,source,source_sha256,note) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT (hook_id,version) DO NOTHING`, h.ID, h.Version, h.Name, h.Phase, h.Priority, h.Enabled, nonNilJSON(h.Actions), nonNilJSON(h.Matchers), h.Source, h.SourceSHA256, h.Note)
	return err
}

func (d *DB) UpdateTrafficTamperHook(h TrafficTamperHook) (TrafficTamperHook, error) {
	var cur int
	if err := d.QueryRow(`SELECT COALESCE(MAX(version),0) FROM traffic_tamper_hook_versions WHERE hook_id=$1`, h.ID).Scan(&cur); err != nil {
		return TrafficTamperHook{}, err
	}
	h.Version = cur + 1
	h.SourceSHA256 = hookSourceSHA(h.Source)
	out, err := scanTamperHook(d.QueryRow(`UPDATE traffic_tamper_hooks SET name=$2,phase=$3,enabled=$4,priority=$5,actions=$6,matchers=$7,source=$8,source_sha256=$9,note=$10,version=$11 WHERE id=$1 RETURNING `+tamperHookCols, h.ID, h.Name, h.Phase, h.Enabled, h.Priority, nonNilJSON(h.Actions), nonNilJSON(h.Matchers), h.Source, h.SourceSHA256, h.Note, h.Version))
	if err == nil {
		_ = d.snapshotTamperHook(out)
	}
	return out, err
}

func (d *DB) ListTrafficTamperHookVersions(hookID int64) ([]TrafficTamperHookVersion, error) {
	rows, err := d.Query(`SELECT id,hook_id,version,name,phase,priority,enabled,actions,matchers,source,source_sha256,note,created_at FROM traffic_tamper_hook_versions WHERE hook_id=$1 ORDER BY version DESC`, hookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrafficTamperHookVersion{}
	for rows.Next() {
		var h TrafficTamperHookVersion
		if err := rows.Scan(&h.ID, &h.HookID, &h.Version, &h.Name, &h.Phase, &h.Priority, &h.Enabled, &h.Actions, &h.Matchers, &h.Source, &h.SourceSHA256, &h.Note, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (d *DB) RollbackTrafficTamperHook(hookID int64, version int) (TrafficTamperHook, error) {
	var h TrafficTamperHook
	if err := d.QueryRow(`SELECT name,phase,enabled,priority,actions,matchers,source,note FROM traffic_tamper_hook_versions WHERE hook_id=$1 AND version=$2`, hookID, version).Scan(&h.Name, &h.Phase, &h.Enabled, &h.Priority, &h.Actions, &h.Matchers, &h.Source, &h.Note); err != nil {
		return h, err
	}
	h.ID = hookID
	return d.UpdateTrafficTamperHook(h)
}

func (d *DB) ToggleTrafficTamperHook(id int64, enabled bool) error {
	_, err := d.Exec(`UPDATE traffic_tamper_hooks SET enabled=$2 WHERE id=$1`, id, enabled)
	return err
}

func (d *DB) DeleteTrafficTamperHook(id int64) error {
	res, err := d.Exec(`DELETE FROM traffic_tamper_hooks WHERE id=$1`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func nonNilJSON(v json.RawMessage) []byte {
	if len(v) == 0 {
		return []byte("{}")
	}
	return v
}
