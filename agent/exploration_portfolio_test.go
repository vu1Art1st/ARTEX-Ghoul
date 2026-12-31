package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func portfolioTestBudget(pct int64) *BudgetState {
	const total int64 = 1_000_000
	return &BudgetState{
		Task: Budget{Tokens: total, Turns: Unlimited, CostMicros: Unlimited},
		Remaining: Budget{
			Tokens: total * pct / 100, Turns: Unlimited, CostMicros: Unlimited,
		},
		Restricted: true, Dispatch: true, Plan: true,
	}
}

func TestBuildPortfolioSnapshotBucketsAndBudgetPressure(t *testing.T) {
	key := portfolioBucketKey{SurfaceClass: "web", VulnClass: "sqli", ActorRole: "anonymous"}
	intents := make([]portfolioIntentInput, 0, 10)
	for i := 0; i < 6; i++ {
		intents = append(intents, portfolioIntentInput{
			ID: int64(i + 1), State: "done", Bucket: key, Yields: 0, Tokens: 100,
		})
	}
	other := portfolioBucketKey{SurfaceClass: "web", VulnClass: "auth", ActorRole: "admin"}
	for i := 0; i < 4; i++ {
		intents = append(intents, portfolioIntentInput{
			ID: int64(i + 7), State: "running", Bucket: other, Yields: 0, Tokens: 50,
		})
	}
	empty := portfolioBucketKey{SurfaceClass: "web", VulnClass: "upload", ActorRole: "auth_admin"}
	in := portfolioSnapshotInput{
		Intents:      intents,
		KnownBuckets: []portfolioBucketKey{key, other, empty},
		Budget:       portfolioTestBudget(80),
		NowUnix:      1_000,
		DeadlineUnix: 2_000,
		SlotsTotal:   4,
	}
	snap := buildPortfolioSnapshot(in)
	buckets, _ := snap["buckets"].([]map[string]any)
	find := func(bucket string) map[string]any {
		for _, b := range buckets {
			if b["bucket_key"] == bucket {
				return b
			}
		}
		return nil
	}
	sqli := find("web/sqli/anonymous")
	if sqli == nil {
		t.Fatalf("sqli bucket missing: %#v", buckets)
	}
	if sqli["total_intents"] != 6 || sqli["completed_intents"] != 6 || sqli["zero_output_intents"] != 6 ||
		sqli["zero_output"] != true || sqli["crowded"] != true || sqli["tokens"] != int64(600) {
		t.Fatalf("sqli bucket wrong: %#v", sqli)
	}
	upload := find("web/upload/auth_admin")
	if upload == nil || upload["total_intents"] != 0 {
		t.Fatalf("empty bucket not represented as zero: %#v", upload)
	}
	if snap["total_intents"] != 10 || snap["zero_output_intents"] != 6 {
		t.Fatalf("totals wrong: %#v", snap)
	}
	slots, _ := snap["slots"].(map[string]any)
	if slots["active_slots"] != 4 || slots["idle_slots"] != 0 {
		t.Fatalf("slots wrong: %#v", slots)
	}

	// 假时钟推进：剩余预算 80% -> 15%，时间剩余同步变化。
	if b, _ := snap["budget"].(map[string]any); b["tokens_percent_remaining"] != 80 || b["budget_pressure"] != "normal" {
		t.Fatalf("budget 80%% wrong: %#v", b)
	}
	in.Budget = portfolioTestBudget(15)
	in.NowUnix = 1_500
	snap = buildPortfolioSnapshot(in)
	budget, _ := snap["budget"].(map[string]any)
	if budget["tokens_percent_remaining"] != 15 || budget["remaining_budget_pct"] != 15 || budget["budget_pressure"] != "critical" {
		t.Fatalf("budget 15%% wrong: %#v", budget)
	}
	if budget["time_remaining_seconds"] != int64(500) {
		t.Fatalf("fake clock time remaining=%#v want 500", budget["time_remaining_seconds"])
	}
}

func TestBuildPortfolioSnapshotTruncatesByBucketAtRuneLimit(t *testing.T) {
	var intents []portfolioIntentInput
	var known []portfolioBucketKey
	for i := 0; i < 30; i++ {
		b := portfolioBucketKey{
			SurfaceClass: fmt.Sprintf("surface-%02d-%s", i, strings.Repeat("x", 40)),
			VulnClass:    "sqli",
			ActorRole:    "anonymous",
		}
		known = append(known, b)
		intents = append(intents, portfolioIntentInput{ID: int64(i + 1), State: "done", Bucket: b})
	}
	snap := buildPortfolioSnapshot(portfolioSnapshotInput{
		Intents: intents, KnownBuckets: known, Budget: portfolioTestBudget(80),
		NowUnix: 1000, DeadlineUnix: 2000, MaxRunes: 1500,
	})
	if snap["truncated"] != true {
		t.Fatalf("expected truncated=true: %#v", snap)
	}
	raw, _ := json.Marshal(snap)
	if len([]rune(string(raw))) > 1500 {
		t.Fatalf("snapshot exceeds rune cap: %d", len([]rune(string(raw))))
	}
	if omitted, _ := snap["omitted_buckets"].(int); omitted <= 0 {
		t.Fatalf("omitted_buckets=%#v", snap["omitted_buckets"])
	}
	if buckets, _ := snap["buckets"].([]map[string]any); len(buckets) >= 30 || len(buckets) == 0 {
		t.Fatalf("bucket truncation wrong: %d", len(buckets))
	}
}

func TestPortfolioSnapshotInGraphOverviewAndPlannerDiscipline(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	t.Setenv("GHOUL_EXPLORATION_BUDGET_VIEW", "true")
	t.Setenv("ARTEX_EXPLORATION_BUDGET_VIEW", "")

	task, err := d.CreateTask("portfolio", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	for i := 0; i < 6; i++ {
		_, err := store.AddNode(db.KindIntent, map[string]any{
			"summary":    fmt.Sprintf("sqli attempt %d", i),
			"surface":    "web",
			"vulnclass":  "sqli",
			"actor_role": "anonymous",
		}, 1, "done", "planner", nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	tools := NewToolSet(store, "planner")
	tools.SetTaskID(task.ID)
	var now int64 = 1_000_000
	tools.portfolioBudget = portfolioTestBudget(80)
	tools.portfolioDeadlineUnix = now + 600
	snap := tools.explorationPortfolioSnapshot(now)
	if snap == nil {
		t.Fatal("snapshot nil")
	}
	overview := tools.graphOverviewData()
	if _, ok := overview["portfolio_snapshot"].(map[string]any); !ok {
		t.Fatalf("graphOverview missing portfolio_snapshot: %#v", overview["portfolio_snapshot"])
	}

	// Planner 代码固定尾纪律：开 flag 出现，关 flag 不出现。
	sysOn := plannerSystemWithTaskPrompt("synthetic goal", "/data", "/work", "")
	if !strings.Contains(sysOn, "预算与探索多样性纪律") {
		t.Fatal("planner discipline tail missing when flag on")
	}
	t.Setenv("GHOUL_EXPLORATION_BUDGET_VIEW", "false")
	sysOff := plannerSystemWithTaskPrompt("synthetic goal", "/data", "/work", "")
	if strings.Contains(sysOff, "预算与探索多样性纪律") {
		t.Fatal("planner discipline tail present when flag off")
	}
	offOverview := tools.graphOverviewData()
	if _, exists := offOverview["portfolio_snapshot"]; exists {
		t.Fatalf("flag-off overview unexpectedly has portfolio_snapshot: %#v", offOverview["portfolio_snapshot"])
	}
}
