package domain

import (
	"strings"
	"time"
)

// QueueState represents a PR's lifecycle stage inside the merge queue.
type QueueState string

// Queue lifecycle states for a pull request in the merge queue.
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

// BatchState represents the lifecycle stage of a speculative merge batch.
type BatchState string

// Lifecycle states for a speculative merge batch.
const (
	BatchBuilding  BatchState = "BUILDING"
	BatchWaitingCI BatchState = "WAITING_CI"
	BatchMerging   BatchState = "MERGING"
	BatchMerged    BatchState = "MERGED"
	BatchFallback  BatchState = "FALLBACK"
	BatchAborted   BatchState = "ABORTED"
)

// IsActive returns true while a batch holds the repository branch slot.
func (s BatchState) IsActive() bool {
	switch s {
	case BatchBuilding, BatchWaitingCI, BatchMerging:
		return true
	default:
		return false
	}
}

// IsTerminal returns true when a batch has finished.
func (s BatchState) IsTerminal() bool {
	return !s.IsActive()
}

// QueueBatch tracks a group of PRs tested together on an ephemeral batch PR.
type QueueBatch struct {
	ID                   string            `json:"id"`
	RepoFullName         string            `json:"repo_full_name"`
	BaseBranch           string            `json:"base_branch"`
	Lane                 string            `json:"lane,omitempty"`
	BaseSHA              string            `json:"base_sha"`
	ParentBatchID        string            `json:"parent_batch_id,omitempty"`
	TrainPosition        int               `json:"train_position,omitempty"`
	InitialTrainPosition int               `json:"initial_train_position,omitempty"`
	CandidateKind        CandidateKind     `json:"candidate_kind,omitempty"`
	BisectParentID       string            `json:"bisect_parent_id,omitempty"`
	BisectSide           string            `json:"bisect_side,omitempty"`
	BisectDepth          int               `json:"bisect_depth,omitempty"`
	BatchBranch          string            `json:"batch_branch"`
	BatchPRNumber        int               `json:"batch_pr_number"`
	BatchPRURL           string            `json:"batch_pr_url,omitempty"`
	BatchHeadSHA         string            `json:"batch_head_sha"`
	State                BatchState        `json:"state"`
	MemberPRs            []int             `json:"member_prs"`
	MemberCommits        map[int]string    `json:"member_commits,omitempty"`
	LastError            string            `json:"last_error,omitempty"`
	LastErrorKey         string            `json:"last_error_key,omitempty"`
	LastErrorParams      map[string]string `json:"last_error_params,omitempty"`
	LastCISummary        string            `json:"last_ci_summary,omitempty"`
	LastCISummaryKey     string            `json:"last_ci_summary_key,omitempty"`
	LastCISummaryParams  map[string]string `json:"last_ci_summary_params,omitempty"`
	LastCIURL            string            `json:"last_ci_url,omitempty"`
	CIObservation        CIObservation     `json:"-"`
	CreatedAt            time.Time         `json:"created_at"`
	StateEnteredAt       time.Time         `json:"state_entered_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
	CompletedAt          time.Time         `json:"completed_at,omitempty"`
}

// EjectCategory classifies why a PR was ejected from the merge queue.
type EjectCategory string

// Structured categories describing why a PR was ejected from the queue.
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
	ID                  string            `json:"id"`
	RepoFullName        string            `json:"repo_full_name"`
	PRNumber            int               `json:"pr_number"`
	BaseBranch          string            `json:"base_branch"`
	Lane                string            `json:"lane,omitempty"`
	HeadBranch          string            `json:"head_branch"`
	HeadSHA             string            `json:"head_sha"`
	BaseSHA             string            `json:"base_sha"`
	BotUpdatedSHA       string            `json:"-"`
	MergeAttemptMethod  string            `json:"-"`
	Title               string            `json:"title"`
	Author              string            `json:"author"`
	HTMLURL             string            `json:"html_url"`
	State               QueueState        `json:"state"`
	PriorityWeight      int               `json:"priority_weight"`
	PriorityLabel       string            `json:"priority_label"`
	DependsOn           []int             `json:"depends_on"`
	AuthorPushCount     int               `json:"author_push_count"`
	ConflictCheckCount  int               `json:"conflict_check_count"`
	AutoResolveCount    int               `json:"auto_resolve_count,omitempty"`
	BranchUpdateCount   int               `json:"branch_update_count"`
	BatchID             string            `json:"batch_id,omitempty"`
	ForceSerial         bool              `json:"force_serial,omitempty"`
	EjectCategory       EjectCategory     `json:"eject_category,omitempty"`
	MergedByQueue       bool              `json:"merged_by_queue"`
	LastError           string            `json:"last_error"`
	LastErrorKey        string            `json:"last_error_key,omitempty"`
	LastErrorParams     map[string]string `json:"last_error_params,omitempty"`
	LastCISummary       string            `json:"last_ci_summary"`
	LastCISummaryKey    string            `json:"last_ci_summary_key,omitempty"`
	LastCISummaryParams map[string]string `json:"last_ci_summary_params,omitempty"`
	LastCIURL           string            `json:"last_ci_url"`
	CIObservation       CIObservation     `json:"-"`
	EnqueuedAt          time.Time         `json:"enqueued_at"`
	PromotedAt          time.Time         `json:"promoted_at,omitempty"`
	CIStartedAt         time.Time         `json:"ci_started_at,omitempty"`
	CompletedAt         time.Time         `json:"completed_at,omitempty"`
	StateEnteredAt      time.Time         `json:"state_entered_at"`
	UpdatedAt           time.Time         `json:"updated_at"`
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
	ID           int64      `json:"id"`
	DeliveryID   string     `json:"delivery_id,omitempty"`
	Event        string     `json:"event"`
	EventType    string     `json:"event_type"`
	Action       string     `json:"action"`
	RepoFullName string     `json:"repo_full_name"`
	Outcome      string     `json:"outcome"`
	HTTPStatus   int        `json:"http_status,omitempty"`
	DurationMS   int64      `json:"duration_ms,omitempty"`
	Message      string     `json:"message"`
	PayloadJSON  string     `json:"payload_json,omitempty"`
	ReplayedAt   *time.Time `json:"replayed_at,omitempty"`
	ReplayedBy   string     `json:"replayed_by,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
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

// AuditEvent captures an immutable queue state transition event.
type AuditEvent struct {
	ID            string            `json:"id"`
	RepoFullName  string            `json:"repo_full_name"`
	PRNumber      int               `json:"pr_number"`
	Kind          string            `json:"kind"`
	FromState     string            `json:"from_state"`
	ToState       string            `json:"to_state"`
	HeadSHA       string            `json:"head_sha"`
	Actor         string            `json:"actor,omitempty"`
	Message       string            `json:"message"`
	MessageKey    string            `json:"message_key,omitempty"`
	MessageParams map[string]string `json:"message_params,omitempty"`
	DetailsJSON   string            `json:"details_json"`
	CreatedAt     time.Time         `json:"created_at"`
}

// SecurityAuditLog captures an append-only security or administrative audit record.
type SecurityAuditLog struct {
	ID            string                 `json:"id"`
	Category      SecurityAuditCategory  `json:"category"`
	Action        SecurityAuditAction    `json:"action"`
	Result        SecurityAuditResult    `json:"result"`
	ActorType     SecurityAuditActorType `json:"actor_type"`
	ActorID       string                 `json:"actor_id,omitempty"`
	ActorName     string                 `json:"actor_name,omitempty"`
	TargetType    string                 `json:"target_type,omitempty"`
	TargetID      string                 `json:"target_id,omitempty"`
	IPAddress     string                 `json:"ip_address,omitempty"`
	RequestID     string                 `json:"request_id,omitempty"`
	Summary       string                 `json:"summary"`
	SummaryKey    string                 `json:"summary_key,omitempty"`
	SummaryParams map[string]string      `json:"summary_params,omitempty"`
	MetadataJSON  string                 `json:"metadata_json"`
	CreatedAt     time.Time              `json:"created_at"`
}

// SecurityAuditFilter filters paginated security audit log queries.
type SecurityAuditFilter struct {
	Category        string
	Action          string
	Result          string
	Actor           string
	TargetType      string
	TargetID        string
	Query           string
	Since           *time.Time
	Until           *time.Time
	Limit           int
	Offset          int
	CursorCreatedAt string
	CursorID        string
	FetchExtra      bool
}

// User represents a console user authenticated via Gitea OAuth2 or break-glass token.
type User struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	AvatarURL   string    `json:"avatar_url"`
	Email       string    `json:"email"`
	Source      string    `json:"source"` // "gitea_oauth" | "forgejo_oauth" | "break_glass" | "manual"
	ExternalID  string    `json:"external_id"`
	Role        string    `json:"role"` // role slug (built-in or custom)
	RoleID      string    `json:"role_id,omitempty"`
	Disabled    bool      `json:"disabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	LastLoginAt time.Time `json:"last_login_at,omitempty"`
}

// AuthSession represents one refresh token rotation record within a session family.
type AuthSession struct {
	ID            string    `json:"id"`
	FamilyID      string    `json:"family_id"`
	UserID        string    `json:"user_id"`
	Username      string    `json:"username,omitempty"`
	TokenHash     string    `json:"-"`
	RotatedFromID string    `json:"rotated_from_id,omitempty"`
	ConsumedAt    time.Time `json:"consumed_at,omitempty"`
	RevokedAt     time.Time `json:"revoked_at,omitempty"`
	ExpiresAt     time.Time `json:"expires_at"`
	UserAgent     string    `json:"user_agent"`
	IP            string    `json:"ip"`
	CreatedAt     time.Time `json:"created_at"`
	SessionKind   string    `json:"session_kind"`
	ClientName    string    `json:"client_name,omitempty"`
	RoleCap       string    `json:"role_cap,omitempty"`
	Scopes        []string  `json:"scopes,omitempty"`
	AllowedRepos  []string  `json:"allowed_repos,omitempty"`
}

// AuthSessionFamilyStatus describes the active state and scope caps of a session family.
type AuthSessionFamilyStatus struct {
	FamilyID     string
	UserID       string
	Active       bool
	SessionKind  string
	ClientName   string
	RoleCap      string
	Scopes       []string
	AllowedRepos []string
}

// CLIAuthRequestStatus represents the lifecycle state of a CLI/MCP browser authorization request.
type CLIAuthRequestStatus string

// Lifecycle states for a CLI/MCP browser authorization request.
const (
	CLIAuthStatusPending  CLIAuthRequestStatus = "pending"
	CLIAuthStatusApproved CLIAuthRequestStatus = "approved"
	CLIAuthStatusDenied   CLIAuthRequestStatus = "denied"
	CLIAuthStatusConsumed CLIAuthRequestStatus = "consumed"
	CLIAuthStatusExpired  CLIAuthRequestStatus = "expired"
)

// OAuthClient represents a dynamically registered OAuth 2.1 public client for remote MCP access.
type OAuthClient struct {
	ClientID                string    `json:"client_id"`
	ClientName              string    `json:"client_name"`
	RedirectURIs            []string  `json:"redirect_uris"`
	TokenEndpointAuthMethod string    `json:"token_endpoint_auth_method"`
	CreatedAt               time.Time `json:"created_at"`
	LastUsedAt              time.Time `json:"last_used_at"`
}

// CLIAuthRequest tracks a pending or resolved CLI/MCP browser OAuth2/device authorization request.
type CLIAuthRequest struct {
	ID                  string               `json:"id"`
	UserCode            string               `json:"user_code"`
	DeviceCodeHash      string               `json:"-"`
	CodeChallenge       string               `json:"-"`
	LoopbackURI         string               `json:"loopback_uri,omitempty"`
	FlowKind            string               `json:"flow_kind,omitempty"`
	OAuthClientID       string               `json:"oauth_client_id,omitempty"`
	OAuthState          string               `json:"oauth_state,omitempty"`
	OAuthResource       string               `json:"oauth_resource,omitempty"`
	ClientName          string               `json:"client_name"`
	RequestedIP         string               `json:"requested_ip"`
	RequestedPreset     string               `json:"requested_preset,omitempty"`
	Status              CLIAuthRequestStatus `json:"status"`
	ApprovedUserID      string               `json:"approved_user_id,omitempty"`
	ApprovedRole        string               `json:"approved_role,omitempty"`
	ApprovedScopes      []string             `json:"approved_scopes,omitempty"`
	AllowedRepos        []string             `json:"allowed_repos,omitempty"`
	ApprovedExpiresDays int                  `json:"approved_expires_in_days,omitempty"`
	AuthCodeHash        string               `json:"-"`
	AuthCodeExpiresAt   time.Time            `json:"auth_code_expires_at,omitempty"`
	ExpiresAt           time.Time            `json:"expires_at"`
	CreatedAt           time.Time            `json:"created_at"`
}

// Mode returns "oauth_redirect" for standard MCP OAuth 2.1 flows, "loopback" when a validated loopback callback URI is bound, otherwise "device".
func (r CLIAuthRequest) Mode() string {
	if strings.EqualFold(strings.TrimSpace(r.FlowKind), "mcp_oauth") {
		return "oauth_redirect"
	}
	if strings.TrimSpace(r.LoopbackURI) != "" {
		return "loopback"
	}
	return "device"
}

// APIToken represents a revocable service/automation API token (mrk_...).
type APIToken struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	UserID       string     `json:"user_id"`
	Username     string     `json:"username,omitempty"`
	Role         string     `json:"role"`
	Scopes       []string   `json:"scopes"`
	AllowedRepos []string   `json:"allowed_repos,omitempty"`
	TokenPrefix  string     `json:"token_prefix"`
	TokenHash    string     `json:"-"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// PasskeyCredential represents a WebAuthn / FIDO2 discoverable passkey bound to a console user.
type PasskeyCredential struct {
	ID              string     `json:"id"`
	UserID          string     `json:"user_id"`
	Username        string     `json:"username,omitempty"`
	Name            string     `json:"name"`
	CredentialID    string     `json:"credential_id"`
	PublicKey       []byte     `json:"-"`
	AttestationType string     `json:"attestation_type,omitempty"`
	AAGUID          string     `json:"aaguid,omitempty"`
	SignCount       uint32     `json:"sign_count"`
	Transports      []string   `json:"transports"`
	BackupEligible  bool       `json:"backup_eligible"`
	BackupState     bool       `json:"backup_state"`
	CloneWarning    bool       `json:"clone_warning"`
	CredentialJSON  string     `json:"-"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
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
