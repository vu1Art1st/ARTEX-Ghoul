package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

func TestFindingVerifyAutoEnabled(t *testing.T) {
	// 默认(未设置/未知值)为 auto;只有显式 off 关闭(内网阶段)。
	for _, mode := range []string{"", "auto", "AUTO", "whatever"} {
		if !findingVerifyAutoEnabled(mode) {
			t.Errorf("mode %q should keep auto-verify enabled", mode)
		}
	}
	if findingVerifyAutoEnabled("off") {
		t.Error("mode off should disable auto-verify")
	}
}

func TestFindingVerifyModeSettingsPatch(t *testing.T) {
	s, _ := newRetestServer(t)
	old, hadOld, err := s.m.pg.GetSetting(settingFindingVerifyMode)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadOld {
			_, _ = s.m.pg.Exec(`UPDATE settings SET value=$1 WHERE key=$2`, old, settingFindingVerifyMode)
		} else {
			_, _ = s.m.pg.Exec(`DELETE FROM settings WHERE key=$1`, settingFindingVerifyMode)
		}
	})
	patch := func(body string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body))
		s.putSettings(w, r)
		return w.Code
	}
	if code := patch(`{"finding_verify_mode":"off"}`); code != http.StatusOK {
		t.Fatalf("set off status=%d", code)
	}
	if got := findingVerifyMode(s.m.pg); got != "off" {
		t.Fatalf("stored mode=%q want off", got)
	}
	if code := patch(`{"finding_verify_mode":"auto"}`); code != http.StatusOK {
		t.Fatalf("set auto status=%d", code)
	}
	if got := findingVerifyMode(s.m.pg); got != "auto" {
		t.Fatalf("stored mode=%q want auto", got)
	}
	if code := patch(`{"finding_verify_mode":"bogus"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid mode status=%d want 400", code)
	}
}

func TestGenericFindingTriggersSkipBuiltinVerifier(t *testing.T) {
	triggers := []*db.AgentTrigger{
		{AgentKey: db.FindingVerifierAgentKey, OnFinding: true},
		{AgentKey: "reporter", OnFinding: true},
		{AgentKey: "vuln_dispatcher", OnFinding: false},
	}
	want := genericFindingTriggers(triggers)
	if len(want) != 1 || want[0].AgentKey != "reporter" {
		t.Fatalf("generic finding triggers=%+v, want only reporter", want)
	}
	if len(genericFindingTriggers(nil)) != 0 {
		t.Fatal("nil triggers must stay empty")
	}
}

// installVerifierAgentWiring installs the real production ToolAugment/ToolResolve
// hooks (including hostTools/findingCheckTools) and restores package globals on cleanup.
func installVerifierAgentWiring(t *testing.T, s *Server, pg *db.DB) {
	t.Helper()
	oldAugment, oldResolve, oldPrompt := agent.ToolAugment, agent.ToolResolve, agent.PromptOverride
	oldTraffic := agent.FindingTrafficBindingEnabled
	oldArtifacts, oldVision, oldCoverage := agent.TaskArtifactsEnabledFn, agent.VisionEnabledFn, agent.CoverageLedgerEnabledFn
	oldUntrusted, oldAntipoll := agent.UntrustedBoundaryEnabledFn, agent.AntipollEnabledFn
	oldList, oldQuota, oldFindingTask := agent.ListTaskArtifacts, agent.TaskArtifactQuota, agent.FindingTaskID
	t.Cleanup(func() {
		agent.ToolAugment, agent.ToolResolve, agent.PromptOverride = oldAugment, oldResolve, oldPrompt
		agent.FindingTrafficBindingEnabled = oldTraffic
		agent.TaskArtifactsEnabledFn, agent.VisionEnabledFn, agent.CoverageLedgerEnabledFn = oldArtifacts, oldVision, oldCoverage
		agent.UntrustedBoundaryEnabledFn, agent.AntipollEnabledFn = oldUntrusted, oldAntipoll
		agent.ListTaskArtifacts, agent.TaskArtifactQuota, agent.FindingTaskID = oldList, oldQuota, oldFindingTask
	})
	wireAgentAugment(pg, t.TempDir(), s.hostTools)
	wireTools(pg, nil)
	agent.PromptOverride = func(key string) (string, bool) {
		if key == db.FindingVerifierAgentKey {
			return agent.VerifierDefaultPrompt, true
		}
		return "", false
	}
}

func TestVerifierFindingCheckToolsWiredAndBound(t *testing.T) {
	s, _ := newRetestServer(t)
	if err := s.seedFindingVerifier(); err != nil {
		t.Fatal(err)
	}
	installVerifierAgentWiring(t, s, s.m.pg)
	ctx := context.Background()
	verifierTools, _, cleanup := agent.AugmentTools(ctx, db.FindingVerifierAgentKey, actool.DefaultTools())
	defer cleanup()
	got := map[string]bool{}
	for _, tool := range verifierTools {
		got[tool.Name()] = true
	}
	for _, name := range []string{"get_finding_check_context", "record_finding_check_result"} {
		if !got[name] {
			t.Fatalf("verifier runtime tools missing %s; got %v", name, got)
		}
	}
	workerTools, _, workerCleanup := agent.AugmentTools(ctx, "worker", actool.DefaultTools())
	defer workerCleanup()
	for _, tool := range workerTools {
		if tool.Name() == "get_finding_check_context" || tool.Name() == "record_finding_check_result" {
			t.Fatalf("verifier-only tool %s leaked to worker", tool.Name())
		}
	}
}

func TestFindingCheckConversationExposesToolsAndSavesVerdict(t *testing.T) {
	s, fid := newRetestServer(t)
	if err := s.seedFindingVerifier(); err != nil {
		t.Fatal(err)
	}
	installVerifierAgentWiring(t, s, s.m.pg)
	var calls atomic.Int32
	setRetestProvider(s, retestProvider{complete: func(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		n := calls.Add(1)
		switch n {
		case 1:
			available := map[string]bool{}
			for _, tool := range req.Tools {
				available[tool.Name] = true
			}
			for _, name := range []string{"get_finding_check_context", "record_finding_check_result"} {
				if !available[name] {
					t.Errorf("verifier request tools missing %s; got %v", name, available)
				}
			}
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "1", Name: "get_finding_check_context", Input: json.RawMessage(`{}`)}}}, "tool_use", llm.Usage{}, nil
		case 2:
			raw, _ := json.Marshal(req.Messages)
			if !bytes.Contains(raw, []byte("original proof")) {
				t.Errorf("verifier did not receive finding snapshot evidence")
			}
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "2", Name: "record_finding_check_result", Input: json.RawMessage(`{"verdict":"verified","summary":"confirmed","evidence":"replayed original proof"}`)}}}, "tool_use", llm.Usage{}, nil
		default:
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("验证结论已保存")}}, "end_turn", llm.Usage{}, nil
		}
	}})
	check, created, err := s.RequestFindingCheck(fid, db.FindingCheckKindVerify)
	if err != nil || !created || check == nil {
		t.Fatalf("RequestFindingCheck check=%+v created=%v err=%v", check, created, err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM conversations WHERE id IN (SELECT conversation_id FROM finding_checks WHERE finding_id=$1)`, fid)
		_, _ = s.m.pg.Exec(`DELETE FROM finding_checks WHERE finding_id=$1`, fid)
	})
	waitRetestIdle(t, s)
	rows, err := s.m.pg.ListFindingChecks(fid)
	if err != nil || len(rows) != 1 {
		t.Fatalf("finding checks=%+v err=%v", rows, err)
	}
	if rows[0].Status != "completed" || rows[0].Verdict != "verified" {
		t.Fatalf("finding check status=%q verdict=%q", rows[0].Status, rows[0].Verdict)
	}
	if calls.Load() != 3 {
		t.Fatalf("verifier LLM calls=%d, want 3", calls.Load())
	}
}
