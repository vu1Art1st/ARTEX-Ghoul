// Ported from BaaRai/ARTEX@95c5cea db/finding_verification.go + db/findings.go (report state/verification helpers)
package db

import (
	"context"
	"database/sql"
	"fmt"
)

// Machine-checked verification state of a finding (S1). Kept apart from
// findings.status, which is the human disposition. Values are validated here
// (server-side), not by a CHECK constraint, like the other findings columns.
const (
	VerificationVerified      = "verified"
	VerificationUnverified    = "unverified"
	VerificationBlocked       = "blocked"
	VerificationNotAssessed   = "not_assessed"
	VerificationFalsePositive = "false_positive"
)

// ValidVerificationStatus reports whether s is a known verification state.
func ValidVerificationStatus(s string) bool {
	switch s {
	case VerificationVerified, VerificationUnverified, VerificationBlocked,
		VerificationNotAssessed, VerificationFalsePositive:
		return true
	}
	return false
}

// SetFindingVerificationStatus records the verification state, POE level and
// note on the standalone findings row. It does not touch status, report or
// evidence. (Renamed from the source SetFindingVerification to avoid colliding
// with this repository's existing deterministic-verifier SetFindingVerification.)
func (d *DB) SetFindingVerificationStatus(findingID int64, status string, poe int, note string) error {
	if !ValidVerificationStatus(status) {
		return fmt.Errorf("invalid verification status %q", status)
	}
	if poe < 0 || poe > 4 {
		return fmt.Errorf("invalid POE level %d (want 0-4)", poe)
	}
	res, err := d.Exec(`UPDATE findings SET verification_status=$2, poe_level=$3, verification_note=$4 WHERE id=$1`,
		findingID, status, poe, note)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrFindingNotFound
	}
	return nil
}

// Finding report stages (findings.report_state). A workflow stage after triage,
// not a verdict: a finding can be confirmed and submitted at the same time.
const (
	FindingReportNone      = "none"
	FindingReportSubmitted = "submitted"
	FindingReportAccepted  = "accepted"
	FindingReportRejected  = "rejected"
	FindingReportDuplicate = "duplicate"
)

// ValidFindingReportState reports whether s is a known report stage.
func ValidFindingReportState(s string) bool {
	switch s {
	case FindingReportNone, FindingReportSubmitted, FindingReportAccepted,
		FindingReportRejected, FindingReportDuplicate:
		return true
	}
	return false
}

// SetFindingReportState updates one finding's report stage and mirrors it onto
// the originating exploration node's payload under "report_state". It does not
// register a status-change notification: report_state is a workflow stage, not
// a triage verdict. Returns rows affected.
func (d *DB) SetFindingReportState(id int64, state string) (int64, error) {
	if !ValidFindingReportState(state) {
		return 0, fmt.Errorf("invalid report state %q", state)
	}
	return d.setFindingCol(id, "report_state", "report_state", state)
}

// FindingReportStateBatchResult is one id's outcome in a bulk report-stage update.
type FindingReportStateBatchResult struct {
	ID      int64  `json:"id"`
	From    string `json:"from,omitempty"`
	Found   bool   `json:"found"`
	Changed bool   `json:"changed"`
}

// SetFindingReportStates updates several findings to the same report stage in
// one transaction. Unknown ids come back as found=false instead of hiding the
// others; a database error rolls the whole batch back.
func (d *DB) SetFindingReportStates(ctx context.Context, ids []int64, state string) ([]FindingReportStateBatchResult, error) {
	if !ValidFindingReportState(state) {
		return nil, fmt.Errorf("invalid report state %q", state)
	}
	out := make([]FindingReportStateBatchResult, 0, len(ids))
	err := d.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			from, found, changed, err := setFindingReportStateTx(ctx, tx, id, state)
			if err != nil {
				return err
			}
			out = append(out, FindingReportStateBatchResult{ID: id, From: from, Found: found, Changed: changed})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func setFindingReportStateTx(ctx context.Context, tx *sql.Tx, id int64, state string) (from string, found bool, changed bool, err error) {
	var nodeID sql.NullInt64
	scanErr := tx.QueryRowContext(ctx, `SELECT COALESCE(report_state,'none'), node_id
FROM findings WHERE id=$1 FOR UPDATE`, id).Scan(&from, &nodeID)
	if scanErr == sql.ErrNoRows {
		return "", false, false, nil
	}
	if scanErr != nil {
		return "", false, false, scanErr
	}
	found = true
	if from == state {
		return from, true, false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE findings SET report_state=$2 WHERE id=$1`, id, state); err != nil {
		return from, true, false, err
	}
	if nodeID.Valid {
		if _, err := tx.ExecContext(ctx, `UPDATE exploration_nodes
			 SET payload = jsonb_set(payload, '{report_state}', to_jsonb($1::text))
			 WHERE id = $2`, state, nodeID.Int64); err != nil {
			return from, true, false, err
		}
	}
	return from, true, true, nil
}
