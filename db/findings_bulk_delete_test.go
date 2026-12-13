// Ported from RuoJi6/ARTEX@c556195（P15 一键清理）的层内验证。
package db

import (
	"context"
	"errors"
	"testing"
)

func TestDeleteFindingsByIDsAndFilter(t *testing.T) {
	d, _, _ := caseTestDB(t)
	ctx := context.Background()
	// 用唯一的 vulnclass 把自己造的记录圈出来：测试库是共享的，按 severity 之类
	// 公共字段筛选会误删/多删别的用例留下的行。
	const class = "p15-bulk-delete"
	id1, err := d.AddFinding(0, 0, class, "a", "high", "s", "e", "w", nil)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := d.AddFinding(0, 0, class, "b", "low", "s", "e", "w", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddFinding(0, 0, class, "c", "low", "s", "e", "w", nil); err != nil {
		t.Fatal(err)
	}

	// 按 id 删除：只删选中的两条中的一条。
	n, err := d.DeleteFindings(ctx, FindingFilter{}, []int64{id1})
	if err != nil || n != 1 {
		t.Fatalf("delete by ids = %d, %v", n, err)
	}
	if got, _ := d.GetFinding(id1); got != nil {
		t.Fatal("deleted finding still readable")
	}
	if got, _ := d.GetFinding(id2); got == nil {
		t.Fatal("unselected finding must survive")
	}

	// 按筛选删除：vulnclass + severity=low 清掉剩下的两条 low。
	n, err = d.DeleteFindings(ctx, FindingFilter{VulnClass: class, Severity: "low"}, nil)
	if err != nil || n != 2 {
		t.Fatalf("delete by filter = %d, %v", n, err)
	}
	// 重复 id 先去重，重复提交同一条不会报错。
	if n, err := d.DeleteFindings(ctx, FindingFilter{}, []int64{id2, id2}); err != nil || n != 0 {
		t.Fatalf("duplicate/already deleted ids = %d, %v", n, err)
	}
}

func TestDeleteFindingsRefusesArchivedTaskAtomically(t *testing.T) {
	d, task, _ := caseTestDB(t)
	ctx := context.Background()
	keepID, err := d.AddFinding(task.ID, 0, "sqli", "keep", "high", "s", "e", "w", nil)
	if err != nil {
		t.Fatal(err)
	}
	deleteID, err := d.AddFinding(task.ID, 0, "xss", "del", "low", "s", "e", "w", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 软删任务 → 证据写锁拒绝整批删除。
	if _, err := d.Exec(`UPDATE tasks SET deleted_at=now() WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DeleteFindings(ctx, FindingFilter{}, []int64{deleteID}); !errors.Is(err, ErrTaskArchiveState) {
		t.Fatalf("archived task: want ErrTaskArchiveState, got %v", err)
	}
	// 整批失败必须无副作用。
	if got, _ := d.GetFinding(deleteID); got == nil {
		t.Fatal("failed batch must not delete anything")
	}
	if got, _ := d.GetFinding(keepID); got == nil {
		t.Fatal("failed batch must not delete anything")
	}
}
