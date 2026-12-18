package domain

import "time"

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

// QueueItem represents a single PR tracked by the merge queue.
type QueueItem struct {
	ID                 int64      `json:"id"`
	RepoFullName       string     `json:"repo_full_name"`
	PRNumber           int        `json:"pr_number"`
	BaseBranch         string     `json:"base_branch"`
	HeadBranch         string     `json:"head_branch"`
	HeadSHA            string     `json:"head_sha"`
	BaseSHA            string     `json:"base_sha"`
	BotUpdatedSHA      string     `json:"-"`
	Title              string     `json:"title"`
	Author             string     `json:"author"`
	HTMLURL            string     `json:"html_url"`
	State              QueueState `json:"state"`
	PriorityWeight     int        `json:"priority_weight"`
	PriorityLabel      string     `json:"priority_label"`
	DependsOn          []int      `json:"depends_on"`
	AuthorPushCount    int        `json:"author_push_count"`
	ConflictCheckCount int        `json:"conflict_check_count"`
	LastError          string     `json:"last_error"`
	LastCISummary      string     `json:"last_ci_summary"`
	LastCIURL          string     `json:"last_ci_url"`
	EnqueuedAt         time.Time  `json:"enqueued_at"`
	StateEnteredAt     time.Time  `json:"state_entered_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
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
