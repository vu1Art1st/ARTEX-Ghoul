package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Agent tool registry (B4) — native implementation of Agent self-provisioned tools.
//
// Two tables back this layer:
//   - agent_tool_registry: named executable tools (command + default argv + env +
//     health-check metadata) that an agent registered for itself.
//   - agent_tool_paths: directories prepended to the dynamic PATH of subprocesses
//     for a given scope (never written to shell rc files).
//
// Scope semantics (all rows carry owner_user_id; Ghoul currently uses "" for the
// single platform/admin owner, the column is reserved for a future multi-user mode):
//
//   - global:  project_id=” AND conversation_id=”
//   - project: project_id=<task/project id> AND conversation_id=”
//   - session: keyed by conversation_id when a chat conversation exists
//     (conversation_id=<session id>, project_id=” unless the context also has a
//     task); otherwise, in a task run, it falls back to project_id=<task id> with
//     conversation_id=” — the same unique key as project scope for that task.
//
// Resolution precedence is session -> project -> global. Because the table's
// unique key is (owner_user_id, project_id, conversation_id, name), a session row
// and a project row for the same name inside the same task share one key: the
// later UpsertAgentTool replaces the earlier row (scope included), which is what
// makes "session overrides project" hold for that task. Chat sessions have their
// own key (conversation_id) and can coexist with project rows.
const (
	AgentToolScopeSession = "session"
	AgentToolScopeProject = "project"
	AgentToolScopeGlobal  = "global"

	AgentToolStatusRegistered = "registered"
	AgentToolStatusVerified   = "verified"
	AgentToolStatusUnverified = "unverified"
)

// AgentTool is one registered executable tool row.
type AgentTool struct {
	ID             int64             `json:"id"`
	OwnerUserID    string            `json:"owner_user_id"`
	ProjectID      string            `json:"project_id"`
	ConversationID string            `json:"conversation_id"`
	Scope          string            `json:"scope"`
	Name           string            `json:"name"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Env            map[string]string `json:"env"`
	Version        string            `json:"version"`
	Source         string            `json:"source"`
	HealthCheck    []string          `json:"health_check"`
	Enabled        bool              `json:"enabled"`
	Status         string            `json:"status"`
	LastError      string            `json:"last_error"`
	SharedAssetID  int64             `json:"shared_asset_id"`
	SharedVersion  int               `json:"shared_version"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// AgentToolPath is one dynamic-PATH directory row.
type AgentToolPath struct {
	ID             int64     `json:"id"`
	OwnerUserID    string    `json:"owner_user_id"`
	ProjectID      string    `json:"project_id"`
	ConversationID string    `json:"conversation_id"`
	Scope          string    `json:"scope"`
	Path           string    `json:"path"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

const agentToolCols = `id, owner_user_id, project_id, conversation_id, scope, name, command,
	args, env, version, source, health_check, enabled, status, last_error,
	shared_asset_id, shared_version, created_at, updated_at`

const agentToolPathCols = `id, owner_user_id, project_id, conversation_id, scope, path, created_at, updated_at`

// scanAgentTool reads one registry row. JSONB columns are decoded into slices/maps
// and normalized to non-nil values so JSON responses stay stable.
func scanAgentTool(s interface{ Scan(...any) error }) (*AgentTool, error) {
	var t AgentTool
	var argsRaw, envRaw, healthRaw []byte
	if err := s.Scan(
		&t.ID, &t.OwnerUserID, &t.ProjectID, &t.ConversationID, &t.Scope,
		&t.Name, &t.Command, &argsRaw, &envRaw, &t.Version, &t.Source, &healthRaw,
		&t.Enabled, &t.Status, &t.LastError, &t.SharedAssetID, &t.SharedVersion,
		&t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if len(argsRaw) > 0 {
		_ = json.Unmarshal(argsRaw, &t.Args)
	}
	if len(envRaw) > 0 {
		_ = json.Unmarshal(envRaw, &t.Env)
	}
	if len(healthRaw) > 0 {
		_ = json.Unmarshal(healthRaw, &t.HealthCheck)
	}
	if t.Args == nil {
		t.Args = []string{}
	}
	if t.Env == nil {
		t.Env = map[string]string{}
	}
	if t.HealthCheck == nil {
		t.HealthCheck = []string{}
	}
	return &t, nil
}

func scanAgentToolPath(s interface{ Scan(...any) error }) (*AgentToolPath, error) {
	var p AgentToolPath
	if err := s.Scan(&p.ID, &p.OwnerUserID, &p.ProjectID, &p.ConversationID, &p.Scope, &p.Path, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	return &p, nil
}

// normalizeAgentToolScope canonicalizes a requested scope. Empty means project.
func normalizeAgentToolScope(scope string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", AgentToolScopeProject:
		return AgentToolScopeProject, nil
	case AgentToolScopeSession, "conversation":
		return AgentToolScopeSession, nil
	case AgentToolScopeGlobal:
		return AgentToolScopeGlobal, nil
	default:
		return "", fmt.Errorf("scope 必须为 session/project/global")
	}
}

// normalizeAgentToolKeys returns the stored (project_id, conversation_id) key for
// a scope given the caller's context (projectID = task id, conversationID = chat
// session id). See the package comment for the keying rules.
func normalizeAgentToolKeys(scope, projectID, conversationID string) (string, string, error) {
	projectID = strings.TrimSpace(projectID)
	conversationID = strings.TrimSpace(conversationID)
	switch scope {
	case AgentToolScopeGlobal:
		return "", "", nil
	case AgentToolScopeProject:
		if projectID == "" {
			return "", "", fmt.Errorf("项目级工具需要当前任务上下文（project_id 缺失）")
		}
		return projectID, "", nil
	case AgentToolScopeSession:
		if conversationID != "" {
			return projectID, conversationID, nil
		}
		if projectID == "" {
			return "", "", fmt.Errorf("会话级工具需要会话或任务上下文")
		}
		return projectID, "", nil
	default:
		return "", "", fmt.Errorf("scope 必须为 session/project/global")
	}
}

func normalizeAgentToolStatus(status string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", AgentToolStatusRegistered:
		return AgentToolStatusRegistered, nil
	case AgentToolStatusVerified:
		return AgentToolStatusVerified, nil
	case AgentToolStatusUnverified:
		return AgentToolStatusUnverified, nil
	default:
		return "", fmt.Errorf("status 必须为 registered/verified/unverified")
	}
}

func normalizeAgentToolRow(item AgentTool) (AgentTool, error) {
	item.OwnerUserID = strings.TrimSpace(item.OwnerUserID)
	scope, err := normalizeAgentToolScope(item.Scope)
	if err != nil {
		return item, err
	}
	item.Scope = scope
	item.ProjectID, item.ConversationID, err = normalizeAgentToolKeys(scope, item.ProjectID, item.ConversationID)
	if err != nil {
		return item, err
	}
	item.Name = strings.TrimSpace(item.Name)
	if item.Name == "" {
		return item, fmt.Errorf("工具名称不能为空")
	}
	item.Command = strings.TrimSpace(item.Command)
	if item.Command == "" {
		return item, fmt.Errorf("工具命令不能为空")
	}
	item.Version = strings.TrimSpace(item.Version)
	item.Source = strings.TrimSpace(item.Source)
	item.LastError = strings.TrimSpace(item.LastError)
	if item.Args == nil {
		item.Args = []string{}
	}
	if item.Env == nil {
		item.Env = map[string]string{}
	}
	if item.HealthCheck == nil {
		item.HealthCheck = []string{}
	}
	status, err := normalizeAgentToolStatus(item.Status)
	if err != nil {
		return item, err
	}
	item.Status = status
	if item.SharedAssetID < 0 || item.SharedVersion < 0 {
		return item, fmt.Errorf("共享资产关联字段不能为负")
	}
	return item, nil
}

// UpsertAgentTool inserts or updates a tool. The conflict target is the table's
// unique key (owner, project, conversation, name): re-registering the same name in
// the same scope updates the existing row in place (id and created_at preserved)
// and records the new scope/command/args/env/status/shared-link fields.
func (d *DB) UpsertAgentTool(ctx context.Context, item AgentTool) (*AgentTool, error) {
	item, err := normalizeAgentToolRow(item)
	if err != nil {
		return nil, err
	}
	argsJSON, err := json.Marshal(item.Args)
	if err != nil {
		return nil, err
	}
	envJSON, err := json.Marshal(item.Env)
	if err != nil {
		return nil, err
	}
	healthJSON, err := json.Marshal(item.HealthCheck)
	if err != nil {
		return nil, err
	}
	row := d.QueryRowContext(ctx, `
INSERT INTO agent_tool_registry (
	owner_user_id, project_id, conversation_id, scope, name, command,
	args, env, version, source, health_check, enabled, status, last_error,
	shared_asset_id, shared_version
) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9,$10,$11::jsonb,$12,$13,$14,$15,$16)
ON CONFLICT (owner_user_id, project_id, conversation_id, name) DO UPDATE SET
	scope = EXCLUDED.scope,
	command = EXCLUDED.command,
	args = EXCLUDED.args,
	env = EXCLUDED.env,
	version = EXCLUDED.version,
	source = EXCLUDED.source,
	health_check = EXCLUDED.health_check,
	enabled = EXCLUDED.enabled,
	status = EXCLUDED.status,
	last_error = EXCLUDED.last_error,
	shared_asset_id = EXCLUDED.shared_asset_id,
	shared_version = EXCLUDED.shared_version,
	updated_at = now()
RETURNING `+agentToolCols,
		item.OwnerUserID, item.ProjectID, item.ConversationID, item.Scope, item.Name, item.Command,
		string(argsJSON), string(envJSON), item.Version, item.Source, string(healthJSON),
		item.Enabled, item.Status, item.LastError, item.SharedAssetID, item.SharedVersion,
	)
	stored, err := scanAgentTool(row)
	if err != nil {
		return nil, err
	}
	return stored, nil
}

// visibleAgentToolWhere is the SQL predicate selecting the rows visible from one
// context: global rows plus the project row for projectID and the session row for
// (projectID, conversationID). Parameters: $1=owner, $2=projectID, $3=conversationID.
const visibleAgentToolWhere = `
	owner_user_id = $1 AND (
		(scope = 'global' AND project_id = '' AND conversation_id = '')
		OR (scope = 'project' AND project_id = $2 AND conversation_id = '' AND $2 <> '')
		OR (scope = 'session' AND (
			($3 <> '' AND project_id = $2 AND conversation_id = $3)
			OR ($3 = '' AND project_id = $2 AND conversation_id = '' AND $2 <> '')
		))
	)`

const visibleAgentToolPathWhere = `
	owner_user_id = $1 AND (
		(scope = 'global' AND project_id = '' AND conversation_id = '')
		OR (scope = 'project' AND project_id = $2 AND conversation_id = '' AND $2 <> '')
		OR (scope = 'session' AND (
			($3 <> '' AND project_id = $2 AND conversation_id = $3)
			OR ($3 = '' AND project_id = $2 AND conversation_id = '' AND $2 <> '')
		))
	)`

const agentToolScopeOrder = `CASE scope WHEN 'session' THEN 0 WHEN 'project' THEN 1 ELSE 2 END`

// ListAgentTools returns every row visible from the given context (session rows
// first, then project, then global), including disabled rows so callers can show
// them; execution paths use ResolveAgentTool, which ignores disabled rows.
func (d *DB) ListAgentTools(ctx context.Context, ownerUserID, projectID, conversationID string) ([]AgentTool, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+agentToolCols+` FROM agent_tool_registry WHERE `+visibleAgentToolWhere+`
		ORDER BY `+agentToolScopeOrder+`, updated_at DESC, name ASC`,
		strings.TrimSpace(ownerUserID), strings.TrimSpace(projectID), strings.TrimSpace(conversationID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentTool, 0)
	for rows.Next() {
		item, err := scanAgentTool(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// ListAllAgentTools returns every row owned by ownerUserID across all scopes and
// contexts (admin/UI view). Ghoul's platform owner is "", so this lists all rows.
func (d *DB) ListAllAgentTools(ctx context.Context, ownerUserID string) ([]AgentTool, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+agentToolCols+` FROM agent_tool_registry WHERE owner_user_id = $1
		ORDER BY `+agentToolScopeOrder+`, updated_at DESC, name ASC`, strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentTool, 0)
	for rows.Next() {
		item, err := scanAgentTool(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// GetAgentTool fetches one row by id. A missing row yields (nil, nil).
func (d *DB) GetAgentTool(ctx context.Context, id int64) (*AgentTool, error) {
	if id <= 0 {
		return nil, nil
	}
	row := d.QueryRowContext(ctx, `SELECT `+agentToolCols+` FROM agent_tool_registry WHERE id = $1`, id)
	item, err := scanAgentTool(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}

// deleteAgentToolByID removes a row. Callers must check scope visibility first
// (done by the server layer for agent-facing unregister; the admin API can delete
// any row).
func (d *DB) DeleteAgentTool(ctx context.Context, id int64) (bool, error) {
	if id <= 0 {
		return false, nil
	}
	res, err := d.ExecContext(ctx, `DELETE FROM agent_tool_registry WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// UpdateAgentToolStatus records the latest health-check outcome. Empty lastError
// clears the previous error. A missing row is an error so health-check bookkeeping
// cannot silently vanish.
func (d *DB) UpdateAgentToolStatus(ctx context.Context, id int64, status, lastError string) error {
	if id <= 0 {
		return fmt.Errorf("工具注册 id 无效")
	}
	status, err := normalizeAgentToolStatus(status)
	if err != nil {
		return err
	}
	lastError = strings.TrimSpace(lastError)
	lastError = limitAgentToolRunes(lastError, 4000)
	res, err := d.ExecContext(ctx, `UPDATE agent_tool_registry SET status = $2, last_error = $3, updated_at = now() WHERE id = $1`, id, status, lastError)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("工具注册不存在: %d", id)
	}
	return nil
}

// SetAgentToolShared links a registry row to a shared-space asset version. assetID
// and version are 0 when the link is cleared.
func (d *DB) SetAgentToolShared(ctx context.Context, id, assetID int64, version int) error {
	if id <= 0 {
		return fmt.Errorf("工具注册 id 无效")
	}
	if assetID < 0 || version < 0 {
		return fmt.Errorf("共享资产关联字段不能为负")
	}
	res, err := d.ExecContext(ctx, `UPDATE agent_tool_registry SET shared_asset_id = $2, shared_version = $3, updated_at = now() WHERE id = $1`, id, assetID, version)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("工具注册不存在: %d", id)
	}
	return nil
}

// resolveAgentToolQuery selects the enabled row for one name, ordered by scope
// precedence (session, project, global), with $1=name, $2=projectID, $3=conversationID
// and owner_user_id=” (Ghoul's platform owner).
const resolveAgentToolQuery = `SELECT ` + agentToolCols + ` FROM agent_tool_registry
	WHERE owner_user_id = '' AND name = $1 AND enabled = true AND (
		(scope = 'global' AND project_id = '' AND conversation_id = '')
		OR (scope = 'project' AND project_id = $2 AND conversation_id = '' AND $2 <> '')
		OR (scope = 'session' AND (
			($3 <> '' AND project_id = $2 AND conversation_id = $3)
			OR ($3 = '' AND project_id = $2 AND conversation_id = '' AND $2 <> '')
		))
	)
	ORDER BY ` + agentToolScopeOrder + `, updated_at DESC, id DESC
	LIMIT 1`

// ResolveAgentTool returns the enabled tool that the given context would use for
// name, applying session -> project -> global precedence. Disabled session/project
// rows are skipped, so a lower-precedence enabled row can still resolve. nil means
// no visible enabled tool exists.
func (d *DB) ResolveAgentTool(ctx context.Context, projectID, conversationID, name string) (*AgentTool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	row := d.QueryRowContext(ctx, resolveAgentToolQuery, name, strings.TrimSpace(projectID), strings.TrimSpace(conversationID))
	item, err := scanAgentTool(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}

// GetAgentToolByName returns the visible row for name regardless of its enabled
// flag, still ordered by scope precedence and preferring enabled rows on a tie.
// It is used by unregister (which must find disabled rows) and by tool_run's
// "registered but disabled" error message; execution must use ResolveAgentTool.
func (d *DB) GetAgentToolByName(ctx context.Context, ownerUserID, projectID, conversationID, name string) (*AgentTool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	row := d.QueryRowContext(ctx, `SELECT `+agentToolCols+` FROM agent_tool_registry
		WHERE `+visibleAgentToolWhere+` AND name = $4
		ORDER BY `+agentToolScopeOrder+`, enabled DESC, updated_at DESC, id DESC
		LIMIT 1`,
		strings.TrimSpace(ownerUserID), strings.TrimSpace(projectID), strings.TrimSpace(conversationID), name)
	item, err := scanAgentTool(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}

func normalizeAgentToolPathRow(item AgentToolPath) (AgentToolPath, error) {
	item.OwnerUserID = strings.TrimSpace(item.OwnerUserID)
	scope, err := normalizeAgentToolScope(item.Scope)
	if err != nil {
		return item, err
	}
	item.Scope = scope
	item.ProjectID, item.ConversationID, err = normalizeAgentToolKeys(scope, item.ProjectID, item.ConversationID)
	if err != nil {
		return item, err
	}
	raw := strings.TrimSpace(item.Path)
	if raw == "" {
		return item, fmt.Errorf("PATH 目录不能为空")
	}
	if !filepath.IsAbs(raw) {
		return item, fmt.Errorf("PATH 目录必须为绝对路径: %s", raw)
	}
	for _, part := range strings.Split(filepath.ToSlash(raw), "/") {
		if part == ".." {
			return item, fmt.Errorf("PATH 目录不允许包含 ..: %s", raw)
		}
	}
	clean := filepath.Clean(raw)
	if clean == string(filepath.Separator) {
		return item, fmt.Errorf("不允许把根目录加入 PATH")
	}
	item.Path = clean
	return item, nil
}

// UpsertAgentPath inserts or updates one dynamic-PATH directory. The conflict
// target is (owner, project, conversation, path); re-adding the same directory in
// the same scope is idempotent and updates scope/updated_at.
func (d *DB) UpsertAgentPath(ctx context.Context, item AgentToolPath) (*AgentToolPath, error) {
	item, err := normalizeAgentToolPathRow(item)
	if err != nil {
		return nil, err
	}
	row := d.QueryRowContext(ctx, `
INSERT INTO agent_tool_paths (owner_user_id, project_id, conversation_id, scope, path)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (owner_user_id, project_id, conversation_id, path) DO UPDATE SET
	scope = EXCLUDED.scope,
	updated_at = now()
RETURNING `+agentToolPathCols,
		item.OwnerUserID, item.ProjectID, item.ConversationID, item.Scope, item.Path)
	stored, err := scanAgentToolPath(row)
	if err != nil {
		return nil, err
	}
	return stored, nil
}

// ListAgentPaths returns every PATH row visible from the given context, ordered
// session -> project -> global then by most recently updated.
func (d *DB) ListAgentPaths(ctx context.Context, ownerUserID, projectID, conversationID string) ([]AgentToolPath, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+agentToolPathCols+` FROM agent_tool_paths WHERE `+visibleAgentToolPathWhere+`
		ORDER BY `+agentToolScopeOrder+`, updated_at DESC, path ASC`,
		strings.TrimSpace(ownerUserID), strings.TrimSpace(projectID), strings.TrimSpace(conversationID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentToolPath, 0)
	for rows.Next() {
		item, err := scanAgentToolPath(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// ListAllAgentPaths returns every PATH row owned by ownerUserID across scopes
// (admin/UI view).
func (d *DB) ListAllAgentPaths(ctx context.Context, ownerUserID string) ([]AgentToolPath, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+agentToolPathCols+` FROM agent_tool_paths WHERE owner_user_id = $1
		ORDER BY `+agentToolScopeOrder+`, updated_at DESC, path ASC`, strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentToolPath, 0)
	for rows.Next() {
		item, err := scanAgentToolPath(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// GetAgentToolPath fetches one PATH row by id. A missing row yields (nil, nil).
func (d *DB) GetAgentToolPath(ctx context.Context, id int64) (*AgentToolPath, error) {
	if id <= 0 {
		return nil, nil
	}
	row := d.QueryRowContext(ctx, `SELECT `+agentToolPathCols+` FROM agent_tool_paths WHERE id = $1`, id)
	item, err := scanAgentToolPath(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}

// DeleteAgentPath removes one dynamic-PATH row. It never touches the filesystem or
// shared assets; callers check scope visibility before deleting.
func (d *DB) DeleteAgentPath(ctx context.Context, id int64) (bool, error) {
	if id <= 0 {
		return false, nil
	}
	res, err := d.ExecContext(ctx, `DELETE FROM agent_tool_paths WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ResolveOrderedPaths returns the deduplicated PATH directories for the current
// context in precedence order: session -> project -> global. Duplicate directories
// keep their first (highest-precedence) position.
func (d *DB) ResolveOrderedPaths(ctx context.Context, projectID, conversationID string) ([]string, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+agentToolPathCols+` FROM agent_tool_paths WHERE `+visibleAgentToolPathWhere+`
		ORDER BY `+agentToolScopeOrder+`, updated_at DESC, path ASC`,
		"", strings.TrimSpace(projectID), strings.TrimSpace(conversationID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	seen := map[string]bool{}
	for rows.Next() {
		item, err := scanAgentToolPath(rows)
		if err != nil {
			return nil, err
		}
		if item.Path == "" || seen[item.Path] {
			continue
		}
		seen[item.Path] = true
		out = append(out, item.Path)
	}
	return out, rows.Err()
}

func limitAgentToolRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
