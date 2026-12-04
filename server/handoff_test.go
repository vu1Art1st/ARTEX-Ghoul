package server

// 期 4 外网→内网 handoff 的纯函数验收：goal 纪律必须写明「初始 scope 只有立足点
// /32」，未授权网段只作提示不得直接动；宿主 IP 回落 URL 字面量。

import (
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestHandoffGoalCarriesDiscipline(t *testing.T) {
	rec := &db.SessionRecord{ID: 7, Kind: "http_php", URL: "http://10.9.8.7/shell.php"}
	pending := []db.PendingScope{{Value: "10.9.9.0/24"}}
	scope := []db.TaskScope{{Kind: "domain", Domain: "example.com"}}
	goal := handoffGoal(rec, "10.9.8.7", pending, scope)
	for _, must := range []string{
		"10.9.8.7/32", "10.9.9.0/24", "未授权", "pending_scope", "session_recon", "tunnel_deploy",
	} {
		if !strings.Contains(goal, must) {
			t.Fatalf("handoff goal 缺 %q:\n%s", must, goal)
		}
	}
	if !strings.Contains(goal, "仅背景参考") {
		t.Fatalf("handoff goal 应说明原 scope 仅背景参考、不自动继承:\n%s", goal)
	}
}

func TestHandoffHostIPFallsBackToURL(t *testing.T) {
	s := &Server{}
	rec := &db.SessionRecord{URL: "http://10.9.8.7:8080/x.php"}
	if got := s.handoffHostIP(rec); got != "10.9.8.7" {
		t.Fatalf("URL 字面量 IP 应为 10.9.8.7，实得 %q", got)
	}
	if got := s.handoffHostIP(&db.SessionRecord{URL: "http://shell.example.com/x"}); got != "" {
		t.Fatalf("域名 host 不应被当作 IP，实得 %q", got)
	}
}
