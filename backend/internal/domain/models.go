package domain

import (
	"strings"
	"time"
)

// QueueState represents a PR's lifecycle stage inside the merge queue.
type QueueState string

const (
	StateQueued       QueueState = "QUEUED"
	StateWaitingDep   QueueState = "WAITING_DEP"
	StateCheckingHead QueueState = "CHECKING_HEAD"
	StateUpdating     QueueState = "UPDATING"
	StateAutoResolve  QueueState = "AUTO_RESOLVE"
	StateWaitingCI    QueueState = "WAITING_CI"
	StateMerging      QueueState = "MERGING"
	StateMerged       QueueState = "MERGED"
	StateEjected      QueueState = "EJECTED"
	StateRemoved      QueueState = "REMOVED"
)

// IsActive returns true when the PR currently holds the repository's active head slot.
func (s QueueState) IsActive() bool {
	switch s {
	case StateCheckingHead, StateUpdating, StateAutoResolve, StateWaitingCI, StateMerging:
		return true
	default:
		return false
	}
}

// IsOpen returns true when the PR is still participating in the queue (waiting or active).
func (s QueueState) IsOpen() bool {
	switch s {
	case StateQueued, StateWaitingDep, StateCheckingHead, StateUpdating, StateAutoResolve, StateWaitingCI, StateMerging:
		return true
	default:
		return false
	}
}

// IsTerminal returns true when the PR has left the queue permanently.
func (s QueueState) IsTerminal() bool {
	return !s.IsOpen()
}

// EjectCategory classifies why a PR was ejected from the merge queue.
type EjectCategory string

const (
	EjectCIFailed      EjectCategory = "ci_failed"
	EjectConflict      EjectCategory = "conflict"
	EjectCITimeout     EjectCategory = "ci_timeout"
	EjectCIMissing     EjectCategory = "ci_missing"
	EjectActivePush    EjectCategory = "active_push"
	EjectManual        EjectCategory = "manual"
	EjectUpdateFailed  EjectCategory = "update_failed"
	EjectMergeRejected EjectCategory = "merge_rejected"
	EjectOther         EjectCategory = "other"
)

// ClassifyEjectReason infers a structured EjectCategory from a free-text ejection reason.
func ClassifyEjectReason(reason string) EjectCategory {
	r := strings.ToLower(strings.TrimSpace(reason))
	if r == "" {
		return EjectOther
	}
	switch {
	case strings.Contains(r, "manually ejected"):
		return EjectManual
	case strings.Contains(r, "conflict") || strings.Contains(r, "unmergeable"):
		return EjectConflict
	case strings.Contains(r, "timed out"):
		return EjectCITimeout
	case strings.Contains(r, "did not appear") || strings.Contains(r, "no ci checks"):
		return EjectCIMissing
	case strings.Contains(r, "new commit") && strings.Contains(r, "active"):
		return EjectActivePush
	case strings.Contains(r, "failed to update branch"):
		return EjectUpdateFailed
	case strings.Contains(r, "merge rejected"):
		return EjectMergeRejected
	case strings.Contains(r, "failed") || strings.Contains(r, "concluded with") || strings.Contains(r, "check"):
		return EjectCIFailed
	default:
		return EjectOther
	}
}

// QueueItem represents a single PR tracked by the merge queue.
type QueueItem struct {
	ID                 int64         `json:"id"`
	RepoFullName       string        `json:"repo_full_name"`
	PRNumber           int           `json:"pr_number"`
	BaseBranch         string        `json:"base_branch"`
	HeadBranch         string        `json:"head_branch"`
	HeadSHA            string        `json:"head_sha"`
	BaseSHA            string        `json:"base_sha"`
	BotUpdatedSHA      string        `json:"-"`
	Title              string        `json:"title"`
	Author             string        `json:"author"`
	HTMLURL            string        `json:"html_url"`
	State              QueueState    `json:"state"`
	PriorityWeight     int           `json:"priority_weight"`
	PriorityLabel      string        `json:"priority_label"`
	DependsOn          []int         `json:"depends_on"`
	AuthorPushCount    int           `json:"author_push_count"`
	ConflictCheckCount int           `json:"conflict_check_count"`
	BranchUpdateCount  int           `json:"branch_update_count"`
	EjectCategory      EjectCategory `json:"eject_category,omitempty"`
	MergedByQueue      bool          `json:"merged_by_queue"`
	LastError          string        `json:"last_error"`
	LastCISummary      string        `json:"last_ci_summary"`
	LastCIURL          string        `json:"last_ci_url"`
	EnqueuedAt         time.Time     `json:"enqueued_at"`
	PromotedAt         time.Time     `json:"promoted_at,omitempty"`
	CIStartedAt        time.Time     `json:"ci_started_at,omitempty"`
	CompletedAt        time.Time     `json:"completed_at,omitempty"`
	StateEnteredAt     time.Time     `json:"state_entered_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

// LeadTimeSec returns total elapsed seconds from enqueue to completion when available.
func (it QueueItem) LeadTimeSec() *int {
	if it.CompletedAt.IsZero() || it.EnqueuedAt.IsZero() || it.CompletedAt.Before(it.EnqueuedAt) {
		return nil
	}
	v := int(it.CompletedAt.Sub(it.EnqueuedAt).Seconds())
	return &v
}

// WaitTimeSec returns elapsed seconds spent waiting in queue before becoming active head.
func (it QueueItem) WaitTimeSec() *int {
	if it.PromotedAt.IsZero() || it.EnqueuedAt.IsZero() || it.PromotedAt.Before(it.EnqueuedAt) {
		return nil
	}
	v := int(it.PromotedAt.Sub(it.EnqueuedAt).Seconds())
	return &v
}

// CITimeSec returns elapsed seconds spent in CI verification through completion.
func (it QueueItem) CITimeSec() *int {
	if it.CompletedAt.IsZero() || it.CIStartedAt.IsZero() || it.CompletedAt.Before(it.CIStartedAt) {
		return nil
	}
	v := int(it.CompletedAt.Sub(it.CIStartedAt).Seconds())
	return &v
}

// WebhookDelivery records a single received Gitea webhook delivery outcome.
type WebhookDelivery struct {
	ID           int64     `json:"id"`
	Event        string    `json:"event"`
	EventType    string    `json:"event_type"`
	Action       string    `json:"action"`
	RepoFullName string    `json:"repo_full_name"`
	Outcome      string    `json:"outcome"`
	Message      string    `json:"message"`
	CreatedAt    time.Time `json:"created_at"`
}

// WebhookStats aggregates webhook delivery health over a rolling window.
type WebhookStats struct {
	Received       int
	Accepted       int
	Ignored        int
	InvalidSig     int
	Failed         int
	LastReceivedAt *time.Time
	LastEvent      string
	LastRepo       string
	LastOutcome    string
}

// RepoKindCount stores an event count grouped by (repo_full_name, kind).
type RepoKindCount struct {
	RepoFullName string
	Kind         string
	Count        int
}

// AuditEvent captures an immutable state transition or operational event.
type AuditEvent struct {
	ID           int64     `json:"id"`
	RepoFullName string    `json:"repo_full_name"`
	PRNumber     int       `json:"pr_number"`
	Kind         string    `json:"kind"`
	FromState    string    `json:"from_state"`
	ToState      string    `json:"to_state"`
	HeadSHA      string    `json:"head_sha"`
	Message      string    `json:"message"`
	DetailsJSON  string    `json:"details_json"`
	CreatedAt    time.Time `json:"created_at"`
}

// KnownRepo stores discovered repository metadata for fast diagnostics and scheduling.
type KnownRepo struct {
	FullName          string    `json:"full_name"`
	DefaultBranch     string    `json:"default_branch"`
	DefaultMergeStyle string    `json:"default_merge_style"`
	HTMLURL           string    `json:"html_url"`
	LastSeenAt        time.Time `json:"last_seen_at"`
}

// PriorityLess defines deterministic queue ordering:
// lower PriorityWeight first, then earlier EnqueuedAt, then lower PRNumber.
func PriorityLess(a, b QueueItem) bool {
	if a.PriorityWeight != b.PriorityWeight {
		return a.PriorityWeight < b.PriorityWeight
	}
	if !a.EnqueuedAt.Equal(b.EnqueuedAt) {
		return a.EnqueuedAt.Before(b.EnqueuedAt)
	}
	return a.PRNumber < b.PRNumber
}
