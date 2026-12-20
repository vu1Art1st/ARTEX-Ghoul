// B13（0.1.8 新特性重写，无源码）：场景组件专属工具过滤——只向 worker 渲染未禁用组件对应的工具。
package agent

import (
	actool "github.com/Autumn-27/norma/tool"

	"github.com/Autumn-27/artex/db"
)

// filterScenarioExclusiveTools 隐藏因场景组件未启用而禁用的专属工具；keys 为空时原样返回。
func filterScenarioExclusiveTools(tools []actool.CoreTool, keys []string) []actool.CoreTool {
	disabled := db.ScenarioDisabledExclusiveTools(keys)
	if len(disabled) == 0 {
		return tools
	}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, t := range tools {
		if t == nil {
			continue
		}
		if disabled[t.Name()] {
			continue
		}
		out = append(out, t)
	}
	return out
}
