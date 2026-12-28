package resource

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
)

type kindRecorder struct {
	mu        sync.Mutex
	calls     map[string]int
	successes map[string]int
	failFirst map[string]int
	started   map[string]chan struct{}
	block     map[string]chan struct{}
}

func newKindRecorder() *kindRecorder {
	return &kindRecorder{
		calls:     map[string]int{},
		successes: map[string]int{},
		failFirst: map[string]int{},
		started:   map[string]chan struct{}{},
		block:     map[string]chan struct{}{},
	}
}

func (k *kindRecorder) releasers() map[Kind]Releaser {
	return map[Kind]Releaser{
		KindLock:           k.Release,
		KindExecSlot:       k.Release,
		KindSandboxSession: k.Release,
		KindProxy:          k.Release,
		KindBackgroundTask: k.Release,
	}
}

func (k *kindRecorder) Release(ctx context.Context, r Resource) error {
	k.mu.Lock()
	k.calls[r.ID]++
	if ch := k.started[r.ID]; ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	if n := k.failFirst[r.ID]; n > 0 {
		k.failFirst[r.ID] = n - 1
		k.mu.Unlock()
		return fmt.Errorf("synthetic release failure for %s", r.ID)
	}
	blockCh := k.block[r.ID]
	k.mu.Unlock()
	if blockCh != nil {
		select {
		case <-blockCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	k.mu.Lock()
	k.successes[r.ID]++
	k.mu.Unlock()
	return nil
}

func (k *kindRecorder) callsFor(id string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.calls[id]
}

func (k *kindRecorder) successesFor(id string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.successes[id]
}

func mustRegister(t *testing.T, m *Manager, id string, kind Kind, owner Owner) Resource {
	t.Helper()
	r, err := m.Register(Resource{ID: id, Kind: kind, Owner: owner, Name: id})
	if err != nil {
		t.Fatalf("register %s: %v", id, err)
	}
	return r
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestNormalExitReleasesEveryKindOnceAndDuplicateCleanupIsIdempotent(t *testing.T) {
	rec := newKindRecorder()
	m, err := NewManager(Options{Releasers: rec.releasers()})
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{Kind: "task", ID: "42"}
	cases := []struct {
		id   string
		kind Kind
	}{
		{"lock:42", KindLock},
		{"slot:42", KindExecSlot},
		{"sandbox:42", KindSandboxSession},
		{"proxy:42", KindProxy},
		{"bg:42", KindBackgroundTask},
	}
	for _, tc := range cases {
		mustRegister(t, m, tc.id, tc.kind, owner)
	}
	other := Owner{Kind: "task", ID: "99"}
	mustRegister(t, m, "lock:99", KindLock, other)

	res, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerNormalExit, Filter: Filter{Owner: &owner}})
	if err != nil {
		t.Fatalf("normal exit cleanup: %v", err)
	}
	if len(res.Released) != len(cases) || len(res.Unreleased) != 1 || res.Unreleased[0].ID != "lock:99" {
		t.Fatalf("released=%v unreleased=%v", res.Released, res.Unreleased)
	}
	for _, tc := range cases {
		if rec.callsFor(tc.id) != 1 || rec.successesFor(tc.id) != 1 {
			t.Fatalf("%s calls=%d successes=%d want 1/1", tc.id, rec.callsFor(tc.id), rec.successesFor(tc.id))
		}
		r, ok := m.Resource(tc.id)
		if !ok || r.State != StateReleased || r.ReleaseSuccesses != 1 || r.ReleaseAttempts != 1 {
			t.Fatalf("%s state=%+v", tc.id, r)
		}
	}
	if r, _ := m.Resource("lock:99"); r.State != StateActive || rec.callsFor("lock:99") != 0 {
		t.Fatalf("other owner resource must remain active: %+v calls=%d", r, rec.callsFor("lock:99"))
	}

	dup, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerDuplicateCleanup, Filter: Filter{Owner: &owner}})
	if err != nil {
		t.Fatalf("duplicate cleanup: %v", err)
	}
	if len(dup.Released) != 0 || len(dup.AlreadyReleased) != len(cases) {
		t.Fatalf("duplicate result released=%v already=%v", dup.Released, dup.AlreadyReleased)
	}
	for _, tc := range cases {
		if rec.callsFor(tc.id) != 1 || rec.successesFor(tc.id) != 1 {
			t.Fatalf("duplicate cleanup released %s again: calls=%d successes=%d", tc.id, rec.callsFor(tc.id), rec.successesFor(tc.id))
		}
		out, err := m.Release(context.Background(), tc.id, "again")
		if err != nil || !out.AlreadyReleased || out.ReleasedNow {
			t.Fatalf("direct duplicate release %s out=%+v err=%v", tc.id, out, err)
		}
		if rec.callsFor(tc.id) != 1 {
			t.Fatalf("direct duplicate release called releaser for %s: %d", tc.id, rec.callsFor(tc.id))
		}
	}
	rep := m.Report()
	if rep.Stats.Total != 6 || rep.Stats.ReleaseSuccesses != len(cases) || len(rep.Unreleased) != 1 || rep.Unreleased[0].ID != "lock:99" {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestUserCancelBlocksNewActionsThenWaitsForInflightConfirmation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "journal.jsonl")
	rec := newKindRecorder()
	m, err := NewManager(Options{Path: path, Releasers: rec.releasers()})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	owner := Owner{Kind: "task", ID: "7"}
	mustRegister(t, m, "lock:7", KindLock, owner)
	mustRegister(t, m, "slot:7", KindExecSlot, owner)
	if err := m.BeginAction(Action{
		ID: "act-1", Owner: owner, Scope: "scope:task7", Permission: "http:post",
		ResourceIDs: []string{"lock:7", "slot:7"}, Description: "synthetic in-flight action",
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct {
		res CleanupResult
		err error
	}, 1)
	go func() {
		res, err := m.Cleanup(ctx, CleanupRequest{
			Trigger: TriggerUserCancel, Filter: Filter{Owner: &owner},
			RevokeScopes: []string{"scope:task7"}, RevokePermissions: []string{"http:post"},
			RevokeReason: "user cancelled",
		})
		done <- struct {
			res CleanupResult
			err error
		}{res, err}
	}()

	waitFor(t, "revocations persisted", func() bool { return len(m.Revocations()) == 2 })
	// New actions are blocked before any in-flight action is confirmed.
	if err := m.BeginAction(Action{ID: "new-scope", Owner: Owner{Kind: "task", ID: "9"}, Scope: "scope:task7", Permission: "read"}); !errors.Is(err, ErrRevokedScope) {
		t.Fatalf("revoked scope new action err=%v", err)
	}
	if err := m.BeginAction(Action{ID: "new-perm", Owner: Owner{Kind: "task", ID: "9"}, Scope: "other", Permission: "http:post"}); !errors.Is(err, ErrRevokedPermission) {
		t.Fatalf("revoked permission new action err=%v", err)
	}
	if err := m.BeginAction(Action{ID: "new-drain", Owner: owner, Scope: "other", Permission: "read"}); !errors.Is(err, ErrActionDraining) {
		t.Fatalf("draining owner new action err=%v", err)
	}
	if rec.callsFor("lock:7") != 0 || rec.callsFor("slot:7") != 0 {
		t.Fatalf("resources released while in-flight action unconfirmed")
	}
	select {
	case r := <-done:
		t.Fatalf("cleanup finished before in-flight action confirmation: res=%+v err=%v", r.res, r.err)
	default:
	}

	if err := m.EndAction("act-1", ActionCompleted, "worker exited"); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("cleanup after action end: %v", r.err)
		}
		if len(r.res.PendingActions) != 0 || len(r.res.Released) != 2 {
			t.Fatalf("cleanup result=%+v", r.res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not finish after action end")
	}
	for _, id := range []string{"lock:7", "slot:7"} {
		if rec.callsFor(id) != 1 || rec.successesFor(id) != 1 {
			t.Fatalf("%s calls=%d successes=%d", id, rec.callsFor(id), rec.successesFor(id))
		}
		if r, _ := m.Resource(id); r.State != StateReleased || r.ReleaseSuccesses != 1 {
			t.Fatalf("%s not released once: %+v", id, r)
		}
	}
	// Revocation remains effective after cleanup.
	if err := m.BeginAction(Action{ID: "post-cleanup", Owner: Owner{Kind: "task", ID: "10"}, Scope: "scope:task7", Permission: "read"}); !errors.Is(err, ErrRevokedScope) {
		t.Fatalf("post-cleanup new action err=%v", err)
	}

	records, err := ReadJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	firstRevoke, firstRelease, actionEnd := -1, -1, -1
	for i, r := range records {
		if r.Event == "revocation" && firstRevoke < 0 {
			firstRevoke = i
		}
		if r.Event == "resource" && r.Resource != nil && (r.Resource.State == StateReleasing || r.Resource.State == StateReleased) && firstRelease < 0 {
			firstRelease = i
		}
		if r.Event == "action" && r.Action != nil && r.Action.ID == "act-1" && r.Action.Status == ActionCompleted && actionEnd < 0 {
			actionEnd = i
		}
	}
	if firstRevoke < 0 || firstRelease < 0 || actionEnd < 0 || !(firstRevoke < actionEnd && actionEnd < firstRelease) {
		t.Fatalf("journal ordering revoke=%d actionEnd=%d release=%d records=%d", firstRevoke, actionEnd, firstRelease, len(records))
	}
}

func TestUserCancelTimeoutLeavesInflightResourcesInReview(t *testing.T) {
	rec := newKindRecorder()
	m, err := NewManager(Options{Releasers: rec.releasers()})
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{Kind: "task", ID: "8"}
	mustRegister(t, m, "lock:8", KindLock, owner)
	if err := m.BeginAction(Action{ID: "act-2", Owner: owner, Scope: "scope:8", Permission: "write", ResourceIDs: []string{"lock:8"}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	res, err := m.Cleanup(ctx, CleanupRequest{Trigger: TriggerUserCancel, Filter: Filter{Owner: &owner}, RevokeScopes: []string{"scope:8"}})
	if !errors.Is(err, ErrInflightPending) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cleanup err=%v want ErrInflightPending and DeadlineExceeded", err)
	}
	if len(res.PendingActions) != 1 || res.PendingActions[0].ID != "act-2" {
		t.Fatalf("pending actions=%+v", res.PendingActions)
	}
	if rec.callsFor("lock:8") != 0 {
		t.Fatalf("unconfirmed in-flight resource was released: calls=%d", rec.callsFor("lock:8"))
	}
	r, _ := m.Resource("lock:8")
	if r.State != StateActive || r.LastStatus != "blocked_by_inflight" || r.StateReason != "inflight_unconfirmed:act-2" {
		t.Fatalf("resource state=%+v", r)
	}
	items := m.ReviewQueue()
	if len(items) != 1 || items[0].ID != "lock:8" || items[0].Responsible == "" || items[0].LastStatus != "blocked_by_inflight" || items[0].Ref == "" {
		t.Fatalf("review queue=%+v", items)
	}
	if got, ok := m.Review(items[0].Ref); !ok || got.ID != "lock:8" || got.Responsible == "" {
		t.Fatalf("Review(%q)=%+v ok=%v", items[0].Ref, got, ok)
	}
	if err := m.EndAction("act-2", ActionFailed, "timed out"); err != nil {
		t.Fatal(err)
	}
	res2, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerDuplicateCleanup, Filter: Filter{Owner: &owner}})
	if err != nil {
		t.Fatalf("cleanup after confirmation: %v", err)
	}
	if len(res2.Released) != 1 || rec.callsFor("lock:8") != 1 || rec.successesFor("lock:8") != 1 {
		t.Fatalf("res=%+v calls=%d successes=%d", res2, rec.callsFor("lock:8"), rec.successesFor("lock:8"))
	}
}

func TestReleaseFailureIsRecordedReviewedAndRetriedAtMostOnce(t *testing.T) {
	rec := newKindRecorder()
	rec.failFirst["proxy:9"] = 1
	m, err := NewManager(Options{Releasers: rec.releasers(), DefaultReviewer: "platform-oncall"})
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{Kind: "task", ID: "9"}
	mustRegister(t, m, "proxy:9", KindProxy, owner)
	res, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerNormalExit, Filter: Filter{Owner: &owner}})
	if !errors.Is(err, ErrReleaseFailed) {
		t.Fatalf("first cleanup err=%v want ErrReleaseFailed", err)
	}
	if len(res.Failed) != 1 || res.Failed[0] != "proxy:9" || rec.callsFor("proxy:9") != 1 || rec.successesFor("proxy:9") != 0 {
		t.Fatalf("res=%+v calls=%d successes=%d", res, rec.callsFor("proxy:9"), rec.successesFor("proxy:9"))
	}
	r, _ := m.Resource("proxy:9")
	if r.State != StateReleaseFailed || r.ReleaseAttempts != 1 || r.ReleaseSuccesses != 0 || r.LastError == "" || r.Responsible != "task:9" {
		t.Fatalf("failed resource=%+v", r)
	}
	items := m.ReviewQueue()
	if len(items) != 1 || items[0].LastStatus != string(StateReleaseFailed) || items[0].Ref == "" || items[0].Responsible == "" {
		t.Fatalf("review queue=%+v", items)
	}
	if got, ok := m.Review(items[0].Ref); !ok || got.LastError == "" {
		t.Fatalf("Review failed: %+v ok=%v", got, ok)
	}
	// Repeated cleanup does not hide the failure or re-invoke the releaser.
	resDup, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerDuplicateCleanup, Filter: Filter{Owner: &owner}})
	if !errors.Is(err, ErrReleaseFailed) || len(resDup.Failed) != 1 || rec.callsFor("proxy:9") != 1 {
		t.Fatalf("duplicate cleanup res=%+v err=%v calls=%d", resDup, err, rec.callsFor("proxy:9"))
	}
	out, err := m.Release(context.Background(), "proxy:9", "manual")
	if err != nil || !out.Skipped || rec.callsFor("proxy:9") != 1 {
		t.Fatalf("direct release on failed resource out=%+v err=%v calls=%d", out, err, rec.callsFor("proxy:9"))
	}
	// Explicit retry succeeds exactly once.
	resRetry, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerNormalExit, Filter: Filter{Owner: &owner}, RetryFailed: true, Actor: "reviewer-1"})
	if err != nil {
		t.Fatalf("retry cleanup: %v", err)
	}
	if len(resRetry.Released) != 1 || rec.callsFor("proxy:9") != 2 || rec.successesFor("proxy:9") != 1 {
		t.Fatalf("retry res=%+v calls=%d successes=%d", resRetry, rec.callsFor("proxy:9"), rec.successesFor("proxy:9"))
	}
	r, _ = m.Resource("proxy:9")
	if r.State != StateReleased || r.ReleaseSuccesses != 1 || r.ReleaseAttempts != 2 {
		t.Fatalf("released resource=%+v", r)
	}
	if _, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerDuplicateCleanup, Filter: Filter{Owner: &owner}}); err != nil {
		t.Fatalf("post-success duplicate cleanup: %v", err)
	}
	if rec.callsFor("proxy:9") != 2 || rec.successesFor("proxy:9") != 1 {
		t.Fatalf("duplicate cleanup after success changed counters: calls=%d successes=%d", rec.callsFor("proxy:9"), rec.successesFor("proxy:9"))
	}
}

func TestReleaserPanicBecomesReleaseFailureWithReview(t *testing.T) {
	m, err := NewManager(Options{Releasers: map[Kind]Releaser{
		KindBackgroundTask: func(context.Context, Resource) error { panic("synthetic boom") },
	}})
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{Kind: "task", ID: "11"}
	mustRegister(t, m, "bg:11", KindBackgroundTask, owner)
	res, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerNormalExit, Filter: Filter{Owner: &owner}})
	if !errors.Is(err, ErrReleaseFailed) || len(res.Failed) != 1 {
		t.Fatalf("panic cleanup res=%+v err=%v", res, err)
	}
	r, _ := m.Resource("bg:11")
	if r.State != StateReleaseFailed || r.ReleaseSuccesses != 0 || r.LastError == "" {
		t.Fatalf("panic resource=%+v", r)
	}
	if items := m.ReviewQueue(); len(items) != 1 || items[0].Ref == "" {
		t.Fatalf("panic review queue=%+v", items)
	}
}

func TestConcurrentDuplicateReleaseInvokesReleaserOnce(t *testing.T) {
	rec := newKindRecorder()
	started := make(chan struct{}, 1)
	rec.started["slot:3"] = started
	block := make(chan struct{})
	rec.block["slot:3"] = block
	m, err := NewManager(Options{Releasers: rec.releasers()})
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{Kind: "task", ID: "10"}
	mustRegister(t, m, "slot:3", KindExecSlot, owner)

	done := make(chan struct {
		out ReleaseOutcome
		err error
	}, 1)
	go func() {
		out, err := m.Release(context.Background(), "slot:3", "first")
		done <- struct {
			out ReleaseOutcome
			err error
		}{out, err}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first releaser did not start")
	}
	dup, err := m.Release(context.Background(), "slot:3", "duplicate")
	if err != nil || !dup.InProgress || dup.ReleasedNow || rec.callsFor("slot:3") != 1 {
		t.Fatalf("concurrent duplicate out=%+v err=%v calls=%d", dup, err, rec.callsFor("slot:3"))
	}
	cleanRes, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerDuplicateCleanup, Filter: Filter{Owner: &owner}})
	if err != nil {
		t.Fatalf("cleanup while releasing: %v", err)
	}
	if len(cleanRes.SkippedInProgress) != 1 || rec.callsFor("slot:3") != 1 {
		t.Fatalf("cleanup while releasing res=%+v calls=%d", cleanRes, rec.callsFor("slot:3"))
	}
	close(block)
	select {
	case r := <-done:
		if r.err != nil || !r.out.ReleasedNow || r.out.State != StateReleased {
			t.Fatalf("first release out=%+v err=%v", r.out, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first release did not finish")
	}
	if rec.callsFor("slot:3") != 1 || rec.successesFor("slot:3") != 1 {
		t.Fatalf("calls=%d successes=%d want 1/1", rec.callsFor("slot:3"), rec.successesFor("slot:3"))
	}
	r, _ := m.Resource("slot:3")
	if r.State != StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("final resource=%+v", r)
	}
	if _, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerDuplicateCleanup, Filter: Filter{Owner: &owner}}); err != nil {
		t.Fatalf("post-release cleanup: %v", err)
	}
	if rec.callsFor("slot:3") != 1 {
		t.Fatalf("post-release cleanup invoked releaser again: %d", rec.callsFor("slot:3"))
	}
}

func TestUnattributedResourcesAreListedForReviewNotDeleted(t *testing.T) {
	rec := newKindRecorder()
	m, err := NewManager(Options{
		Releasers:       rec.releasers(),
		DefaultReviewer: "platform-oncall",
		OwnerVerifier: func(o Owner) bool {
			return !(o.Kind == "task" && o.ID == "ghost")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := m.Register(Resource{ID: "lock:orphan", Kind: KindLock})
	if err != nil {
		t.Fatal(err)
	}
	if orphan.State != StateNeedsReview || orphan.StateReason != "owner_missing" || orphan.Responsible != "platform-oncall" {
		t.Fatalf("orphan at registration=%+v", orphan)
	}
	ghost := mustRegister(t, m, "sandbox:ghost", KindSandboxSession, Owner{Kind: "task", ID: "ghost"})
	if ghost.State != StateNeedsReview || ghost.StateReason != "owner_unresolved" || ghost.Responsible == "" {
		t.Fatalf("ghost at registration=%+v", ghost)
	}
	okOwner := Owner{Kind: "task", ID: "ok"}
	mustRegister(t, m, "proxy:ok", KindProxy, okOwner)

	res, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerProcessRestart})
	if err != nil {
		t.Fatalf("global cleanup with orphans: %v", err)
	}
	if len(res.Released) != 1 || res.Released[0] != "proxy:ok" {
		t.Fatalf("released=%v", res.Released)
	}
	if rec.callsFor("lock:orphan") != 0 || rec.callsFor("sandbox:ghost") != 0 || rec.callsFor("proxy:ok") != 1 {
		t.Fatalf("unexpected releaser calls orphan=%d ghost=%d ok=%d", rec.callsFor("lock:orphan"), rec.callsFor("sandbox:ghost"), rec.callsFor("proxy:ok"))
	}
	if len(res.NeedsReview) != 2 {
		t.Fatalf("needs review=%v", res.NeedsReview)
	}
	q := m.ReviewQueue()
	found := map[string]ReviewItem{}
	for _, it := range q {
		found[it.ID] = it
	}
	for _, id := range []string{"lock:orphan", "sandbox:ghost"} {
		it, ok := found[id]
		if !ok || it.Responsible == "" || it.LastStatus == "" || it.Ref == "" {
			t.Fatalf("missing/incomplete review item for %s: %+v", id, it)
		}
		resolved, ok := m.Review(it.Ref)
		if !ok || resolved.ID != id {
			t.Fatalf("Review(%q)=%+v ok=%v", it.Ref, resolved, ok)
		}
	}
	if found["lock:orphan"].Owner != "unattributed" || found["lock:orphan"].Responsible != "platform-oncall" {
		t.Fatalf("orphan review item=%+v", found["lock:orphan"])
	}
	if err := m.AssignOwner("lock:orphan", Owner{Kind: "task", ID: "42"}, "task:42", "reviewer-1"); err != nil {
		t.Fatal(err)
	}
	newOwner := Owner{Kind: "task", ID: "42"}
	res2, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerNormalExit, Filter: Filter{Owner: &newOwner}})
	if err != nil {
		t.Fatalf("cleanup after ownership assignment: %v", err)
	}
	if len(res2.Released) != 1 || res2.Released[0] != "lock:orphan" || rec.callsFor("lock:orphan") != 1 || rec.successesFor("lock:orphan") != 1 {
		t.Fatalf("res=%+v calls=%d successes=%d", res2, rec.callsFor("lock:orphan"), rec.successesFor("lock:orphan"))
	}
	if rec.callsFor("sandbox:ghost") != 0 {
		t.Fatalf("unattributed ghost was released")
	}
}

type failOnReleaseStore struct {
	Store
	failID string
}

func (s *failOnReleaseStore) Append(rec Record) error {
	if rec.Event == "resource" && rec.Resource != nil && rec.Resource.ID == s.failID && rec.Resource.State == StateReleased {
		return errors.New("injected journal write failure")
	}
	return s.Store.Append(rec)
}

func (s *failOnReleaseStore) Close() error {
	if c, ok := s.Store.(interface{ Close() error }); ok {
		return c.Close()
	}
	return nil
}

func TestProcessRestartRecoveryPreservesRevocationsBudgetAndAtMostOnceRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	rec := newKindRecorder()
	fs, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := &failOnReleaseStore{Store: fs, failID: "slot:uncertain"}
	m1, err := NewManager(Options{Store: wrapped, Releasers: rec.releasers()})
	if err != nil {
		t.Fatal(err)
	}
	task1 := Owner{Kind: "task", ID: "1"}
	task2 := Owner{Kind: "task", ID: "2"}
	task3 := Owner{Kind: "task", ID: "3"}
	mustRegister(t, m1, "lock:active", KindLock, task1)
	mustRegister(t, m1, "proxy:done", KindProxy, task1)
	if _, err := m1.Release(context.Background(), "proxy:done", "completed"); err != nil {
		t.Fatalf("release proxy:done: %v", err)
	}
	mustRegister(t, m1, "slot:uncertain", KindExecSlot, task2)
	if out, err := m1.Release(context.Background(), "slot:uncertain", "before-crash"); err == nil {
		t.Fatalf("expected injected persistence error, got outcome %+v", out)
	}
	if rec.callsFor("slot:uncertain") != 1 || rec.successesFor("slot:uncertain") != 1 {
		t.Fatalf("slot:uncertain external release calls=%d successes=%d", rec.callsFor("slot:uncertain"), rec.successesFor("slot:uncertain"))
	}
	mustRegister(t, m1, "lock:unknown", KindLock, Owner{})
	mustRegister(t, m1, "session:3", KindSandboxSession, task3)
	if err := m1.BeginAction(Action{ID: "act-3", Owner: task3, Scope: "scope:live", Permission: "perm:read", ResourceIDs: []string{"session:3"}}); err != nil {
		t.Fatal(err)
	}
	if err := m1.RevokeScope("scope:revoked", "user revoked"); err != nil {
		t.Fatal(err)
	}
	if err := m1.RevokePermission("perm:write", "user revoked"); err != nil {
		t.Fatal(err)
	}
	if err := m1.CheckpointBudget(BudgetSnapshot{TaskID: "1", Spent: Spend{Tokens: 220, Turns: 3, CostMicros: 123}, Restricted: true, Known: true}); err != nil {
		t.Fatal(err)
	}
	if err := m1.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulated head-of-line write for slot:uncertain was the start record; the
	// successful release record never reached disk before the process stopped.
	m2, err := NewManager(Options{Path: path, Releasers: rec.releasers(), DefaultReviewer: "platform-oncall"})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	uncertain, _ := m2.Resource("slot:uncertain")
	if uncertain.State != StateUncertain || uncertain.StateReason != "release_outcome_unknown" || uncertain.ReleaseSuccesses != 0 {
		t.Fatalf("recovered uncertain resource=%+v", uncertain)
	}
	if a, _ := m2.Action("act-3"); a.Status != ActionUnconfirmed {
		t.Fatalf("recovered action status=%s want %s", a.Status, ActionUnconfirmed)
	}
	if e := func() error {
		return m2.EndAction("act-3", ActionCompleted, "fabricated")
	}(); !errors.Is(e, ErrActionAlreadyEnded) {
		t.Fatalf("EndAction on unconfirmed action err=%v", e)
	}
	if r, _ := m2.Resource("proxy:done"); r.State != StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("recovered released resource=%+v", r)
	}
	if len(m2.Revocations()) != 2 {
		t.Fatalf("revocations lost after restart: %+v", m2.Revocations())
	}
	if err := m2.BeginAction(Action{ID: "after-restart-scope", Owner: Owner{Kind: "task", ID: "9"}, Scope: "scope:revoked", Permission: "other"}); !errors.Is(err, ErrRevokedScope) {
		t.Fatalf("revoked scope after restart err=%v", err)
	}
	if err := m2.BeginAction(Action{ID: "after-restart-perm", Owner: Owner{Kind: "task", ID: "9"}, Scope: "other", Permission: "perm:write"}); !errors.Is(err, ErrRevokedPermission) {
		t.Fatalf("revoked permission after restart err=%v", err)
	}
	snap, ok := m2.Budget("1")
	if !ok || snap.Spent.Tokens != 220 || snap.Spent.Turns != 3 || snap.Spent.CostMicros != 123 || !snap.Restricted || !snap.Known {
		t.Fatalf("budget after restart=%+v ok=%v", snap, ok)
	}
	ledger := agent.NewBudgetLedger(agent.NewBudgetWithCost(500, 0, 0), agent.Budget{Tokens: agent.Unlimited, Turns: agent.Unlimited, CostMicros: agent.Unlimited})
	ledger.RestoreSpend(agent.Spend{Tokens: snap.Spent.Tokens, Turns: snap.Spent.Turns, CostMicros: snap.Spent.CostMicros})
	if st := ledger.State(); st.Spent.Tokens != 220 || st.Remaining.Tokens != 280 {
		t.Fatalf("budget ledger after restart spent=%d remaining=%d want 220/280", st.Spent.Tokens, st.Remaining.Tokens)
	}

	// Disabling stats display must not weaken any safety gate.
	m2.SetStatsDisplay(false)
	if err := m2.BeginAction(Action{ID: "after-stats-off", Owner: Owner{Kind: "task", ID: "9"}, Scope: "scope:revoked", Permission: "other"}); !errors.Is(err, ErrRevokedScope) {
		t.Fatalf("revoked scope with stats display off err=%v", err)
	}
	rep := m2.Report()
	if rep.Stats.DisplayEnabled || rep.Stats.Total != 0 || len(rep.Unreleased) == 0 {
		t.Fatalf("report with stats off=%+v", rep)
	}

	res, err := m2.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerProcessRestart})
	if !errors.Is(err, ErrInflightPending) {
		t.Fatalf("restart cleanup err=%v want ErrInflightPending for unconfirmed action", err)
	}
	if len(res.PendingActions) != 1 || res.PendingActions[0].ID != "act-3" {
		t.Fatalf("pending actions=%+v", res.PendingActions)
	}
	if len(res.Released) != 1 || res.Released[0] != "lock:active" {
		t.Fatalf("restart released=%v", res.Released)
	}
	if rec.callsFor("lock:active") != 1 || rec.successesFor("lock:active") != 1 {
		t.Fatalf("lock:active calls=%d successes=%d", rec.callsFor("lock:active"), rec.successesFor("lock:active"))
	}
	if rec.callsFor("proxy:done") != 1 || rec.callsFor("slot:uncertain") != 1 || rec.callsFor("session:3") != 0 || rec.callsFor("lock:unknown") != 0 {
		t.Fatalf("restart release counters proxy=%d uncertain=%d session=%d unknown=%d",
			rec.callsFor("proxy:done"), rec.callsFor("slot:uncertain"), rec.callsFor("session:3"), rec.callsFor("lock:unknown"))
	}
	if r, _ := m2.Resource("session:3"); r.State != StateActive || r.LastStatus != "blocked_by_inflight" {
		t.Fatalf("session:3 after restart cleanup=%+v", r)
	}

	if err := m2.ResolveAction("act-3", ActionCompleted, "reviewed: target action had exited"); err != nil {
		t.Fatal(err)
	}
	res2, err := m2.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerProcessRestart})
	if err != nil {
		t.Fatalf("restart cleanup after action review: %v", err)
	}
	if len(res2.Released) != 1 || res2.Released[0] != "session:3" || rec.callsFor("session:3") != 1 || rec.successesFor("session:3") != 1 {
		t.Fatalf("res2=%+v session calls=%d successes=%d", res2, rec.callsFor("session:3"), rec.successesFor("session:3"))
	}
	if rec.callsFor("slot:uncertain") != 1 || rec.callsFor("lock:unknown") != 0 {
		t.Fatalf("uncertain/orphan resources were retried blindly: uncertain=%d unknown=%d", rec.callsFor("slot:uncertain"), rec.callsFor("lock:unknown"))
	}
	if err := m2.ResolveUncertainRelease("slot:uncertain", true, "reviewer-2", "external container confirmed stopped"); err != nil {
		t.Fatal(err)
	}
	if r, _ := m2.Resource("slot:uncertain"); r.State != StateReleased || r.ReleaseSuccesses != 1 {
		t.Fatalf("resolved uncertain resource=%+v", r)
	}
	if rec.callsFor("slot:uncertain") != 1 {
		t.Fatalf("uncertain review invoked releaser again: %d", rec.callsFor("slot:uncertain"))
	}
	if len(m2.ReviewQueue()) != 1 || m2.ReviewQueue()[0].ID != "lock:unknown" {
		t.Fatalf("final review queue=%+v want only lock:unknown", m2.ReviewQueue())
	}
	if err := m2.BeginAction(Action{ID: "post-restart-revoked", Owner: Owner{Kind: "task", ID: "9"}, Scope: "scope:revoked", Permission: "other"}); !errors.Is(err, ErrRevokedScope) {
		t.Fatalf("revocation did not survive restart cleanup themes: err=%v", err)
	}
}

func TestUnknownBudgetFailsClosedAcrossRestartAndStatsRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "budget.jsonl")
	m1, err := NewManager(Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := m1.CheckpointBudget(BudgetSnapshot{TaskID: "t-unknown", Restricted: true, Known: false, BlockReason: "ledger_unreadable"}); err != nil {
		t.Fatal(err)
	}
	if err := m1.CheckpointBudget(BudgetSnapshot{TaskID: "t-halted", Restricted: true, Known: true, Spent: Spend{Tokens: 500}, Halted: true, HaltReason: "missing_usage_threshold"}); err != nil {
		t.Fatal(err)
	}
	if err := m1.CheckpointBudget(BudgetSnapshot{TaskID: "t-blocked", Restricted: true, Known: true, Blocked: true, BlockReason: "budget_exhausted"}); err != nil {
		t.Fatal(err)
	}
	must := func(id, task string) error {
		return m1.BeginAction(Action{ID: id, Owner: Owner{Kind: "task", ID: task}, Scope: "scope:ok", Permission: "read"})
	}
	if err := must("a-unknown", "t-unknown"); !errors.Is(err, ErrBudgetUnknown) {
		t.Fatalf("unknown budget err=%v want ErrBudgetUnknown", err)
	}
	if err := must("a-halted", "t-halted"); !errors.Is(err, ErrBudgetHalted) {
		t.Fatalf("halted budget err=%v want ErrBudgetHalted", err)
	}
	if err := must("a-blocked", "t-blocked"); !errors.Is(err, ErrBudgetBlocked) {
		t.Fatalf("blocked budget err=%v want ErrBudgetBlocked", err)
	}
	if err := m1.Close(); err != nil {
		t.Fatal(err)
	}
	m2, err := NewManager(Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.SetStatsDisplay(false)
	if err := m2.BeginAction(Action{ID: "b-unknown", Owner: Owner{Kind: "task", ID: "t-unknown"}, Scope: "scope:ok", Permission: "read"}); !errors.Is(err, ErrBudgetUnknown) {
		t.Fatalf("unknown budget after restart err=%v", err)
	}
	if err := m2.CheckBudget("t-unknown"); !errors.Is(err, ErrBudgetUnknown) {
		t.Fatalf("CheckBudget unknown err=%v", err)
	}
	if err := m2.BeginAction(Action{ID: "b-halted", Owner: Owner{Kind: "task", ID: "t-halted"}, Scope: "scope:ok", Permission: "read"}); !errors.Is(err, ErrBudgetHalted) {
		t.Fatalf("halted budget after restart err=%v", err)
	}
	if err := m2.BeginAction(Action{ID: "b-blocked", Owner: Owner{Kind: "task", ID: "t-blocked"}, Scope: "scope:ok", Permission: "read"}); !errors.Is(err, ErrBudgetBlocked) {
		t.Fatalf("blocked budget after restart err=%v", err)
	}
	if snap, ok := m2.Budget("t-unknown"); !ok || snap.Restricted != true || snap.Known != false {
		t.Fatalf("unknown budget snapshot after restart=%+v ok=%v", snap, ok)
	}
	if err := m2.CheckBudget("unconfigured-task"); err != nil {
		t.Fatalf("unrestricted task should allow dispatch: %v", err)
	}
}

func TestTaskTimeoutRevokesAndReleasesOnlyTimedOutOwnerResources(t *testing.T) {
	rec := newKindRecorder()
	m, err := NewManager(Options{Releasers: rec.releasers(), DefaultReviewer: "platform-oncall"})
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{Kind: "task", ID: "20"}
	other := Owner{Kind: "task", ID: "21"}
	mustRegister(t, m, "lock:20", KindLock, owner)
	mustRegister(t, m, "sandbox:20", KindSandboxSession, owner)
	mustRegister(t, m, "proxy:21", KindProxy, other)
	if err := m.BeginAction(Action{
		ID: "timeout-act", Owner: owner, Scope: "scope:timeout", Permission: "exec:shell",
		ResourceIDs: []string{"lock:20", "sandbox:20"},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan struct {
		res CleanupResult
		err error
	}, 1)
	go func() {
		res, err := m.Cleanup(ctx, CleanupRequest{
			Trigger: TriggerTaskTimeout, Filter: Filter{Owner: &owner},
			RevokeScopes: []string{"scope:timeout"}, RevokePermissions: []string{"exec:shell"},
			RevokeReason: "task timeout",
		})
		done <- struct {
			res CleanupResult
			err error
		}{res, err}
	}()
	waitFor(t, "timeout revocation", func() bool { return len(m.Revocations()) == 2 })
	if err := m.BeginAction(Action{ID: "new-after-timeout", Owner: Owner{Kind: "task", ID: "22"}, Scope: "scope:timeout", Permission: "read"}); !errors.Is(err, ErrRevokedScope) {
		t.Fatalf("new action after timeout err=%v", err)
	}
	if rec.callsFor("lock:20") != 0 || rec.callsFor("sandbox:20") != 0 {
		t.Fatal("timeout cleanup released resources before action confirmation")
	}
	if err := m.EndAction("timeout-act", ActionFailed, "task deadline reached"); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("timeout cleanup err=%v", r.err)
		}
		if len(r.res.Released) != 2 {
			t.Fatalf("timeout released=%v", r.res.Released)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout cleanup did not complete")
	}
	if rec.callsFor("lock:20") != 1 || rec.callsFor("sandbox:20") != 1 || rec.callsFor("proxy:21") != 0 {
		t.Fatalf("timeout cleanup calls lock=%d sandbox=%d proxy21=%d", rec.callsFor("lock:20"), rec.callsFor("sandbox:20"), rec.callsFor("proxy:21"))
	}
	if r, _ := m.Resource("proxy:21"); r.State != StateActive {
		t.Fatalf("unrelated owner resource changed: %+v", r)
	}
	m.SetStatsDisplay(false)
	if err := m.BeginAction(Action{ID: "new-after-stats-off", Owner: Owner{Kind: "task", ID: "22"}, Scope: "other", Permission: "exec:shell"}); !errors.Is(err, ErrRevokedPermission) {
		t.Fatalf("revoked permission with stats off err=%v", err)
	}
	resDup, err := m.Cleanup(context.Background(), CleanupRequest{Trigger: TriggerDuplicateCleanup, Filter: Filter{Owner: &owner}})
	if err != nil {
		t.Fatalf("duplicate timeout cleanup err=%v", err)
	}
	if len(resDup.Released) != 0 || len(resDup.AlreadyReleased) != 2 {
		t.Fatalf("duplicate timeout cleanup=%+v", resDup)
	}
	if rec.callsFor("lock:20") != 1 || rec.callsFor("sandbox:20") != 1 {
		t.Fatalf("duplicate timeout cleanup re-released: lock=%d sandbox=%d", rec.callsFor("lock:20"), rec.callsFor("sandbox:20"))
	}
}
