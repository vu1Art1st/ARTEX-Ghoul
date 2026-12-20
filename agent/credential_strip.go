// Ported from IcebergN2026/artex-ld@f89a374 agent/tools_insert.go（B7 stripAuthSecrets）
package agent

import "github.com/Autumn-27/artex/db"

// stripAuthSecrets 移除资产 auth 条目中的 secret：Worker/Planner 工具输出不得携带。
func stripAuthSecrets(assets []*db.Asset) {
	for _, a := range assets {
		if a == nil {
			continue
		}
		for _, item := range a.Auth {
			delete(item, "secret")
		}
	}
}
