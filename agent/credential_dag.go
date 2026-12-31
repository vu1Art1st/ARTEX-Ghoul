package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

// G3.3 凭据与前置依赖 DAG 投影。
//
// Goal payload 可选 required_prerequisites（字符串或 {name, source_hint} 数组）。
// 凭据元数据（issuer_fact_id/unlocks/required_for/expires_at）由 record_credential
// 写入 asset_credentials.extra 或 credentials 表；这里只读取元数据，绝不读取或
// 回显 secret。

type goalPrerequisite struct {
	Name       string `json:"name"`
	SourceHint string `json:"source_hint,omitempty"`
}

func credentialExtraInt(v any) int64 {
	switch v := v.(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	case string:
		var n int64
		_, _ = fmt.Sscan(strings.TrimSpace(v), &n)
		return n
	default:
		return 0
	}
}

func credentialExtraStrings(v any) []string {
	switch v := v.(type) {
	case []string:
		return db.NormalizeCredentialMetaList(v)
	case []any:
		raw := make([]string, 0, len(v))
		for _, item := range v {
			if item == nil {
				continue
			}
			raw = append(raw, fmt.Sprint(item))
		}
		return db.NormalizeCredentialMetaList(raw)
	case string:
		return db.NormalizeCredentialMetaList([]string{v})
	default:
		return nil
	}
}

func parseCredentialExpiresAt(v any) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	switch typed := v.(type) {
	case string:
		s := strings.TrimSpace(typed)
		if s == "" {
			return nil, nil
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
			t, err := time.Parse(layout, s)
			if err == nil {
				return &t, nil
			}
		}
		return nil, fmt.Errorf("expires_at 格式非法：%q（使用 RFC3339，如 2026-12-31T23:59:59Z 或 YYYY-MM-DD）", s)
	case float64:
		if typed > 0 {
			t := time.Unix(int64(typed), 0).UTC()
			return &t, nil
		}
	}
	return nil, nil
}

type goalPrerequisiteList []goalPrerequisite

func (l *goalPrerequisiteList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*l = nil
		return nil
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := make(goalPrerequisiteList, 0, len(raw))
	for _, item := range raw {
		item = json.RawMessage(strings.TrimSpace(string(item)))
		if len(item) == 0 {
			continue
		}
		if item[0] == '"' {
			var name string
			if err := json.Unmarshal(item, &name); err != nil {
				return err
			}
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, goalPrerequisite{Name: name})
			}
			continue
		}
		var obj struct {
			Name       string `json:"name"`
			Text       string `json:"text"`
			Label      string `json:"label"`
			SourceHint string `json:"source_hint"`
			Source     string `json:"source"`
		}
		if err := json.Unmarshal(item, &obj); err != nil {
			return err
		}
		name := strings.TrimSpace(obj.Name)
		if name == "" {
			name = strings.TrimSpace(obj.Text)
		}
		if name == "" {
			name = strings.TrimSpace(obj.Label)
		}
		if name == "" {
			continue
		}
		hint := strings.TrimSpace(obj.SourceHint)
		if hint == "" {
			hint = strings.TrimSpace(obj.Source)
		}
		out = append(out, goalPrerequisite{Name: name, SourceHint: hint})
	}
	*l = out
	return nil
}

func goalPrerequisitePayload(list goalPrerequisiteList) []map[string]any {
	if len(list) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		item := map[string]any{"name": name}
		if hint := strings.TrimSpace(p.SourceHint); hint != "" {
			item["source_hint"] = hint
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type credentialGoalInfo struct {
	ID   int64
	Text string
	Reqs goalPrerequisiteList
}

func parseCredentialGoalInfo(g *db.Node) credentialGoalInfo {
	info := credentialGoalInfo{ID: g.ID}
	if g == nil {
		return info
	}
	var p struct {
		Text                  string               `json:"text"`
		RequiredPrerequisites goalPrerequisiteList `json:"required_prerequisites"`
		Prerequisites         goalPrerequisiteList `json:"prerequisites"`
	}
	if json.Unmarshal(g.Payload, &p) == nil {
		info.Text = strings.TrimSpace(p.Text)
		info.Reqs = p.RequiredPrerequisites
		if len(info.Reqs) == 0 {
			info.Reqs = p.Prerequisites
		}
	}
	return info
}

func credentialExpired(e db.CredentialDAGEntry, now time.Time) bool {
	return e.ExpiresAt != nil && e.ExpiresAt.Before(now)
}

func credentialSatisfiesPrerequisite(e db.CredentialDAGEntry, name string, now time.Time) bool {
	name = strings.TrimSpace(name)
	if name == "" || credentialExpired(e, now) {
		return false
	}
	for _, u := range e.Unlocks {
		if strings.EqualFold(strings.TrimSpace(u), name) {
			return true
		}
	}
	for _, r := range e.RequiredFor {
		if strings.EqualFold(strings.TrimSpace(r), name) {
			return true
		}
	}
	if e.Username != "" && strings.EqualFold(strings.TrimSpace(e.Username), name) {
		return true
	}
	return false
}

func formatMissingPrerequisite(p goalPrerequisite) string {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return ""
	}
	if hint := strings.TrimSpace(p.SourceHint); hint != "" {
		return fmt.Sprintf("%s (来源待探索: %s)", name, hint)
	}
	return fmt.Sprintf("%s (来源待探索)", name)
}

func credentialApplicableGoals(e db.CredentialDAGEntry, goals []credentialGoalInfo, now time.Time) []int64 {
	var out []int64
	for _, g := range goals {
		match := false
		for _, r := range e.RequiredFor {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			if r == fmt.Sprint(g.ID) || strings.EqualFold(r, g.Text) {
				match = true
				break
			}
		}
		if !match {
			for _, p := range g.Reqs {
				if credentialSatisfiesPrerequisite(e, p.Name, now) {
					match = true
					break
				}
			}
		}
		if match {
			out = append(out, g.ID)
		}
	}
	return out
}

// buildCredentialDAG 是纯函数：只读 Goal/凭据元数据，生成 Planner 精简投影。
// 返回值中绝不包含凭据 secret。
func buildCredentialDAG(goals []*db.Node, creds []db.CredentialDAGEntry, now time.Time) map[string]any {
	infos := make([]credentialGoalInfo, 0, len(goals))
	hasRequirements := false
	for _, g := range goals {
		info := parseCredentialGoalInfo(g)
		if len(info.Reqs) > 0 {
			hasRequirements = true
		}
		infos = append(infos, info)
	}
	if !hasRequirements && len(creds) == 0 {
		return nil
	}

	goalsOut := make([]map[string]any, 0, len(infos))
	for _, g := range infos {
		missing := make([]string, 0)
		for _, req := range g.Reqs {
			if strings.TrimSpace(req.Name) == "" {
				continue
			}
			satisfied := false
			for _, e := range creds {
				if credentialSatisfiesPrerequisite(e, req.Name, now) {
					satisfied = true
					break
				}
			}
			if !satisfied {
				if msg := formatMissingPrerequisite(req); msg != "" {
					missing = append(missing, msg)
				}
			}
		}
		goalsOut = append(goalsOut, map[string]any{
			"goal_id":               g.ID,
			"text":                  g.Text,
			"missing_prerequisites": missing,
		})
	}

	avail := make([]map[string]any, 0, len(creds))
	for _, e := range creds {
		expired := credentialExpired(e, now)
		item := map[string]any{
			"credential_id":    e.CredentialID,
			"cred_type":        e.CredType,
			"applicable_goals": credentialApplicableGoals(e, infos, now),
			"source_fact_id":   e.IssuerFactID,
			"issuer_fact_id":   e.IssuerFactID,
		}
		if e.CredentialStore != "" {
			item["credential_store"] = e.CredentialStore
		}
		if e.Username != "" {
			item["username"] = e.Username
		}
		if e.Domain != "" {
			item["domain"] = e.Domain
		}
		if len(e.Unlocks) > 0 {
			item["unlocks"] = e.Unlocks
		}
		if len(e.RequiredFor) > 0 {
			item["required_for"] = e.RequiredFor
		}
		if e.ExpiresAt != nil {
			item["expires_at"] = e.ExpiresAt.UTC().Format(time.RFC3339)
			item["expired_suspect"] = expired
			if expired {
				item["status"] = "expired_suspect"
			}
		}
		avail = append(avail, item)
	}
	return map[string]any{
		"note":                  "凭据仅投影元数据（credential_id/类型/适用目标/来源 fact_id），不回显明文 secret",
		"goals":                 goalsOut,
		"available_credentials": avail,
	}
}

// credentialDAGData 为 graphOverview 读取只读凭据 DAG。
func (t *ToolSet) credentialDAGData(goals []*db.Node) map[string]any {
	if t == nil || t.ts == nil {
		return nil
	}
	var creds []db.CredentialDAGEntry
	if t.as != nil && t.taskID > 0 {
		if rows, err := t.as.Credentials().CredentialDAGForTask(t.taskID); err == nil {
			creds = rows
		}
	}
	return buildCredentialDAG(goals, creds, time.Now())
}
