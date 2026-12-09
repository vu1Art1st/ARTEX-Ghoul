// Ported from sharenjun/ARTEX-main@cf084b8 server/worker_pool.go 的纯函数契约（B6）。
// 这些用例不碰数据库：池为空/槽位解析/任务级优先级都是决定「是否改变既有行为」的关键判据。
package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestWorkerPoolProfileIDCyclesBySlot(t *testing.T) {
	ids := []int64{11, 22}
	for slot, want := range map[string]int64{"work#1": 11, "work#2": 22, "work#3": 11, "work#4": 22, "chat": 11} {
		got, ok := workerPoolProfileID(ids, slot)
		if !ok || got != want {
			t.Fatalf("slot %s: got (%d,%v), want (%d,true)", slot, got, ok, want)
		}
	}
	if _, ok := workerPoolProfileID(nil, "work#1"); ok {
		t.Fatal("empty pool must not select a profile")
	}
}

func TestWorkerSlotIndexNormalises(t *testing.T) {
	for name, want := range map[string]int{"work#1": 0, "work#3": 2, "chat": 0, "work#": 0, "worker": 0} {
		if got := workerSlotIndex(name); got != want {
			t.Fatalf("%q: got %d, want %d", name, got, want)
		}
	}
}

func TestValidateWorkerPoolProfileIDs(t *testing.T) {
	if err := validateWorkerPoolProfileIDs([]int64{1, 2, 3}); err != nil {
		t.Fatalf("valid pool rejected: %v", err)
	}
	for name, ids := range map[string][]int64{
		"duplicate": {1, 1},
		"zero":      {0},
		"negative":  {-3},
	} {
		if err := validateWorkerPoolProfileIDs(ids); err == nil {
			t.Fatalf("%s must be rejected", name)
		}
	}
	tooMany := make([]int64, maxWorkerPoolProfiles+1)
	for i := range tooMany {
		tooMany[i] = int64(i + 1)
	}
	if err := validateWorkerPoolProfileIDs(tooMany); err == nil || !strings.Contains(err.Error(), "最多") {
		t.Fatalf("over-limit pool must be rejected, got %v", err)
	}
}

func TestTaskUsesWorkerPoolPrecedence(t *testing.T) {
	task := &Task{}
	if taskUsesWorkerPool(task, []int64{7}, false) != true {
		t.Fatal("empty chain + pool + no binding must use the pool")
	}
	if taskUsesWorkerPool(task, nil, false) {
		t.Fatal("empty pool must keep the legacy path")
	}
	if taskUsesWorkerPool(task, []int64{7}, true) {
		t.Fatal("an explicit worker Agent binding must win over the pool")
	}
	task.LLMProfileIDs = []int64{5} // 显式任务模型链
	if taskUsesWorkerPool(task, []int64{7}, false) {
		t.Fatal("an explicit task chain must win over the pool")
	}
}

// TestWorkerPoolProviderBindsSlotRuntime 走真实的 provider 解析：池内两个配置，
// work#2 必须拿到第二个配置的模型（不漂移、不轮询故障转移）。
func TestWorkerPoolProviderBindsSlotRuntime(t *testing.T) {
	s := ssTestServer(t)
	// ssTestServer 只装配了 pg；provider 缓存需要初始化（真实进程由 NewServer 建）。
	s.provByProfile = map[int64]*provEntry{}
	// 名字唯一约束：用随机后缀，并在用例结束时删掉这两条配置（不留脏数据给其它用例）。
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	mk := func(name, model string) int64 {
		id, err := s.m.pg.SaveProfile(&db.LLMProfile{Name: name, Format: "openai", BaseURL: "https://example.invalid/v1", Model: model, APIKey: "sk-test"})
		if err != nil {
			t.Fatalf("save profile %s: %v", name, err)
		}
		t.Cleanup(func() { _ = s.m.pg.DeleteProfile(id) })
		return id
	}
	a, b := mk("b6-slot-a-"+suffix, "slot-model-a"), mk("b6-slot-b-"+suffix, "slot-model-b")
	raw, _ := json.Marshal([]int64{a, b})
	if err := s.m.pg.SetSetting(settingWorkerPoolProfiles, string(raw)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.SetSetting(settingWorkerPoolProfiles, "[]") })
	ids, err := s.m.workerPoolProfileIDs()
	if err != nil || len(ids) != 2 {
		t.Fatalf("pool load: ids=%v err=%v", ids, err)
	}
	for slot, want := range map[string]string{"work#1": "slot-model-a", "work#2": "slot-model-b", "work#3": "slot-model-a"} {
		rt := &taskLLMRuntime{s: s, agentKey: "worker", workerSlot: slot, workerPoolIDs: ids, workerPoolPinned: true}
		prov, cfg, selected, err := rt.workerPoolProvider()
		if err != nil || !selected || prov == nil {
			t.Fatalf("%s: selected=%v err=%v", slot, selected, err)
		}
		if cfg.Model != want {
			t.Fatalf("%s: model=%q, want %q", slot, cfg.Model, want)
		}
	}
	// 空池：selected=false，调用方回退到既有链路（等价移植前行为）。
	rt := &taskLLMRuntime{s: s, agentKey: "worker", workerSlot: "work#1", workerPoolIDs: nil, workerPoolPinned: true}
	if _, _, selected, err := rt.workerPoolProvider(); selected || err != nil {
		t.Fatalf("empty pool must not select, got selected=%v err=%v", selected, err)
	}
}
