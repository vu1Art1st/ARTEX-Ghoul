package db

import (
	"context"
	"time"
)

// MCPToolSetting is one per-tool override for an external MCP server. Missing rows
// mean enabled (existing behavior); only explicit disabled/enabled overrides are
// persisted so the default state never changes.
type MCPToolSetting struct {
	ServerName string    `json:"server_name"`
	ToolName   string    `json:"tool_name"`
	Enabled    bool      `json:"enabled"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (d *DB) ListMCPToolSettings(ctx context.Context) ([]MCPToolSetting, error) {
	rows, err := d.QueryContext(ctx, `SELECT server_name, tool_name, enabled, updated_at FROM mcp_tool_settings ORDER BY server_name, tool_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MCPToolSetting, 0)
	for rows.Next() {
		var item MCPToolSetting
		if err := rows.Scan(&item.ServerName, &item.ToolName, &item.Enabled, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *DB) UpsertMCPToolSettings(ctx context.Context, items []MCPToolSetting) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mcp_tool_settings(server_name, tool_name, enabled, updated_at)
			VALUES ($1,$2,$3,now())
			ON CONFLICT (server_name, tool_name) DO UPDATE SET enabled=EXCLUDED.enabled, updated_at=now()`,
			item.ServerName, item.ToolName, item.Enabled); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MCPDisabledToolSet returns the set of explicitly disabled tools for one server.
func (d *DB) MCPDisabledToolSet(ctx context.Context, serverName string) (map[string]bool, error) {
	rows, err := d.QueryContext(ctx, `SELECT tool_name FROM mcp_tool_settings WHERE server_name=$1 AND enabled=false`, serverName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// UpdateMCPStatus records the last connection/discovery result for a server.
func (d *DB) UpdateMCPStatus(ctx context.Context, id int64, status, lastErr string, toolCount int) error {
	if len(lastErr) > 2000 {
		lastErr = lastErr[:2000]
	}
	_, err := d.ExecContext(ctx, `UPDATE mcp_servers SET status=$2, last_error=$3, tool_count=$4, updated_at=now() WHERE id=$1`, id, status, lastErr, toolCount)
	return err
}
