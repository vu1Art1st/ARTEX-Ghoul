// Ported from sharenjun/ARTEX-main@cf084b8 server/check_contract_migration.go
package server

import (
	"log"

	"github.com/Autumn-27/artex/db"
)

func seedGoalsScopeBinding(pg *db.DB) {
	const flag = "goals_scope_binding_v1"
	if v, _, _ := pg.GetSetting(flag); v == "true" {
		return
	}
	if err := pg.AddAgentToToolBinding("goals", []string{"add_task_scope"}); err != nil {
		log.Printf("[tools] goals scope binding: %v", err)
		return
	}
	_ = pg.SetSetting(flag, "true")
}
