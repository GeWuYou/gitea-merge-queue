package realtime

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type stubStore struct {
	store.Store
	err         error
	repoChanged bool
}

func (s *stubStore) UpsertQueueItem(_ context.Context, item domain.QueueItem) (domain.QueueItem, error) {
	return item, s.err
}
func (s *stubStore) AppendEvent(_ context.Context, _ domain.AuditEvent) error { return s.err }
func (s *stubStore) AppendSecurityAudit(_ context.Context, _ domain.SecurityAuditLog) error {
	return s.err
}
func (s *stubStore) PruneAuditEvents(_ context.Context, _ time.Time) error    { return s.err }
func (s *stubStore) PruneSecurityAudits(_ context.Context, _ time.Time) error { return s.err }
func (s *stubStore) PruneWebhookDeliveries(_ context.Context, _ time.Time) error {
	return s.err
}
func (s *stubStore) UpsertKnownRepo(_ context.Context, _ domain.KnownRepo) error {
	return s.err
}
func (s *stubStore) UpsertKnownRepoTrackingChange(_ context.Context, _ domain.KnownRepo) (bool, error) {
	return s.repoChanged, s.err
}
func (s *stubStore) UpsertSystemSettings(_ context.Context, _ domain.SystemSettings, _ int) (domain.SystemSettingsRecord, error) {
	return domain.SystemSettingsRecord{}, s.err
}
func (s *stubStore) CreateNotificationChannel(_ context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error) {
	return ch, s.err
}
func (s *stubStore) UpdateNotificationChannel(_ context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error) {
	return ch, s.err
}
func (s *stubStore) DeleteNotificationChannel(_ context.Context, _ string) error { return s.err }
func (s *stubStore) UpsertUserByExternal(_ context.Context, u domain.User, _ string) (domain.User, error) {
	return u, s.err
}
func (s *stubStore) UpdateUserRoleAndStatus(_ context.Context, id string, role string, disabled bool) (domain.User, error) {
	return domain.User{ID: id, Role: role, Disabled: disabled}, s.err
}
func (s *stubStore) CreateUser(_ context.Context, u domain.User) (domain.User, error) {
	return u, s.err
}
func (s *stubStore) DeleteUser(_ context.Context, _ string) error { return s.err }
func (s *stubStore) CreateRole(_ context.Context, r domain.RoleRecord, _ []string) (domain.RoleRecord, error) {
	return r, s.err
}
func (s *stubStore) UpdateRole(_ context.Context, r domain.RoleRecord) (domain.RoleRecord, error) {
	return r, s.err
}
func (s *stubStore) DeleteRole(_ context.Context, _ string) error { return s.err }
func (s *stubStore) SetRolePermissions(_ context.Context, id string, perms []string) (domain.RoleRecord, error) {
	return domain.RoleRecord{ID: id, Permissions: perms}, s.err
}
func (s *stubStore) CreateAuthSession(_ context.Context, sess domain.AuthSession) (domain.AuthSession, error) {
	return sess, s.err
}
func (s *stubStore) RotateAuthSession(_ context.Context, _, _ string, _ time.Time, _, _ string) (domain.AuthSession, string, error) {
	return domain.AuthSession{}, "", s.err
}
func (s *stubStore) RevokeAuthSessionFamily(_ context.Context, _ string) error { return s.err }
func (s *stubStore) CreateAPIToken(_ context.Context, tok domain.APIToken) (domain.APIToken, error) {
	return tok, s.err
}
func (s *stubStore) RevokeAPIToken(_ context.Context, _, _ string, _ bool) error { return s.err }
func (s *stubStore) CreatePasskey(_ context.Context, pk domain.PasskeyCredential) (domain.PasskeyCredential, error) {
	return pk, s.err
}
func (s *stubStore) RenamePasskey(_ context.Context, _ string, _ string, _ bool, name string) (domain.PasskeyCredential, error) {
	return domain.PasskeyCredential{Name: name}, s.err
}
func (s *stubStore) DeletePasskey(_ context.Context, _ string, _ string, _ bool) error { return s.err }
func (s *stubStore) ApproveCLIAuthRequest(_ context.Context, id string, _ string, _ string, _ []string, _ int, _ string, _ time.Time) (domain.CLIAuthRequest, error) {
	return domain.CLIAuthRequest{ID: id}, s.err
}
func (s *stubStore) DenyCLIAuthRequest(_ context.Context, _ string) error { return s.err }
func (s *stubStore) ConsumeCLIAuthRequest(_ context.Context, id string) (domain.CLIAuthRequest, error) {
	return domain.CLIAuthRequest{ID: id}, s.err
}
func (s *stubStore) CreateOAuthClient(_ context.Context, c domain.OAuthClient) (domain.OAuthClient, error) {
	return c, s.err
}
func (s *stubStore) TouchUserLastLogin(_ context.Context, _ string, _ time.Time) error { return s.err }

func assertNoPublish(t *testing.T, sub *Subscriber, label string) {
	t.Helper()
	select {
	case got := <-sub.Events():
		t.Fatalf("expected no publish on %s, got %v", label, got)
	case <-time.After(30 * time.Millisecond):
	}
}

func assertPublishedTopics(t *testing.T, sub *Subscriber, label string, want []Topic) {
	t.Helper()
	select {
	case got := <-sub.Events():
		if !slices.Equal(got, want) {
			t.Fatalf("%s topics = %v, want %v", label, got, want)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("timed out waiting for %s topics", label)
	}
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
	assertNoPublish(t, sub, "failed write")

	inner.err = nil
	if err := obs.AppendEvent(context.Background(), domain.AuditEvent{Kind: "test"}); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}
	assertPublishedTopics(t, sub, "AppendEvent", []Topic{TopicAnalytics, TopicEvents, TopicOverview})

	if _, err := obs.UpsertSystemSettings(context.Background(), domain.SystemSettings{}, 0); err != nil {
		t.Fatalf("UpsertSystemSettings failed: %v", err)
	}
	assertPublishedTopics(t, sub, "UpsertSystemSettings", []Topic{TopicOverview, TopicSettings})

	if _, err := obs.CreateNotificationChannel(context.Background(), domain.NotificationChannel{Name: "ops"}); err != nil {
		t.Fatalf("CreateNotificationChannel failed: %v", err)
	}
	assertPublishedTopics(t, sub, "CreateNotificationChannel", []Topic{TopicSettings})

	if _, err := obs.UpdateNotificationChannel(context.Background(), domain.NotificationChannel{ID: "id", Name: "ops"}); err != nil {
		t.Fatalf("UpdateNotificationChannel failed: %v", err)
	}
	assertPublishedTopics(t, sub, "UpdateNotificationChannel", []Topic{TopicSettings})

	if err := obs.DeleteNotificationChannel(context.Background(), "id"); err != nil {
		t.Fatalf("DeleteNotificationChannel failed: %v", err)
	}
	assertPublishedTopics(t, sub, "DeleteNotificationChannel", []Topic{TopicSettings})

	// UpsertKnownRepo with changed=false must emit zero events (prevents /repos SSE loop).
	inner.repoChanged = false
	if err := obs.UpsertKnownRepo(context.Background(), domain.KnownRepo{FullName: "acme/app"}); err != nil {
		t.Fatalf("UpsertKnownRepo unchanged failed: %v", err)
	}
	assertNoPublish(t, sub, "known_repo metadata unchanged")

	// UpsertKnownRepo with changed=true must emit TopicOverview + TopicRepos.
	inner.repoChanged = true
	if err := obs.UpsertKnownRepo(context.Background(), domain.KnownRepo{FullName: "acme/app", DefaultBranch: "trunk"}); err != nil {
		t.Fatalf("UpsertKnownRepo changed failed: %v", err)
	}
	assertPublishedTopics(t, sub, "UpsertKnownRepo", []Topic{TopicOverview, TopicRepos})

	assertAuditAndPrunePublishes(t, obs, sub)
	assertAccessOpsPublishes(t, obs, sub)
}

func assertAuditAndPrunePublishes(t *testing.T, obs store.Store, sub *Subscriber) {
	t.Helper()
	// AppendSecurityAudit and PruneSecurityAudits publish ONLY TopicAudit (never TopicEvents).
	if err := obs.AppendSecurityAudit(context.Background(), domain.SecurityAuditLog{Action: domain.AuditActionAdminTokenLogin}); err != nil {
		t.Fatalf("AppendSecurityAudit failed: %v", err)
	}
	assertPublishedTopics(t, sub, "AppendSecurityAudit", []Topic{TopicAudit})

	if err := obs.PruneSecurityAudits(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("PruneSecurityAudits failed: %v", err)
	}
	assertPublishedTopics(t, sub, "PruneSecurityAudits", []Topic{TopicAudit})

	// Prune operations publish Events/Analytics and Analytics respectively.
	if err := obs.PruneAuditEvents(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("PruneAuditEvents failed: %v", err)
	}
	assertPublishedTopics(t, sub, "PruneAuditEvents", []Topic{TopicAnalytics, TopicEvents})

	if err := obs.PruneWebhookDeliveries(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("PruneWebhookDeliveries failed: %v", err)
	}
	assertPublishedTopics(t, sub, "PruneWebhookDeliveries", []Topic{TopicAnalytics})
}

func assertAccessOpsPublishes(t *testing.T, obs store.Store, sub *Subscriber) {
	t.Helper()
	// Auth/access mutators publish TopicAccess; RotateAuthSession and TouchUserLastLogin do not.
	accessOps := []struct {
		name string
		fn   func() error
	}{
		{"UpsertUserByExternal", func() error {
			_, e := obs.UpsertUserByExternal(context.Background(), domain.User{Username: "a"}, "viewer")
			return e
		}},
		{"UpdateUserRoleAndStatus", func() error {
			_, e := obs.UpdateUserRoleAndStatus(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001", "admin", false)
			return e
		}},
		{"CreateUser", func() error { _, e := obs.CreateUser(context.Background(), domain.User{Username: "u"}); return e }},
		{"DeleteUser", func() error { return obs.DeleteUser(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001") }},
		{"CreateRole", func() error {
			_, e := obs.CreateRole(context.Background(), domain.RoleRecord{Slug: "r"}, nil)
			return e
		}},
		{"UpdateRole", func() error { _, e := obs.UpdateRole(context.Background(), domain.RoleRecord{ID: "r"}); return e }},
		{"DeleteRole", func() error { return obs.DeleteRole(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001") }},
		{"SetRolePermissions", func() error {
			_, e := obs.SetRolePermissions(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001", []string{"dashboard.read"})
			return e
		}},
		{"CreateAuthSession", func() error { _, e := obs.CreateAuthSession(context.Background(), domain.AuthSession{}); return e }},
		{"RevokeAuthSessionFamily", func() error { return obs.RevokeAuthSessionFamily(context.Background(), "fam") }},
		{"CreateAPIToken", func() error { _, e := obs.CreateAPIToken(context.Background(), domain.APIToken{}); return e }},
		{"RevokeAPIToken", func() error {
			return obs.RevokeAPIToken(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001", "0195b4e2-3d9a-7000-8000-000000000001", true)
		}},
		{"CreatePasskey", func() error { _, e := obs.CreatePasskey(context.Background(), domain.PasskeyCredential{}); return e }},
		{"RenamePasskey", func() error {
			_, e := obs.RenamePasskey(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001", "0195b4e2-3d9a-7000-8000-000000000001", true, "k")
			return e
		}},
		{"DeletePasskey", func() error {
			return obs.DeletePasskey(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001", "0195b4e2-3d9a-7000-8000-000000000001", true)
		}},
		{"ApproveCLIAuthRequest", func() error {
			_, e := obs.ApproveCLIAuthRequest(context.Background(), "id", "0195b4e2-3d9a-7000-8000-000000000001", "viewer", nil, 7, "h", time.Now())
			return e
		}},
		{"DenyCLIAuthRequest", func() error { return obs.DenyCLIAuthRequest(context.Background(), "id") }},
		{"ConsumeCLIAuthRequest", func() error { _, e := obs.ConsumeCLIAuthRequest(context.Background(), "id"); return e }},
		{"CreateOAuthClient", func() error { _, e := obs.CreateOAuthClient(context.Background(), domain.OAuthClient{}); return e }},
	}
	for _, op := range accessOps {
		if err := op.fn(); err != nil {
			t.Fatalf("%s failed: %v", op.name, err)
		}
		assertPublishedTopics(t, sub, op.name, []Topic{TopicAccess})
	}

	if _, _, err := obs.RotateAuthSession(context.Background(), "old", "new", time.Now(), "ua", "127.0.0.1"); err != nil {
		t.Fatalf("RotateAuthSession failed: %v", err)
	}
	if err := obs.TouchUserLastLogin(context.Background(), "0195b4e2-3d9a-7000-8000-000000000001", time.Now()); err != nil {
		t.Fatalf("TouchUserLastLogin failed: %v", err)
	}
	assertNoPublish(t, sub, "RotateAuthSession/TouchUserLastLogin")
}

type maintenanceStubStore struct {
	stubStore
	walCalled      bool
	optimizeCalled bool
	pruneItems     int64
	pruneBatches   int64
	sizeCapRes     store.DBSizeCapResult
}

func (m *maintenanceStubStore) CheckpointWAL(_ context.Context) error {
	m.walCalled = true
	return m.err
}

func (m *maintenanceStubStore) PruneTerminalQueueHistory(_ context.Context, _ time.Time) (int64, int64, error) {
	return m.pruneItems, m.pruneBatches, m.err
}

func (m *maintenanceStubStore) EnforceDBSizeCap(_ context.Context, _ int64, _ time.Time) (store.DBSizeCapResult, error) {
	return m.sizeCapRes, m.err
}

func (m *maintenanceStubStore) Optimize(_ context.Context) error {
	m.optimizeCalled = true
	return m.err
}

func TestObserveStoreForwardsMaintenanceInterfaces(t *testing.T) {
	ctx := context.Background()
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

	assertSQLiteMaintenanceForwarding(ctx, t, broker, sub)
	assertStubMaintenanceForwarding(ctx, t, broker, sub)
	assertPlainMaintenanceNoOps(ctx, t, broker, sub)
}

func assertSQLiteMaintenanceForwarding(ctx context.Context, t *testing.T, broker *Broker, sub *Subscriber) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "observer.db")
	st, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	obs := ObserveStore(st, broker)
	cp, ok := obs.(store.WALCheckpointer)
	if !ok {
		t.Fatal("observedStore must satisfy store.WALCheckpointer")
	}
	hm, ok := obs.(store.HistoryMaintainer)
	if !ok {
		t.Fatal("observedStore must satisfy store.HistoryMaintainer")
	}

	if err := cp.CheckpointWAL(ctx); err != nil {
		t.Fatalf("CheckpointWAL failed: %v", err)
	}
	if err := hm.Optimize(ctx); err != nil {
		t.Fatalf("Optimize failed: %v", err)
	}

	aged := time.Now().UTC().Add(-400 * 24 * time.Hour)
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       1,
		BaseBranch:     "main",
		HeadBranch:     "feat/old",
		HeadSHA:        "abc123",
		State:          domain.StateMerged,
		EnqueuedAt:     aged,
		StateEnteredAt: aged,
		CompletedAt:    aged,
		UpdatedAt:      aged,
	}); err != nil {
		t.Fatalf("seed aged queue item: %v", err)
	}

	prunedItems, prunedBatches, err := hm.PruneTerminalQueueHistory(ctx, time.Now().UTC().Add(-30*24*time.Hour))
	if err != nil || prunedItems != 1 || prunedBatches != 0 {
		t.Fatalf("PruneTerminalQueueHistory = (%d, %d, %v), want (1, 0, nil)", prunedItems, prunedBatches, err)
	}
	assertPublishedTopics(t, sub, "PruneTerminalQueueHistory", []Topic{TopicAnalytics, TopicEvents, TopicOverview, TopicQueues})

	prunedItems, prunedBatches, err = hm.PruneTerminalQueueHistory(ctx, time.Now().UTC().Add(-30*24*time.Hour))
	if err != nil || prunedItems != 0 || prunedBatches != 0 {
		t.Fatalf("expected no-op second prune, got items=%d batches=%d err=%v", prunedItems, prunedBatches, err)
	}
	assertNoPublish(t, sub, "PruneTerminalQueueHistory no-op")

	if _, err := hm.EnforceDBSizeCap(ctx, 512<<20, time.Now().UTC().Add(-7*24*time.Hour)); err != nil {
		t.Fatalf("EnforceDBSizeCap failed: %v", err)
	}
	assertNoPublish(t, sub, "EnforceDBSizeCap under cap")
}

func assertStubMaintenanceForwarding(ctx context.Context, t *testing.T, broker *Broker, sub *Subscriber) {
	t.Helper()
	mStub := &maintenanceStubStore{
		sizeCapRes: store.DBSizeCapResult{PrunedAudits: 3},
	}
	mObs := ObserveStore(mStub, broker)
	if err := mObs.(store.WALCheckpointer).CheckpointWAL(ctx); err != nil || !mStub.walCalled {
		t.Fatalf("stub CheckpointWAL failed: called=%v err=%v", mStub.walCalled, err)
	}
	if err := mObs.(store.HistoryMaintainer).Optimize(ctx); err != nil || !mStub.optimizeCalled {
		t.Fatalf("stub Optimize failed: called=%v err=%v", mStub.optimizeCalled, err)
	}
	if _, err := mObs.(store.HistoryMaintainer).EnforceDBSizeCap(ctx, 1024, time.Now().UTC()); err != nil {
		t.Fatalf("stub EnforceDBSizeCap failed: %v", err)
	}
	assertPublishedTopics(t, sub, "EnforceDBSizeCap pruned", []Topic{TopicAnalytics, TopicEvents, TopicOverview, TopicQueues})
}

func assertPlainMaintenanceNoOps(ctx context.Context, t *testing.T, broker *Broker, sub *Subscriber) {
	t.Helper()
	plainObs := ObserveStore(&stubStore{}, broker)
	if err := plainObs.(store.WALCheckpointer).CheckpointWAL(ctx); err != nil {
		t.Fatalf("plain CheckpointWAL err = %v", err)
	}
	if items, batches, err := plainObs.(store.HistoryMaintainer).PruneTerminalQueueHistory(ctx, time.Now().UTC()); err != nil || items != 0 || batches != 0 {
		t.Fatalf("plain PruneTerminalQueueHistory = (%d, %d, %v)", items, batches, err)
	}
	if res, err := plainObs.(store.HistoryMaintainer).EnforceDBSizeCap(ctx, 1024, time.Now().UTC()); err != nil || res != (store.DBSizeCapResult{}) {
		t.Fatalf("plain EnforceDBSizeCap = (%+v, %v)", res, err)
	}
	if err := plainObs.(store.HistoryMaintainer).Optimize(ctx); err != nil {
		t.Fatalf("plain Optimize err = %v", err)
	}
	assertNoPublish(t, sub, "plain optional no-ops")
}
