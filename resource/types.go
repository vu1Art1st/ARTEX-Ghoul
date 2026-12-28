// Package resource implements deterministic, durable resource lifecycle cleanup,
// scope/permission revocation gates, in-flight action confirmation and budget
// state recovery for long-running Ghoul tasks.
//
// The package is intentionally free of network, container and LLM dependencies:
// callers register concrete resources together with per-kind releasers, and the
// manager guarantees the lifecycle invariants (at most one successful release per
// known resource, no blind deletion of unattributed resources, explicit review
// entries for every unreleased item, fail-closed revocation and budget gates).
package resource

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Kind identifies a class of runtime resource owned by a task or session.
type Kind string

const (
	KindLock           Kind = "lock"
	KindExecSlot       Kind = "exec_slot"
	KindSandboxSession Kind = "sandbox_session"
	KindProxy          Kind = "proxy"
	KindBackgroundTask Kind = "background_task"
)

// State is the durable lifecycle state of one resource.
type State string

const (
	StateActive        State = "active"
	StateReleasing     State = "releasing"
	StateReleased      State = "released"
	StateReleaseFailed State = "release_failed"
	// StateUncertain means a release was started before a crash/restart and its
	// external outcome is unknown. It is never retried automatically because the
	// previous process may already have released the resource successfully.
	StateUncertain State = "release_uncertain"
	// StateNeedsReview marks a resource whose owner is missing or no longer
	// resolvable. It is listed for manual review and never released blindly.
	StateNeedsReview State = "needs_review"
)

// Trigger identifies why a cleanup pass runs.
type Trigger string

const (
	TriggerNormalExit       Trigger = "normal_exit"
	TriggerUserCancel       Trigger = "user_cancel"
	TriggerTaskTimeout      Trigger = "task_timeout"
	TriggerProcessRestart   Trigger = "process_restart"
	TriggerDuplicateCleanup Trigger = "duplicate_cleanup"
)

// Owner is the stable attribution of a resource. Both fields must be set for
// the owner to be considered known.
type Owner struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Valid reports whether the owner has both a kind and an id.
func (o Owner) Valid() bool {
	return strings.TrimSpace(o.Kind) != "" && strings.TrimSpace(o.ID) != ""
}

// Key returns the canonical "kind:id" identity, or "" when invalid.
func (o Owner) Key() string {
	if !o.Valid() {
		return ""
	}
	return strings.TrimSpace(o.Kind) + ":" + strings.TrimSpace(o.ID)
}

// Resource is one registered runtime resource and its durable cleanup state.
type Resource struct {
	ID               string            `json:"id"`
	Kind             Kind              `json:"kind"`
	Owner            Owner             `json:"owner"`
	Name             string            `json:"name,omitempty"`
	Meta             map[string]string `json:"meta,omitempty"`
	State            State             `json:"state"`
	StateReason      string            `json:"state_reason,omitempty"`
	LastStatus       string            `json:"last_status"`
	LastError        string            `json:"last_error,omitempty"`
	Responsible      string            `json:"responsible"`
	ReviewRef        string            `json:"review_ref"`
	ReleaseAttempts  int               `json:"release_attempts"`
	ReleaseSuccesses int               `json:"release_successes"`
	LastTrigger      Trigger           `json:"last_trigger,omitempty"`
	RegisteredAt     time.Time         `json:"registered_at"`
	LastAttemptAt    *time.Time        `json:"last_attempt_at,omitempty"`
	ReleasedAt       *time.Time        `json:"released_at,omitempty"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

// Releaser performs the concrete idempotent release for one kind of resource.
// Returning nil confirms the external release succeeded; returning an error
// records a release_failed state with a review entry.
type Releaser func(context.Context, Resource) error

// Action statuses tracked by the revocation gate.
type ActionStatus string

const (
	ActionInFlight    ActionStatus = "in_flight"
	ActionCompleted   ActionStatus = "completed"
	ActionFailed      ActionStatus = "failed"
	ActionUnconfirmed ActionStatus = "unconfirmed"
)

// Action is one dispatched action tracked by the gate. An action is considered
// confirmed finished only after EndAction records a terminal status.
type Action struct {
	ID          string       `json:"id"`
	Owner       Owner        `json:"owner"`
	Scope       string       `json:"scope,omitempty"`
	Permission  string       `json:"permission,omitempty"`
	BudgetID    string       `json:"budget_id,omitempty"`
	ResourceIDs []string     `json:"resource_ids,omitempty"`
	Description string       `json:"description,omitempty"`
	Status      ActionStatus `json:"status"`
	StartedAt   time.Time    `json:"started_at"`
	EndedAt     *time.Time   `json:"ended_at,omitempty"`
	EndReason   string       `json:"end_reason,omitempty"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// Spend mirrors the budget ledger's token/turn/cost counters.
type Spend struct {
	Tokens     int64 `json:"tokens"`
	Turns      int64 `json:"turns"`
	CostMicros int64 `json:"cost_micros"`
}

// BudgetSnapshot is the durable budget state for one task. A restricted but
// unknown state always fail-closes: it is never treated as unlimited.
type BudgetSnapshot struct {
	TaskID      string    `json:"task_id"`
	Spent       Spend     `json:"spent"`
	Restricted  bool      `json:"restricted"`
	Known       bool      `json:"known"`
	Halted      bool      `json:"halted"`
	HaltReason  string    `json:"halt_reason,omitempty"`
	Blocked     bool      `json:"blocked"`
	BlockReason string    `json:"block_reason,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Revocation records a revoked scope or permission value.
type Revocation struct {
	Kind      string    `json:"kind"` // scope | permission
	Value     string    `json:"value"`
	Reason    string    `json:"reason,omitempty"`
	RevokedAt time.Time `json:"revoked_at"`
}

// Filter selects resources and actions for one cleanup pass. Nil/zero fields
// match everything.
type Filter struct {
	Owner *Owner   `json:"owner,omitempty"`
	IDs   []string `json:"ids,omitempty"`
	Kinds []Kind   `json:"kinds,omitempty"`
}

// CleanupRequest describes one cleanup/revocation pass.
type CleanupRequest struct {
	Trigger           Trigger  `json:"trigger"`
	Filter            Filter   `json:"filter"`
	ActionIDs         []string `json:"action_ids,omitempty"`
	RevokeScopes      []string `json:"revoke_scopes,omitempty"`
	RevokePermissions []string `json:"revoke_permissions,omitempty"`
	RevokeReason      string   `json:"revoke_reason,omitempty"`
	RetryFailed       bool     `json:"retry_failed,omitempty"`
	Actor             string   `json:"actor,omitempty"`
}

// ReleaseOutcome reports what happened for one resource in a release request.
type ReleaseOutcome struct {
	ResourceID      string `json:"resource_id"`
	State           State  `json:"state"`
	ReleasedNow     bool   `json:"released_now"`
	AlreadyReleased bool   `json:"already_released"`
	InProgress      bool   `json:"in_progress"`
	Skipped         bool   `json:"skipped"`
	SkipReason      string `json:"skip_reason,omitempty"`
	Error           string `json:"error,omitempty"`
}

// CleanupResult summarizes one pass. Unreleased always contains every current
// review item so callers can inspect failures, uncertain releases and orphans.
type CleanupResult struct {
	Trigger            Trigger      `json:"trigger"`
	StartedAt          time.Time    `json:"started_at"`
	FinishedAt         time.Time    `json:"finished_at"`
	Released           []string     `json:"released,omitempty"`
	AlreadyReleased    []string     `json:"already_released,omitempty"`
	SkippedInProgress  []string     `json:"skipped_in_progress,omitempty"`
	Failed             []string     `json:"failed,omitempty"`
	NeedsReview        []string     `json:"needs_review,omitempty"`
	RevokedScopes      []string     `json:"revoked_scopes,omitempty"`
	RevokedPermissions []string     `json:"revoked_permissions,omitempty"`
	PendingActions     []ReviewItem `json:"pending_actions,omitempty"`
	Unreleased         []ReviewItem `json:"unreleased,omitempty"`
}

// ReviewItem is an explicit, resolvable entry for anything not recycled. It
// always names an owner/responsible operator, the last status and a review ref.
type ReviewItem struct {
	Ref         string    `json:"ref"`
	Type        string    `json:"type"` // resource | action
	ID          string    `json:"id"`
	Kind        string    `json:"kind,omitempty"`
	Owner       string    `json:"owner"`
	Responsible string    `json:"responsible"`
	LastStatus  string    `json:"last_status"`
	State       string    `json:"state,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Stats is the display-oriented summary. Disabling display never changes gates.
type Stats struct {
	DisplayEnabled     bool          `json:"display_enabled"`
	Total              int           `json:"total"`
	ByState            map[State]int `json:"by_state,omitempty"`
	ByKind             map[Kind]int  `json:"by_kind,omitempty"`
	ReleaseSuccesses   int           `json:"release_successes"`
	SuppressedReleases int64         `json:"suppressed_releases"`
	BlockedActions     int64         `json:"blocked_actions"`
	RevokedScopes      int           `json:"revoked_scopes"`
	RevokedPermissions int           `json:"revoked_permissions"`
}

// Options configures a Manager.
type Options struct {
	// Path is the durable append-only journal path. When Store is nil and Path is
	// empty, an in-memory store is used (useful for single-process tests only).
	Path string
	// Store overrides Path when non-nil.
	Store Store
	// Releasers maps resource kinds to their external release functions.
	Releasers map[Kind]Releaser
	// OwnerVerifier optionally confirms that an owner still exists. A false
	// result moves the resource to needs_review instead of releasing it.
	OwnerVerifier func(Owner) bool
	// DefaultReviewer is the responsible operator recorded on unattributed or
	// failed items when no more specific owner is available.
	DefaultReviewer string
}

var (
	ErrResourceNotFound      = errors.New("resource: resource not found")
	ErrResourceConflict      = errors.New("resource: resource id already exists with another kind")
	ErrInvalidResource       = errors.New("resource: resource requires id and kind")
	ErrActionExists          = errors.New("resource: action id already exists")
	ErrActionNotFound        = errors.New("resource: action not found")
	ErrActionAlreadyEnded    = errors.New("resource: action already ended")
	ErrInvalidAction         = errors.New("resource: action requires id")
	ErrRevokedScope          = errors.New("resource: scope authorization revoked")
	ErrRevokedPermission     = errors.New("resource: permission authorization revoked")
	ErrActionDraining        = errors.New("resource: owner is being cleaned up")
	ErrBudgetUnknown         = errors.New("resource: restricted budget state unknown")
	ErrBudgetHalted          = errors.New("resource: budget halted")
	ErrBudgetBlocked         = errors.New("resource: budget blocks dispatch")
	ErrReleaseFailed         = errors.New("resource: release failed")
	ErrInflightPending       = errors.New("resource: in-flight actions not confirmed finished")
	ErrInvalidRevocation     = errors.New("resource: revocation requires a non-empty value")
	ErrInvalidBudgetSnapshot = errors.New("resource: budget snapshot requires task id")
)
