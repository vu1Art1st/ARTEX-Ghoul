// Ported from IcebergN2026/artex-ld@f89a374 server/assembly.go（seedPrompts 模板/场景块，B2）
// 说明：源把这段播种写在 server/assembly.go 的 seedPrompts 里；本仓库共享文件只加不改，
// 独立成文件，由 server.New 在 seedPrompts 之后调用。
package server

import (
	"log"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// seedPromptTemplateLibrary 幂等播种内置模板库与六场景分类预设（首插 only，不覆盖用户改动）。
func seedPromptTemplateLibrary(pg *db.DB) {
	if pg == nil {
		return
	}
	// 内置默认规划模板：正文单源=agent.BuiltinPromptSeeds()["planner"]。
	if inserted, err := pg.SeedPlannerTemplateIfEmpty(db.PlannerTemplateBuiltinName, db.PlannerTemplateBuiltinNKey, agent.BuiltinPromptSeeds()["planner"], true); err != nil {
		log.Printf("[prompts] seed planner_templates 内置默认模板失败: %v", err)
	} else if inserted {
		log.Printf("[tpl] planner 模板首插：外网渗透（nkey=%s）", db.PlannerTemplateBuiltinNKey)
	}
	if inserted, err := pg.SeedWorkerTemplateIfEmpty(db.WorkerTemplateBuiltinName, db.WorkerTemplateBuiltinNKey, agent.BuiltinPromptSeeds()["worker"], true); err != nil {
		log.Printf("[prompts] seed worker_templates 外网渗透默认模板失败: %v", err)
	} else if inserted {
		log.Printf("[tpl] worker 模板首插：外网渗透（nkey=%s）", db.WorkerTemplateBuiltinNKey)
	}
	// 五领域 planner 模板（builtin=true、is_default=false；同名已存在则跳过）。
	for name, body := range agent.PlannerDomainSeeds() {
		if inserted, err := pg.SeedPlannerTemplateIfEmpty(name, name, body, false); err != nil {
			log.Printf("[prompts] seed planner 领域模板 %s 失败: %v", name, err)
		} else if inserted {
			log.Printf("[tpl] planner 领域模板首插：%s", name)
		}
	}
	for _, seed := range agent.WorkerDomainSeeds() {
		if inserted, err := pg.SeedWorkerTemplateIfEmpty(seed.NKey, seed.NKey, seed.Body, false); err != nil {
			log.Printf("[prompts] seed worker 场景模板 %s 失败: %v", seed.NKey, err)
		} else if inserted {
			log.Printf("[tpl] worker 场景模板首插：%s", seed.NKey)
		}
	}
	// 六场景分类预设：内网渗透/权限提升/漏洞利用默认开审核，其余默认关；种子意图默认关。
	catScenarios := []struct {
		name   string
		tplKey string
		review bool
	}{
		{"外网渗透", "外网渗透", false},
		{"内网渗透", "内网渗透", true},
		{"权限提升", "权限提升", true},
		{"漏洞利用", "漏洞利用", true},
		{"漏洞挖掘", "漏洞挖掘", false},
		{"代码审计", "代码审计", false},
	}
	for _, sc := range catScenarios {
		var tplID, workerTplID int64
		if tpl, err := pg.GetPlannerTemplateByNKey(sc.tplKey); err == nil && tpl != nil {
			tplID = tpl.ID
		}
		if tpl, err := pg.GetWorkerTemplateByNKey(sc.tplKey); err == nil && tpl != nil {
			workerTplID = tpl.ID
		}
		if inserted, err := pg.SeedTaskCategoryPresetIfEmpty(sc.name, sc.review, tplID, workerTplID, false, ""); err != nil {
			log.Printf("[prompts] seed 场景分类 %s 失败: %v", sc.name, err)
		} else if inserted {
			log.Printf("[tpl] 场景分类首插：%s（review=%v）", sc.name, sc.review)
		}
	}
}
