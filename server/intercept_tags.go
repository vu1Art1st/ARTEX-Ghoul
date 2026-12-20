// Ported from IcebergN2026/artex-ld@f89a374 server/intercept.go（B6 标签管理端点 + 元数据归一）
// 说明：源把标签端点写在 server/intercept.go；本仓库共享文件只加不改，独立成文件。
package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// normalizeStringList 去空白/去空/去重（保持首次出现顺序）。
func normalizeStringList(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		t := strings.TrimSpace(v)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// normalizeInterceptMeta 归一化规则 tags/agents 并校验长度/数量；agents 含 all 时收敛为 ["all"]。
func normalizeInterceptMeta(tags, agents []string) ([]string, []string, error) {
	tags = normalizeStringList(tags)
	if len(tags) > 10 {
		return nil, nil, fmt.Errorf("单条规则最多 10 个标签")
	}
	for _, t := range tags {
		if len(t) > 32 {
			return nil, nil, fmt.Errorf("标签长度不能超过 32 字符：%q", t)
		}
	}
	agents = normalizeStringList(agents)
	for _, a := range agents {
		if a == "all" {
			agents = []string{"all"}
			break
		}
	}
	if len(agents) == 0 {
		agents = []string{"all"}
	}
	for _, a := range agents {
		if len(a) > 64 {
			return nil, nil, fmt.Errorf("agent 名长度不能超过 64 字符：%q", a)
		}
	}
	return tags, agents, nil
}

// --- 拦截规则标签管理 ---
// 已知标签存 settings("intercept_tags",JSON 数组)；标签本身附着在规则 tags 列。
const interceptTagsSettingKey = "intercept_tags"

func loadInterceptKnownTags(pg *db.DB) []string {
	raw, ok, err := pg.GetSetting(interceptTagsSettingKey)
	if err != nil || !ok {
		return nil
	}
	var tags []string
	if json.Unmarshal([]byte(raw), &tags) != nil {
		return nil
	}
	return normalizeStringList(tags)
}

func (s *Server) interceptListTags(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range loadInterceptKnownTags(pg) {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	rules, err := pg.ListInterceptRules()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for _, rule := range rules {
		for _, t := range rule.Tags {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"tags": out})
}

func (s *Server) interceptSaveTags(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		Tags []string `json:"tags"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	tags := normalizeStringList(req.Tags)
	if len(tags) > 50 {
		writeErr(w, 400, "标签总数不能超过 50 个")
		return
	}
	for _, t := range tags {
		if len(t) > 32 {
			writeErr(w, 400, fmt.Sprintf("标签长度不能超过 32 字符：%q", t))
			return
		}
	}
	raw, _ := json.Marshal(tags)
	if err := pg.SetSetting(interceptTagsSettingKey, string(raw)); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"tags": tags})
}

func (s *Server) interceptRenameTag(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	var req struct {
		NewName string `json:"new_name"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	newName := strings.TrimSpace(req.NewName)
	if name == "" || newName == "" {
		writeErr(w, 400, "标签名不能为空")
		return
	}
	if len(newName) > 32 {
		writeErr(w, 400, "标签长度不能超过 32 字符")
		return
	}
	if newName == name {
		writeJSON(w, 200, map[string]any{"renamed": name, "rules_affected": 0})
		return
	}
	known := loadInterceptKnownTags(pg)
	for _, t := range known {
		if t == newName {
			writeErr(w, 400, "目标标签已存在")
			return
		}
	}
	renamed := false
	for i, t := range known {
		if t == name {
			known[i] = newName
			renamed = true
		}
	}
	if renamed {
		raw, _ := json.Marshal(known)
		if err := pg.SetSetting(interceptTagsSettingKey, string(raw)); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	affected, err := pg.RenameInterceptTagInRules(name, newName)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !renamed && affected == 0 {
		writeErr(w, 404, "标签不存在")
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"renamed": newName, "rules_affected": affected})
}

func (s *Server) interceptApplyAgentsForTag(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, 400, "bad tag name")
		return
	}
	var req struct {
		Agents []string `json:"agents"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	agents := normalizeStringList(req.Agents)
	for _, a := range agents {
		if a == "all" {
			agents = []string{"all"}
			break
		}
	}
	if len(agents) == 0 {
		agents = []string{"all"}
	}
	for _, a := range agents {
		if len(a) > 64 {
			writeErr(w, 400, fmt.Sprintf("agent 名长度不能超过 64 字符：%q", a))
			return
		}
	}
	affected, err := pg.SetInterceptAgentsForTag(name, agents)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"tag": name, "agents": agents, "rules_affected": affected})
}

func (s *Server) interceptDeleteTag(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, 400, "bad tag name")
		return
	}
	known := loadInterceptKnownTags(pg)
	kept := make([]string, 0, len(known))
	for _, t := range known {
		if t != name {
			kept = append(kept, t)
		}
	}
	raw, _ := json.Marshal(kept)
	if err := pg.SetSetting(interceptTagsSettingKey, string(raw)); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	affected, err := pg.RemoveInterceptTagFromRules(name)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"deleted": name, "rules_affected": affected})
}

func (s *Server) interceptTagUntagged(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, 400, "bad tag name")
		return
	}
	affected, err := pg.TagUntaggedInterceptRules(name)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"tag": name, "rules_affected": affected})
}

func (s *Server) interceptBatchSetTags(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		IDs  []int64  `json:"ids"`
		Tags []string `json:"tags"`
		Mode string   `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad request body")
		return
	}
	if req.Mode != "replace" && req.Mode != "append" {
		writeErr(w, 400, "mode 必须是 replace 或 append")
		return
	}
	tags := normalizeStringList(req.Tags)
	if len(tags) > 10 {
		writeErr(w, 400, "单条规则最多 10 个标签")
		return
	}
	for _, t := range tags {
		if len(t) > 32 {
			writeErr(w, 400, fmt.Sprintf("标签长度不能超过 32 字符：%q", t))
			return
		}
	}
	affected, err := pg.BatchUpdateInterceptRuleTags(req.IDs, tags, req.Mode == "append")
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"affected": affected})
}

// normalizeJudgeMeta 归一化 fallback_action/tool_names（B10 规则级 judge）。
func normalizeJudgeMeta(action, fallback string, toolNames []string) (string, []string, error) {
	fb := strings.TrimSpace(fallback)
	switch fb {
	case "":
		fb = "ask"
	case "allow", "ask", "deny":
	default:
		return "", nil, fmt.Errorf("fallback_action 必须是 allow、ask 或 deny")
	}
	tools := normalizeStringList(toolNames)
	if len(tools) > 100 {
		return "", nil, fmt.Errorf("tool_names 最多 100 个")
	}
	for _, t := range tools {
		if len(t) > 200 {
			return "", nil, fmt.Errorf("工具名长度不能超过 200 字符：%q", t)
		}
	}
	return fb, tools, nil
}
