// Ported from RuoJi6/ARTEX@c556195 server/conversation_sandbox_test.go
package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/sandbox"
)

func TestSandboxTargetForTrigger(t *testing.T) {
	task := sandboxTargetForTrigger("reporter", 5, false, 18)
	if task.Scope != sandbox.ScopeTask || task.OwnerID != "5" {
		t.Fatalf("reporter task = %+v", task)
	}
	merged := sandboxTargetForTrigger("reporter", 5, true, 19)
	if merged.Scope != sandbox.ScopeSession || merged.OwnerID != "conv-19" {
		t.Fatalf("multi-task reporter = %+v", merged)
	}
	other := sandboxTargetForTrigger("auto", 5, false, 20)
	if other.Scope != sandbox.ScopeSession || other.OwnerID != "conv-20" {
		t.Fatalf("non-reporter = %+v", other)
	}
	noTask := sandboxTargetForTrigger("reporter", 0, false, 21)
	if noTask.Scope != sandbox.ScopeSession || noTask.OwnerID != "conv-21" {
		t.Fatalf("reporter without task = %+v", noTask)
	}
}

func TestResolveConversationSandbox(t *testing.T) {
	savedTask := &db.Conversation{ID: 18, SandboxScope: "task", SandboxOwnerID: "5"}
	scope, owner := resolveConversationSandbox(savedTask, 9, true)
	if scope != "task" || owner != "5" {
		t.Fatalf("stored task binding must win, got %s %s", scope, owner)
	}

	savedSession := &db.Conversation{ID: 19, SandboxScope: "session", SandboxOwnerID: "conv-19"}
	scope, owner = resolveConversationSandbox(savedSession, 5, true)
	if scope != "session" || owner != "conv-19" {
		t.Fatalf("stored session binding must win over findings, got %s %s", scope, owner)
	}

	historical := &db.Conversation{ID: 20}
	scope, owner = resolveConversationSandbox(historical, 7, true)
	if scope != "task" || owner != "7" {
		t.Fatalf("historical finding fallback = %s %s", scope, owner)
	}

	plain := &db.Conversation{ID: 21}
	scope, owner = resolveConversationSandbox(plain, 0, false)
	if scope != "session" || owner != "conv-21" {
		t.Fatalf("plain conversation = %s %s", scope, owner)
	}
}

func TestConversationListReturnsSandboxTarget(t *testing.T) {
	s, _ := newRetestServer(t)
	pg := s.m.pg
	// 本仓库的 findings 没有 report_conversation_id 列（源侧该能力不在移植范围），
	// 因此这里验证存量行为：已保存的绑定优先，未绑定的会话回落到 conv-<id> 容器。
	saved, err := pg.CreateConversation("reporter", "saved binding", nil)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := pg.CreateConversation("auto", "plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM conversations WHERE id IN ($1,$2)`, saved.ID, plain.ID)
	})
	if err := pg.SetConversationSandbox(saved.ID, "session", "conv-"+strconv.FormatInt(saved.ID, 10)); err != nil {
		t.Fatal(err)
	}

	w := retestRequest(s.pgListConversations, http.MethodGet, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	var body struct {
		Conversations []conversationListItem `json:"conversations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	found := map[int64]conversationListItem{}
	for _, item := range body.Conversations {
		if item.ID == saved.ID || item.ID == plain.ID {
			found[item.ID] = item
		}
	}
	if len(found) != 2 {
		t.Fatalf("found %d conversations", len(found))
	}
	if found[saved.ID].SandboxScope != "session" || found[saved.ID].SandboxOwnerID != "conv-"+strconv.FormatInt(saved.ID, 10) {
		t.Fatalf("stored session binding = %+v", found[saved.ID].Conversation)
	}
	if found[plain.ID].SandboxScope != "session" || found[plain.ID].SandboxOwnerID != "conv-"+strconv.FormatInt(plain.ID, 10) {
		t.Fatalf("plain conversation = %+v", found[plain.ID].Conversation)
	}
}
