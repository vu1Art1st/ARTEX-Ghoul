package resource

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Release attempts to release one resource immediately. Repeated calls for a
// released or in-progress resource never invoke the releaser again.
func (m *Manager) Release(ctx context.Context, id, reason string) (ReleaseOutcome, error) {
	return m.releaseResource(ctx, id, TriggerNormalExit, reason, false)
}

// RetryRelease explicitly retries a previously failed release. It refuses to
// retry uncertain (crash-interrupted) or unattributed resources.
func (m *Manager) RetryRelease(ctx context.Context, id, reason string) (ReleaseOutcome, error) {
	return m.releaseResource(ctx, id, TriggerNormalExit, reason, true)
}

func safeRelease(ctx context.Context, rel Releaser, r Resource) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("releaser panic: %v", recovered)
		}
	}()
	return rel(ctx, r)
}

func (m *Manager) releaseResource(ctx context.Context, id string, trigger Trigger, reason string, allowRetry bool) (ReleaseOutcome, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	m.mu.Lock()
	r, ok := m.resources[id]
	if !ok {
		m.mu.Unlock()
		return ReleaseOutcome{ResourceID: id}, fmt.Errorf("%w: %s", ErrResourceNotFound, id)
	}
	switch r.State {
	case StateReleased:
		m.suppressedReleases++
		out := ReleaseOutcome{ResourceID: id, State: r.State, AlreadyReleased: true}
		m.mu.Unlock()
		return out, nil
	case StateReleasing:
		m.suppressedReleases++
		out := ReleaseOutcome{ResourceID: id, State: r.State, InProgress: true}
		m.mu.Unlock()
		return out, nil
	case StateUncertain:
		out := ReleaseOutcome{ResourceID: id, State: r.State, Skipped: true, SkipReason: "release outcome uncertain; manual review required"}
		m.mu.Unlock()
		return out, nil
	case StateNeedsReview:
		out := ReleaseOutcome{ResourceID: id, State: r.State, Skipped: true, SkipReason: "owner attribution requires review"}
		m.mu.Unlock()
		return out, nil
	case StateReleaseFailed:
		if !allowRetry {
			out := ReleaseOutcome{ResourceID: id, State: r.State, Skipped: true, SkipReason: "previous release failed; explicit retry required"}
			m.mu.Unlock()
			return out, nil
		}
	case StateActive:
	default:
		out := ReleaseOutcome{ResourceID: id, State: r.State, Skipped: true, SkipReason: "unsupported resource state"}
		m.mu.Unlock()
		return out, nil
	}
	if reason := m.attributionIssueLocked(r); reason != "" {
		if err := m.markNeedsReviewLocked(r, reason, trigger); err != nil {
			m.mu.Unlock()
			return ReleaseOutcome{ResourceID: id, State: r.State}, err
		}
		out := ReleaseOutcome{ResourceID: id, State: r.State, Skipped: true, SkipReason: reason}
		m.mu.Unlock()
		return out, nil
	}
	if err := ctx.Err(); err != nil {
		out := ReleaseOutcome{ResourceID: id, State: r.State, Skipped: true, SkipReason: "context done before release"}
		m.mu.Unlock()
		return out, err
	}
	rel := m.releasers[r.Kind]
	old := cloneResource(r)
	now := time.Now().UTC()
	r.State = StateReleasing
	r.StateReason = strings.TrimSpace(reason)
	r.LastStatus = string(StateReleasing)
	r.LastError = ""
	r.ReleaseAttempts++
	r.LastTrigger = trigger
	r.LastAttemptAt = &now
	r.UpdatedAt = now
	if err := m.persistResourceLocked(r); err != nil {
		*r = *old
		m.mu.Unlock()
		return ReleaseOutcome{ResourceID: id, State: old.State}, fmt.Errorf("persist release start %s: %w", id, err)
	}
	snapshot := *cloneResource(r)
	m.mu.Unlock()

	var relErr error
	if rel == nil {
		relErr = fmt.Errorf("no releaser configured for kind %s", snapshot.Kind)
	} else {
		relErr = safeRelease(ctx, rel, snapshot)
	}

	now = time.Now().UTC()
	m.mu.Lock()
	r = m.resources[id]
	if r == nil {
		m.mu.Unlock()
		return ReleaseOutcome{ResourceID: id}, fmt.Errorf("%w: %s", ErrResourceNotFound, id)
	}
	if relErr == nil {
		if r.State != StateReleasing || r.ReleaseSuccesses >= 1 {
			state := r.State
			m.mu.Unlock()
			return ReleaseOutcome{ResourceID: id, State: state}, fmt.Errorf("%w: release invariant violated for %s", ErrReleaseFailed, id)
		}
		r.State = StateReleased
		r.StateReason = ""
		r.LastStatus = string(StateReleased)
		r.LastError = ""
		r.ReleaseSuccesses++
		r.ReleasedAt = &now
		r.UpdatedAt = now
		persistErr := m.persistResourceLocked(r)
		m.notifyLocked()
		out := ReleaseOutcome{ResourceID: id, State: StateReleased, ReleasedNow: true}
		m.mu.Unlock()
		if persistErr != nil {
			return out, fmt.Errorf("persist release success %s: %w", id, persistErr)
		}
		return out, nil
	}
	r.State = StateReleaseFailed
	r.StateReason = "release_failed"
	r.LastStatus = string(StateReleaseFailed)
	r.LastError = relErr.Error()
	r.UpdatedAt = now
	persistErr := m.persistResourceLocked(r)
	m.notifyLocked()
	out := ReleaseOutcome{ResourceID: id, State: StateReleaseFailed, Error: relErr.Error()}
	m.mu.Unlock()
	err := fmt.Errorf("%w: %s: %v", ErrReleaseFailed, id, relErr)
	if persistErr != nil {
		return out, errors.Join(err, fmt.Errorf("persist release failure %s: %w", id, persistErr))
	}
	return out, err
}

func (m *Manager) beginDrainLocked(owner *Owner) (string, bool) {
	if owner != nil && owner.Valid() {
		key := owner.Key()
		m.draining[key]++
		return key, false
	}
	m.drainingGlobal++
	return "", true
}

func (m *Manager) endDrain(key string, global bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if global {
		if m.drainingGlobal > 0 {
			m.drainingGlobal--
		}
		return
	}
	if n := m.draining[key]; n > 1 {
		m.draining[key] = n - 1
	} else {
		delete(m.draining, key)
	}
}

func (m *Manager) markNeedsReview(id, reason string, trigger Trigger) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.resources[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrResourceNotFound, id)
	}
	return m.markNeedsReviewLocked(r, reason, trigger)
}

func (m *Manager) attributionIssueLocked(r *Resource) string {
	if r == nil {
		return ""
	}
	if !r.Owner.Valid() {
		return "owner_missing"
	}
	if m.ownerVerifier != nil && !m.ownerVerifier(r.Owner) {
		return "owner_unresolved"
	}
	return ""
}

func (m *Manager) markNeedsReviewLocked(r *Resource, reason string, trigger Trigger) error {
	if r.State != StateActive && r.State != StateNeedsReview {
		return nil
	}
	changed := false
	if r.State == StateActive {
		r.State = StateNeedsReview
		r.LastStatus = string(StateNeedsReview)
		r.StateReason = reason
		r.LastTrigger = trigger
		changed = true
	}
	if reason != "" && r.StateReason == "" {
		r.StateReason = reason
		changed = true
	}
	if !changed {
		return nil
	}
	r.UpdatedAt = time.Now().UTC()
	if err := m.persistResourceLocked(r); err != nil {
		return fmt.Errorf("persist needs_review %s: %w", r.ID, err)
	}
	m.notifyLocked()
	return nil
}

func (m *Manager) markBlockedByInflight(id, actionID string, trigger Trigger) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.resources[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrResourceNotFound, id)
	}
	if r.State != StateActive {
		return nil
	}
	reason := "inflight_unconfirmed:" + actionID
	if r.LastStatus == "blocked_by_inflight" && r.StateReason == reason {
		return nil
	}
	r.LastStatus = "blocked_by_inflight"
	r.StateReason = reason
	r.LastTrigger = trigger
	r.UpdatedAt = time.Now().UTC()
	if err := m.persistResourceLocked(r); err != nil {
		return fmt.Errorf("persist blocked_by_inflight %s: %w", id, err)
	}
	m.notifyLocked()
	return nil
}

func (m *Manager) targetResourceIDsLocked(filter Filter) (map[string]struct{}, map[string]Owner) {
	ids := map[string]struct{}{}
	for _, id := range filter.IDs {
		if id = strings.TrimSpace(id); id != "" {
			ids[id] = struct{}{}
		}
	}
	kinds := map[Kind]struct{}{}
	for _, k := range filter.Kinds {
		kinds[Kind(strings.TrimSpace(string(k)))] = struct{}{}
	}
	ownerFilter := ""
	if filter.Owner != nil {
		ownerFilter = filter.Owner.Key()
	}
	targets := map[string]struct{}{}
	owners := map[string]Owner{}
	for _, id := range sortedResourceIDs(m.resources) {
		if len(ids) > 0 {
			if _, ok := ids[id]; !ok {
				continue
			}
		}
		r := m.resources[id]
		if len(kinds) > 0 {
			if _, ok := kinds[r.Kind]; !ok {
				continue
			}
		}
		if ownerFilter != "" && r.Owner.Key() != ownerFilter {
			continue
		}
		targets[id] = struct{}{}
		if r.Owner.Valid() {
			owners[r.Owner.Key()] = r.Owner
		}
	}
	return targets, owners
}

func actionRelevant(a *Action, req CleanupRequest, targets map[string]struct{}, owners map[string]Owner) bool {
	if len(req.ActionIDs) > 0 {
		for _, id := range req.ActionIDs {
			if strings.TrimSpace(id) == a.ID {
				return true
			}
		}
		return false
	}
	if req.Filter.Owner != nil && req.Filter.Owner.Valid() {
		return a.Owner.Key() == req.Filter.Owner.Key()
	}
	if len(targets) > 0 {
		for _, rid := range a.ResourceIDs {
			if _, ok := targets[rid]; ok {
				return true
			}
		}
		if a.Owner.Valid() {
			if _, ok := owners[a.Owner.Key()]; ok {
				return true
			}
		}
		return false
	}
	return true
}

func (m *Manager) collectPendingLocked(req CleanupRequest, targets map[string]struct{}, owners map[string]Owner) (pending []Action, anyInflight bool) {
	for _, id := range sortedActionIDs(m.actions) {
		a := m.actions[id]
		if !actionRelevant(a, req, targets, owners) {
			continue
		}
		switch a.Status {
		case ActionInFlight:
			pending = append(pending, *cloneAction(a))
			anyInflight = true
		case ActionUnconfirmed:
			pending = append(pending, *cloneAction(a))
		}
	}
	return pending, anyInflight
}

func (m *Manager) waitRelevantActions(ctx context.Context, req CleanupRequest, targets map[string]struct{}, owners map[string]Owner) []Action {
	for {
		m.mu.Lock()
		pending, anyInflight := m.collectPendingLocked(req, targets, owners)
		if !anyInflight {
			m.mu.Unlock()
			return pending
		}
		ch := m.changed
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			m.mu.Lock()
			pending, _ = m.collectPendingLocked(req, targets, owners)
			m.mu.Unlock()
			return pending
		case <-ch:
		}
	}
}

// Cleanup runs one ordered cleanup pass:
//  1. install the drain gate and durably revoke requested scopes/permissions so
//     no new action can be dispatched;
//  2. wait for already dispatched in-flight actions matching the cleanup target
//     to be explicitly confirmed finished (or record them as pending);
//  3. release known attributed resources at most once, never blindly deleting
//     unattributed resources, and leave explicit review entries for everything
//     unreleased.
func (m *Manager) Cleanup(ctx context.Context, req CleanupRequest) (CleanupResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.Trigger == "" {
		req.Trigger = TriggerDuplicateCleanup
	}
	result := CleanupResult{Trigger: req.Trigger, StartedAt: time.Now().UTC()}
	var errs []error

	m.mu.Lock()
	drainKey, drainGlobal := m.beginDrainLocked(req.Filter.Owner)
	revReason := strings.TrimSpace(req.RevokeReason)
	if revReason == "" {
		revReason = string(req.Trigger)
	}
	seenScopes := map[string]bool{}
	for _, scope := range req.RevokeScopes {
		scope = strings.TrimSpace(scope)
		if scope == "" {
			errs = append(errs, ErrInvalidRevocation)
			continue
		}
		rev, _, err := m.revokeLocked("scope", scope, revReason)
		if rev.Value != "" && !seenScopes[rev.Value] {
			seenScopes[rev.Value] = true
			result.RevokedScopes = append(result.RevokedScopes, rev.Value)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	seenPerms := map[string]bool{}
	for _, perm := range req.RevokePermissions {
		perm = strings.TrimSpace(perm)
		if perm == "" {
			errs = append(errs, ErrInvalidRevocation)
			continue
		}
		rev, _, err := m.revokeLocked("permission", perm, revReason)
		if rev.Value != "" && !seenPerms[rev.Value] {
			seenPerms[rev.Value] = true
			result.RevokedPermissions = append(result.RevokedPermissions, rev.Value)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	sort.Strings(result.RevokedScopes)
	sort.Strings(result.RevokedPermissions)
	targets, owners := m.targetResourceIDsLocked(req.Filter)
	m.mu.Unlock()
	defer m.endDrain(drainKey, drainGlobal)

	// 2. Verify already dispatched actions are confirmed ended.
	pending := m.waitRelevantActions(ctx, req, targets, owners)
	pendingRefs := map[string]string{}
	pendingOwners := map[string]string{}
	pendingIDs := make([]string, 0, len(pending))
	for _, a := range pending {
		pendingIDs = append(pendingIDs, a.ID)
		for _, rid := range a.ResourceIDs {
			if _, exists := pendingRefs[rid]; !exists {
				pendingRefs[rid] = a.ID
			}
		}
		if a.Owner.Valid() {
			pendingOwners[a.Owner.Key()] = a.ID
		}
		if item, ok := m.Review(reviewRefForAction(a.ID)); ok {
			result.PendingActions = append(result.PendingActions, item)
		}
	}
	if len(pending) > 0 {
		err := fmt.Errorf("%w: %s", ErrInflightPending, strings.Join(pendingIDs, ","))
		if ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
		}
		errs = append(errs, err)
	}

	// 3. Release target resources with at-most-once success and full review.
	targetIDs := make([]string, 0, len(targets))
	for id := range targets {
		targetIDs = append(targetIDs, id)
	}
	sort.Strings(targetIDs)
	for _, id := range targetIDs {
		r, ok := m.Resource(id)
		if !ok {
			continue
		}
		heldBy := pendingRefs[id]
		if heldBy == "" && r.Owner.Valid() {
			heldBy = pendingOwners[r.Owner.Key()]
		}
		if heldBy != "" && r.State == StateActive {
			if err := m.markBlockedByInflight(id, heldBy, req.Trigger); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		switch r.State {
		case StateReleased:
			result.AlreadyReleased = append(result.AlreadyReleased, id)
			continue
		case StateReleasing:
			m.mu.Lock()
			m.suppressedReleases++
			m.mu.Unlock()
			result.SkippedInProgress = append(result.SkippedInProgress, id)
			continue
		case StateUncertain:
			result.NeedsReview = append(result.NeedsReview, id)
			continue
		case StateNeedsReview:
			result.NeedsReview = append(result.NeedsReview, id)
			continue
		case StateReleaseFailed:
			if !req.RetryFailed {
				result.Failed = append(result.Failed, id)
				errs = append(errs, fmt.Errorf("%w: %s (previously failed: %s)", ErrReleaseFailed, id, r.LastError))
				continue
			}
		case StateActive:
		default:
			continue
		}

		// Attribution gate: never blindly release unknown owners.
		if !r.Owner.Valid() {
			if err := m.markNeedsReview(id, "owner_missing", req.Trigger); err != nil {
				errs = append(errs, err)
			}
			result.NeedsReview = append(result.NeedsReview, id)
			continue
		}
		if m.ownerVerifier != nil && !m.ownerVerifier(r.Owner) {
			if err := m.markNeedsReview(id, "owner_unresolved", req.Trigger); err != nil {
				errs = append(errs, err)
			}
			result.NeedsReview = append(result.NeedsReview, id)
			continue
		}

		outcome, err := m.releaseResource(ctx, id, req.Trigger, strings.TrimSpace(req.Actor), req.RetryFailed)
		if err != nil {
			if errors.Is(err, ErrReleaseFailed) {
				result.Failed = append(result.Failed, id)
			}
			errs = append(errs, err)
			continue
		}
		switch {
		case outcome.ReleasedNow:
			result.Released = append(result.Released, id)
		case outcome.AlreadyReleased:
			result.AlreadyReleased = append(result.AlreadyReleased, id)
		case outcome.InProgress:
			result.SkippedInProgress = append(result.SkippedInProgress, id)
		case outcome.Skipped:
			if outcome.State == StateNeedsReview || outcome.State == StateUncertain {
				result.NeedsReview = append(result.NeedsReview, id)
			}
		}
	}

	result.Unreleased = m.ReviewQueue()
	result.FinishedAt = time.Now().UTC()
	return result, errors.Join(errs...)
}
