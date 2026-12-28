package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/resource"
)

func newResourceTestManager(t *testing.T) *Manager {
	t.Helper()
	m := &Manager{dir: t.TempDir(), tasks: map[string]*Task{}}
	if err := m.initResources(m.dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if m.resources != nil {
			_ = m.resources.Close()
		}
	})
	return m
}

func newResourceTestServer(t *testing.T, m *Manager) *Server {
	t.Helper()
	s := &Server{
		m: m, engine: NewEngine(m), ctx: context.Background(),
		jwtKey: []byte("resource-test-key"), dataDir: t.TempDir(),
		chatBusy: map[string]bool{}, chatCancel: map[string]context.CancelCauseFunc{},
		triggerQ: map[string][]triggeredRun{}, triggerActive: map[string]int{},
		triggerCfg: map[string]triggerBehavior{}, profChatAgents: map[int64]*agent.ChatAgent{},
		provByProfile: map[int64]*provEntry{}, taskAgents: map[string]*taskAgentBundle{},
	}
	s.reviewRunner = newReviewRunner(s)
	s.wireResourceReleasers()
	return s
}

func testResourceHTTP(t *testing.T, h http.Handler, key []byte, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	tok, err := signJWT(key)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: invalid JSON response %q: %v", method, path, rec.Body.String(), err)
	}
	return rec.Code, out
}

func TestReviewSlotLockResourceCleanupReleasesActualLease(t *testing.T) {
	m := newResourceTestManager(t)
	m.tasks["42"] = &Task{ID: "42"}
	s := newResourceTestServer(t, m)
	slot := s.reviewRunner.slotFor("42")
	if !slot.acquire("prescreen", time.Minute) {
		t.Fatal("acquire review lease")
	}
	leaseID := slot.leaseID()
	if leaseID == "" {
		t.Fatal("review lease did not register a resource")
	}
	r, ok := m.resources.Resource(leaseID)
	if !ok || r.Kind != resource.KindLock || r.Owner.Key() != "task:42" || r.State != resource.StateActive {
		t.Fatalf("review lock resource=%+v ok=%v", r, ok)
	}
	res, err := m.cleanupTaskResources(context.Background(), "42", resource.TriggerNormalExit)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if len(res.Released) != 1 || res.Released[0] != leaseID {
		t.Fatalf("cleanup released=%v", res.Released)
	}
	r, _ = m.resources.Resource(leaseID)
	if r.State != resource.StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("released review lock=%+v", r)
	}
	// The actual slot state was cleared by the releaser, so a new lease can be taken.
	if !slot.acquire("chat", time.Minute) {
		t.Fatal("review slot remained busy after cleanup release")
	}
	secondID := slot.leaseID()
	if secondID == "" || secondID == leaseID {
		t.Fatalf("second lease id=%q first=%q", secondID, leaseID)
	}
	// Releasing the old lease token must not clear the new holder.
	slot.releaseLease(leaseID)
	if got := slot.leaseID(); got != secondID {
		t.Fatalf("stale release cleared new lease: got=%q want=%q", got, secondID)
	}
	if _, err := m.cleanupTaskResources(context.Background(), "42", resource.TriggerDuplicateCleanup); err != nil {
		t.Fatalf("duplicate cleanup: %v", err)
	}
	if r, _ := m.resources.Resource(secondID); r.State != resource.StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("second review lock=%+v", r)
	}
}

func TestWorkerSlotResourceRetiresAndReleasesOnce(t *testing.T) {
	m := newResourceTestManager(t)
	task := &Task{ID: "77"}
	m.tasks[task.ID] = task
	s := newResourceTestServer(t, m)
	e := s.engine
	rtCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	set := &taskWorkerSet{task: task, rt: &taskRuntime{ctx: rtCtx}, loops: map[string]*workerLoopSlot{}, desired: 1}
	slot := &workerLoopSlot{name: "work#1", done: make(chan struct{})}
	set.loops[slot.name] = slot
	e.workerSets.Store(task.ID, set)
	e.registerExecSlotResource(task, slot)
	id := slot.resourceID
	if id == "" {
		t.Fatal("worker slot did not register a resource")
	}
	if r, _ := m.resources.Resource(id); r.Kind != resource.KindExecSlot || r.State != resource.StateActive {
		t.Fatalf("slot resource=%+v", r)
	}
	go func() {
		for !slot.retired.Load() {
			time.Sleep(time.Millisecond)
		}
		e.markExecSlotReleased(slot, "worker loop exited")
		close(slot.done)
	}()
	res, err := m.cleanupTaskResources(context.Background(), task.ID, resource.TriggerUserCancel)
	if err != nil {
		t.Fatalf("cleanup exec slot: %v", err)
	}
	if len(res.Released) != 1 || res.Released[0] != id {
		t.Fatalf("released=%v", res.Released)
	}
	if !slot.retired.Load() {
		t.Fatal("worker slot was not retired by cleanup")
	}
	r, _ := m.resources.Resource(id)
	if r.State != resource.StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("released worker slot=%+v", r)
	}
	if _, err := m.cleanupTaskResources(context.Background(), task.ID, resource.TriggerDuplicateCleanup); err != nil {
		t.Fatalf("duplicate cleanup: %v", err)
	}
	if r, _ := m.resources.Resource(id); r.ReleaseSuccesses != 1 {
		t.Fatalf("duplicate cleanup double released slot: %+v", r)
	}
}

func TestSandboxObserverTracksContainerGenerationsAndExplicitStop(t *testing.T) {
	m := newResourceTestManager(t)
	m.tasks["5"] = &Task{ID: "5"}
	prev := sandbox.Default()
	mgr, err := sandbox.New(sandbox.Config{Mode: sandbox.ModeLocal, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.SetDefault(mgr)
	t.Cleanup(func() { sandbox.SetDefault(prev) })
	obs := newSandboxResourceObserver(m)
	target := sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: "5"}
	obs.ContainerReady(target, "cid-1")
	first := obs.entries[target.Key()].resourceID
	if first == "" {
		t.Fatal("sandbox ready did not register a resource")
	}
	if r, _ := m.resources.Resource(first); r.Kind != resource.KindSandboxSession || r.Owner.Key() != "task:5" || r.State != resource.StateActive {
		t.Fatalf("sandbox resource=%+v", r)
	}
	// Repeated Ensure for the same container is idempotent.
	obs.ContainerReady(target, "cid-1")
	if got := obs.entries[target.Key()].resourceID; got != first {
		t.Fatalf("same container registered another resource %q != %q", got, first)
	}
	res, err := m.cleanupTaskResources(context.Background(), "5", resource.TriggerTaskTimeout, taskCleanupKinds(resource.TriggerTaskTimeout)...)
	if err != nil {
		t.Fatalf("cleanup sandbox: %v", err)
	}
	if len(res.Released) != 1 || res.Released[0] != first {
		t.Fatalf("released=%v", res.Released)
	}
	// A recreated container gets a new generation resource.
	obs.ContainerReady(target, "cid-2")
	second := obs.entries[target.Key()].resourceID
	if second == "" || second == first {
		t.Fatalf("recreated sandbox resource=%q first=%q", second, first)
	}
	// An explicit stop marks it released without invoking the releaser again.
	obs.ContainerStopped(target)
	r, _ := m.resources.Resource(second)
	if r.State != resource.StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("explicitly stopped sandbox=%+v", r)
	}
	if _, ok := obs.entries[target.Key()]; ok {
		t.Fatal("stopped sandbox remained in observer map")
	}
}

func TestTaskProxyResourceClosedByCleanupAndForgetTask(t *testing.T) {
	m := newResourceTestManager(t)
	m.tasks["42"] = &Task{ID: "42"}
	m.mu.Lock()
	m.trafficOn = true
	m.mu.Unlock()
	port := freePort(t)
	m.taskProxy = newTaskProxyManager(t.TempDir(), &fakeTunnelLister{}, func() string { return "" }, port, port)
	m.wireTaskProxyObserver(m.resources)
	defer m.taskProxy.Close()
	addr, _ := m.TaskProxyForTask(42)
	if addr == "" {
		t.Fatal("task proxy did not start")
	}
	gen := m.taskProxy.proxies[42].generation
	id := proxyResourceID(42, port, gen)
	if r, ok := m.resources.Resource(id); !ok || r.Kind != resource.KindProxy || r.Owner.Key() != "task:42" || r.State != resource.StateActive {
		t.Fatalf("proxy resource=%+v ok=%v", r, ok)
	}
	res, err := m.cleanupTaskResources(context.Background(), "42", resource.TriggerTaskTimeout, taskCleanupKinds(resource.TriggerTaskTimeout)...)
	if err != nil {
		t.Fatalf("cleanup proxy: %v", err)
	}
	if len(res.Released) != 1 || res.Released[0] != id {
		t.Fatalf("released=%v", res.Released)
	}
	if m.taskProxy.proxies[42] != nil || managedPortRegistered(port) {
		t.Fatal("cleanup did not actually close task proxy")
	}
	if r, _ := m.resources.Resource(id); r.State != resource.StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("closed proxy resource=%+v", r)
	}
	// A recreated proxy gets a fresh generation and forgetTask closes + releases it.
	addr2, _ := m.TaskProxyForTask(42)
	if addr2 == "" || m.taskProxy.proxies[42] == nil {
		t.Fatal("proxy did not restart after cleanup")
	}
	newGen := m.taskProxy.proxies[42].generation
	newID := proxyResourceID(42, port, newGen)
	if newID == id {
		t.Fatalf("unexpected proxy resource id reuse %q", newID)
	}
	m.forgetTask("42", 42)
	if m.taskProxy.proxies[42] != nil {
		t.Fatal("forgetTask did not close task proxy")
	}
	if r, _ := m.resources.Resource(newID); r.State != resource.StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("forgotten proxy resource=%+v", r)
	}
}

type failOnceReleaser struct {
	calls     atomic.Int64
	successes atomic.Int64
}

func (f *failOnceReleaser) release(context.Context, resource.Resource) error {
	if f.calls.Add(1) == 1 {
		return errors.New("synthetic API release failure")
	}
	f.successes.Add(1)
	return nil
}

func TestResourceReviewHTTPListRetryAssignAndAuth(t *testing.T) {
	m := newResourceTestManager(t)
	m.tasks["9"] = &Task{ID: "9"}
	s := newResourceTestServer(t, m)
	releaser := &failOnceReleaser{}
	m.resources.SetReleaser(resource.KindProxy, releaser.release)
	_, err := m.resources.Register(resource.Resource{
		ID: "proxy:task:9:1", Kind: resource.KindProxy, Owner: taskResourceOwner("9"), Meta: map[string]string{"task_id": "9"},
	})
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := m.resources.Register(resource.Resource{ID: "lock:orphan-1", Kind: resource.KindLock})
	if err != nil || orphan.State != resource.StateNeedsReview {
		t.Fatalf("orphan register=%+v err=%v", orphan, err)
	}
	h := s.Handler()

	// Unauthenticated access is still rejected by the existing JWT gate.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/review", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d body=%s", rec.Code, rec.Body.String())
	}
	code, out := testResourceHTTP(t, h, s.jwtKey, http.MethodGet, "/api/resources/review", nil)
	if code != http.StatusOK {
		t.Fatalf("list status=%d out=%v", code, out)
	}
	items, _ := out["unreleased"].([]any)
	if len(items) != 2 {
		t.Fatalf("unreleased=%v want 2", out["unreleased"])
	}
	stats, _ := out["stats"].(map[string]any)
	if stats == nil || stats["display_enabled"] != true {
		t.Fatalf("stats=%v", out["stats"])
	}

	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodGet, "/api/resources/review/proxy:task:9:1", nil)
	if code != http.StatusOK || out["id"] != "proxy:task:9:1" || out["responsible"] == "" || out["last_status"] == "" || out["ref"] == "" {
		t.Fatalf("get status=%d out=%v", code, out)
	}

	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/proxy:task:9:1/retry", map[string]any{"actor": "reviewer-1"})
	if code != http.StatusBadGateway {
		t.Fatalf("first retry status=%d out=%v", code, out)
	}
	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/proxy:task:9:1/retry", map[string]any{"actor": "reviewer-1"})
	if code != http.StatusOK || releaser.successes.Load() != 1 {
		t.Fatalf("second retry status=%d out=%v successes=%d", code, out, releaser.successes.Load())
	}
	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/proxy:task:9:1/retry", nil)
	if code != http.StatusOK || releaser.calls.Load() != 2 {
		t.Fatalf("released resource retry status=%d out=%v calls=%d", code, out, releaser.calls.Load())
	}

	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/lock:orphan-1/assign-owner", map[string]any{
		"owner_kind": "task", "owner_id": "9", "responsible": "task:9", "actor": "reviewer-2",
	})
	if code != http.StatusOK || out["state"] != "active" || out["responsible"] != "task:9" {
		t.Fatalf("assign-owner status=%d out=%v", code, out)
	}
	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/lock:orphan-1/assign-owner", map[string]any{"owner_kind": "task"})
	if code != http.StatusBadRequest {
		t.Fatalf("invalid assign-owner status=%d out=%v", code, out)
	}
	// Resolving a non-uncertain resource or using the wrong action payload is rejected.
	code, _ = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/lock:orphan-1/resolve", map[string]any{"released": true})
	if code != http.StatusConflict {
		t.Fatalf("resolve active resource status=%d want 409", code)
	}
	code, _ = testResourceHTTP(t, h, s.jwtKey, http.MethodGet, "/api/resources/review/does-not-exist", nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing item status=%d want 404", code)
	}
}

func TestResourceReviewHTTPResolveUnconfirmedActionAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	rm1, err := resource.NewManager(resource.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := rm1.BeginAction(resource.Action{ID: "act-restart", Owner: resource.Owner{Kind: "task", ID: "9"}, Scope: "scope:task9", Permission: "exec"}); err != nil {
		t.Fatal(err)
	}
	if err := rm1.Close(); err != nil {
		t.Fatal(err)
	}
	rm2, err := resource.NewManager(resource.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rm2.Close() })
	s := newResourceTestServer(t, &Manager{tasks: map[string]*Task{}, resources: rm2})
	h := s.Handler()
	code, out := testResourceHTTP(t, h, s.jwtKey, http.MethodGet, "/api/resources/review", nil)
	if code != http.StatusOK || len(out["unreleased"].([]any)) != 1 {
		t.Fatalf("list before resolve status=%d out=%v", code, out)
	}
	code, _ = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/act-restart/resolve", map[string]any{"reviewer": "oncall"})
	if code != http.StatusBadRequest {
		t.Fatalf("resolve without status=%d want 400", code)
	}
	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodPost, "/api/resources/review/act-restart/resolve", map[string]any{"status": "completed", "note": "worker exited", "reviewer": "oncall"})
	if code != http.StatusOK || out["last_status"] != "completed" || out["type"] != "action" {
		t.Fatalf("resolve action status=%d out=%v", code, out)
	}
	code, out = testResourceHTTP(t, h, s.jwtKey, http.MethodGet, "/api/resources/review", nil)
	if code != http.StatusOK || out["unreleased"] != nil {
		t.Fatalf("list after resolve status=%d out=%v", code, out)
	}
	if err := rm2.BeginAction(resource.Action{ID: "after", Owner: resource.Owner{Kind: "task", ID: "9"}, Scope: "scope:task9", Permission: "exec"}); err != nil {
		t.Fatalf("action should be allowed again: %v", err)
	}
}
