package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// FindingProofInfo projects the evidence/verification state of one finding node
// for planner graph overview (G4.5): only verified evidence may count as proven.
type FindingProofInfo struct {
	NodeID             int64  `json:"node_id"`
	FindingID          int64  `json:"finding_id"`
	Status             string `json:"status"`
	VerificationStatus string `json:"verification_status"`
	TrafficCount       int    `json:"traffic_count"`
}

// GoalProofCurrent reports whether goalID currently has a valid audited proof
// bound to the saved evidence snapshot (CommitGoalProof).
func (s *ExplorationStore) GoalProofCurrent(ctx context.Context, goalID int64) (bool, error) {
	if s == nil || goalID <= 0 {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var state string
	var raw json.RawMessage
	if err := tx.QueryRowContext(ctx, `SELECT state, goal_audit FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind='goal'`, goalID, s.expID).Scan(&state, &raw); err != nil {
		return false, err
	}
	if state != "met" {
		return false, nil
	}
	var audits []GoalAudit
	if err := json.Unmarshal(raw, &audits); err != nil {
		return false, err
	}
	hasProve := false
	for _, audit := range audits {
		if audit.Event == "prove" {
			hasProve = true
			break
		}
	}
	if !hasProve {
		// Legacy/directly-marked met goals have no audited CommitGoalProof snapshot.
		return false, nil
	}
	return s.currentGoalProof(ctx, tx, goalID)
}

// FindingProofInfos returns findings-table verification metadata keyed by
// exploration finding node id.
func (s *ExplorationStore) FindingProofInfos(ctx context.Context, nodeIDs []int64) (map[int64]FindingProofInfo, error) {
	out := map[int64]FindingProofInfo{}
	if s == nil || len(nodeIDs) == 0 {
		return out, nil
	}
	seen := map[int64]bool{}
	args := make([]any, 0, len(nodeIDs))
	placeholders := make([]string, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		args = append(args, id)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
	}
	if len(args) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT f.node_id, f.id, COALESCE(f.status,''), COALESCE(f.verification_status,'unverified'),
		(SELECT count(*) FROM finding_traffic_bindings b WHERE b.finding_id=f.id)
		FROM findings f WHERE f.node_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var info FindingProofInfo
		if err := rows.Scan(&info.NodeID, &info.FindingID, &info.Status, &info.VerificationStatus, &info.TrafficCount); err != nil {
			return nil, err
		}
		out[info.NodeID] = info
	}
	return out, rows.Err()
}
