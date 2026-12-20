// Ported from IcebergN2026/artex-ld@f89a374 db/worker_templates_test.go / db/scenario_templates_test.go（B2）
// 适配：本仓库测试基建为 db 包 testDSN(t)；聚焦模板 CRUD/默认/种子与场景预设。
package db

import (
	"errors"
	"testing"
)

func TestTemplateLibraryCRUD(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	const name = "测试模板-B2"
	defer d.Exec(`DELETE FROM planner_templates WHERE name=$1`, name)
	defer d.Exec(`DELETE FROM worker_templates WHERE name=$1`, name)

	// 创建（nkey 归一）→ 重名冲突。
	p, err := d.CreatePlannerTemplate(PlannerTemplateInput{Name: name, Body: "planner body {{.Goal}}"})
	if err != nil {
		t.Fatalf("CreatePlannerTemplate: %v", err)
	}
	if _, err := d.CreatePlannerTemplate(PlannerTemplateInput{Name: " " + name + " ", Body: "x"}); !errors.Is(err, ErrPlannerTemplateNameConflict) {
		t.Fatalf("duplicate name err = %v, want ErrPlannerTemplateNameConflict", err)
	}
	defer d.DeletePlannerTemplate(p.ID)

	// PATCH 正文；按 nkey 查回。
	body2 := "planner body v2 {{.Goal}}"
	if _, err := d.PatchPlannerTemplate(p.ID, PlannerTemplatePatch{Body: &body2}); err != nil {
		t.Fatalf("PatchPlannerTemplate: %v", err)
	}
	got, err := d.GetPlannerTemplateByNKey(taskTemplateNKey(name))
	if err != nil || got == nil || got.Body != body2 {
		t.Fatalf("GetPlannerTemplateByNKey = %+v, %v", got, err)
	}

	// 设为默认 → 默认正文；默认行禁删。
	if _, err := d.SetDefaultPlannerTemplate(p.ID); err != nil {
		t.Fatalf("SetDefaultPlannerTemplate: %v", err)
	}
	if body, err := d.DefaultPlannerTemplateBody(); err != nil || body != body2 {
		t.Fatalf("DefaultPlannerTemplateBody = %q, %v", body, err)
	}
	if _, err := d.DeletePlannerTemplate(p.ID); !errors.Is(err, ErrPlannerTemplateDefaultProtected) {
		t.Fatalf("delete default err = %v, want ErrPlannerTemplateDefaultProtected", err)
	}
	// 清默认后可删（恢复全库无默认不影响其他测试）。
	if _, err := d.Exec(`UPDATE planner_templates SET is_default=false WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	ok, err := d.DeletePlannerTemplate(p.ID)
	if err != nil || !ok {
		t.Fatalf("DeletePlannerTemplate = %v, %v", ok, err)
	}

	// Worker 模板：创建/更新/默认/删除 + 空正文拒绝。
	if _, err := d.CreateWorkerTemplate(WorkerTemplateInput{Name: name, Body: "  "}); !errors.Is(err, ErrWorkerTemplateInvalid) {
		t.Fatalf("empty worker body err = %v, want ErrWorkerTemplateInvalid", err)
	}
	w, err := d.CreateWorkerTemplate(WorkerTemplateInput{Name: name, Body: "worker body"})
	if err != nil {
		t.Fatalf("CreateWorkerTemplate: %v", err)
	}
	defer d.DeleteWorkerTemplate(w.ID)
	if _, err := d.SetDefaultWorkerTemplate(w.ID); err != nil {
		t.Fatalf("SetDefaultWorkerTemplate: %v", err)
	}
	if body, err := d.DefaultWorkerTemplateBody(); err != nil || body != "worker body" {
		t.Fatalf("DefaultWorkerTemplateBody = %q, %v", body, err)
	}
	// seed 幂等：同名（nkey）再 seed 不插入、不覆盖。
	if inserted, err := d.SeedWorkerTemplateIfEmpty(name, taskTemplateNKey(name), "should-not-overwrite", false); err != nil || inserted {
		t.Fatalf("SeedWorkerTemplateIfEmpty duplicate = %v, %v; want false,nil", inserted, err)
	}
}

func TestScenarioPresetDefaults(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	const name = "测试场景-B2"
	nkey := taskTemplateNKey(name)
	defer d.Exec(`DELETE FROM task_categories WHERE nkey=$1`, nkey)

	inserted, err := d.SeedTaskCategoryPresetIfEmpty(name, true, 11, 22, false, "")
	if err != nil || !inserted {
		t.Fatalf("SeedTaskCategoryPresetIfEmpty = %v, %v", inserted, err)
	}
	// 再 seed 不覆盖（ON CONFLICT DO NOTHING）。
	if inserted, err := d.SeedTaskCategoryPresetIfEmpty(name, false, 0, 0, true, "x"); err != nil || inserted {
		t.Fatalf("second seed = %v, %v; want false,nil", inserted, err)
	}
	cat, err := d.GetTaskCategoryByNKey(nkey)
	if err != nil || cat == nil {
		t.Fatalf("GetTaskCategoryByNKey = %+v, %v", cat, err)
	}
	defs, err := d.GetScenarioDefaults(&cat.ID)
	if err != nil || defs == nil {
		t.Fatalf("GetScenarioDefaults = %+v, %v", defs, err)
	}
	if !defs.ReviewEnabled || defs.PlannerTemplateID != 11 || defs.WorkerTemplateID != 22 {
		t.Fatalf("scenario defaults = %+v", defs)
	}
	// 无分类 id → 零值默认（关审核、pentest）。
	if defs, err := d.GetScenarioDefaults(nil); err != nil || defs == nil || defs.ReviewEnabled {
		t.Fatalf("nil category defaults = %+v, %v", defs, err)
	}
}
