package realtime

import (
	"context"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

type observedStore struct {
	store.Store
	broker *Broker
}

var (
	_ store.WALCheckpointer      = (*observedStore)(nil)
	_ store.HistoryMaintainer    = (*observedStore)(nil)
	_ store.MetricsReader        = (*observedStore)(nil)
	_ store.StorageStatsProvider = (*observedStore)(nil)
)

// ObserveStore wraps a store.Store so every successful state mutation automatically
// publishes the matching SSE invalidation topics without coupling domain packages to the broker.
func ObserveStore(inner store.Store, broker *Broker) store.Store {
	if inner == nil || broker == nil {
		return inner
	}
	return &observedStore{Store: inner, broker: broker}
}

func (s *observedStore) UpsertQueueItem(ctx context.Context, item domain.QueueItem) (domain.QueueItem, error) {
	out, err := s.Store.UpsertQueueItem(ctx, item)
	if err == nil {
		s.broker.Publish(TopicQueues, TopicOverview, TopicAnalytics)
	}
	return out, err
}

func (s *observedStore) UpdateQueueItem(ctx context.Context, item domain.QueueItem) error {
	err := s.Store.UpdateQueueItem(ctx, item)
	if err == nil {
		s.broker.Publish(TopicQueues, TopicOverview, TopicAnalytics)
	}
	return err
}

func (s *observedStore) CreateBatch(ctx context.Context, batch domain.QueueBatch) (domain.QueueBatch, error) {
	out, err := s.Store.CreateBatch(ctx, batch)
	if err == nil {
		s.broker.Publish(TopicQueues, TopicOverview, TopicAnalytics)
	}
	return out, err
}

func (s *observedStore) UpdateBatch(ctx context.Context, batch domain.QueueBatch) error {
	err := s.Store.UpdateBatch(ctx, batch)
	if err == nil {
		s.broker.Publish(TopicQueues, TopicOverview, TopicAnalytics)
	}
	return err
}

func (s *observedStore) AppendEvent(ctx context.Context, ev domain.AuditEvent) error {
	err := s.Store.AppendEvent(ctx, ev)
	if err == nil {
		s.broker.Publish(TopicEvents, TopicOverview, TopicAnalytics)
	}
	return err
}

func (s *observedStore) AppendSecurityAudit(ctx context.Context, entry domain.SecurityAuditLog) error {
	err := s.Store.AppendSecurityAudit(ctx, entry)
	if err == nil {
		s.broker.Publish(TopicAudit)
	}
	return err
}

func (s *observedStore) PruneSecurityAudits(ctx context.Context, before time.Time) error {
	err := s.Store.PruneSecurityAudits(ctx, before)
	if err == nil {
		s.broker.Publish(TopicAudit)
	}
	return err
}

func (s *observedStore) AppendWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error {
	err := s.Store.AppendWebhookDelivery(ctx, d)
	if err == nil {
		s.broker.Publish(TopicOverview, TopicAnalytics, TopicRepos)
	}
	return err
}

func (s *observedStore) UpsertKnownRepo(ctx context.Context, repo domain.KnownRepo) error {
	if tracker, ok := s.Store.(store.KnownRepoChangeTracker); ok {
		changed, err := tracker.UpsertKnownRepoTrackingChange(ctx, repo)
		if err == nil && changed {
			s.broker.Publish(TopicRepos, TopicOverview)
		}
		return err
	}
	err := s.Store.UpsertKnownRepo(ctx, repo)
	if err == nil && strings.TrimSpace(repo.FullName) != "" {
		s.broker.Publish(TopicRepos, TopicOverview)
	}
	return err
}

func (s *observedStore) PruneAuditEvents(ctx context.Context, before time.Time) error {
	err := s.Store.PruneAuditEvents(ctx, before)
	if err == nil {
		s.broker.Publish(TopicEvents, TopicAnalytics)
	}
	return err
}

func (s *observedStore) PruneWebhookDeliveries(ctx context.Context, before time.Time) error {
	err := s.Store.PruneWebhookDeliveries(ctx, before)
	if err == nil {
		s.broker.Publish(TopicAnalytics)
	}
	return err
}

func (s *observedStore) SaveGlobalPolicy(ctx context.Context, p domain.GlobalPolicy, expectedVersion int) (domain.GlobalPolicy, error) {
	out, err := s.Store.SaveGlobalPolicy(ctx, p, expectedVersion)
	if err == nil {
		s.broker.Publish(TopicPolicies, TopicOverview, TopicRepos, TopicQueues)
	}
	return out, err
}

func (s *observedStore) UpsertRunnerPool(ctx context.Context, pool domain.RunnerPool) (domain.RunnerPool, error) {
	out, err := s.Store.UpsertRunnerPool(ctx, pool)
	if err == nil {
		s.broker.Publish(TopicPolicies, TopicOverview, TopicRepos, TopicQueues)
	}
	return out, err
}

func (s *observedStore) DeleteRunnerPool(ctx context.Context, name string) error {
	err := s.Store.DeleteRunnerPool(ctx, name)
	if err == nil {
		s.broker.Publish(TopicPolicies, TopicOverview, TopicRepos, TopicQueues)
	}
	return err
}

func (s *observedStore) UpsertRepoOverride(ctx context.Context, override domain.RepoOverride) (domain.RepoOverride, error) {
	out, err := s.Store.UpsertRepoOverride(ctx, override)
	if err == nil {
		s.broker.Publish(TopicPolicies, TopicOverview, TopicRepos, TopicQueues)
	}
	return out, err
}

func (s *observedStore) DeleteRepoOverride(ctx context.Context, repoFullName string) error {
	err := s.Store.DeleteRepoOverride(ctx, repoFullName)
	if err == nil {
		s.broker.Publish(TopicPolicies, TopicOverview, TopicRepos, TopicQueues)
	}
	return err
}

func (s *observedStore) UpsertSystemSettings(ctx context.Context, settings domain.SystemSettings, expectedVersion int) (domain.SystemSettingsRecord, error) {
	out, err := s.Store.UpsertSystemSettings(ctx, settings, expectedVersion)
	if err == nil {
		s.broker.Publish(TopicSettings, TopicOverview)
	}
	return out, err
}

func (s *observedStore) CreateNotificationChannel(ctx context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error) {
	out, err := s.Store.CreateNotificationChannel(ctx, ch)
	if err == nil {
		s.broker.Publish(TopicSettings)
	}
	return out, err
}

func (s *observedStore) UpdateNotificationChannel(ctx context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error) {
	out, err := s.Store.UpdateNotificationChannel(ctx, ch)
	if err == nil {
		s.broker.Publish(TopicSettings)
	}
	return out, err
}

func (s *observedStore) DeleteNotificationChannel(ctx context.Context, id string) error {
	err := s.Store.DeleteNotificationChannel(ctx, id)
	if err == nil {
		s.broker.Publish(TopicSettings)
	}
	return err
}

func (s *observedStore) UpsertUserByExternal(ctx context.Context, u domain.User, defaultRole string) (domain.User, error) {
	out, err := s.Store.UpsertUserByExternal(ctx, u, defaultRole)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) UpdateUserRoleAndStatus(ctx context.Context, id string, role string, disabled bool) (domain.User, error) {
	out, err := s.Store.UpdateUserRoleAndStatus(ctx, id, role, disabled)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) CreateUser(ctx context.Context, u domain.User) (domain.User, error) {
	out, err := s.Store.CreateUser(ctx, u)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) DeleteUser(ctx context.Context, id string) error {
	err := s.Store.DeleteUser(ctx, id)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return err
}

func (s *observedStore) CreateRole(ctx context.Context, role domain.RoleRecord, permissions []string) (domain.RoleRecord, error) {
	out, err := s.Store.CreateRole(ctx, role, permissions)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) UpdateRole(ctx context.Context, role domain.RoleRecord) (domain.RoleRecord, error) {
	out, err := s.Store.UpdateRole(ctx, role)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) DeleteRole(ctx context.Context, id string) error {
	err := s.Store.DeleteRole(ctx, id)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return err
}

func (s *observedStore) SetRolePermissions(ctx context.Context, roleID string, permissions []string) (domain.RoleRecord, error) {
	out, err := s.Store.SetRolePermissions(ctx, roleID, permissions)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) CreateAuthSession(ctx context.Context, sess domain.AuthSession) (domain.AuthSession, error) {
	out, err := s.Store.CreateAuthSession(ctx, sess)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) RevokeAuthSessionFamily(ctx context.Context, familyID string) error {
	err := s.Store.RevokeAuthSessionFamily(ctx, familyID)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return err
}

func (s *observedStore) CreateAPIToken(ctx context.Context, tok domain.APIToken) (domain.APIToken, error) {
	out, err := s.Store.CreateAPIToken(ctx, tok)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) RevokeAPIToken(ctx context.Context, id string, ownerUserID string, allowAny bool) error {
	err := s.Store.RevokeAPIToken(ctx, id, ownerUserID, allowAny)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return err
}

func (s *observedStore) CreatePasskey(ctx context.Context, pk domain.PasskeyCredential) (domain.PasskeyCredential, error) {
	out, err := s.Store.CreatePasskey(ctx, pk)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) RenamePasskey(ctx context.Context, id string, ownerUserID string, allowAny bool, name string) (domain.PasskeyCredential, error) {
	out, err := s.Store.RenamePasskey(ctx, id, ownerUserID, allowAny, name)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) DeletePasskey(ctx context.Context, id string, ownerUserID string, allowAny bool) error {
	err := s.Store.DeletePasskey(ctx, id, ownerUserID, allowAny)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return err
}

func (s *observedStore) ApproveCLIAuthRequest(ctx context.Context, id string, userID string, role string, scopes []string, expiresInDays int, authCodeHash string, authCodeExpiresAt time.Time) (domain.CLIAuthRequest, error) {
	out, err := s.Store.ApproveCLIAuthRequest(ctx, id, userID, role, scopes, expiresInDays, authCodeHash, authCodeExpiresAt)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) DenyCLIAuthRequest(ctx context.Context, id string) error {
	err := s.Store.DenyCLIAuthRequest(ctx, id)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return err
}

func (s *observedStore) ConsumeCLIAuthRequest(ctx context.Context, id string) (domain.CLIAuthRequest, error) {
	out, err := s.Store.ConsumeCLIAuthRequest(ctx, id)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) CreateOAuthClient(ctx context.Context, client domain.OAuthClient) (domain.OAuthClient, error) {
	out, err := s.Store.CreateOAuthClient(ctx, client)
	if err == nil {
		s.broker.Publish(TopicAccess)
	}
	return out, err
}

func (s *observedStore) CheckpointWAL(ctx context.Context) error {
	if cp, ok := s.Store.(store.WALCheckpointer); ok {
		return cp.CheckpointWAL(ctx)
	}
	return nil
}

func (s *observedStore) PruneTerminalQueueHistory(ctx context.Context, before time.Time) (int64, int64, error) {
	hm, ok := s.Store.(store.HistoryMaintainer)
	if !ok {
		return 0, 0, nil
	}
	items, batches, err := hm.PruneTerminalQueueHistory(ctx, before)
	if err == nil && (items > 0 || batches > 0) {
		s.broker.Publish(TopicQueues, TopicOverview, TopicAnalytics, TopicEvents)
	}
	return items, batches, err
}

func (s *observedStore) EnforceDBSizeCap(ctx context.Context, maxBytes int64, minKeepBefore time.Time) (store.DBSizeCapResult, error) {
	hm, ok := s.Store.(store.HistoryMaintainer)
	if !ok {
		return store.DBSizeCapResult{}, nil
	}
	res, err := hm.EnforceDBSizeCap(ctx, maxBytes, minKeepBefore)
	if err == nil {
		var topics []Topic
		if res.PrunedWebhooks+res.PrunedAudits+res.PrunedItems+res.PrunedBatches > 0 {
			topics = append(topics, TopicQueues, TopicOverview, TopicAnalytics, TopicEvents)
		}
		if res.PrunedSecurityAudits > 0 {
			topics = append(topics, TopicAudit)
		}
		if res.PrunedAuthSessions > 0 {
			topics = append(topics, TopicAccess)
		}
		if len(topics) > 0 {
			s.broker.Publish(topics...)
		}
	}
	return res, err
}

func (s *observedStore) Optimize(ctx context.Context) error {
	if hm, ok := s.Store.(store.HistoryMaintainer); ok {
		return hm.Optimize(ctx)
	}
	return nil
}

func (s *observedStore) ListCompletedDurationsSince(ctx context.Context, since *time.Time, repoFullName string) ([]store.CompletedDurationSample, error) {
	if mr, ok := s.Store.(store.MetricsReader); ok {
		return mr.ListCompletedDurationsSince(ctx, since, repoFullName)
	}
	items, err := s.ListCompletedItemsSince(ctx, since, repoFullName)
	if err != nil {
		return nil, err
	}
	out := make([]store.CompletedDurationSample, 0, len(items))
	for _, it := range items {
		out = append(out, store.CompletedDurationSample{
			State:         it.State,
			MergedByQueue: it.MergedByQueue,
			EnqueuedAt:    it.EnqueuedAt,
			PromotedAt:    it.PromotedAt,
			CIStartedAt:   it.CIStartedAt,
			CompletedAt:   it.CompletedAt,
		})
	}
	return out, nil
}

func (s *observedStore) StorageStats(ctx context.Context) (store.StorageStats, error) {
	if sp, ok := s.Store.(store.StorageStatsProvider); ok {
		return sp.StorageStats(ctx)
	}
	return store.StorageStats{}, nil
}

func (s *observedStore) FindAPITokenByID(ctx context.Context, id string) (*domain.APIToken, error) {
	if f, ok := s.Store.(interface {
		FindAPITokenByID(context.Context, string) (*domain.APIToken, error)
	}); ok {
		return f.FindAPITokenByID(ctx, id)
	}
	return nil, nil
}

func (s *observedStore) ListWebhookDeliveries(ctx context.Context, filter domain.WebhookDeliveryFilter) ([]domain.WebhookDelivery, int, error) {
	if f, ok := s.Store.(interface {
		ListWebhookDeliveries(context.Context, domain.WebhookDeliveryFilter) ([]domain.WebhookDelivery, int, error)
	}); ok {
		return f.ListWebhookDeliveries(ctx, filter)
	}
	return []domain.WebhookDelivery{}, 0, nil
}

func (s *observedStore) GetWebhookDelivery(ctx context.Context, id int64) (*domain.WebhookDelivery, error) {
	if f, ok := s.Store.(interface {
		GetWebhookDelivery(context.Context, int64) (*domain.WebhookDelivery, error)
	}); ok {
		return f.GetWebhookDelivery(ctx, id)
	}
	return nil, nil
}

func (s *observedStore) MarkWebhookDeliveryReplayed(ctx context.Context, id int64, actor string, at time.Time) error {
	if f, ok := s.Store.(interface {
		MarkWebhookDeliveryReplayed(context.Context, int64, string, time.Time) error
	}); ok {
		err := f.MarkWebhookDeliveryReplayed(ctx, id, actor, at)
		if err == nil {
			s.broker.Publish(TopicOverview, TopicAnalytics, TopicRepos)
		}
		return err
	}
	return domain.ErrNotFound
}

func (s *observedStore) ApproveCLIAuthRequestWithRepos(
	ctx context.Context, id, userID, role string, scopes, allowedRepos []string, expiresInDays int, authCodeHash string, authCodeExpiresAt time.Time,
) (domain.CLIAuthRequest, error) {
	if f, ok := s.Store.(interface {
		ApproveCLIAuthRequestWithRepos(context.Context, string, string, string, []string, []string, int, string, time.Time) (domain.CLIAuthRequest, error)
	}); ok {
		out, err := f.ApproveCLIAuthRequestWithRepos(ctx, id, userID, role, scopes, allowedRepos, expiresInDays, authCodeHash, authCodeExpiresAt)
		if err == nil {
			s.broker.Publish(TopicAccess)
		}
		return out, err
	}
	return s.ApproveCLIAuthRequest(ctx, id, userID, role, scopes, expiresInDays, authCodeHash, authCodeExpiresAt)
}
