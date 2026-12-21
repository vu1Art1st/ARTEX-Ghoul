// Compact adaptation of BaaRai/ARTEX@95c5cea traffic_tamper_hooks.
package db

import (
	"database/sql"
	"encoding/json"
	"time"
)

type TrafficTamperHook struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Phase     string          `json:"phase"`
	Enabled   bool            `json:"enabled"`
	Actions   json.RawMessage `json:"actions"`
	Matchers  json.RawMessage `json:"matchers"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func scanTamperHook(row interface{ Scan(...any) error }) (TrafficTamperHook, error) {
	var h TrafficTamperHook
	err := row.Scan(&h.ID, &h.Name, &h.Phase, &h.Enabled, &h.Actions, &h.Matchers, &h.CreatedAt, &h.UpdatedAt)
	return h, err
}

func (d *DB) ListTrafficTamperHooks() ([]TrafficTamperHook, error) {
	rows, err := d.Query(`SELECT id,name,phase,enabled,actions,matchers,created_at,updated_at FROM traffic_tamper_hooks ORDER BY id`)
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
	out, err := scanTamperHook(d.QueryRow(`INSERT INTO traffic_tamper_hooks(name,phase,enabled,actions,matchers) VALUES($1,$2,$3,$4,$5) RETURNING id,name,phase,enabled,actions,matchers,created_at,updated_at`, h.Name, h.Phase, h.Enabled, nonNilJSON(h.Actions), nonNilJSON(h.Matchers)))
	return out, err
}

func (d *DB) UpdateTrafficTamperHook(h TrafficTamperHook) (TrafficTamperHook, error) {
	out, err := scanTamperHook(d.QueryRow(`UPDATE traffic_tamper_hooks SET name=$2,phase=$3,enabled=$4,actions=$5,matchers=$6 WHERE id=$1 RETURNING id,name,phase,enabled,actions,matchers,created_at,updated_at`, h.ID, h.Name, h.Phase, h.Enabled, nonNilJSON(h.Actions), nonNilJSON(h.Matchers)))
	return out, err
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
