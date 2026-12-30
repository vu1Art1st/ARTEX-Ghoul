package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/egress"
)

var contractFixedTime = time.Date(2026, 12, 30, 12, 0, 0, 0, time.FixedZone("CST", 8*60*60))

func pinContractTestEnv(t *testing.T) {
	t.Helper()
	oldPrompt := PromptOverride
	oldLookup := FeatureFlagSettingLookup
	oldTask := TaskArtifactsEnabledFn
	oldVision := VisionEnabledFn
	oldCoverage := CoverageLedgerEnabledFn
	oldUntrusted := UntrustedBoundaryEnabledFn
	oldAntipoll := AntipollEnabledFn
	oldFinding := FindingTrafficBindingEnabled
	oldProfile := egress.CurrentProfile()
	t.Cleanup(func() {
		PromptOverride = oldPrompt
		FeatureFlagSettingLookup = oldLookup
		TaskArtifactsEnabledFn = oldTask
		VisionEnabledFn = oldVision
		CoverageLedgerEnabledFn = oldCoverage
		UntrustedBoundaryEnabledFn = oldUntrusted
		AntipollEnabledFn = oldAntipoll
		FindingTrafficBindingEnabled = oldFinding
		egress.SetProfile(oldProfile)
	})
	PromptOverride = nil
	FeatureFlagSettingLookup = nil
	TaskArtifactsEnabledFn = nil
	VisionEnabledFn = nil
	CoverageLedgerEnabledFn = nil
	UntrustedBoundaryEnabledFn = nil
	AntipollEnabledFn = nil
	FindingTrafficBindingEnabled = nil
	egress.SetProfile(egress.Profile{Name: "off"})
	for _, spec := range FeatureFlagSpecs() {
		t.Setenv("GHOUL_"+spec.Key, "")
		t.Setenv("ARTEX_"+spec.Key, "")
	}
	t.Setenv("GHOUL_COMPLETION_REVIEW", "")
	t.Setenv("ARTEX_COMPLETION_REVIEW", "")
	t.Setenv("GHOUL_TOOL_GUARD", "")
	t.Setenv("ARTEX_TOOL_GUARD", "")
}

func collectContractSnapshots(t *testing.T) map[string]ContractSnapshot {
	t.Helper()
	planner, err := PlannerContractSnapshot("拿下目标", "/data", "/work", contractFixedTime)
	if err != nil {
		t.Fatalf("planner contract snapshot: %v", err)
	}
	worker, err := WorkerContractSnapshot("", "", "/data", "/run", false, contractFixedTime)
	if err != nil {
		t.Fatalf("worker contract snapshot: %v", err)
	}
	return map[string]ContractSnapshot{"planner": planner, "worker": worker}
}

func contractJSONBytes(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal contract: %v", err)
	}
	return string(b)
}

type contractBaselineFile struct {
	SchemaVersion int                         `json:"schema_version"`
	ReviewNote    string                      `json:"review_note"`
	Roles         map[string]ContractSnapshot `json:"roles"`
}

func TestContractDigestStableWithFixedClock(t *testing.T) {
	pinContractTestEnv(t)
	PromptOverride = func(key string) (string, bool) {
		switch key {
		case "planner":
			return "PLANNER 目标={{.Goal}} 当前时间={{.Now}}", true
		case "worker":
			return "WORKER 当前时间={{.Now}}", true
		default:
			return "", false
		}
	}

	p1, err := PlannerContractSnapshot("拿下目标", "/data", "/work", contractFixedTime)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := PlannerContractSnapshot("拿下目标", "/data", "/work", contractFixedTime)
	if err != nil {
		t.Fatal(err)
	}
	if contractJSONBytes(t, p1) != contractJSONBytes(t, p2) {
		t.Fatal("same fixed clock must produce byte-identical planner contract")
	}
	if len(p1.Volatile) == 0 || p1.Volatile[0].Kind != "timestamp" {
		t.Fatalf("timestamp metadata must be listed separately, got %+v", p1.Volatile)
	}

	later := contractFixedTime.Add(37*time.Minute + 11*time.Second)
	p3, err := PlannerContractSnapshot("拿下目标", "/data", "/work", later)
	if err != nil {
		t.Fatal(err)
	}
	if diff := CompareContractSnapshots(p1, p3); !diff.Empty() {
		t.Fatalf("timestamps must not churn the stable digest: %+v", diff)
	}

	w1, err := WorkerContractSnapshot("", "", "/data", "/run", false, contractFixedTime)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := WorkerContractSnapshot("", "", "/data", "/run", false, later)
	if err != nil {
		t.Fatal(err)
	}
	if contractJSONBytes(t, w1) != contractJSONBytes(t, w2) {
		t.Fatal("worker contract must be stable across clocks after timestamp normalization")
	}
	if len(w1.Volatile) == 0 {
		t.Fatal("worker timestamp metadata must be listed separately")
	}
}

func TestNormalizeContractText(t *testing.T) {
	text := "header 2026-12-30 12:00:00 CST\r\n" +
		"body 2026-12-29T01:02:03Z   \n\n" +
		"【本机可用工具】\n- python3: runtime\n\n【共享空间与运行时】\n- stable\n" +
		"- 当前运行时回退：system python。\n"
	got, volatile := NormalizeContractText(text, "system:test")
	if strings.Contains(got, "2026-12-30") || strings.Contains(got, "2026-12-29T") {
		t.Fatalf("timestamps not normalized: %q", got)
	}
	if strings.Count(got, "<timestamp>") != 2 {
		t.Fatalf("expected two timestamp placeholders, got %q", got)
	}
	if len(volatile) != 2 || volatile[0].Location != "system:test#0" || volatile[1].Location != "system:test#1" {
		t.Fatalf("volatile metadata not listed separately: %+v", volatile)
	}
	if strings.Contains(got, "本机可用工具") || strings.Contains(got, "当前运行时回退") {
		t.Fatalf("host-specific runtime metadata should be stripped: %q", got)
	}
	if !strings.Contains(got, "stable") {
		t.Fatalf("stable prompt content lost: %q", got)
	}
}

func TestPromptAssemblySegmentsMatchProduction(t *testing.T) {
	pinContractTestEnv(t)
	PromptOverride = func(key string) (string, bool) {
		switch key {
		case "planner":
			return "PLANNER_BODY", true
		case "worker":
			return "WORKER_BODY", true
		case "worker.intranet":
			return "WORKER_INTRANET_BODY", true
		default:
			return "", false
		}
	}
	planner := plannerSystem("goal", "/data", "/work")
	plannerSegs := plannerSystemSegments("goal", "/data", "/work", "", nowStr())
	if planner != joinPromptSegments(plannerSegs...) {
		t.Fatal("plannerSystem must equal the concatenation of its contract segments")
	}
	worker := workerSystem("", "", "/data", "/run", false)
	workerSegs := workerSystemSegments("", "", "/data", "/run", false, nowStr())
	if worker != joinPromptSegments(workerSegs...) {
		t.Fatal("workerSystem must equal the concatenation of its contract segments")
	}
}

func TestContractDigestToolSemantics(t *testing.T) {
	baseTool := ContractToolInput{
		Name:        "demo",
		Description: "first description",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"a": map[string]any{"type": "string", "description": "alpha"},
				"b": map[string]any{"type": "integer", "description": "beta"},
			},
			"required": []string{"a"},
		},
	}
	base, err := BuildContractSnapshot("test", nil, []ContractToolInput{baseTool})
	if err != nil {
		t.Fatal(err)
	}

	proseOnly := baseTool
	proseOnly.Description = "reworded description"
	actual, err := BuildContractSnapshot("test", nil, []ContractToolInput{proseOnly})
	if err != nil {
		t.Fatal(err)
	}
	diff := CompareContractSnapshots(base, actual)
	if len(diff.SemanticToolChanges) != 0 {
		t.Fatalf("description-only change must not be semantic: %+v", diff)
	}
	if len(diff.ProseToolChanges) == 0 {
		t.Fatal("description-only change must still be reported")
	}

	semantic := ContractToolInput{
		Name:        "demo",
		Description: "first description",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"a": map[string]any{"type": "string", "description": "alpha"},
				"b": map[string]any{"type": "string", "description": "beta"},
			},
			"required": []string{"a", "b"},
		},
	}
	actual, err = BuildContractSnapshot("test", nil, []ContractToolInput{semantic})
	if err != nil {
		t.Fatal(err)
	}
	diff = CompareContractSnapshots(base, actual)
	if len(diff.SemanticToolChanges) == 0 {
		t.Fatalf("schema type/required change must be semantic review-required: %+v", diff)
	}

	added := ContractToolInput{Name: "extra", Description: "extra tool", Schema: map[string]any{"type": "object"}}
	actual, err = BuildContractSnapshot("test", nil, []ContractToolInput{baseTool, added})
	if err != nil {
		t.Fatal(err)
	}
	diff = CompareContractSnapshots(base, actual)
	if len(diff.SemanticToolChanges) == 0 {
		t.Fatalf("tool membership change must be semantic review-required: %+v", diff)
	}

	j1, err := CanonicalContractJSON(map[string]any{
		"required": []string{"b", "a"},
		"enum":     []string{"z", "a"},
		"props":    map[string]any{"y": true, "x": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	j2, err := CanonicalContractJSON(map[string]any{
		"props":    map[string]any{"x": false, "y": true},
		"enum":     []string{"a", "z"},
		"required": []string{"a", "b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if j1 != j2 {
		t.Fatalf("canonical JSON must normalize key/required/enum order: %s != %s", j1, j2)
	}
}

func TestWorkerChainSkelInjectionLocation(t *testing.T) {
	pinContractTestEnv(t)
	source, err := os.ReadFile("worker.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckWorkerChainSkelInjectionPosition(source); err != nil {
		t.Fatalf("worker.go L3 injection position check failed: %v", err)
	}

	webIntent := &db.Node{ID: 7, Payload: json.RawMessage(`{"summary":"对登录口做 sql 注入","chain_tags":["web"]}`)}
	adIntent := &db.Node{ID: 8, Payload: json.RawMessage(`{"summary":"域内 kerberos 委派","chain_tags":["ad"]}`)}
	sys := workerSystem("", "", "/data", "/run", false)
	if strings.Contains(sys, "<chains-skeleton") {
		t.Fatal("L3 chainskel skeleton must not be in the worker system prompt")
	}
	ctxWeb := renderWorkerIntentContext(webIntent, "")
	ctxAd := renderWorkerIntentContext(adIntent, "")
	if !strings.Contains(ctxWeb, `<chains-skeleton source="chains-skeleton" category="web">`) {
		t.Fatalf("L3 skeleton missing from first user context: %q", ctxWeb)
	}
	if !strings.Contains(ctxAd, `category="ad"`) {
		t.Fatalf("second intent did not get its own skeleton: %q", ctxAd)
	}
	if ctxWeb == ctxAd {
		t.Fatal("per-intent skeleton context must differ across intents")
	}
	if !strings.Contains(ctxWeb, "意图 id: 7") {
		t.Fatalf("intent block missing from user context: %q", ctxWeb)
	}
}

func TestCheckWorkerChainSkelInjectionPositionRejectsSystemInjection(t *testing.T) {
	good := []byte(`package agent
func renderWorkerIntentContext() { _ = chainskel.ForIntent(nil) }
func workerSystem() string { return "static" }
`)
	if err := CheckWorkerChainSkelInjectionPosition(good); err != nil {
		t.Fatalf("good source rejected: %v", err)
	}
	badSystem := []byte(`package agent
func renderWorkerIntentContext() { _ = chainskel.ForIntent(nil) }
func workerSystem() { sysBody += chainskel.ForIntent(nil) }
`)
	if err := CheckWorkerChainSkelInjectionPosition(badSystem); err == nil {
		t.Fatal("system injection must be rejected")
	}
	badSysBody := []byte(`package agent
func renderWorkerIntentContext() { _ = chainskel.ForIntent(nil) }
func build() { sysBody += chainskel.Section([]string{"web"}) }
`)
	if err := CheckWorkerChainSkelInjectionPosition(badSysBody); err == nil {
		t.Fatal("chainskel.Section appended to sysBody must be rejected")
	}
	missingUser := []byte(`package agent
func helper() { _ = chainskel.ForIntent(nil) }
`)
	if err := CheckWorkerChainSkelInjectionPosition(missingUser); err == nil {
		t.Fatal("skeleton injection outside renderWorkerIntentContext must be rejected")
	}
}

func TestFeatureFlagOffOnOffContractByteEqual(t *testing.T) {
	pinContractTestEnv(t)
	base := collectContractSnapshots(t)
	intent := &db.Node{ID: 9, Payload: json.RawMessage(`{"summary":"sql 注入","chain_tags":["web"]}`)}
	baseUser := renderWorkerIntentContext(intent, "")

	for _, spec := range FeatureFlagSpecs() {
		spec := spec
		t.Run(spec.Key, func(t *testing.T) {
			// on
			t.Setenv("GHOUL_"+spec.Key, "true")
			_ = collectContractSnapshots(t)
			// off again — must be byte-identical to the original baseline
			t.Setenv("GHOUL_"+spec.Key, "false")
			final := collectContractSnapshots(t)
			for _, role := range []string{"planner", "worker"} {
				if contractJSONBytes(t, base[role]) != contractJSONBytes(t, final[role]) {
					t.Fatalf("%s off->on->off changed %s system/tool contract", spec.Key, role)
				}
				if diff := CompareContractSnapshots(base[role], final[role]); !diff.Empty() {
					t.Fatalf("%s off->on->off diff for %s: %+v", spec.Key, role, diff)
				}
			}
			if got := renderWorkerIntentContext(intent, ""); got != baseUser {
				t.Fatalf("%s off->on->off changed worker user context", spec.Key)
			}
			t.Setenv("GHOUL_"+spec.Key, "")
			t.Setenv("ARTEX_"+spec.Key, "")
		})
	}

	// The completion-review flag defaults on; turning it off and back on must
	// restore the exact baseline prompt/tool contract.
	t.Setenv("GHOUL_COMPLETION_REVIEW", "off")
	_ = collectContractSnapshots(t)
	t.Setenv("GHOUL_COMPLETION_REVIEW", "")
	restored := collectContractSnapshots(t)
	for _, role := range []string{"planner", "worker"} {
		if contractJSONBytes(t, base[role]) != contractJSONBytes(t, restored[role]) {
			t.Fatalf("completion review off->on did not restore %s contract", role)
		}
	}
}

func TestContractSnapshotGateRequiresReviewedBaseline(t *testing.T) {
	pinContractTestEnv(t)
	raw, err := os.ReadFile(filepath.Join("testdata", "contract_digest.json"))
	if err != nil {
		t.Fatalf("missing reviewed contract baseline: %v", err)
	}
	var baseline contractBaselineFile
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatalf("invalid contract baseline: %v", err)
	}
	if baseline.SchemaVersion != ContractDigestSchemaVersion {
		t.Fatalf("baseline schema_version=%d want %d", baseline.SchemaVersion, ContractDigestSchemaVersion)
	}
	if !strings.Contains(strings.ToLower(baseline.ReviewNote), "review") {
		t.Fatal("baseline must carry a review note; never silently regenerate it")
	}
	actual := collectContractSnapshots(t)
	for _, role := range []string{"planner", "worker"} {
		base, ok := baseline.Roles[role]
		if !ok {
			t.Fatalf("baseline missing role %s", role)
		}
		diff := CompareContractSnapshots(base, actual[role])
		if !diff.Empty() {
			t.Fatalf("contract drift for %s (semantic/permission changes require explicit review; do not update testdata/contract_digest.json to hide accidental drift):\n%+v", role, diff)
		}
	}
}
