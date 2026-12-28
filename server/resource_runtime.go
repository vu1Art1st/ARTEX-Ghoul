package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/resource"
)

func taskResourceOwner(taskID string) resource.Owner {
	return resource.Owner{Kind: "task", ID: strings.TrimSpace(taskID)}
}

func proxyResourceID(taskID int64, port int, generation uint64) string {
	return fmt.Sprintf("proxy:task:%d:%d:%d", taskID, port, generation)
}

// initResources opens the durable resource journal and wires the real proxy and
// sandbox releasers whose owners already exist when NewManager runs.
func (m *Manager) initResources(dir string) error {
	if m == nil {
		return fmt.Errorf("nil manager")
	}
	rm, err := resource.NewManager(resource.Options{
		Path:            filepath.Join(dir, "resources", "journal.jsonl"),
		DefaultReviewer: "platform-oncall",
		OwnerVerifier: func(o resource.Owner) bool {
			if strings.EqualFold(strings.TrimSpace(o.Kind), "task") {
				if m == nil {
					return false
				}
				_, ok := m.Task(strings.TrimSpace(o.ID))
				return ok
			}
			return o.Valid()
		},
		Releasers: map[resource.Kind]resource.Releaser{
			resource.KindProxy:          m.releaseProxyResource,
			resource.KindSandboxSession: releaseSandboxContainerResource,
		},
	})
	if err != nil {
		return err
	}
	m.resources = rm
	m.wireTaskProxyObserver(rm)
	return nil
}

func (m *Manager) wireTaskProxyObserver(rm *resource.Manager) {
	if m == nil || m.taskProxy == nil || rm == nil {
		return
	}
	m.taskProxy.SetObserver(
		func(taskID int64, port int, generation uint64) {
			if taskID <= 0 || port <= 0 || generation == 0 {
				return
			}
			tid := strconv.FormatInt(taskID, 10)
			_, err := rm.Register(resource.Resource{
				ID:    proxyResourceID(taskID, port, generation),
				Kind:  resource.KindProxy,
				Owner: taskResourceOwner(tid),
				Name:  fmt.Sprintf("task %d MITM proxy :%d", taskID, port),
				Meta: map[string]string{
					"task_id":    tid,
					"port":       strconv.Itoa(port),
					"generation": strconv.FormatUint(generation, 10),
				},
			})
			if err != nil {
				log.Printf("[resource] register task %d proxy :%d: %v", taskID, port, err)
			}
		},
		func(taskID int64, port int, generation uint64) {
			if taskID <= 0 || port <= 0 || generation == 0 {
				return
			}
			if _, err := rm.MarkReleased(proxyResourceID(taskID, port, generation), "task proxy instance closed"); err != nil && !errors.Is(err, resource.ErrResourceNotFound) {
				log.Printf("[resource] mark task %d proxy :%d released: %v", taskID, port, err)
			}
		},
	)
}

func (m *Manager) releaseProxyResource(_ context.Context, r resource.Resource) error {
	if m == nil || m.taskProxy == nil {
		return nil
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(r.Meta["task_id"]), 10, 64)
	if err != nil || taskID <= 0 {
		return fmt.Errorf("proxy resource %s has invalid task_id metadata", r.ID)
	}
	generation, _ := strconv.ParseUint(strings.TrimSpace(r.Meta["generation"]), 10, 64)
	m.taskProxy.closeTaskGeneration(taskID, generation)
	return nil
}

// sandboxResourceObserver maps live sandbox containers to durable resource IDs.
// A new generation is registered when a container is recreated after a prior
// release, while repeated Ensure calls for the same container stay idempotent.
type sandboxResourceObserver struct {
	m       *Manager
	mu      sync.Mutex
	entries map[string]sandboxResourceEntry
	seq     atomic.Uint64
}

type sandboxResourceEntry struct {
	containerID string
	resourceID  string
}

func newSandboxResourceObserver(m *Manager) *sandboxResourceObserver {
	return &sandboxResourceObserver{m: m, entries: map[string]sandboxResourceEntry{}}
}

func sandboxOwner(t sandbox.Target) resource.Owner {
	switch t.Scope {
	case sandbox.ScopeTask:
		return resource.Owner{Kind: "task", ID: strings.TrimSpace(t.OwnerID)}
	case sandbox.ScopeSession:
		return resource.Owner{Kind: "session", ID: strings.TrimSpace(t.OwnerID)}
	default:
		if strings.TrimSpace(t.OwnerID) != "" {
			return resource.Owner{Kind: "ephemeral", ID: strings.TrimSpace(t.OwnerID)}
		}
		return resource.Owner{}
	}
}

func (o *sandboxResourceObserver) ContainerReady(t sandbox.Target, containerID string) {
	if o == nil || o.m == nil || o.m.resources == nil || !t.Valid() {
		return
	}
	rm := o.m.resources
	key := t.Key()
	o.mu.Lock()
	defer o.mu.Unlock()
	if prev, ok := o.entries[key]; ok && prev.resourceID != "" {
		if existing, found := rm.Resource(prev.resourceID); found {
			sameContainer := prev.containerID == "" || containerID == "" || prev.containerID == containerID
			if sameContainer && (existing.State == resource.StateActive || existing.State == resource.StateReleasing) {
				if containerID != "" && prev.containerID == "" {
					prev.containerID = containerID
					o.entries[key] = prev
				}
				return
			}
			if existing.State == resource.StateActive || existing.State == resource.StateReleasing {
				if _, err := rm.MarkReleased(prev.resourceID, "sandbox container replaced"); err != nil {
					log.Printf("[resource] mark replaced sandbox %s released: %v", prev.resourceID, err)
				}
			}
		}
	}
	seq := o.seq.Add(1)
	id := fmt.Sprintf("sandbox:%s:%s:%d", t.Scope, t.OwnerID, seq)
	meta := map[string]string{
		"scope":    string(t.Scope),
		"owner_id": t.OwnerID,
	}
	if containerID != "" {
		meta["container_id"] = containerID
	}
	if _, err := rm.Register(resource.Resource{
		ID:    id,
		Kind:  resource.KindSandboxSession,
		Owner: sandboxOwner(t),
		Name:  fmt.Sprintf("sandbox %s", key),
		Meta:  meta,
	}); err != nil {
		log.Printf("[resource] register sandbox %s: %v", id, err)
		return
	}
	o.entries[key] = sandboxResourceEntry{containerID: containerID, resourceID: id}
}

func (o *sandboxResourceObserver) markTargetReleased(t sandbox.Target, reason string) {
	if o == nil || o.m == nil || o.m.resources == nil || !t.Valid() {
		return
	}
	o.mu.Lock()
	entry, ok := o.entries[t.Key()]
	if ok {
		delete(o.entries, t.Key())
	}
	o.mu.Unlock()
	if !ok || entry.resourceID == "" {
		return
	}
	if _, err := o.m.resources.MarkReleased(entry.resourceID, reason); err != nil && !errors.Is(err, resource.ErrResourceNotFound) {
		log.Printf("[resource] mark sandbox %s released: %v", entry.resourceID, err)
	}
}

func (o *sandboxResourceObserver) ContainerStopped(t sandbox.Target) {
	o.markTargetReleased(t, "sandbox container stopped")
}

func (o *sandboxResourceObserver) ContainerRemoved(t sandbox.Target) {
	o.markTargetReleased(t, "sandbox container removed")
}

func releaseSandboxContainerResource(ctx context.Context, r resource.Resource) error {
	mgr := sandbox.Default()
	if mgr == nil || !mgr.Enabled() {
		return nil
	}
	target := sandbox.Target{
		Scope:   sandbox.Scope(strings.TrimSpace(r.Meta["scope"])),
		OwnerID: strings.TrimSpace(r.Meta["owner_id"]),
	}
	if !target.Valid() {
		return fmt.Errorf("sandbox resource %s has invalid target metadata", r.ID)
	}
	return mgr.Stop(ctx, target)
}

// wireResourceReleasers binds the server subsystems that appear after Manager
// construction (review locks, worker execution slots, background jobs).
func (s *Server) wireResourceReleasers() {
	if s == nil || s.m == nil || s.m.resources == nil {
		return
	}
	s.m.resources.SetReleaser(resource.KindLock, s.releaseReviewLockResource)
	s.m.resources.SetReleaser(resource.KindExecSlot, s.releaseExecSlotResource)
	s.m.resources.SetReleaser(resource.KindBackgroundTask, s.releaseBackgroundTaskResource)
}

func (s *Server) releaseReviewLockResource(_ context.Context, r resource.Resource) error {
	if s == nil || s.reviewRunner == nil {
		return nil
	}
	taskID := strings.TrimSpace(r.Meta["task_id"])
	if taskID == "" {
		return fmt.Errorf("lock resource %s has no task_id metadata", r.ID)
	}
	slot := s.reviewRunner.slotFor(taskID)
	slot.releaseIf(r.ID)
	return nil
}

func (s *Server) releaseExecSlotResource(ctx context.Context, r resource.Resource) error {
	if s == nil || s.engine == nil {
		return nil
	}
	return s.engine.releaseExecSlotResource(ctx, r)
}

func (s *Server) releaseBackgroundTaskResource(_ context.Context, r resource.Resource) error {
	switch strings.TrimSpace(r.Meta["job"]) {
	case "vulnintel_sync":
		if s != nil && s.vulnIntel != nil {
			s.vulnIntel.Cancel()
		}
		return nil
	default:
		return fmt.Errorf("background resource %s has unknown job %q", r.ID, r.Meta["job"])
	}
}

var execSlotSeq atomic.Uint64

func (e *Engine) registerExecSlotResource(t *Task, slot *workerLoopSlot) {
	if e == nil || t == nil || slot == nil || e.m == nil || e.m.resources == nil {
		return
	}
	id := fmt.Sprintf("slot:task:%s:%s:%d", t.ID, slot.name, execSlotSeq.Add(1))
	_, err := e.m.resources.Register(resource.Resource{
		ID:    id,
		Kind:  resource.KindExecSlot,
		Owner: taskResourceOwner(t.ID),
		Name:  fmt.Sprintf("worker slot %s for task %s", slot.name, t.ID),
		Meta: map[string]string{
			"task_id":   t.ID,
			"slot_name": slot.name,
		},
	})
	if err != nil {
		log.Printf("[resource] register worker slot %s: %v", id, err)
		return
	}
	slot.resourceID = id
}

func (e *Engine) markExecSlotReleased(slot *workerLoopSlot, reason string) {
	if e == nil || slot == nil || slot.resourceID == "" || e.m == nil || e.m.resources == nil {
		return
	}
	if _, err := e.m.resources.MarkReleased(slot.resourceID, reason); err != nil && !errors.Is(err, resource.ErrResourceNotFound) {
		log.Printf("[resource] mark worker slot %s released: %v", slot.resourceID, err)
	}
}

func (e *Engine) releaseExecSlotResource(ctx context.Context, r resource.Resource) error {
	if e == nil {
		return nil
	}
	taskID := strings.TrimSpace(r.Meta["task_id"])
	if taskID == "" {
		return fmt.Errorf("exec slot resource %s has no task_id metadata", r.ID)
	}
	value, ok := e.workerSets.Load(taskID)
	if !ok {
		return nil // loop belonged to an earlier process or already exited
	}
	set := value.(*taskWorkerSet)
	set.mu.Lock()
	var target *workerLoopSlot
	for _, slot := range set.loops {
		if slot.resourceID == r.ID {
			target = slot
			break
		}
	}
	var done chan struct{}
	if target != nil {
		target.retire()
		done = target.done
	}
	set.mu.Unlock()
	if target == nil || done == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// cleanupTaskResources reclaims resources attributed to one task. Callers pass
// the trigger reason (normal exit, user cancellation, timeout or restart). An
// empty kinds list means every kind.
func (m *Manager) cleanupTaskResources(ctx context.Context, taskID string, trigger resource.Trigger, kinds ...resource.Kind) (resource.CleanupResult, error) {
	if m == nil || m.resources == nil {
		return resource.CleanupResult{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner := taskResourceOwner(taskID)
	res, err := m.resources.Cleanup(ctx, resource.CleanupRequest{
		Trigger:      trigger,
		Filter:       resource.Filter{Owner: &owner, Kinds: kinds},
		RevokeReason: "task " + taskID + " " + string(trigger),
	})
	if err != nil {
		log.Printf("[resource] task %s cleanup (%s) incomplete: %v", taskID, trigger, err)
	}
	return res, err
}

func taskCleanupKinds(trigger resource.Trigger) []resource.Kind {
	if trigger == resource.TriggerUserCancel {
		return nil // includes exec slots during permanent teardown
	}
	return []resource.Kind{
		resource.KindLock,
		resource.KindProxy,
		resource.KindSandboxSession,
		resource.KindBackgroundTask,
	}
}

func terminalResourceTrigger(status string) resource.Trigger {
	if strings.EqualFold(strings.TrimSpace(status), "timeout") {
		return resource.TriggerTaskTimeout
	}
	return resource.TriggerNormalExit
}

// scheduleTaskResourceCleanup runs terminal cleanup without blocking the task
// state-transition lock. Failures remain visible in the review queue/journal.
func (m *Manager) scheduleTaskResourceCleanup(taskID string, trigger resource.Trigger) {
	if m == nil || m.resources == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = m.cleanupTaskResources(ctx, taskID, trigger, taskCleanupKinds(trigger)...)
	}()
}

// reconcileResourceRecovery runs the process-restart pass once on startup after
// tasks are loaded, so known owners are verified and crash-interrupted releases
// or unconfirmed actions remain reviewable instead of being retried blindly.
func (m *Manager) reconcileResourceRecovery(ctx context.Context) {
	if m == nil || m.resources == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := m.resources.Cleanup(cctx, resource.CleanupRequest{Trigger: resource.TriggerProcessRestart})
	if err != nil {
		log.Printf("[resource] startup recovery incomplete: %v", err)
		return
	}
	if len(res.Released) > 0 || len(res.NeedsReview) > 0 || len(res.PendingActions) > 0 {
		log.Printf("[resource] startup recovery released=%d needs_review=%d pending_actions=%d", len(res.Released), len(res.NeedsReview), len(res.PendingActions))
	}
}
