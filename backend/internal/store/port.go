package store

import (
	"context"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
)

// EventFilter filters paginated audit event queries.
type EventFilter struct {
	RepoFullName string
	PRNumber     int
	Kind         string
	Limit        int
	Offset       int
}

// HistoryFilter filters paginated completed queue item history queries.
type HistoryFilter struct {
	RepoFullName string
	State        string
	Limit        int
	Offset       int
}

// Store defines the persistence port (default: pure-Go SQLite WAL; pluggable for Postgres).
type Store interface {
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
	CountEventsSince(ctx context.Context, kind string, since time.Time) (int, error)

	// Audit events & analytics projections
	AppendEvent(ctx context.Context, ev domain.AuditEvent) error
	ListEvents(ctx context.Context, filter EventFilter) ([]domain.AuditEvent, int, error)
	ListAnalyticsEvents(ctx context.Context, since *time.Time, repoFullName string) ([]domain.AuditEvent, error)
	FirstEventTime(ctx context.Context) (*time.Time, error)
	CountAllEventsByKind(ctx context.Context) (map[string]int, error)
	CountRepoEventsByKind(ctx context.Context) ([]domain.RepoKindCount, error)

	// Webhook telemetry
	AppendWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error
	GetWebhookStats(ctx context.Context, since time.Time) (domain.WebhookStats, error)
	CountWebhookDeliveriesByOutcome(ctx context.Context) (map[string]int, error)
	PruneWebhookDeliveries(ctx context.Context, before time.Time) error

	// Known repositories cache
	UpsertKnownRepo(ctx context.Context, repo domain.KnownRepo) error
	ListKnownRepos(ctx context.Context) ([]domain.KnownRepo, error)
}
