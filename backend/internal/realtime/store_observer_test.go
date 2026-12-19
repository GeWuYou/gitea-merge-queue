package realtime

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

type stubStore struct {
	store.Store
	err error
}

func (s *stubStore) UpsertQueueItem(_ context.Context, item domain.QueueItem) (domain.QueueItem, error) {
	return item, s.err
}
func (s *stubStore) AppendEvent(_ context.Context, _ domain.AuditEvent) error { return s.err }
func (s *stubStore) UpsertKnownRepo(_ context.Context, _ domain.KnownRepo) error {
	return s.err
}
func (s *stubStore) UpsertSystemSettings(_ context.Context, _ domain.SystemSettings, _ int) (domain.SystemSettingsRecord, error) {
	return domain.SystemSettingsRecord{}, s.err
}

func TestObserveStorePublishesOnSuccessOnly(t *testing.T) {
	broker := NewBroker(WithCoalesceWindow(0))
	defer broker.Close()

	all := make(map[Topic]bool, len(AllTopics()))
	for _, tp := range AllTopics() {
		all[tp] = true
	}
	sub, err := broker.Subscribe(all)
	if err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}
	defer broker.Unsubscribe(sub)

	inner := &stubStore{err: errors.New("boom")}
	obs := ObserveStore(inner, broker)

	if _, err := obs.UpsertQueueItem(context.Background(), domain.QueueItem{}); err == nil {
		t.Fatal("expected error from failing inner store")
	}
	select {
	case got := <-sub.Events():
		t.Fatalf("expected no publish on failed write, got %v", got)
	case <-time.After(30 * time.Millisecond):
	}

	inner.err = nil
	if err := obs.AppendEvent(context.Background(), domain.AuditEvent{Kind: "test"}); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}
	select {
	case got := <-sub.Events():
		want := []Topic{TopicAnalytics, TopicEvents, TopicOverview}
		if !slices.Equal(got, want) {
			t.Fatalf("got topics %v, want %v", got, want)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("timed out waiting for AppendEvent topics")
	}

	if _, err := obs.UpsertSystemSettings(context.Background(), domain.SystemSettings{}, 0); err != nil {
		t.Fatalf("UpsertSystemSettings failed: %v", err)
	}
	select {
	case got := <-sub.Events():
		want := []Topic{TopicOverview, TopicSettings}
		if !slices.Equal(got, want) {
			t.Fatalf("got topics %v, want %v", got, want)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("timed out waiting for UpsertSystemSettings topics")
	}
}
