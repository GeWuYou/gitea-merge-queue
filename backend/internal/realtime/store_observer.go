package realtime

import (
	"context"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

type observedStore struct {
	store.Store
	broker *Broker
}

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

func (s *observedStore) AppendWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error {
	err := s.Store.AppendWebhookDelivery(ctx, d)
	if err == nil {
		s.broker.Publish(TopicOverview, TopicAnalytics, TopicRepos)
	}
	return err
}

func (s *observedStore) UpsertKnownRepo(ctx context.Context, repo domain.KnownRepo) error {
	err := s.Store.UpsertKnownRepo(ctx, repo)
	if err == nil {
		s.broker.Publish(TopicRepos, TopicOverview)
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
