package db

import (
	"strings"
	"time"
)

// CoverageEntry is one agent-reported coverage ledger row (BaaRai B4 subset).
type CoverageEntry struct {
	TaskID    int64     `json:"task_id"`
	RiskClass string    `json:"risk_class"`
	Outcome   string    `json:"outcome"`
	Note      string    `json:"note,omitempty"`
	Actor     string    `json:"actor,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

var ValidCoverageOutcome = map[string]bool{
	"reported": true, "no_issue_found": true, "ruled_out": true, "not_applicable": true, "needs_follow_up": true,
}

func (d *DB) RecordCoverage(taskID int64, riskClass, outcome, note, actor string) error {
	riskClass = strings.TrimSpace(riskClass)
	outcome = strings.TrimSpace(outcome)
	if taskID <= 0 || riskClass == "" || !ValidCoverageOutcome[outcome] {
		return ErrCoverageInvalid
	}
	_, err := d.Exec(`INSERT INTO coverage_ledger(task_id,risk_class,outcome,note,actor) VALUES($1,$2,$3,$4,$5)
ON CONFLICT (task_id,risk_class) DO UPDATE SET outcome=EXCLUDED.outcome, note=EXCLUDED.note, actor=EXCLUDED.actor, updated_at=now()`,
		taskID, riskClass, outcome, strings.TrimSpace(note), strings.TrimSpace(actor))
	return err
}

func (d *DB) ListCoverage(taskID int64) ([]CoverageEntry, error) {
	rows, err := d.Query(`SELECT task_id,risk_class,outcome,COALESCE(note,''),COALESCE(actor,''),updated_at FROM coverage_ledger WHERE task_id=$1 ORDER BY risk_class`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CoverageEntry{}
	for rows.Next() {
		var e CoverageEntry
		if err := rows.Scan(&e.TaskID, &e.RiskClass, &e.Outcome, &e.Note, &e.Actor, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
