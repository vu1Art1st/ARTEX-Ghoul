// Ported from IcebergN2026/artex-ld@f89a374 db/scenario_template_migration.go、db/task_categories.go（B2 场景预设）
// 说明：源把场景预设并入 task_categories；本仓库为共享文件只加不改，场景相关的
// 读取/播种函数独立成文件，不改本仓库原有 TaskCategory CRUD 的字段集。
package db

import (
	"database/sql"
)

const ExternalPentestTemplateName = "外网渗透"

// ScenarioDefaults 是建任务时从分类预设包读出的默认值（源 task_categories 同名语义）。
type ScenarioDefaults struct {
	ID                   int64
	ReviewEnabled        bool
	PlannerTemplateID    int64
	WorkerTemplateID     int64
	AssetMode            string
	DefaultDescription   string
	SeedFirstIntent      bool
	SeedExecutor         string
}

// GetTaskCategoryByNKey 按 nkey（改名稳定的内部键）取分类；无匹配返回 (nil,nil)。
func (d *DB) GetTaskCategoryByNKey(nkey string) (*TaskCategory, error) {
	category, err := scanTaskCategory(d.QueryRow(`
SELECT `+taskCategoryCols+`
FROM task_categories category
LEFT JOIN tasks task ON task.category_id=category.id
WHERE category.nkey=$1
GROUP BY category.id`, nkey))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &category, nil
}

// SeedTaskCategoryPresetIfEmpty 幂等首插带预设包的分类（内置五领域场景，m03167 场景并入分类）。
// ON CONFLICT (nkey) DO NOTHING：用户已有同名分类时不覆盖其预设。
func (d *DB) SeedTaskCategoryPresetIfEmpty(name string, reviewEnabled bool, plannerTemplateID, workerTemplateID int64, seedFirstIntent bool, seedExecutor string) (bool, error) {
	name, nkey, err := normalizeTaskCategoryName(name)
	if err != nil {
		return false, err
	}
	res, err := d.Exec(`INSERT INTO task_categories(name, nkey, default_review_enabled, default_planner_template_id, default_worker_template_id, seed_first_intent, seed_executor)
VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (nkey) DO NOTHING`, name, nkey, reviewEnabled, plannerTemplateID, workerTemplateID, seedFirstIntent, seedExecutor)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// GetScenarioDefaults 按分类 id 读取场景预设包（建任务兜底用）；分类不存在返回零值与 nil。
func (d *DB) GetScenarioDefaults(categoryID *int64) (*ScenarioDefaults, error) {
	if categoryID == nil || *categoryID <= 0 {
		return &ScenarioDefaults{AssetMode: "pentest"}, nil
	}
	var s ScenarioDefaults
	var plannerID, workerID int64
	err := d.QueryRow(`SELECT id, default_review_enabled, default_planner_template_id, default_worker_template_id,
       COALESCE(asset_mode,''), COALESCE(default_description,''), seed_first_intent, COALESCE(seed_executor,'')
FROM task_categories WHERE id=$1`, *categoryID).Scan(&s.ID, &s.ReviewEnabled, &plannerID, &workerID, &s.AssetMode, &s.DefaultDescription, &s.SeedFirstIntent, &s.SeedExecutor)
	if err == sql.ErrNoRows {
		return &ScenarioDefaults{AssetMode: "pentest"}, nil
	}
	if err != nil {
		return nil, err
	}
	s.PlannerTemplateID = plannerID
	s.WorkerTemplateID = workerID
	return &s, nil
}

// GetScenarioDefaultsByNKey 按 nkey 读取场景预设包（spawn_task 按 Planner 模板 nkey 选分类用）。
func (d *DB) GetScenarioDefaultsByNKey(nkey string) (*ScenarioDefaults, error) {
	if nkey == "" {
		return nil, nil
	}
	var s ScenarioDefaults
	var plannerID, workerID int64
	err := d.QueryRow(`SELECT id, default_review_enabled, default_planner_template_id, default_worker_template_id,
       COALESCE(asset_mode,''), COALESCE(default_description,''), seed_first_intent, COALESCE(seed_executor,'')
FROM task_categories WHERE nkey=$1`, nkey).Scan(&s.ID, &s.ReviewEnabled, &plannerID, &workerID, &s.AssetMode, &s.DefaultDescription, &s.SeedFirstIntent, &s.SeedExecutor)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.PlannerTemplateID = plannerID
	s.WorkerTemplateID = workerID
	return &s, nil
}
