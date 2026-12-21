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
	riskClass = NormalizeCoverageRiskClass(riskClass)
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

// CoverageFrontierCell is one coverage frontier entry (BaaRai B4 subset).
type CoverageFrontierCell struct {
	TaskID         int64     `json:"task_id"`
	Surface        string    `json:"surface"`
	RiskArea       string    `json:"risk_area"`
	Vector         string    `json:"vector,omitempty"`
	Actor          string    `json:"actor,omitempty"`
	State          string    `json:"state"`
	RequiresDevice bool      `json:"requires_device,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

var coverageAliases = map[string]string{
	"sql_injection": "sqli", "injection": "injection", "xss": "xss", "idor": "idor_bola", "bola": "idor_bola",
	"auth": "authn_authz", "authz": "authn_authz", "ssrf": "ssrf", "business": "business_logic", "misconfiguration": "misconfig",
}

// NormalizeCoverageRiskClass maps common aliases to a canonical class.
func NormalizeCoverageRiskClass(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if canonical, ok := coverageAliases[v]; ok {
		return canonical
	}
	return v
}

func (d *DB) RecordCoverageFrontier(taskID int64, c CoverageFrontierCell) error {
	c.RiskArea = NormalizeCoverageRiskClass(c.RiskArea)
	c.Surface = strings.TrimSpace(c.Surface)
	if taskID <= 0 || c.Surface == "" || c.RiskArea == "" {
		return ErrCoverageInvalid
	}
	state := strings.TrimSpace(c.State)
	if state == "" {
		state = "untested"
	}
	_, err := d.Exec(`INSERT INTO coverage_frontier(task_id,surface,risk_area,vector,actor,state,requires_device) VALUES($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (task_id,surface,risk_area,vector,actor) DO UPDATE SET state=EXCLUDED.state, requires_device=EXCLUDED.requires_device, updated_at=now()`,
		taskID, c.Surface, c.RiskArea, strings.TrimSpace(c.Vector), strings.TrimSpace(c.Actor), state, c.RequiresDevice)
	return err
}

func (d *DB) ListCoverageFrontier(taskID int64) ([]CoverageFrontierCell, error) {
	rows, err := d.Query(`SELECT task_id,surface,risk_area,COALESCE(vector,''),COALESCE(actor,''),state,requires_device,updated_at FROM coverage_frontier WHERE task_id=$1 ORDER BY risk_area,surface`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CoverageFrontierCell{}
	for rows.Next() {
		var c CoverageFrontierCell
		if err := rows.Scan(&c.TaskID, &c.Surface, &c.RiskArea, &c.Vector, &c.Actor, &c.State, &c.RequiresDevice, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
