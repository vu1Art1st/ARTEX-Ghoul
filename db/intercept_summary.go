// Ported from RuoJi6/ARTEX@c556195 db/intercept.go（P18 审批轻量汇总）。
package db

// InterceptPendingSummary is a lightweight snapshot of unresolved approval
// requests without loading tool_input JSONB or historical rows.
type InterceptPendingSummary struct {
	Count      int      `json:"count"`
	AgentNames []string `json:"agent_names,omitempty"`
}

// CountPendingIntercepts returns the number of unresolved approval requests.
func (d *DB) CountPendingIntercepts() (int, error) {
	var count int
	if err := d.QueryRow(`SELECT COUNT(*) FROM intercept_pending WHERE status='pending'`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// TaskPendingInterceptSummary returns the pending count and distinct agent names
// awaiting approval for one task.
func (d *DB) TaskPendingInterceptSummary(taskID string) (InterceptPendingSummary, error) {
	rows, err := d.Query(`SELECT agent_name, COUNT(*) FROM intercept_pending WHERE status='pending' AND task_id=$1 GROUP BY agent_name ORDER BY agent_name`, taskID)
	if err != nil {
		return InterceptPendingSummary{}, err
	}
	defer rows.Close()
	out := InterceptPendingSummary{AgentNames: []string{}}
	for rows.Next() {
		var agent string
		var n int
		if err := rows.Scan(&agent, &n); err != nil {
			return InterceptPendingSummary{}, err
		}
		out.Count += n
		if agent != "" {
			out.AgentNames = append(out.AgentNames, agent)
		}
	}
	return out, rows.Err()
}
