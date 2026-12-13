// Ported from RuoJi6/ARTEX@c556195 db/api_tokens.go 的层内验证（P19）。
package db

import (
	"testing"
	"time"
)

func TestAPITokenLifecycle(t *testing.T) {
	d, _, _ := caseTestDB(t)

	tok, plaintext, err := d.CreateAPIToken(APITokenInput{
		Name:   "生命周期用例",
		Scopes: []string{APIScopeRead, APIScopeTaskCreate},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteAPIToken(tok.ID) })
	if plaintext == "" || tok.ID == 0 {
		t.Fatal("empty token")
	}
	// 只存哈希：按明文哈希能查到，按明文本身不能(没有这种查询面)。
	got, err := d.APITokenByHash(HashAPIToken(plaintext))
	if err != nil || got == nil || got.ID != tok.ID {
		t.Fatalf("lookup by hash = %+v, %v", got, err)
	}
	if !got.HasScope(APIScopeRead) || got.HasScope(APIScopeTaskControl) {
		t.Fatalf("scopes = %v", got.Scopes)
	}
	if !got.Usable(time.Now()) {
		t.Fatal("fresh token must be usable")
	}

	// 列表包含它；吊销后不再可用；重复吊销不报错。
	list, err := d.ListAPITokens()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range list {
		if item.ID == tok.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("token missing from list")
	}
	if err := d.RevokeAPIToken(tok.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = d.APITokenByHash(HashAPIToken(plaintext))
	if got.Usable(time.Now()) {
		t.Fatal("revoked token still usable")
	}
	if err := d.RevokeAPIToken(tok.ID); err != nil {
		t.Fatalf("second revoke: %v", err)
	}

	// 配额记账：同一任务重复记录只算一次。
	if err := d.RecordAPITokenTask(tok.ID, 999001); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordAPITokenTask(tok.ID, 999001); err != nil {
		t.Fatal(err)
	}
	hour, ids, err := d.APITokenTaskUsage(tok.ID)
	if err != nil {
		t.Fatal(err)
	}
	if hour != 1 || len(ids) != 1 {
		t.Fatalf("usage = %d/%v", hour, ids)
	}

	// 审计：写入后可按令牌读到，且成功/失败都记录。
	for _, ok := range []bool{true, false} {
		if err := d.InsertMCPAudit(MCPAuditEntry{
			TokenID: tok.ID, TokenName: tok.Name, Tool: "list_tasks",
			Args: "{}", OK: ok, Result: "r", RemoteAddr: "127.0.0.1", DurationMS: 3,
		}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := d.ListMCPAudit(tok.ID, 10)
	if err != nil || len(entries) != 2 {
		t.Fatalf("audit = %d, %v", len(entries), err)
	}
	// 删除令牌后审计仍保留（token_id 无外键）。
	if err := d.DeleteAPIToken(tok.ID); err != nil {
		t.Fatal(err)
	}
	entries, err = d.ListMCPAudit(tok.ID, 10)
	if err != nil || len(entries) != 2 {
		t.Fatalf("audit after delete = %d, %v", len(entries), err)
	}
}
