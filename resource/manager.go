package resource

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Manager owns the durable resource registry, revocation gate, in-flight action
// tracker and budget snapshots. All mutating methods are concurrency-safe.
type Manager struct {
	mu                 sync.Mutex
	store              Store
	releasers          map[Kind]Releaser
	ownerVerifier      func(Owner) bool
	defaultReviewer    string
	resources          map[string]*Resource
	actions            map[string]*Action
	revokedScopes      map[string]Revocation
	revokedPermissions map[string]Revocation
	budgets            map[string]*BudgetSnapshot
	draining           map[string]int
	drainingGlobal     int
	seq                int64
	changed            chan struct{}
	statsDisplay       bool
	suppressedReleases int64
	blockedActions     int64
}

// Report is the operator-facing summary. Unreleased is always populated even
// when stats display is disabled; disabling display only hides counters.
type Report struct {
	GeneratedAt time.Time    `json:"generated_at"`
	Stats       Stats        `json:"stats"`
	Unreleased  []ReviewItem `json:"unreleased,omitempty"`
}

// NewManager opens/replays the durable journal, recovers interrupted release
// and action states, and returns a ready Manager.
func NewManager(opts Options) (*Manager, error) {
	var store Store
	if opts.Store != nil {
		store = opts.Store
	} else if strings.TrimSpace(opts.Path) != "" {
		fs, err := NewFileStore(opts.Path)
		if err != nil {
			return nil, err
		}
		store = fs
	} else {
		store = &memoryStore{}
	}
	reviewer := strings.TrimSpace(opts.DefaultReviewer)
	if reviewer == "" {
		reviewer = "platform-oncall"
	}
	m := &Manager{
		store:              store,
		releasers:          make(map[Kind]Releaser, len(opts.Releasers)),
		ownerVerifier:      opts.OwnerVerifier,
		defaultReviewer:    reviewer,
		resources:          map[string]*Resource{},
		actions:            map[string]*Action{},
		revokedScopes:      map[string]Revocation{},
		revokedPermissions: map[string]Revocation{},
		budgets:            map[string]*BudgetSnapshot{},
		draining:           map[string]int{},
		changed:            make(chan struct{}),
		statsDisplay:       true,
	}
	for k, rel := range opts.Releasers {
		if rel != nil {
			m.releasers[k] = rel
		}
	}
	records, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("load resource journal: %w", err)
	}
	for _, rec := range records {
		m.applyRecordLocked(rec)
	}
	if err := m.recoverLocked(); err != nil {
		return nil, err
	}
	return m, nil
}

// Close releases the underlying file handle when present.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	if c, ok := m.store.(interface{ Close() error }); ok {
		return c.Close()
	}
	return nil
}

// SetReleaser installs or replaces the releaser for one kind. Managers created
// before an owning subsystem exists can bind its releaser afterwards.
func (m *Manager) SetReleaser(kind Kind, rel Releaser) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if rel == nil {
		delete(m.releasers, kind)
		return
	}
	m.releasers[kind] = rel
}

// MarkReleased records a release that another subsystem already performed
// (for example an explicit API stop or a normal lease release). It never calls
// a releaser and never overwrites an in-progress cleanup; an already released
// resource stays a single successful release.
func (m *Manager) MarkReleased(id, reason string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.resources[strings.TrimSpace(id)]
	if !ok {
		return false, fmt.Errorf("%w: %s", ErrResourceNotFound, id)
	}
	switch r.State {
	case StateReleased:
		m.suppressedReleases++
		return false, nil
	case StateReleasing:
		// Cleanup owns the transition; the releaser's completion handler will
		// finalize it once, so ignore the nested notification.
		return false, nil
	case StateActive, StateReleaseFailed:
	default:
		return false, nil
	}
	now := time.Now().UTC()
	r.State = StateReleased
	r.StateReason = strings.TrimSpace(reason)
	r.LastStatus = string(StateReleased)
	r.LastError = ""
	r.ReleaseSuccesses = 1
	r.ReleasedAt = &now
	r.UpdatedAt = now
	if err := m.persistResourceLocked(r); err != nil {
		return false, fmt.Errorf("persist marked release %s: %w", id, err)
	}
	m.notifyLocked()
	return true, nil
}

func (m *Manager) applyRecordLocked(rec Record) {
	switch rec.Event {
	case "resource":
		if rec.Resource != nil && rec.Resource.ID != "" {
			m.resources[rec.Resource.ID] = cloneResource(rec.Resource)
		}
	case "revocation":
		if rec.Revocation != nil {
			switch rec.Revocation.Kind {
			case "scope":
				m.revokedScopes[rec.Revocation.Value] = *rec.Revocation
			case "permission":
				m.revokedPermissions[rec.Revocation.Value] = *rec.Revocation
			}
		}
	case "action":
		if rec.Action != nil && rec.Action.ID != "" {
			m.actions[rec.Action.ID] = cloneAction(rec.Action)
		}
	case "budget":
		if rec.Budget != nil && rec.Budget.TaskID != "" {
			b := *rec.Budget
			m.budgets[b.TaskID] = &b
		}
	}
	if rec.Seq > m.seq {
		m.seq = rec.Seq
	}
}

func (m *Manager) recoverLocked() error {
	now := time.Now().UTC()
	for _, id := range sortedResourceIDs(m.resources) {
		r := m.resources[id]
		if r.Responsible == "" {
			r.Responsible = m.responsibleLocked(*r)
		}
		if r.ReviewRef == "" {
			r.ReviewRef = reviewRefForResource(r.ID)
		}
		if r.State != StateReleasing {
			continue
		}
		r.State = StateUncertain
		r.StateReason = "release_outcome_unknown"
		r.LastStatus = string(StateUncertain)
		r.LastError = "process restarted while release was in progress; outcome requires review"
		r.UpdatedAt = now
		if err := m.persistResourceLocked(r); err != nil {
			return fmt.Errorf("persist recovered resource %s: %w", id, err)
		}
	}
	for _, id := range sortedActionIDs(m.actions) {
		a := m.actions[id]
		if a.Status != ActionInFlight {
			continue
		}
		a.Status = ActionUnconfirmed
		a.EndReason = "process restarted before confirmation"
		a.UpdatedAt = now
		if err := m.persistActionLocked(a); err != nil {
			return fmt.Errorf("persist recovered action %s: %w", id, err)
		}
	}
	return nil
}

func (m *Manager) appendLocked(rec Record) error {
	next := m.seq + 1
	rec.Seq = next
	if rec.Time.IsZero() {
		rec.Time = time.Now().UTC()
	}
	if err := m.store.Append(rec); err != nil {
		return err
	}
	m.seq = next
	return nil
}

func (m *Manager) persistResourceLocked(r *Resource) error {
	return m.appendLocked(Record{Event: "resource", Resource: cloneResource(r)})
}

func (m *Manager) persistActionLocked(a *Action) error {
	return m.appendLocked(Record{Event: "action", Action: cloneAction(a)})
}

func (m *Manager) persistBudgetLocked(b *BudgetSnapshot) error {
	cp := *b
	return m.appendLocked(Record{Event: "budget", Budget: &cp})
}

func (m *Manager) persistRevocationLocked(rev *Revocation) error {
	cp := *rev
	return m.appendLocked(Record{Event: "revocation", Revocation: &cp})
}

func (m *Manager) notifyLocked() {
	close(m.changed)
	m.changed = make(chan struct{})
}

func (m *Manager) responsibleLocked(r Resource) string {
	if strings.TrimSpace(r.Responsible) != "" {
		return strings.TrimSpace(r.Responsible)
	}
	if r.Owner.Valid() {
		return r.Owner.Key()
	}
	return m.defaultReviewer
}

func reviewRefForResource(id string) string {
	return "reclaim://review/resource/" + url.PathEscape(id)
}

func reviewRefForAction(id string) string {
	return "reclaim://review/action/" + url.PathEscape(id)
}

// Register adds a resource to the durable registry. Re-registering the same id
// and kind is idempotent and never resets a released/failed state.
func (m *Manager) Register(r Resource) (Resource, error) {
	r.ID = strings.TrimSpace(r.ID)
	r.Kind = Kind(strings.TrimSpace(string(r.Kind)))
	if r.ID == "" || r.Kind == "" {
		return Resource{}, ErrInvalidResource
	}
	r.Owner = Owner{Kind: strings.TrimSpace(r.Owner.Kind), ID: strings.TrimSpace(r.Owner.ID)}
	attributionReason := ""
	if !r.Owner.Valid() {
		attributionReason = "owner_missing"
	} else if m.ownerVerifier != nil && !m.ownerVerifier(r.Owner) {
		attributionReason = "owner_unresolved"
	}
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.resources[r.ID]; ok {
		if existing.Kind != r.Kind {
			return *cloneResource(existing), ErrResourceConflict
		}
		return *cloneResource(existing), nil
	}
	if r.Meta != nil {
		r.Meta = cloneMap(r.Meta)
	}
	r.State = StateActive
	r.StateReason = ""
	r.LastStatus = "registered"
	r.LastError = ""
	r.ReleaseAttempts = 0
	r.ReleaseSuccesses = 0
	r.LastTrigger = ""
	r.RegisteredAt = now
	r.UpdatedAt = now
	r.LastAttemptAt = nil
	r.ReleasedAt = nil
	r.Responsible = strings.TrimSpace(r.Responsible)
	if r.Responsible == "" {
		if r.Owner.Valid() {
			r.Responsible = r.Owner.Key()
		} else {
			r.Responsible = m.defaultReviewer
		}
	}
	if r.ReviewRef == "" {
		r.ReviewRef = reviewRefForResource(r.ID)
	}
	if attributionReason != "" {
		r.State = StateNeedsReview
		r.StateReason = attributionReason
		r.LastStatus = string(StateNeedsReview)
	}
	m.resources[r.ID] = &r
	if err := m.persistResourceLocked(&r); err != nil {
		delete(m.resources, r.ID)
		return Resource{}, fmt.Errorf("persist registered resource %s: %w", r.ID, err)
	}
	m.notifyLocked()
	return *cloneResource(&r), nil
}

// Resource returns a copy of one registered resource.
func (m *Manager) Resource(id string) (Resource, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.resources[id]
	if !ok {
		return Resource{}, false
	}
	return *cloneResource(r), true
}

// Action returns a copy of one tracked action.
func (m *Manager) Action(id string) (Action, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.actions[id]
	if !ok {
		return Action{}, false
	}
	return *cloneAction(a), true
}

// Actions returns copies of all tracked actions sorted by id.
func (m *Manager) Actions() []Action {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := sortedActionIDs(m.actions)
	out := make([]Action, 0, len(ids))
	for _, id := range ids {
		out = append(out, *cloneAction(m.actions[id]))
	}
	return out
}

// SetStatsDisplay disables/enables counter display only. Safety gates, cleanup
// and the review queue are never affected by this setting.
func (m *Manager) SetStatsDisplay(enabled bool) {
	m.mu.Lock()
	m.statsDisplay = enabled
	m.mu.Unlock()
}

// Report returns current counters (when display is enabled) and all unreleased
// review entries.
func (m *Manager) Report() Report {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := m.reviewQueueLocked()
	st := Stats{DisplayEnabled: m.statsDisplay}
	if m.statsDisplay {
		st.Total = len(m.resources)
		st.ByState = map[State]int{}
		st.ByKind = map[Kind]int{}
		for _, r := range m.resources {
			st.ByState[r.State]++
			st.ByKind[r.Kind]++
			st.ReleaseSuccesses += r.ReleaseSuccesses
		}
		st.SuppressedReleases = m.suppressedReleases
		st.BlockedActions = m.blockedActions
		st.RevokedScopes = len(m.revokedScopes)
		st.RevokedPermissions = len(m.revokedPermissions)
	}
	return Report{GeneratedAt: time.Now().UTC(), Stats: st, Unreleased: items}
}

func (m *Manager) reviewQueueLocked() []ReviewItem {
	items := make([]ReviewItem, 0)
	for _, id := range sortedResourceIDs(m.resources) {
		r := m.resources[id]
		if r.State == StateReleased {
			continue
		}
		items = append(items, m.reviewItemForResourceLocked(r))
	}
	for _, id := range sortedActionIDs(m.actions) {
		a := m.actions[id]
		if a.Status != ActionUnconfirmed {
			continue
		}
		items = append(items, m.reviewItemForActionLocked(a))
	}
	return items
}

func (m *Manager) reviewItemForResourceLocked(r *Resource) ReviewItem {
	owner := r.Owner.Key()
	if owner == "" {
		owner = "unattributed"
	}
	responsible := strings.TrimSpace(r.Responsible)
	if responsible == "" {
		responsible = m.responsibleLocked(*r)
	}
	last := strings.TrimSpace(r.LastStatus)
	if last == "" {
		last = string(r.State)
	}
	ref := r.ReviewRef
	if ref == "" {
		ref = reviewRefForResource(r.ID)
	}
	return ReviewItem{
		Ref:         ref,
		Type:        "resource",
		ID:          r.ID,
		Kind:        string(r.Kind),
		Owner:       owner,
		Responsible: responsible,
		LastStatus:  last,
		State:       string(r.State),
		Reason:      r.StateReason,
		LastError:   r.LastError,
		UpdatedAt:   r.UpdatedAt,
	}
}

func (m *Manager) reviewItemForActionLocked(a *Action) ReviewItem {
	owner := a.Owner.Key()
	if owner == "" {
		owner = "unattributed"
	}
	responsible := owner
	if owner == "unattributed" {
		responsible = m.defaultReviewer
	}
	ref := reviewRefForAction(a.ID)
	reason := "action_unconfirmed_after_restart"
	if strings.TrimSpace(a.EndReason) != "" {
		reason = a.EndReason
	}
	return ReviewItem{
		Ref:         ref,
		Type:        "action",
		ID:          a.ID,
		Owner:       owner,
		Responsible: responsible,
		LastStatus:  string(a.Status),
		State:       string(a.Status),
		Reason:      reason,
		UpdatedAt:   a.UpdatedAt,
	}
}

// ReviewQueue returns all unresolved resource and action review entries.
func (m *Manager) ReviewQueue() []ReviewItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reviewQueueLocked()
}

// Review resolves either a review ref or a bare resource/action id.
func (m *Manager) Review(refOrID string) (ReviewItem, bool) {
	refOrID = strings.TrimSpace(refOrID)
	if refOrID == "" {
		return ReviewItem{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range sortedResourceIDs(m.resources) {
		r := m.resources[id]
		if r.ID == refOrID || r.ReviewRef == refOrID || reviewRefForResource(r.ID) == refOrID {
			return m.reviewItemForResourceLocked(r), true
		}
	}
	for _, id := range sortedActionIDs(m.actions) {
		a := m.actions[id]
		if a.ID == refOrID || reviewRefForAction(a.ID) == refOrID {
			return m.reviewItemForActionLocked(a), true
		}
	}
	return ReviewItem{}, false
}

// AssignOwner resolves an unattributed resource during manual review. It never
// releases the resource itself; a later cleanup/retry performs the release.
func (m *Manager) AssignOwner(id string, owner Owner, responsible, actor string) error {
	owner.Kind = strings.TrimSpace(owner.Kind)
	owner.ID = strings.TrimSpace(owner.ID)
	if !owner.Valid() {
		return fmt.Errorf("%w: owner requires kind and id", ErrInvalidResource)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.resources[id]
	if !ok {
		return ErrResourceNotFound
	}
	if r.State == StateReleased || r.State == StateReleasing {
		return fmt.Errorf("%w: resource %s is already %s", ErrResourceConflict, id, r.State)
	}
	r.Owner = owner
	if strings.TrimSpace(responsible) != "" {
		r.Responsible = strings.TrimSpace(responsible)
	} else {
		r.Responsible = owner.Key()
	}
	if r.State == StateNeedsReview && (r.StateReason == "owner_missing" || r.StateReason == "owner_unresolved") {
		r.State = StateActive
		r.StateReason = "owner_assigned"
		r.LastStatus = "owner_assigned"
	}
	if actor != "" {
		r.StateReason += ";reviewed_by=" + actor
	}
	r.UpdatedAt = time.Now().UTC()
	if err := m.persistResourceLocked(r); err != nil {
		return fmt.Errorf("persist owner assignment %s: %w", id, err)
	}
	m.notifyLocked()
	return nil
}

// ResolveUncertainRelease records the manual review outcome for a release that
// was interrupted by a process restart. It never invokes the releaser.
func (m *Manager) ResolveUncertainRelease(id string, released bool, reviewer, note string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.resources[id]
	if !ok {
		return ErrResourceNotFound
	}
	if r.State != StateUncertain {
		return fmt.Errorf("%w: resource %s is %s, not %s", ErrResourceConflict, id, r.State, StateUncertain)
	}
	now := time.Now().UTC()
	if released {
		r.State = StateReleased
		r.StateReason = ""
		r.LastStatus = string(StateReleased)
		r.LastError = ""
		r.ReleaseSuccesses = 1
		r.ReleasedAt = &now
	} else {
		r.State = StateReleaseFailed
		r.StateReason = "manual_retry_required"
		r.LastStatus = string(StateReleaseFailed)
		r.LastError = strings.TrimSpace(note)
	}
	if reviewer != "" {
		if strings.TrimSpace(note) != "" {
			r.StateReason += ";reviewed_by=" + reviewer + ":" + strings.TrimSpace(note)
		} else {
			r.StateReason += ";reviewed_by=" + reviewer
		}
	}
	r.UpdatedAt = now
	if err := m.persistResourceLocked(r); err != nil {
		return fmt.Errorf("persist uncertain release resolution %s: %w", id, err)
	}
	m.notifyLocked()
	return nil
}

// ---------------- revocation gate ----------------

// RevokeScope durably revokes a scope value. New actions carrying that scope
// are denied immediately; the revocation survives restart.
func (m *Manager) RevokeScope(scope, reason string) error {
	return m.Revoke(Revocation{Kind: "scope", Value: scope, Reason: reason})
}

// RevokePermission durably revokes a permission value.
func (m *Manager) RevokePermission(permission, reason string) error {
	return m.Revoke(Revocation{Kind: "permission", Value: permission, Reason: reason})
}

// Revoke durably adds one scope or permission revocation. Existing revocations
// are idempotent. The in-memory gate is updated before persistence, so a journal
// write failure fails closed within this process and returns the write error.
func (m *Manager) Revoke(rev Revocation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, err := m.revokeLocked(rev.Kind, rev.Value, rev.Reason)
	return err
}

func (m *Manager) revokeLocked(kind, value, reason string) (Revocation, bool, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	value = strings.TrimSpace(value)
	if value == "" || (kind != "scope" && kind != "permission") {
		return Revocation{}, false, ErrInvalidRevocation
	}
	var mp map[string]Revocation
	if kind == "scope" {
		mp = m.revokedScopes
	} else {
		mp = m.revokedPermissions
	}
	if existing, ok := mp[value]; ok {
		return existing, true, nil
	}
	rev := Revocation{Kind: kind, Value: value, Reason: strings.TrimSpace(reason), RevokedAt: time.Now().UTC()}
	mp[value] = rev
	if err := m.persistRevocationLocked(&rev); err != nil {
		return rev, false, fmt.Errorf("persist revocation %s %q: %w", kind, value, err)
	}
	return rev, false, nil
}

// Revocations returns all durable revoked scopes/permissions sorted.
func (m *Manager) Revocations() []Revocation {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Revocation, 0, len(m.revokedScopes)+len(m.revokedPermissions))
	for _, v := range m.revokedScopes {
		out = append(out, v)
	}
	for _, v := range m.revokedPermissions {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Value < out[j].Value
	})
	return out
}

// ---------------- budget state ----------------

// CheckpointBudget persists the latest budget snapshot for a task. On restart
// the spent counters and fail-closed flags are restored instead of reset to 0.
func (m *Manager) CheckpointBudget(s BudgetSnapshot) error {
	s.TaskID = strings.TrimSpace(s.TaskID)
	if s.TaskID == "" {
		return ErrInvalidBudgetSnapshot
	}
	s.UpdatedAt = time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := s
	m.budgets[s.TaskID] = &cp
	if err := m.persistBudgetLocked(&cp); err != nil {
		// Keep the in-memory snapshot: budget fail-closed beats durability here.
		return fmt.Errorf("persist budget snapshot %s: %w", s.TaskID, err)
	}
	return nil
}

// Budget returns the durable snapshot for taskID.
func (m *Manager) Budget(taskID string) (BudgetSnapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.budgets[strings.TrimSpace(taskID)]
	if !ok {
		return BudgetSnapshot{}, false
	}
	return *b, true
}

// CheckBudget reports whether budget state permits dispatch for taskID. A
// restricted but unknown state is denied, never treated as unlimited.
func (m *Manager) CheckBudget(taskID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checkBudgetLocked(strings.TrimSpace(taskID))
}

func (m *Manager) checkBudgetLocked(taskID string) error {
	if taskID == "" {
		return nil
	}
	b, ok := m.budgets[taskID]
	if !ok || !b.Restricted {
		return nil
	}
	if !b.Known {
		return fmt.Errorf("%w: task %s", ErrBudgetUnknown, taskID)
	}
	if b.Halted {
		return fmt.Errorf("%w: task %s %s", ErrBudgetHalted, taskID, b.HaltReason)
	}
	if b.Blocked {
		return fmt.Errorf("%w: task %s %s", ErrBudgetBlocked, taskID, b.BlockReason)
	}
	return nil
}

// ---------------- in-flight actions ----------------

// BeginAction checks the revocation, drain and budget gates and durably records
// a new in-flight action. Denied actions never enter the in-flight set.
func (m *Manager) BeginAction(a Action) error {
	a.ID = strings.TrimSpace(a.ID)
	if a.ID == "" {
		return ErrInvalidAction
	}
	a.Owner = Owner{Kind: strings.TrimSpace(a.Owner.Kind), ID: strings.TrimSpace(a.Owner.ID)}
	now := time.Now().UTC()
	if a.StartedAt.IsZero() {
		a.StartedAt = now
	}
	a.Status = ActionInFlight
	a.EndedAt = nil
	a.EndReason = ""
	a.UpdatedAt = now
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.actions[a.ID]; ok {
		return fmt.Errorf("%w: %s", ErrActionExists, a.ID)
	}
	if err := m.checkGateLocked(a); err != nil {
		m.blockedActions++
		return err
	}
	m.actions[a.ID] = cloneAction(&a)
	if err := m.persistActionLocked(&a); err != nil {
		delete(m.actions, a.ID)
		return fmt.Errorf("persist action start %s: %w", a.ID, err)
	}
	m.notifyLocked()
	return nil
}

func actionBudgetID(a Action) string {
	if id := strings.TrimSpace(a.BudgetID); id != "" {
		return id
	}
	if strings.EqualFold(strings.TrimSpace(a.Owner.Kind), "task") {
		return strings.TrimSpace(a.Owner.ID)
	}
	return ""
}

func (m *Manager) checkGateLocked(a Action) error {
	if m.drainingGlobal > 0 {
		return fmt.Errorf("%w: all owners", ErrActionDraining)
	}
	if a.Owner.Valid() {
		if n := m.draining[a.Owner.Key()]; n > 0 {
			return fmt.Errorf("%w: %s", ErrActionDraining, a.Owner.Key())
		}
	}
	if scope := strings.TrimSpace(a.Scope); scope != "" {
		if rev, ok := m.revokedScopes[scope]; ok {
			return fmt.Errorf("%w: %s (%s)", ErrRevokedScope, scope, rev.Reason)
		}
		if rev, ok := m.revokedScopes["*"]; ok {
			return fmt.Errorf("%w: * (%s)", ErrRevokedScope, rev.Reason)
		}
	}
	if perm := strings.TrimSpace(a.Permission); perm != "" {
		if rev, ok := m.revokedPermissions[perm]; ok {
			return fmt.Errorf("%w: %s (%s)", ErrRevokedPermission, perm, rev.Reason)
		}
		if rev, ok := m.revokedPermissions["*"]; ok {
			return fmt.Errorf("%w: * (%s)", ErrRevokedPermission, rev.Reason)
		}
	}
	if err := m.checkBudgetLocked(actionBudgetID(a)); err != nil {
		return err
	}
	return nil
}

// EndAction confirms that a previously dispatched in-flight action ended. It is
// idempotent for terminal actions and refuses to fabricate confirmation for an
// action whose outcome was lost in a restart (use ResolveAction after review).
func (m *Manager) EndAction(id string, status ActionStatus, reason string) error {
	if status != ActionCompleted && status != ActionFailed {
		return fmt.Errorf("%w: terminal status required", ErrInvalidAction)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.actions[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrActionNotFound, id)
	}
	if a.Status == ActionUnconfirmed {
		return fmt.Errorf("%w: action %s is unconfirmed; review and ResolveAction first", ErrActionAlreadyEnded, id)
	}
	if a.Status != ActionInFlight {
		return nil
	}
	now := time.Now().UTC()
	a.Status = status
	a.EndedAt = &now
	a.EndReason = reason
	a.UpdatedAt = now
	if err := m.persistActionLocked(a); err != nil {
		// Keep the terminal state in memory so waiters are released; restart will
		// conservatively mark it unconfirmed if the write was lost.
		m.notifyLocked()
		return fmt.Errorf("persist action end %s: %w", id, err)
	}
	m.notifyLocked()
	return nil
}

// ResolveAction records an explicit manual confirmation for an action left
// unconfirmed by a restart.
func (m *Manager) ResolveAction(id string, status ActionStatus, reason string) error {
	if status != ActionCompleted && status != ActionFailed {
		return fmt.Errorf("%w: terminal status required", ErrInvalidAction)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.actions[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrActionNotFound, id)
	}
	if a.Status != ActionUnconfirmed {
		return fmt.Errorf("%w: action %s is %s", ErrActionAlreadyEnded, id, a.Status)
	}
	now := time.Now().UTC()
	a.Status = status
	a.EndedAt = &now
	a.EndReason = strings.TrimSpace(reason)
	a.UpdatedAt = now
	if err := m.persistActionLocked(a); err != nil {
		return fmt.Errorf("persist action resolution %s: %w", id, err)
	}
	m.notifyLocked()
	return nil
}

// ---------------- clone/sort helpers ----------------

func cloneMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneResource(in *Resource) *Resource {
	if in == nil {
		return nil
	}
	out := *in
	out.Meta = cloneMap(in.Meta)
	if in.LastAttemptAt != nil {
		t := *in.LastAttemptAt
		out.LastAttemptAt = &t
	}
	if in.ReleasedAt != nil {
		t := *in.ReleasedAt
		out.ReleasedAt = &t
	}
	return &out
}

func cloneAction(in *Action) *Action {
	if in == nil {
		return nil
	}
	out := *in
	if in.ResourceIDs != nil {
		out.ResourceIDs = append([]string(nil), in.ResourceIDs...)
	}
	if in.EndedAt != nil {
		t := *in.EndedAt
		out.EndedAt = &t
	}
	return &out
}

func sortedResourceIDs(m map[string]*Resource) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedActionIDs(m map[string]*Action) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
