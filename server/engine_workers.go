// Ported from RuoJi6/ARTEX@c556195 server/engine_workers.go
// Adapted to this repo's worker-slot architecture (work#N loops over a routines
// group). The semantics are preserved: growing starts the missing slots
// immediately; shrinking retires a slot so it stops claiming new intents but lets
// the intent it is already executing finish, and the slot name is reused only by a
// fresh loop once the retired one has exited.
package server

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"

	"github.com/Autumn-27/artex/db"
)

// workerLoopSlot is one live worker loop. retired stops it from claiming new
// intents; the in-flight intent still runs to completion.
type workerLoopSlot struct {
	name       string
	retired    atomic.Bool
	resourceID string
	done       chan struct{}
}

func (s *workerLoopSlot) retire() { s.retired.Store(true) }

// taskWorkerSet tracks the live worker loops of one started task.
type taskWorkerSet struct {
	mu      sync.Mutex
	task    *Task
	rt      *taskRuntime
	loops   map[string]*workerLoopSlot
	desired int
}

// workerSet returns the set for a started task, creating it on first use. rt is
// the task's routines group (shared with the planner loop) so shutdown waits for
// every worker loop too.
func (e *Engine) workerSet(t *Task, rt *taskRuntime) *taskWorkerSet {
	if v, ok := e.workerSets.Load(t.ID); ok {
		return v.(*taskWorkerSet)
	}
	set := &taskWorkerSet{task: t, rt: rt, loops: map[string]*workerLoopSlot{}}
	actual, _ := e.workerSets.LoadOrStore(t.ID, set)
	return actual.(*taskWorkerSet)
}

// desiredWorkerCount resolves the target concurrency: the task's own override
// when set (1..MaxTaskWorkerCount), otherwise the global workers setting.
func (e *Engine) desiredWorkerCount(t *Task) int {
	override := 0
	if t != nil {
		override = t.lifecycleSnapshot().WorkerCount
	}
	return resolveWorkerCount(override, e.m.Workers())
}

// resolveWorkerCount turns (task override, global setting) into the effective
// concurrency: 0 follows the global setting, both are clamped to
// 1..db.MaxTaskWorkerCount. Pure so the policy is testable without a Manager.
func resolveWorkerCount(override, global int) int {
	count := override
	if count <= 0 {
		count = global
	}
	if count <= 0 {
		count = defaultWorkers
	}
	if count > db.MaxTaskWorkerCount {
		count = db.MaxTaskWorkerCount
	}
	return count
}

// startWorkerSlotLocked launches the loop for one slot. Caller holds set.mu.
func (e *Engine) startWorkerSlotLocked(t *Task, set *taskWorkerSet, name string) {
	slot := &workerLoopSlot{name: name, done: make(chan struct{})}
	set.loops[name] = slot
	e.registerExecSlotResource(t, slot)
	rt := e.registerTaskRoutines(set.rt.ctx, t.ID, 1)
	runTaskRoutine(rt, func(loopCtx context.Context) { e.workerLoop(loopCtx, t, slot) })
}

// startWorkers launches the initial worker loops for a task (called from Run).
func (e *Engine) startWorkers(ctx context.Context, t *Task, rt *taskRuntime) {
	set := e.workerSet(t, rt)
	set.mu.Lock()
	defer set.mu.Unlock()
	set.desired = e.desiredWorkerCount(t)
	for i := 0; i < set.desired; i++ {
		name := fmt.Sprintf("work#%d", i+1)
		e.startWorkerSlotLocked(t, set, name)
	}
}

// ReconcileWorkers applies the latest persisted worker_count without restarting
// the task. Growing starts the missing slots immediately; shrinking retires the
// extra slots, which stop claiming but finish the intent they already run.
func (e *Engine) ReconcileWorkers(t *Task) {
	if t == nil {
		return
	}
	e.deleteMu.RLock()
	defer e.deleteMu.RUnlock()
	if e.IsDeleting(t.ID) {
		return
	}
	value, ok := e.workerSets.Load(t.ID)
	if !ok {
		return // not started yet: Run will read the latest configuration
	}
	set := value.(*taskWorkerSet)
	set.mu.Lock()
	defer set.mu.Unlock()
	if set.rt.ctx.Err() != nil {
		return
	}
	desired := e.desiredWorkerCount(t)
	set.desired = desired
	for name, slot := range set.loops {
		if workerSlotIndex(name) > desired {
			slot.retire()
		}
	}
	for i := 1; i <= desired; i++ {
		name := fmt.Sprintf("work#%d", i)
		slot, live := set.loops[name]
		if !live {
			e.startWorkerSlotLocked(t, set, name)
			continue
		}
		if slot.retired.Load() {
			// A retired loop for this name has not exited yet; a new one may only
			// take the name after the old one is gone, otherwise two loops would
			// claim under the same slot label.
			continue
		}
	}
	log.Printf("[engine] task %s worker 并发调整为 %d", t.ID, desired)
}

// finishWorkerSlot removes an exited loop so its slot name can be reused by a
// later grow, and tells ReconcileWorkers to start a replacement if it is still
// wanted (shrink-then-grow while the retired slot was finishing its intent).
func (e *Engine) finishWorkerSlot(taskID string, slot *workerLoopSlot) {
	e.markExecSlotReleased(slot, "worker loop exited")
	value, ok := e.workerSets.Load(taskID)
	if !ok {
		return
	}
	set := value.(*taskWorkerSet)
	set.mu.Lock()
	if set.loops[slot.name] == slot {
		delete(set.loops, slot.name)
	}
	t, desired := set.task, set.desired
	set.mu.Unlock()
	if t != nil && workerSlotIndex(slot.name) <= desired {
		e.ReconcileWorkers(t)
	}
}

// ReconcileDefaultWorkers is called after a global workers save: tasks without an
// explicit override follow the new default.
func (e *Engine) ReconcileDefaultWorkers() {
	e.workerSets.Range(func(_, value any) bool {
		set := value.(*taskWorkerSet)
		set.mu.Lock()
		t := set.task
		set.mu.Unlock()
		if t != nil && t.lifecycleSnapshot().WorkerCount == 0 {
			e.ReconcileWorkers(t)
		}
		return true
	})
}

// WorkerCounts reports (actual live loops, target) for the UI.
func (e *Engine) WorkerCounts(t *Task) (actual, target int) {
	if t == nil {
		return 0, 0
	}
	target = e.desiredWorkerCount(t)
	value, ok := e.workerSets.Load(t.ID)
	if !ok {
		return 0, target
	}
	set := value.(*taskWorkerSet)
	set.mu.Lock()
	defer set.mu.Unlock()
	for name, slot := range set.loops {
		if workerSlotIndex(name) <= set.desired && !slot.retired.Load() {
			actual++
		}
	}
	return actual, set.desired
}
