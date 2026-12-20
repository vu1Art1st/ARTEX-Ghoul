// Ported from IcebergN2026/artex-ld@f89a374 db/intercept.go（B6 标签/作用域写路径）
// 说明：源直接扩展了 CreateInterceptRule/UpdateInterceptRule 的签名；本仓库共享文件只加不改，
// 保留原签名供既有调用点使用，新增带 tags/agents 的 *WithMeta 版本与标签批处理函数。
package db

import (
	"database/sql"
	"encoding/json"
)

// marshalJSONStringArray 把字符串数组序列化为 JSONB 入参；nil 归一为 []。
func marshalJSONStringArray(v []string) string {
	if v == nil {
		v = []string{}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// CreateInterceptRuleWithMeta 创建规则并写入 tags/agents（空 agents 归一为 ["all"]）。
func (d *DB) CreateInterceptRuleWithMeta(name, matchTarget, matchType, pattern, action, message string, priority int, enabled bool, timeoutEnabled bool, timeoutSeconds int, timeoutAction string, tags, agents []string) (InterceptRule, error) {
	if len(agents) == 0 {
		agents = []string{"all"}
	}
	tagsJSON, agentsJSON := marshalJSONStringArray(tags), marshalJSONStringArray(agents)
	row := d.QueryRow(`
INSERT INTO intercept_rules(name, enabled, priority, match_target, match_type, pattern, action, message, timeout_enabled, timeout_seconds, timeout_action, tags, agents)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13::jsonb)
RETURNING `+interceptRuleCols,
		name, enabled, priority, matchTarget, matchType, pattern, action, message, timeoutEnabled, timeoutSeconds, timeoutAction, tagsJSON, agentsJSON)
	return scanInterceptRule(row)
}

// UpdateInterceptRuleWithMeta 全量更新规则并写入 tags/agents（空 agents 归一为 ["all"]）。
func (d *DB) UpdateInterceptRuleWithMeta(id int64, name, matchTarget, matchType, pattern, action, message string, priority int, enabled bool, timeoutEnabled bool, timeoutSeconds int, timeoutAction string, tags, agents []string) (InterceptRule, error) {
	if len(agents) == 0 {
		agents = []string{"all"}
	}
	tagsJSON, agentsJSON := marshalJSONStringArray(tags), marshalJSONStringArray(agents)
	row := d.QueryRow(`
UPDATE intercept_rules
   SET name=$2, enabled=$3, priority=$4, match_target=$5,
       match_type=$6, pattern=$7, action=$8, message=$9,
       timeout_enabled=$10, timeout_seconds=$11, timeout_action=$12,
       tags=$13::jsonb, agents=$14::jsonb
WHERE id=$1
RETURNING `+interceptRuleCols,
		id, name, enabled, priority, matchTarget, matchType, pattern, action, message, timeoutEnabled, timeoutSeconds, timeoutAction, tagsJSON, agentsJSON)
	return scanInterceptRule(row)
}

// RemoveInterceptTagFromRules 从所有规则的 tags 数组中移除指定标签，返回受影响规则数。
func (d *DB) RemoveInterceptTagFromRules(tag string) (int64, error) {
	res, err := d.Exec(`UPDATE intercept_rules SET tags = tags - $1 WHERE tags ? $1`, tag)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RenameInterceptTagInRules 把所有规则 tags 数组中的 oldTag 重命名为 newTag。
func (d *DB) RenameInterceptTagInRules(oldTag, newTag string) (int64, error) {
	res, err := d.Exec(`
UPDATE intercept_rules
   SET tags = (SELECT jsonb_agg(CASE WHEN t = $1 THEN $2 ELSE t END)
                 FROM jsonb_array_elements_text(tags) AS t)
 WHERE tags ? $1`, oldTag, newTag)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetInterceptAgentsForTag 把带指定标签的所有规则的 agents 批量覆盖为给定值。
func (d *DB) SetInterceptAgentsForTag(tag string, agents []string) (int64, error) {
	if len(agents) == 0 {
		agents = []string{"all"}
	}
	res, err := d.Exec(`UPDATE intercept_rules SET agents=$2::jsonb WHERE tags ? $1`,
		tag, marshalJSONStringArray(agents))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// TagUntaggedInterceptRules 给所有未分类规则追加指定标签。
func (d *DB) TagUntaggedInterceptRules(tag string) (int64, error) {
	res, err := d.Exec(`UPDATE intercept_rules SET tags = tags || to_jsonb($1::text) WHERE tags = '[]'::jsonb`, tag)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// BatchUpdateInterceptRuleTags 批量给指定规则设置标签；appendMode=true 时去重合并。
func (d *DB) BatchUpdateInterceptRuleTags(ids []int64, tags []string, appendMode bool) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tagsJSON := marshalJSONStringArray(tags)
	var (
		res sql.Result
		err error
	)
	if appendMode {
		res, err = d.Exec(`UPDATE intercept_rules
   SET tags = (SELECT COALESCE(jsonb_agg(DISTINCT value ORDER BY value),'[]'::jsonb)
                 FROM jsonb_array_elements_text(tags || $2::jsonb) AS t(value))
 WHERE id = ANY($1)`, ids, tagsJSON)
	} else {
		res, err = d.Exec(`UPDATE intercept_rules SET tags = $2::jsonb WHERE id = ANY($1)`, ids, tagsJSON)
	}
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
