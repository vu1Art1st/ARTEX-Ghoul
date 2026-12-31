package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

func TestRoleModelOverridesRouteModelsAndRecordUsage(t *testing.T) {
	s := ssTestServer(t)
	if err := s.m.pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	s.provByProfile = map[int64]*provEntry{}
	s.provByRoleModel = map[profileModelKey]*provEntry{}

	var mu sync.Mutex
	models := []string{}
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		model, _ := body["model"].(string)
		mu.Lock()
		models = append(models, model)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []map[string]any{{
					"type": "message", "role": "assistant",
					"content": []map[string]any{{"type": "output_text", "text": "ok"}},
				}},
				"usage": map[string]int{"input_tokens": 27, "output_tokens": 9},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 27, "completion_tokens": 9},
		})
	}))
	defer providerSrv.Close()

	suffix := fmt.Sprint(time.Now().UnixNano())
	profileName := "g45-role-overrides-" + suffix
	profileID, err := s.m.pg.SaveProfile(&db.LLMProfile{
		Name: profileName, Format: "openai-responses", BaseURL: providerSrv.URL + "/v1",
		Model: "base-model", APIKey: "sk-test", Streaming: false,
		RoleModelOverrides: map[string]string{
			"planner": "model-A", "worker": "model-B", "goals": "model-C", "reviewer": "model-D",
		},
		PriceInputPerM: 1, PriceOutputPerM: 2, PriceCurrency: "USD",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profileName)
		_ = s.m.pg.DeleteProfile(profileID)
	})
	// Round-trip the new profile field through the DB.
	loaded, err := s.m.pg.ProfileByID(profileID)
	if err != nil || loaded == nil || loaded.RoleModelOverrides["planner"] != "model-A" || loaded.RoleModelOverrides["worker"] != "model-B" {
		t.Fatalf("role_model_overrides not persisted: %+v err=%v", loaded, err)
	}

	task, err := s.m.pg.CreateTaskWithOptions("g45 role model", "synthetic goal", db.TaskCreateOptions{LLMProfileIDs: []int64{profileID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(task.ID) })
	taskID := strconv.FormatInt(task.ID, 10)

	completeAs := func(prov llm.Provider, role, session string) {
		t.Helper()
		ctx := llmrec.WithTaskID(context.Background(), taskID)
		ctx = llmrec.WithRole(ctx, role)
		ctx = transcript.WithSessionID(ctx, session)
		if _, _, _, err := prov.Complete(ctx, llm.CompletionRequest{
			Messages: []llm.Message{llm.UserText("ping")},
		}); err != nil {
			t.Fatalf("complete role=%s: %v", role, err)
		}
	}

	// Task runtime routes Planner to model A and Worker to model B via role overrides.
	plannerRT := &taskLLMRuntime{s: s, taskID: taskID, agentKey: "planner"}
	plannerSel, err := plannerRT.currentFor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	completeAs(plannerSel.provider, db.UsageRolePlanner, fmt.Sprintf("exp%d-planner", task.ExplorationID))
	workerRT := &taskLLMRuntime{s: s, taskID: taskID, agentKey: "worker"}
	workerSel, err := workerRT.currentFor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	completeAs(workerSel.provider, db.UsageRoleWorker, fmt.Sprintf("exp%d-worker-i1", task.ExplorationID))

	// Goals/reviewer/mainagent resolve their own override (or base model when absent).
	goalsProv, goalsCfg, ok := s.providerForRole(profileID, "goals")
	if !ok || goalsCfg.Model != "model-C" {
		t.Fatalf("goals override cfg=%q ok=%v", goalsCfg.Model, ok)
	}
	completeAs(goalsProv, db.UsageRolePlanner, fmt.Sprintf("exp%d-goals", task.ExplorationID))
	reviewProv, reviewCfg, ok := s.providerForRole(profileID, "reviewer")
	if !ok || reviewCfg.Model != "model-D" {
		t.Fatalf("reviewer override cfg=%q ok=%v", reviewCfg.Model, ok)
	}
	completeAs(reviewProv, db.UsageRoleReviewer, fmt.Sprintf("exp%d-reviewer", task.ExplorationID))
	mainProv, mainCfg, ok := s.providerForRole(profileID, "mainagent")
	if !ok || mainCfg.Model != "base-model" {
		t.Fatalf("mainagent should keep base model, cfg=%q ok=%v", mainCfg.Model, ok)
	}
	completeAs(mainProv, db.UsageRoleMainAgent, fmt.Sprintf("exp%d-main", task.ExplorationID))

	mu.Lock()
	gotModels := append([]string(nil), models...)
	mu.Unlock()
	wantModels := []string{"model-A", "model-B", "model-C", "model-D", "base-model"}
	if fmt.Sprint(gotModels) != fmt.Sprint(wantModels) {
		t.Fatalf("requested models=%v want=%v", gotModels, wantModels)
	}

	// llm_usage rows keep role/model/profile_id attribution for each role call.
	rows, err := s.m.pg.Query(`SELECT COALESCE(role,''), model, profile_id, input_tokens, output_tokens
		FROM llm_usage WHERE profile_name=$1 ORDER BY id`, profileName)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type usageRow struct {
		role, model   string
		profileID     int64
		in, outTokens int
	}
	var got []usageRow
	for rows.Next() {
		var r usageRow
		if err := rows.Scan(&r.role, &r.model, &r.profileID, &r.in, &r.outTokens); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if len(got) != 5 {
		t.Fatalf("llm_usage rows=%d want 5: %+v", len(got), got)
	}
	type wantUsage struct{ role, model string }
	wantUsageRows := []wantUsage{
		{db.UsageRolePlanner, "model-A"}, {db.UsageRoleWorker, "model-B"},
		{db.UsageRolePlanner, "model-C"}, {db.UsageRoleReviewer, "model-D"},
		{db.UsageRoleMainAgent, "base-model"},
	}
	for i, w := range wantUsageRows {
		if got[i].role != w.role || got[i].model != w.model || got[i].profileID != profileID || got[i].in != 27 || got[i].outTokens != 9 {
			t.Fatalf("usage row %d=%+v want role=%s model=%s profile=%d tokens=27/9", i, got[i], w.role, w.model, profileID)
		}
	}

	// No overrides: every role uses the profile's default model.
	plainName := "g45-role-plain-" + suffix
	plainID, err := s.m.pg.SaveProfile(&db.LLMProfile{
		Name: plainName, Format: "openai-responses", BaseURL: providerSrv.URL + "/v1",
		Model: "plain-model", APIKey: "sk-test", Streaming: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, plainName)
		_ = s.m.pg.DeleteProfile(plainID)
	})
	for _, role := range []string{"planner", "worker", "goals", "reviewer"} {
		prov, cfg, ok := s.providerForRole(plainID, role)
		if !ok || cfg.Model != "plain-model" {
			t.Fatalf("plain profile role %s cfg=%q ok=%v", role, cfg.Model, ok)
		}
		completeAs(prov, db.NormalizeUsageRole(role), fmt.Sprintf("exp%d-plain", task.ExplorationID))
	}
	mu.Lock()
	gotModels = append([]string(nil), models...)
	mu.Unlock()
	for _, m := range gotModels[5:] {
		if m != "plain-model" {
			t.Fatalf("plain profile request model=%q want plain-model", m)
		}
	}
}
