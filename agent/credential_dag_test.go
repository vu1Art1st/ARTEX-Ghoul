package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestBuildCredentialDAGMissingPrerequisitesAndNoSecret(t *testing.T) {
	goalPayload := mustPayload(map[string]any{
		"text": "获取跨区执行权限",
		"required_prerequisites": []map[string]any{
			{"name": "svc_passwd_a"},
			{"name": "api_token_b"},
			{"name": "approval_ticket_c", "source_hint": "第三业务区"},
		},
	})
	goals := []*db.Node{{ID: 7, State: "open", Payload: goalPayload}}
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	creds := []db.CredentialDAGEntry{
		{CredentialID: 11, CredType: "password", Username: "svc_a", IssuerFactID: 101, Unlocks: []string{"svc_passwd_a"}, RequiredFor: []string{"7"}},
		{CredentialID: 12, CredType: "token", Username: "api_b", IssuerFactID: 102, Unlocks: []string{"api_token_b"}},
		// 同一个 secret 字段不存在于 DAGEntry；即使调用方误填也不会出现在投影里。
	}
	dag := buildCredentialDAG(goals, creds, now)
	if dag == nil {
		t.Fatal("credential DAG is nil for goal with prerequisites")
	}
	raw, _ := json.Marshal(dag)
	if strings.Contains(string(raw), "secret") && strings.Contains(string(raw), "S3cr3t") {
		t.Fatalf("DAG leaked secret: %s", raw)
	}
	gout, ok := dag["goals"].([]map[string]any)
	if !ok || len(gout) != 1 {
		t.Fatalf("goals projection=%#v", dag["goals"])
	}
	missing, _ := gout[0]["missing_prerequisites"].([]string)
	if len(missing) != 1 || missing[0] != "approval_ticket_c (来源待探索: 第三业务区)" {
		t.Fatalf("missing_prerequisites=%#v want only approval_ticket_c", missing)
	}
	avail, _ := dag["available_credentials"].([]map[string]any)
	if len(avail) != 2 {
		t.Fatalf("available_credentials=%#v", avail)
	}
	for _, item := range avail {
		if _, exists := item["secret"]; exists {
			t.Fatalf("available credential leaked secret key: %#v", item)
		}
		if item["source_fact_id"] == nil || item["credential_id"] == nil || item["cred_type"] == nil {
			t.Fatalf("available credential missing required projection fields: %#v", item)
		}
		if ag, _ := item["applicable_goals"].([]int64); len(ag) != 1 || ag[0] != 7 {
			t.Fatalf("applicable_goals=%#v", item["applicable_goals"])
		}
	}
	// 过期凭据必须标 expired_suspect，且不能把未满足前置误判为已满足。
	expiredAt := now.Add(-time.Hour)
	creds = append(creds, db.CredentialDAGEntry{
		CredentialID: 13, CredType: "ticket", IssuerFactID: 103,
		Unlocks: []string{"approval_ticket_c"}, ExpiresAt: &expiredAt,
	})
	dag = buildCredentialDAG(goals, creds, now)
	gout = dag["goals"].([]map[string]any)
	missing = gout[0]["missing_prerequisites"].([]string)
	if len(missing) != 1 || missing[0] != "approval_ticket_c (来源待探索: 第三业务区)" {
		t.Fatalf("expired credential must not satisfy prerequisite: %#v", missing)
	}
	avail = dag["available_credentials"].([]map[string]any)
	last := avail[len(avail)-1]
	if last["expired_suspect"] != true || last["status"] != "expired_suspect" {
		t.Fatalf("expired credential not marked: %#v", last)
	}
}

func TestCredentialDAGProjectionIntegration(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	task, err := d.CreateTask("credential dag", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	assets := d.Assets()
	host := fmt.Sprintf("g33-%d.invalid", time.Now().UnixNano())
	assetID, err := assets.UpsertRootDomain(db.UpsertRootDomainReq{Domain: host, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = assets.DeleteByIDs([]int64{assetID}) })
	if _, err := assets.AddAgentScope(task.ID, "root_domain", host, "synthetic scope", "manual"); err != nil {
		t.Fatal(err)
	}

	store := d.Exploration(task.ExplorationID)
	issuerFact, err := store.AddNode(db.KindFact, map[string]any{"summary": "synthetic issuer fact"}, 5, "confirmed", "worker", []int64{assetID})
	if err != nil {
		t.Fatal(err)
	}
	tools := NewToolSet(store, "planner")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(assets, d.Companies())

	goalID, err := tools.addOneGoal(goalItem{
		Text: "获取跨区执行权限",
		RequiredPrerequisites: goalPrerequisiteList{
			{Name: "svc_passwd_a"},
			{Name: "api_token_b"},
			{Name: "approval_ticket_c", SourceHint: "第三业务区"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	record := func(input string) map[string]any {
		res, err := tools.recordCredential().Call(context.Background(), json.RawMessage(input), nil)
		if err != nil || res.IsError {
			t.Fatalf("record_credential failed: err=%v result=%s", err, res.Flatten())
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatalf("decode record_credential: %v raw=%s", err, res.Flatten())
		}
		return out
	}
	runSuffix := fmt.Sprint(time.Now().UnixNano())
	firstSecret := "Synthetic-Secret-A-" + runSuffix
	secondSecret := "Synthetic-Token-B-" + runSuffix
	ticketSecret := "Synthetic-Ticket-C-" + runSuffix
	record(fmt.Sprintf(`{"asset_id":%d,"cred_type":"password","username":"svc_a","secret":%q,"source":"synthetic",
		"issuer_fact_id":%d,"unlocks":["svc_passwd_a"],"required_for":["%d"],"expires_at":"2099-01-01T00:00:00Z"}`,
		assetID, firstSecret, issuerFact, goalID))
	record(fmt.Sprintf(`{"asset_id":%d,"cred_type":"token","username":"api_b","secret":%q,"source":"synthetic",
		"issuer_fact_id":%d,"unlocks":["api_token_b"]}`, assetID, secondSecret, issuerFact))

	overview := tools.graphOverviewData()
	raw, _ := json.Marshal(overview)
	for _, secret := range []string{firstSecret, secondSecret} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("graphOverview leaked credential secret %q: %s", secret, raw)
		}
	}
	dag, ok := overview["credential_dag"].(map[string]any)
	if !ok {
		t.Fatalf("credential_dag missing: %#v", overview["credential_dag"])
	}
	goalsOut, _ := dag["goals"].([]map[string]any)
	if len(goalsOut) != 1 {
		t.Fatalf("credential_dag.goals=%#v", dag["goals"])
	}
	missing, _ := goalsOut[0]["missing_prerequisites"].([]string)
	if len(missing) != 1 || missing[0] != "approval_ticket_c (来源待探索: 第三业务区)" {
		t.Fatalf("only approval_ticket_c should remain missing: %#v", missing)
	}
	avail, _ := dag["available_credentials"].([]map[string]any)
	if len(avail) != 2 {
		t.Fatalf("available_credentials=%#v", avail)
	}
	for _, item := range avail {
		if item["credential_id"] == nil || item["cred_type"] == nil || fmt.Sprint(item["source_fact_id"]) != fmt.Sprint(issuerFact) {
			t.Fatalf("available credential fields wrong: %#v", item)
		}
	}

	// 过期凭据：标记 expired_suspect，且不满足 approval_ticket_c。
	record(fmt.Sprintf(`{"asset_id":%d,"cred_type":"ticket","username":"ticket_c","secret":%q,"source":"synthetic",
		"issuer_fact_id":%d,"unlocks":["approval_ticket_c"],"expires_at":"2000-01-01T00:00:00Z"}`,
		assetID, ticketSecret, issuerFact))
	overview = tools.graphOverviewData()
	raw, _ = json.Marshal(overview)
	if strings.Contains(string(raw), ticketSecret) {
		t.Fatalf("graphOverview leaked expired credential secret: %s", raw)
	}
	dag = overview["credential_dag"].(map[string]any)
	goalsOut = dag["goals"].([]map[string]any)
	missing = goalsOut[0]["missing_prerequisites"].([]string)
	if len(missing) != 1 {
		t.Fatalf("expired credential must not satisfy missing prerequisite: %#v", missing)
	}
	avail = dag["available_credentials"].([]map[string]any)
	expiredFound := false
	for _, item := range avail {
		if item["expired_suspect"] == true && item["status"] == "expired_suspect" {
			expiredFound = true
		}
		if _, exists := item["secret"]; exists {
			t.Fatalf("available credential leaked secret: %#v", item)
		}
	}
	if !expiredFound {
		t.Fatalf("expired credential not marked expired_suspect: %#v", avail)
	}

	// CredentialStore（凭据加密表）也应持久化 DAG 元数据且不回显明文到 DAG。
	cs := db.NewCredentialStore(d, []byte("synthetic-master-key"))
	exp := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	credID, err := cs.Create(context.Background(), &db.CredentialRecord{
		TaskID: task.ID, Username: "store_user", CredType: db.CredPassword,
		Secret: "Synthetic-Store-Secret", Source: "synthetic", IssuerFactID: issuerFact,
		Unlocks: []string{"store_unlock"}, RequiredFor: []string{"stage-X"}, ExpiresAt: &exp,
	})
	if err != nil {
		t.Fatalf("CredentialStore.Create: %v", err)
	}
	// defer 在函数返回时先于前面的 defer d.Close() 执行，避免清理时 DB 已关闭。
	defer func() { _ = cs.Delete(context.Background(), credID) }()
	got, err := cs.Get(context.Background(), credID)
	if err != nil || got == nil {
		t.Fatalf("CredentialStore.Get: %v %#v", err, got)
	}
	if got.IssuerFactID != issuerFact || len(got.Unlocks) != 1 || got.Unlocks[0] != "store_unlock" ||
		len(got.RequiredFor) != 1 || got.RequiredFor[0] != "stage-X" || got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("CredentialStore metadata not persisted: %#v", got)
	}
	if strings.Contains(fmt.Sprint(got.ExpiresAt), "secret") {
		t.Fatal("unexpected secret in metadata")
	}
}
