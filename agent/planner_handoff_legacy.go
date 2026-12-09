// 本仓库移植前的 Planner 交接简版（todos + 版本 CAS），B5 起由
// GHOUL_PLANNER_HANDOFF=legacy 选用；默认走 agent/planner_handoff.go 的 v2 协议。
package agent

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

const plannerHandoffTimeout = 2 * time.Second

// PlannerHandoffLegacyMode 读取 GHOUL_PLANNER_HANDOFF / ARTEX_PLANNER_HANDOFF。
// 只有显式 legacy 才回退到简版；未设置或其它取值一律走 v2（与本仓库「默认开」一致）。
func PlannerHandoffLegacyMode() bool {
	for _, key := range []string{"GHOUL_PLANNER_HANDOFF", "ARTEX_PLANNER_HANDOFF"} {
		switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
		case "legacy", "v1", "off", "0", "false", "disabled":
			return true
		}
	}
	return false
}

func (p *Planner) setLegacyHandoffStore(store *db.DB) {
	p.todoMu.Lock()
	p.handoffLegacyStore = store
	if p.handoffVersions == nil {
		p.handoffVersions = map[int64]int64{}
	}
	p.todoMu.Unlock()
}

func (p *Planner) restorePlannerHandoff(ctx context.Context, taskID, expID int64, todos *actool.TodoStore, emit func(db.Activity)) {
	if p.handoffLegacyStore == nil || len(todos.List()) > 0 {
		return
	}
	save, restore := p.handoffLegacyStore.PlannerHandoffOptions()
	_ = save
	if !restore {
		return
	}
	queryCtx, cancel := context.WithTimeout(ctx, plannerHandoffTimeout)
	defer cancel()
	handoff, err := p.handoffLegacyStore.LoadPlannerHandoffLegacy(queryCtx, taskID)
	if err != nil || handoff == nil {
		if err != nil && emit != nil {
			emit(db.Activity{Worker: "planner", Kind: "planner_handoff", IsError: true,
				Summary: "Planner 交接恢复失败，继续使用内存待办", Detail: err.Error()})
		}
		return
	}
	todos.Restore(plannerTodosFromDB(handoff.Content.Todos))
	p.todoMu.Lock()
	p.handoffVersions[expID] = handoff.Version
	p.todoMu.Unlock()
	if emit != nil {
		metadata, _ := json.Marshal(map[string]any{"version": handoff.Version, "todos": len(handoff.Content.Todos)})
		emit(db.Activity{Worker: "planner", Kind: "planner_handoff", Summary: "Planner 交接已恢复",
			Detail: "已恢复跨唤醒规划待办；业务状态、权限和检查预算不受影响", Metadata: metadata})
	}
}

func (p *Planner) savePlannerHandoff(ctx context.Context, taskID, expID int64, todos *actool.TodoStore, emit func(db.Activity)) {
	if p.handoffLegacyStore == nil {
		return
	}
	save, _ := p.handoffLegacyStore.PlannerHandoffOptions()
	if !save {
		return
	}
	p.todoMu.Lock()
	expected := p.handoffVersions[expID]
	p.todoMu.Unlock()
	queryCtx, cancel := context.WithTimeout(ctx, plannerHandoffTimeout)
	defer cancel()
	version, err := p.handoffLegacyStore.SavePlannerHandoffLegacy(queryCtx, taskID, expected, plannerTodosToDB(todos.List()))
	if err != nil {
		if emit != nil {
			emit(db.Activity{Worker: "planner", Kind: "planner_handoff", IsError: true,
				Summary: "Planner 交接保存失败", Detail: err.Error()})
		}
		return
	}
	p.todoMu.Lock()
	p.handoffVersions[expID] = version
	p.todoMu.Unlock()
}
