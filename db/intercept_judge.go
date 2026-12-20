// B10（0.1.8 新特性重写，无源码）：规则级 judge / fallback_action / seed_key / tool_names 的存储写路径，
// 以及审批记录 decision_source 的显式回写（区分 rule:judge / rule+judge-preask）。
package db

import "encoding/json"

// CreateInterceptRuleExtended 创建规则（含 fallback_action/seed_key/tool_names/tags/agents）。
func (d *DB) CreateInterceptRuleExtended(name, matchTarget, matchType, pattern, action, message string, priority int, enabled bool, timeoutEnabled bool, timeoutSeconds int, timeoutAction, fallbackAction, seedKey string, toolNames, tags, agents []string) (InterceptRule, error) {
	if fallbackAction == "" {
		fallbackAction = "ask"
	}
	if len(agents) == 0 {
		agents = []string{"all"}
	}
	if toolNames == nil {
		toolNames = []string{}
	}
	tagsJSON, agentsJSON, toolJSON := marshalJSONStringArray(tags), marshalJSONStringArray(agents), marshalJSONStringArray(toolNames)
	row := d.QueryRow(`
INSERT INTO intercept_rules(name, enabled, priority, match_target, match_type, pattern, action, message, timeout_enabled, timeout_seconds, timeout_action, tags, agents, fallback_action, seed_key, tool_names)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13::jsonb,$14,$15,$16::jsonb)
RETURNING `+interceptRuleCols,
		name, enabled, priority, matchTarget, matchType, pattern, action, message, timeoutEnabled, timeoutSeconds, timeoutAction, tagsJSON, agentsJSON, fallbackAction, seedKey, toolJSON)
	return scanInterceptRule(row)
}

// UpdateInterceptRuleExtended 全量更新规则（含 fallback_action/seed_key/tool_names/tags/agents）。
func (d *DB) UpdateInterceptRuleExtended(id int64, name, matchTarget, matchType, pattern, action, message string, priority int, enabled bool, timeoutEnabled bool, timeoutSeconds int, timeoutAction, fallbackAction, seedKey string, toolNames, tags, agents []string) (InterceptRule, error) {
	if fallbackAction == "" {
		fallbackAction = "ask"
	}
	if len(agents) == 0 {
		agents = []string{"all"}
	}
	if toolNames == nil {
		toolNames = []string{}
	}
	tagsJSON, agentsJSON, toolJSON := marshalJSONStringArray(tags), marshalJSONStringArray(agents), marshalJSONStringArray(toolNames)
	row := d.QueryRow(`
UPDATE intercept_rules
   SET name=$2, enabled=$3, priority=$4, match_target=$5,
       match_type=$6, pattern=$7, action=$8, message=$9,
       timeout_enabled=$10, timeout_seconds=$11, timeout_action=$12,
       tags=$13::jsonb, agents=$14::jsonb, fallback_action=$15, seed_key=$16, tool_names=$17::jsonb
WHERE id=$1
RETURNING `+interceptRuleCols,
		id, name, enabled, priority, matchTarget, matchType, pattern, action, message, timeoutEnabled, timeoutSeconds, timeoutAction, tagsJSON, agentsJSON, fallbackAction, seedKey, toolJSON)
	return scanInterceptRule(row)
}

// SetInterceptDecisionSource 回写审批记录的 decision_source（如 rule:judge / rule+judge-preask / model）。
func (d *DB) SetInterceptDecisionSource(id int64, source string) error {
	if id <= 0 || source == "" {
		return nil
	}
	_, err := d.Exec(`UPDATE intercept_pending SET decision_source=$2 WHERE id=$1`, id, source)
	return err
}

var _ = json.Marshal
