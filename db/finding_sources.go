package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// appendFindingSourceWorkerTx keeps the exploration finding node traceable after
// a duplicate merge: source_workers lists every reporting worker exactly once
// (order preserved) and merged_reports counts duplicate confirmations.
func appendFindingSourceWorkerTx(tx *sql.Tx, nodeID int64, worker string) error {
	worker = strings.TrimSpace(worker)
	if tx == nil || nodeID <= 0 || worker == "" {
		return nil
	}
	var raw string
	err := tx.QueryRow(`SELECT payload::text FROM exploration_nodes WHERE id=$1 AND kind='finding' FOR UPDATE`, nodeID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	payload := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &payload)
	workers := make([]string, 0, 2)
	seen := map[string]bool{}
	switch list := payload["source_workers"].(type) {
	case []any:
		for _, item := range list {
			if s, ok := item.(string); ok && s != "" && !seen[s] {
				seen[s] = true
				workers = append(workers, s)
			}
		}
	case []string:
		for _, s := range list {
			if s != "" && !seen[s] {
				seen[s] = true
				workers = append(workers, s)
			}
		}
	}
	if !seen[worker] {
		workers = append(workers, worker)
	}
	payload["source_workers"] = workers
	merged := 0.0
	if v, ok := payload["merged_reports"].(float64); ok {
		merged = v
	}
	payload["merged_reports"] = merged + 1
	updated, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE exploration_nodes SET payload=$2, content_version=content_version+1 WHERE id=$1`, nodeID, string(updated))
	return err
}
