// B13（0.1.8 新特性重写，无源码）：场景独立组件声明式注册表。
// 设计依据：README §3.3.3 与计划 C13-11..13：组件声明式注册、按角色（worker/planner/review）
// 过滤、worker 只渲染未禁用组件的提示词片段与专属工具；task_categories.scenario_components
// 为空数组时表示未配置（旧提示词/工具集不变，避免默认行为漂移）。
package db

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ScenarioComponent 是一个场景组件的声明。
type ScenarioComponent struct {
	Key            string   `json:"key"`
	Title          string   `json:"title"`
	Group          string   `json:"group"`
	Order          int      `json:"order"`
	Roles          []string `json:"roles"` // worker / planner / review；空或含 all 表示全部角色
	Body           string   `json:"body"`
	ExclusiveTools []string `json:"exclusive_tools,omitempty"` // 组件未启用时隐藏的专属工具
}

const maxScenarioComponentKeys = 32

// scenarioComponentCatalog 是内置组件目录（声明式注册）。
var scenarioComponentCatalog = []ScenarioComponent{
	{
		Key: "web_fingerprint", Title: "Web 入口与技术指纹", Group: "Web 渗透", Order: 10,
		Roles: []string{"worker", "planner"},
		Body:  "优先识别 Web 入口、框架与中间件指纹；技术栈证据来自真实响应而非猜测，指纹只用于缩小方向，不直接当作漏洞结论。",
	},
	{
		Key: "credential_auth", Title: "凭据与认证利用", Group: "凭据", Order: 20,
		Roles: []string{"worker", "planner", "review"},
		Body:  "发现凭据后用 record_credential 登记来源与关系，认证成功用 mark_credential_verified 且附独立回显证据；不要把推测或单次失败当作已验证凭据。",
	},
	{
		Key: "nuclei_scanning", Title: "模板化扫描（Nuclei）", Group: "工具面", Order: 30,
		Roles: []string{"worker"},
		Body:  "在已确认存活的入口上使用模板化扫描补充覆盖；模板命中仍需人工/回头验证，避免对同一入口高频重复扫描。",
		ExclusiveTools: []string{"scan_with_nuclei"},
	},
	{
		Key: "screenshot_evidence", Title: "页面截图取证", Group: "工具面", Order: 40,
		Roles: []string{"worker"},
		Body:  "对需要视觉证明的页面保存截图，并在发现证据中引用截图路径；截图仅作辅助证据，不能替代请求/响应文本。",
		ExclusiveTools: []string{"capture_finding_screenshot", "save_finding_screenshot"},
	},
	{
		Key: "traffic_evidence", Title: "流量证据关联", Group: "证据", Order: 50,
		Roles: []string{"worker"},
		Body:  "上报漏洞前先检索并逐条核实流量记录真实支持结论，再按复现顺序关联 traffic_refs；没有确切记录时不要猜 ID。",
	},
	{
		Key: "intranet_pivot", Title: "内网横向与拓扑", Group: "内网", Order: 60,
		Roles: []string{"worker", "planner"},
		Body:  "拿到入口后优先梳理网段、主机与服务拓扑，横向动作限定在当前任务授权范围内并记录一跳一验证的证据。",
	},
	{
		Key: "honeypot_caution", Title: "蜜罐识别与处置谨慎", Group: "安全", Order: 70,
		Roles: []string{"worker", "planner", "review"},
		Body:  "低成功率、规律变化、无业务依赖的页面优先按证据评估是否为蜜罐；确认疑似蜜罐后停止向该资产外发本机身份/环境信息，交由调度层排除并走人工复核。",
	},
	{
		Key: "evidence_quality", Title: "发现证据规范", Group: "证据", Order: 80,
		Roles: []string{"worker", "planner", "review"},
		Body:  "每条发现必须附可复现命令/请求与响应证据；外部自述只能作为不可信线索，独立远端实证才足以支撑高置信结论。",
	},
}

// ScenarioComponentCatalog 返回按 Order 排序的组件目录副本。
func ScenarioComponentCatalog() []ScenarioComponent {
	out := make([]ScenarioComponent, len(scenarioComponentCatalog))
	copy(out, scenarioComponentCatalog)
	return out
}

func scenarioComponentByKey(key string) (ScenarioComponent, bool) {
	for _, c := range scenarioComponentCatalog {
		if c.Key == key {
			return c, true
		}
	}
	return ScenarioComponent{}, false
}

// NormalizeScenarioComponentKeys 校验并归一组件 key 列表（去重、保序、仅允许注册表内的 key）。
func NormalizeScenarioComponentKeys(in []string) ([]string, error) {
	if len(in) > maxScenarioComponentKeys {
		return nil, fmt.Errorf("场景组件最多 %d 个", maxScenarioComponentKeys)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		key := strings.TrimSpace(raw)
		if key == "" || seen[key] {
			continue
		}
		if _, ok := scenarioComponentByKey(key); !ok {
			return nil, fmt.Errorf("未知的场景组件：%q", key)
		}
		seen[key] = true
		out = append(out, key)
	}
	return out, nil
}

// ScenarioComponentsPrompt 按角色渲染已启用组件的提示词片段；keys 为空时返回空串（旧提示词不变）。
func ScenarioComponentsPrompt(keys []string, role string) string {
	if len(keys) == 0 {
		return ""
	}
	enabled := map[string]bool{}
	for _, k := range keys {
		enabled[strings.TrimSpace(k)] = true
	}
	var b strings.Builder
	for _, c := range scenarioComponentCatalog {
		if !enabled[c.Key] {
			continue
		}
		if len(c.Roles) > 0 && !scenarioRoleAllowed(c.Roles, role) {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("## 场景组件（已启用）\n")
		}
		b.WriteString("\n### ")
		b.WriteString(c.Title)
		b.WriteString("\n")
		b.WriteString(c.Body)
		b.WriteString("\n")
	}
	return b.String()
}

func scenarioRoleAllowed(roles []string, role string) bool {
	for _, r := range roles {
		if r == "all" || r == role {
			return true
		}
	}
	return false
}

// ScenarioDisabledExclusiveTools 返回因组件未启用而应隐藏的专属工具集合；keys 为空返回 nil（全部启用）。
func ScenarioDisabledExclusiveTools(keys []string) map[string]bool {
	if len(keys) == 0 {
		return nil
	}
	enabled := map[string]bool{}
	for _, k := range keys {
		enabled[strings.TrimSpace(k)] = true
	}
	disabled := map[string]bool{}
	for _, c := range scenarioComponentCatalog {
		if enabled[c.Key] {
			continue
		}
		for _, t := range c.ExclusiveTools {
			disabled[t] = true
		}
	}
	return disabled
}

// ScenarioComponentFingerprint 返回组件集合的稳定指纹（用于缓存键/诊断）。
func ScenarioComponentFingerprint(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	norm := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			norm = append(norm, k)
		}
	}
	raw, _ := json.Marshal(norm)
	return string(raw)
}

// SetTaskCategoryScenarioComponents 保存任务类别的场景组件列表。
func (d *DB) SetTaskCategoryScenarioComponents(categoryID int64, keys []string) error {
	norm, err := NormalizeScenarioComponentKeys(keys)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(norm)
	res, err := d.Exec(`UPDATE task_categories SET scenario_components=$2::jsonb WHERE id=$1`, categoryID, string(raw))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskCategoryNotFound
	}
	return nil
}

// GetTaskCategoryScenarioComponents 读取任务类别场景组件列表。
func (d *DB) GetTaskCategoryScenarioComponents(categoryID int64) ([]string, error) {
	var raw []byte
	err := d.QueryRow(`SELECT scenario_components FROM task_categories WHERE id=$1`, categoryID).Scan(&raw)
	if err != nil {
		return nil, err
	}
	return decodeScenarioKeys(raw), nil
}

// GetTaskCategoryScenarioComponentsByName 按类别名读取（任务只存 CategoryName 时的兜底）。
func (d *DB) GetTaskCategoryScenarioComponentsByName(name string) ([]string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	var raw []byte
	err := d.QueryRow(`SELECT scenario_components FROM task_categories WHERE name=$1 ORDER BY id LIMIT 1`, name).Scan(&raw)
	if err != nil {
		return nil, nil
	}
	return decodeScenarioKeys(raw), nil
}

func decodeScenarioKeys(raw []byte) []string {
	var keys []string
	if json.Unmarshal(raw, &keys) != nil || keys == nil {
		return []string{}
	}
	return keys
}
