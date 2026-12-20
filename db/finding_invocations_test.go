// Ported from IcebergN2026/artex-ld@f89a374 db/finding_invocations_test.go（B4，节选）
// 适配：本仓库测试基建为 db 包 testDSN(t)；聚焦幂等登记/补发/回填会话。
package db

import (
	"testing"
	"time"
)

func TestFindingInvocationIdempotent(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	task, err := d.CreateTaskWithOptions("派发测试任务", "goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)

	// 需要一条 findings 行（finding_agent_invocations.finding_id 外键）。
	// 用本仓库既有接口直接插一条最小 finding 记录，避免依赖其它包测试基建。
	findingID := int64(0)
	if err := d.QueryRow(`INSERT INTO findings(task_id, title, severity, vulnclass, summary, evidence, status)
		VALUES ($1,'b4 测试漏洞','high','rce','summary','evidence','confirmed') RETURNING id`, task.ID).Scan(&findingID); err != nil {
		t.Skipf("findings schema shape differs (%v) — skipping", err)
	}
	defer d.Exec(`DELETE FROM findings WHERE id=$1`, findingID)
	defer d.Exec(`DELETE FROM finding_agent_invocations WHERE finding_id=$1`, findingID)

	inv, inserted, err := d.RecordFindingInvocation("vuln_dispatcher", findingID, task.ID, "reason-1")
	if err != nil || !inserted || inv.FindingID != findingID || inv.AgentKey != "vuln_dispatcher" {
		t.Fatalf("RecordFindingInvocation = %+v inserted=%v err=%v", inv, inserted, err)
	}
	// 同 (agent_key, finding_id) 重复登记：不新增，返回 inserted=false。
	if _, inserted2, err := d.RecordFindingInvocation("vuln_dispatcher", findingID, task.ID, "reason-2"); err != nil || inserted2 {
		t.Fatalf("second RecordFindingInvocation inserted=%v err=%v, want false,nil", inserted2, err)
	}
	// 待补发：created 早于 olderThan 阈值时可见（先回填 last_retry_at 为很久以前）。
	if _, err := d.Exec(`UPDATE finding_agent_invocations SET created_at=now()-interval '1 hour', last_retry_at=NULL WHERE finding_id=$1`, findingID); err != nil {
		t.Fatal(err)
	}
	pending, err := d.PendingFindingInvocations(time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range pending {
		if p.FindingID == findingID && p.AgentKey == "vuln_dispatcher" {
			found = true
		}
	}
	if !found {
		t.Fatalf("PendingFindingInvocations did not include %d", findingID)
	}
	// 回填会话后不再补发。
	if err := d.SetFindingInvocationConversation("vuln_dispatcher", findingID, 12345); err != nil {
		t.Fatalf("SetFindingInvocationConversation: %v", err)
	}
	pending, err = d.PendingFindingInvocations(time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pending {
		if p.FindingID == findingID {
			t.Fatalf("conversation-bound invocation still pending: %+v", p)
		}
	}
}
