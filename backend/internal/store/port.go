// Package store defines the persistence port and query filter types.
package store

import (
	"context"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

// EventFilter filters paginated queue state transition event queries.
type EventFilter struct {
	RepoFullName    string
	PRNumber        int
	Kind            string
	Since           *time.Time
	Until           *time.Time
	Limit           int
	Offset          int
	CursorCreatedAt string
	CursorID        string
	FetchExtra      bool
}

// HistoryFilter filters paginated completed queue item history queries.
type HistoryFilter struct {
	RepoFullName string
	State        string
	Limit        int
	Offset       int
}

// QueueDiagnosticSnapshot combines local facts for one queue item at one SQLite read point.
type QueueDiagnosticSnapshot struct {
	ObservedAt    time.Time
	DefaultBranch string
	Item          domain.QueueItem
	Batch         *domain.QueueBatch
	Slots         []ActiveQueueSlot
	Events        []domain.AuditEvent
}

// ActiveQueueSlot identifies an active queue processing slot for a repository and base branch.
type ActiveQueueSlot struct {
	RepoFullName string
	BaseBranch   string
	BatchID      string
}

// Store defines the persistence port (default: pure-Go SQLite WAL; pluggable for Postgres).
type Store interface {
	GetQueueDiagnosticSnapshot(ctx context.Context, repoFullName string, prNumber int, attemptID string, includeSlots bool) (*QueueDiagnosticSnapshot, error)

	Ping(ctx context.Context) error
	Close() error
	Backup(ctx context.Context, destPath string) error

	// Policy seeding & runtime CRUD
	HasGlobalPolicy(ctx context.Context) (bool, error)
	GetGlobalPolicy(ctx context.Context) (domain.GlobalPolicy, error)
	SaveGlobalPolicy(ctx context.Context, p domain.GlobalPolicy, expectedVersion int) (domain.GlobalPolicy, error)
	SeedGlobalPolicy(ctx context.Context, p domain.GlobalPolicy) error

	ListRunnerPools(ctx context.Context) ([]domain.RunnerPool, error)
	UpsertRunnerPool(ctx context.Context, pool domain.RunnerPool) (domain.RunnerPool, error)
	DeleteRunnerPool(ctx context.Context, name string) error

	ListRepoOverrides(ctx context.Context) ([]domain.RepoOverride, error)
	GetRepoOverride(ctx context.Context, repoFullName string) (*domain.RepoOverride, error)
	UpsertRepoOverride(ctx context.Context, override domain.RepoOverride) (domain.RepoOverride, error)
	DeleteRepoOverride(ctx context.Context, repoFullName string) error

	// Queue items
	ListOpenQueueItems(ctx context.Context) ([]domain.QueueItem, error)
	ListOpenQueueItemsByRepo(ctx context.Context, repoFullName string) ([]domain.QueueItem, error)
	GetOpenQueueItem(ctx context.Context, repoFullName string, prNumber int) (*domain.QueueItem, error)
	UpsertQueueItem(ctx context.Context, item domain.QueueItem) (domain.QueueItem, error)
	UpdateQueueItem(ctx context.Context, item domain.QueueItem) error
	ListTerminalQueueItems(ctx context.Context, filter HistoryFilter) ([]domain.QueueItem, int, error)
	ListCompletedItemsSince(ctx context.Context, since *time.Time, repoFullName string) ([]domain.QueueItem, error)
	CountEjectedByCategory(ctx context.Context) (map[domain.EjectCategory]int, error)
	CountEventsSince(ctx context.Context, kind string, since time.Time) (int, error)

	// Queue state transition events & analytics projections
	AppendEvent(ctx context.Context, ev domain.AuditEvent) error
	ListEvents(ctx context.Context, filter EventFilter) ([]domain.AuditEvent, int, error)
	ListAnalyticsEvents(ctx context.Context, since *time.Time, repoFullName string) ([]domain.AuditEvent, error)
	FirstEventTime(ctx context.Context) (*time.Time, error)
	CountAllEventsByKind(ctx context.Context) (map[string]int, error)
	CountRepoEventsByKind(ctx context.Context) ([]domain.RepoKindCount, error)
	PruneAuditEvents(ctx context.Context, before time.Time) error

	// Append-only security & administrative audit logs
	AppendSecurityAudit(ctx context.Context, entry domain.SecurityAuditLog) error
	ListSecurityAudits(ctx context.Context, filter domain.SecurityAuditFilter) ([]domain.SecurityAuditLog, int, error)
	PruneSecurityAudits(ctx context.Context, before time.Time) error

	// Webhook telemetry
	AppendWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error
	GetWebhookStats(ctx context.Context, since time.Time) (domain.WebhookStats, error)
	LatestAcceptedWebhookDelivery(ctx context.Context, repoFullName string) (*domain.WebhookDelivery, error)
	CountWebhookDeliveriesByOutcome(ctx context.Context) (map[string]int, error)
	PruneWebhookDeliveries(ctx context.Context, before time.Time) error

	// Known repositories cache
	UpsertKnownRepo(ctx context.Context, repo domain.KnownRepo) error
	ListKnownRepos(ctx context.Context) ([]domain.KnownRepo, error)

	// Speculative batches
	CreateBatch(ctx context.Context, batch domain.QueueBatch) (domain.QueueBatch, error)
	UpdateBatch(ctx context.Context, batch domain.QueueBatch) error
	GetActiveBatch(ctx context.Context, repoFullName, baseBranch string) (*domain.QueueBatch, error)
	ListActiveBatches(ctx context.Context) ([]domain.QueueBatch, error)
	ListActiveBatchesByRepo(ctx context.Context, repoFullName string) ([]domain.QueueBatch, error)
	ListBatchesSince(ctx context.Context, since *time.Time, repoFullName string) ([]domain.QueueBatch, error)

	// System secrets, users, roles, dual-token sessions, and service API tokens
	GetOrCreateSystemSecret(ctx context.Context, key string, generator func() (string, error)) (string, error)
	UpsertUserByExternal(ctx context.Context, u domain.User, defaultRole string) (domain.User, error)
	EnsureBreakGlassUser(ctx context.Context) (domain.User, error)
	GetUserByID(ctx context.Context, id string) (*domain.User, error)
	ListUsers(ctx context.Context) ([]domain.User, error)
	CreateUser(ctx context.Context, u domain.User) (domain.User, error)
	UpdateUserRoleAndStatus(ctx context.Context, id string, role string, disabled bool) (domain.User, error)
	DeleteUser(ctx context.Context, id string) error
	SaveUserGiteaOAuthToken(ctx context.Context, userID string, accessEnc, refreshEnc string, expiresAt *time.Time) error
	GetUserGiteaOAuthToken(ctx context.Context, userID string) (accessEnc, refreshEnc string, expiresAt *time.Time, err error)

	// Normalized RBAC roles & role_permissions
	ListRoles(ctx context.Context) ([]domain.RoleRecord, error)
	GetRoleByID(ctx context.Context, id string) (*domain.RoleRecord, error)
	GetRoleBySlug(ctx context.Context, slug string) (*domain.RoleRecord, error)
	CreateRole(ctx context.Context, role domain.RoleRecord, permissions []string) (domain.RoleRecord, error)
	UpdateRole(ctx context.Context, role domain.RoleRecord) (domain.RoleRecord, error)
	DeleteRole(ctx context.Context, id string) error
	SetRolePermissions(ctx context.Context, roleID string, permissions []string) (domain.RoleRecord, error)
	GetRolePermissionsBySlug(ctx context.Context, slug string) ([]string, error)

	CreateAuthSession(ctx context.Context, sess domain.AuthSession) (domain.AuthSession, error)
	FindAuthSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.AuthSession, error)
	GetAuthSessionFamilyStatus(ctx context.Context, familyID string) (*domain.AuthSessionFamilyStatus, error)
	RotateAuthSession(ctx context.Context, oldTokenHash, newTokenHash string, newExpiresAt time.Time, userAgent, ip string) (rotated domain.AuthSession, reusedFamilyID string, err error)
	RevokeAuthSessionFamily(ctx context.Context, familyID string) error
	ListActiveAuthSessions(ctx context.Context, userID string) ([]domain.AuthSession, error)
	DeleteExpiredAuthSessions(ctx context.Context, before time.Time) error

	// CLI/MCP browser OAuth2 & device authorization requests
	CreateCLIAuthRequest(ctx context.Context, req domain.CLIAuthRequest) (domain.CLIAuthRequest, error)
	GetCLIAuthRequestByID(ctx context.Context, id string) (*domain.CLIAuthRequest, error)
	GetCLIAuthRequestByDeviceHash(ctx context.Context, deviceCodeHash string) (*domain.CLIAuthRequest, error)
	GetCLIAuthRequestByAuthCodeHash(ctx context.Context, authCodeHash string) (*domain.CLIAuthRequest, error)
	ApproveCLIAuthRequest(ctx context.Context, id string, userID string, role string, scopes []string, expiresInDays int, authCodeHash string, authCodeExpiresAt time.Time) (domain.CLIAuthRequest, error)
	DenyCLIAuthRequest(ctx context.Context, id string) error
	ConsumeCLIAuthRequest(ctx context.Context, id string) (domain.CLIAuthRequest, error)
	PruneExpiredCLIAuthRequests(ctx context.Context, before time.Time) error

	// Dynamically registered OAuth 2.1 clients (RFC 7591 for remote MCP)
	CreateOAuthClient(ctx context.Context, client domain.OAuthClient) (domain.OAuthClient, error)
	GetOAuthClientByID(ctx context.Context, clientID string) (*domain.OAuthClient, error)
	TouchOAuthClient(ctx context.Context, clientID string, at time.Time) error
	PruneOAuthClients(ctx context.Context, before time.Time, maxKeep int) error

	CreateAPIToken(ctx context.Context, tok domain.APIToken) (domain.APIToken, error)
	FindAPITokenByHash(ctx context.Context, tokenHash string) (*domain.APIToken, error)
	TouchAPIToken(ctx context.Context, id string, at time.Time) error
	ListAPITokens(ctx context.Context, userID string) ([]domain.APIToken, error)
	RevokeAPIToken(ctx context.Context, id string, ownerUserID string, allowAny bool) error

	TouchUserLastLogin(ctx context.Context, userID string, at time.Time) error

	// System settings (single-row CAS)
	GetSystemSettings(ctx context.Context) (*domain.SystemSettingsRecord, error)
	UpsertSystemSettings(ctx context.Context, settings domain.SystemSettings, expectedVersion int) (domain.SystemSettingsRecord, error)

	// Multi-channel notifications & outbound delivery ledger
	ListNotificationChannels(ctx context.Context) ([]domain.NotificationChannel, error)
	GetNotificationChannel(ctx context.Context, id string) (*domain.NotificationChannel, error)
	CreateNotificationChannel(ctx context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error)
	UpdateNotificationChannel(ctx context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error)
	DeleteNotificationChannel(ctx context.Context, id string) error
	AppendNotificationDelivery(ctx context.Context, d domain.NotificationDelivery) error
	ListNotificationDeliveries(ctx context.Context, filter domain.NotificationDeliveryFilter) ([]domain.NotificationDelivery, int, error)
	PruneNotificationDeliveries(ctx context.Context, before time.Time) error

	// WebAuthn / Passkey credentials
	CreatePasskey(ctx context.Context, pk domain.PasskeyCredential) (domain.PasskeyCredential, error)
	GetPasskeyByCredentialID(ctx context.Context, credentialID string) (*domain.PasskeyCredential, error)
	ListPasskeys(ctx context.Context, userID string) ([]domain.PasskeyCredential, error)
	CountPasskeys(ctx context.Context) (int, error)
	UpdatePasskeyUsage(ctx context.Context, id string, signCount uint32, backupEligible, backupState, cloneWarning bool, credentialJSON string, usedAt time.Time) error
	RenamePasskey(ctx context.Context, id string, ownerUserID string, allowAny bool, name string) (domain.PasskeyCredential, error)
	DeletePasskey(ctx context.Context, id string, ownerUserID string, allowAny bool) error
}

// KnownRepoChangeTracker is optionally implemented by Store adapters to report whether
// UpsertKnownRepo inserted a new repository or modified stored metadata (ignoring last_seen_at).
type KnownRepoChangeTracker interface {
	UpsertKnownRepoTrackingChange(ctx context.Context, repo domain.KnownRepo) (changed bool, err error)
}

// WALCheckpointer is optionally implemented by Store adapters that support periodic WAL checkpointing.
type WALCheckpointer interface {
	CheckpointWAL(ctx context.Context) error
}

// DBSizeCapResult summarizes a database size-cap enforcement pass.
type DBSizeCapResult struct {
	TotalBytesBefore     int64
	TotalBytesAfter      int64
	PrunedWebhooks       int64
	PrunedAudits         int64
	PrunedSecurityAudits int64
	PrunedAuthSessions   int64
	PrunedItems          int64
	PrunedBatches        int64
	Vacuumed             bool
}

// CompletedDurationSample holds minimal timestamp fields needed for latency metrics
// without deserializing full queue_items rows and JSON blobs.
type CompletedDurationSample struct {
	State         domain.QueueState
	MergedByQueue bool
	EnqueuedAt    time.Time
	PromotedAt    time.Time
	CIStartedAt   time.Time
	CompletedAt   time.Time
}

// LeadTimeSec returns total elapsed seconds from enqueue to completion when available.
func (s CompletedDurationSample) LeadTimeSec() *int {
	if s.CompletedAt.IsZero() || s.EnqueuedAt.IsZero() || s.CompletedAt.Before(s.EnqueuedAt) {
		return nil
	}
	v := int(s.CompletedAt.Sub(s.EnqueuedAt).Seconds())
	return &v
}

// WaitTimeSec returns elapsed seconds spent waiting in queue before promotion when available.
func (s CompletedDurationSample) WaitTimeSec() *int {
	if s.PromotedAt.IsZero() || s.EnqueuedAt.IsZero() || s.PromotedAt.Before(s.EnqueuedAt) {
		return nil
	}
	v := int(s.PromotedAt.Sub(s.EnqueuedAt).Seconds())
	return &v
}

// CITimeSec returns elapsed seconds spent in CI verification through completion when available.
func (s CompletedDurationSample) CITimeSec() *int {
	if s.CompletedAt.IsZero() || s.CIStartedAt.IsZero() || s.CompletedAt.Before(s.CIStartedAt) {
		return nil
	}
	v := int(s.CompletedAt.Sub(s.CIStartedAt).Seconds())
	return &v
}

// MetricsReader is optionally implemented by Store adapters to serve lightweight
// timestamp-only duration samples for Prometheus scraping.
type MetricsReader interface {
	ListCompletedDurationsSince(ctx context.Context, since *time.Time, repoFullName string) ([]CompletedDurationSample, error)
}

// StorageStats reports SQLite main database and WAL file sizes in bytes.
type StorageStats struct {
	DBBytes  int64
	WALBytes int64
}

// StorageStatsProvider is optionally implemented by Store adapters to report
// database and WAL file sizes for operational monitoring.
type StorageStatsProvider interface {
	StorageStats(ctx context.Context) (StorageStats, error)
}

// HistoryMaintainer is optionally implemented by Store adapters to prune aged terminal queue history,
// enforce a hard database size ceiling, and refresh query planner statistics.
type HistoryMaintainer interface {
	PruneTerminalQueueHistory(ctx context.Context, before time.Time) (prunedItems, prunedBatches int64, err error)
	EnforceDBSizeCap(ctx context.Context, maxBytes int64, minKeepBefore time.Time) (DBSizeCapResult, error)
	Optimize(ctx context.Context) error
}
