package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestMigration019SchemaAndIndexes(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "mig019.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var count int
	if err := st.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '019_bisect_dlq_token_scope.sql'`,
	).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected migration 019 applied, count=%d err=%v", count, err)
	}

	for _, idx := range []string{
		"idx_webhook_deliveries_outcome_id",
		"idx_webhook_deliveries_repo_id",
	} {
		var name string
		if err := st.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&name); err != nil || name != idx {
			t.Fatalf("expected index %s to exist, got name=%q err=%v", idx, name, err)
		}
	}
}

func TestMigration019QueueBatchBisectFields(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "bisect.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	parent, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:  "acme/app",
		BaseBranch:    "main",
		BaseSHA:       "base1",
		BatchBranch:   "mq-batch-parent",
		BatchPRNumber: 100,
		BatchHeadSHA:  "head1",
		State:         domain.BatchFallback,
		MemberPRs:     []int{1, 2, 3, 4},
	})
	if err != nil {
		t.Fatalf("CreateBatch parent: %v", err)
	}
	if parent.CandidateKind != domain.CandidateKindBatch {
		t.Fatalf("expected default CandidateKind=batch, got %q", parent.CandidateKind)
	}

	child, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:   "acme/app",
		BaseBranch:     "main",
		BaseSHA:        "base1",
		TrainPosition:  0,
		CandidateKind:  domain.CandidateKindBisect,
		BisectParentID: parent.ID,
		BisectSide:     "left",
		BisectDepth:    1,
		BatchBranch:    "mq-batch-left",
		BatchPRNumber:  101,
		BatchHeadSHA:   "head2",
		State:          domain.BatchWaitingCI,
		MemberPRs:      []int{1, 2},
	})
	if err != nil {
		t.Fatalf("CreateBatch child: %v", err)
	}

	got, err := st.GetActiveBatch(ctx, "acme/app", "main")
	if err != nil || got == nil {
		t.Fatalf("GetActiveBatch: got=%+v err=%v", got, err)
	}
	if got.CandidateKind != domain.CandidateKindBisect ||
		got.BisectParentID != parent.ID ||
		got.BisectSide != "left" ||
		got.BisectDepth != 1 {
		t.Fatalf("unexpected bisect fields: %+v", got)
	}

	child.BisectSide = "right"
	child.BisectDepth = 2
	child.CandidateKind = domain.CandidateKindPriority
	if err := st.UpdateBatch(ctx, child); err != nil {
		t.Fatalf("UpdateBatch: %v", err)
	}

	all, err := st.ListActiveBatchesByRepo(ctx, "ACME/APP")
	if err != nil || len(all) != 1 {
		t.Fatalf("ListActiveBatchesByRepo: len=%d err=%v", len(all), err)
	}
	if all[0].CandidateKind != domain.CandidateKindPriority || all[0].BisectSide != "right" || all[0].BisectDepth != 2 {
		t.Fatalf("unexpected updated bisect fields: %+v", all[0])
	}
}

func TestMigration019WebhookDeliveriesDLQAndReplay(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "dlq.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	entries := []domain.WebhookDelivery{
		{
			DeliveryID:   "deliv-1",
			Event:        "pull_request",
			EventType:    "pull_request_sync",
			Action:       "synchronized",
			RepoFullName: "Acme/App",
			Outcome:      "accepted",
			HTTPStatus:   202,
			DurationMS:   12,
			Message:      "reconciliation queued",
			PayloadJSON:  `{"action":"synchronized","repository":{"full_name":"Acme/App"}}`,
			CreatedAt:    t0,
		},
		{
			DeliveryID:   "deliv-2",
			Event:        "issue_comment",
			Action:       "created",
			RepoFullName: "Acme/App",
			Outcome:      "ignored",
			HTTPStatus:   200,
			DurationMS:   4,
			Message:      "ignored non-command PR comment",
			PayloadJSON:  `{"action":"created"}`,
			CreatedAt:    t0.Add(time.Second),
		},
		{
			DeliveryID:   "deliv-3",
			Event:        "status",
			RepoFullName: "Other/Svc",
			Outcome:      "bad_request",
			HTTPStatus:   400,
			DurationMS:   2,
			Message:      "invalid json payload",
			CreatedAt:    t0.Add(2 * time.Second),
		},
	}
	for _, d := range entries {
		if err := st.AppendWebhookDelivery(ctx, d); err != nil {
			t.Fatalf("AppendWebhookDelivery %s: %v", d.DeliveryID, err)
		}
	}

	list, total, err := st.ListWebhookDeliveries(ctx, domain.WebhookDeliveryFilter{
		Repo:  "acme/app",
		Limit: 10,
	})
	if err != nil || total != 2 || len(list) != 2 {
		t.Fatalf("ListWebhookDeliveries by repo: total=%d len=%d err=%v", total, len(list), err)
	}
	if list[0].DeliveryID != "deliv-2" || list[1].DeliveryID != "deliv-1" {
		t.Fatalf("expected newest-first order, got %+v", list)
	}
	if list[1].HTTPStatus != 202 || list[1].DurationMS != 12 || list[1].PayloadJSON == "" {
		t.Fatalf("expected persisted telemetry fields, got %+v", list[1])
	}

	filtered, total2, err := st.ListWebhookDeliveries(ctx, domain.WebhookDeliveryFilter{
		Outcome: "bad_request",
		Event:   "status",
	})
	if err != nil || total2 != 1 || len(filtered) != 1 || filtered[0].DeliveryID != "deliv-3" {
		t.Fatalf("ListWebhookDeliveries by outcome+event: total=%d items=%+v err=%v", total2, filtered, err)
	}

	got, err := st.GetWebhookDelivery(ctx, list[1].ID)
	if err != nil || got == nil || got.DeliveryID != "deliv-1" {
		t.Fatalf("GetWebhookDelivery: got=%+v err=%v", got, err)
	}
	missing, err := st.GetWebhookDelivery(ctx, 999999)
	if err != nil || missing != nil {
		t.Fatalf("expected nil for missing delivery, got=%+v err=%v", missing, err)
	}

	replayTime := t0.Add(5 * time.Minute)
	if err := st.MarkWebhookDeliveryReplayed(ctx, list[1].ID, "alice", replayTime); err != nil {
		t.Fatalf("MarkWebhookDeliveryReplayed: %v", err)
	}
	replayed, err := st.GetWebhookDelivery(ctx, list[1].ID)
	if err != nil || replayed == nil || replayed.ReplayedBy != "alice" || replayed.ReplayedAt == nil || !replayed.ReplayedAt.Equal(replayTime) {
		t.Fatalf("expected replay metadata persisted, got %+v err=%v", replayed, err)
	}
	if err := st.MarkWebhookDeliveryReplayed(ctx, 999999, "alice", replayTime); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing delivery replay, got %v", err)
	}
}

func TestMigration019AllowedReposRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "scopes.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	user, err := st.UpsertUserByExternal(ctx, domain.User{
		Username: "alice", Source: "gitea_oauth", ExternalID: "u-1", Role: "admin",
	}, "viewer")
	if err != nil {
		t.Fatalf("UpsertUserByExternal: %v", err)
	}

	wantRepos := []string{"acme/*", "org/special-repo"}
	assertAPITokenAllowedRepos(ctx, t, st, user.ID, wantRepos)
	assertAuthSessionAllowedRepos(ctx, t, st, user.ID, wantRepos)
	assertCLIAuthAllowedRepos(ctx, t, st, user.ID, wantRepos)
}

func assertAPITokenAllowedRepos(ctx context.Context, t *testing.T, st *Store, userID string, wantRepos []string) {
	t.Helper()
	tok, err := st.CreateAPIToken(ctx, domain.APIToken{
		Name:         "scoped-bot",
		UserID:       userID,
		Role:         "operator",
		Scopes:       []string{"queues.operate"},
		AllowedRepos: wantRepos,
		TokenPrefix:  "mrk_12345678",
		TokenHash:    "hash-scoped-tok",
	})
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	byHash, err := st.FindAPITokenByHash(ctx, "hash-scoped-tok")
	if err != nil || byHash == nil || !reflect.DeepEqual(byHash.AllowedRepos, wantRepos) {
		t.Fatalf("FindAPITokenByHash allowed_repos mismatch: got=%+v err=%v", byHash, err)
	}
	byID, err := st.FindAPITokenByID(ctx, tok.ID)
	if err != nil || byID == nil || !reflect.DeepEqual(byID.AllowedRepos, wantRepos) {
		t.Fatalf("FindAPITokenByID allowed_repos mismatch: got=%+v err=%v", byID, err)
	}
	listed, err := st.ListAPITokens(ctx, userID)
	if err != nil || len(listed) != 1 || !reflect.DeepEqual(listed[0].AllowedRepos, wantRepos) {
		t.Fatalf("ListAPITokens allowed_repos mismatch: got=%+v err=%v", listed, err)
	}
}

func assertAuthSessionAllowedRepos(ctx context.Context, t *testing.T, st *Store, userID string, wantRepos []string) {
	t.Helper()
	exp := time.Now().UTC().Add(24 * time.Hour)
	_, err := st.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:     "0195b4e2-3d9a-7000-8000-000000000101",
		UserID:       userID,
		TokenHash:    "sess-hash-1",
		ExpiresAt:    exp,
		SessionKind:  "cli",
		ClientName:   "mergerail-cli",
		RoleCap:      "operator",
		Scopes:       []string{"queues.read"},
		AllowedRepos: wantRepos,
	})
	if err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}
	fam, err := st.GetAuthSessionFamilyStatus(ctx, "0195b4e2-3d9a-7000-8000-000000000101")
	if err != nil || !fam.Active || !reflect.DeepEqual(fam.AllowedRepos, wantRepos) {
		t.Fatalf("GetAuthSessionFamilyStatus allowed_repos mismatch: got=%+v err=%v", fam, err)
	}
	rotated, _, err := st.RotateAuthSession(ctx, "sess-hash-1", "sess-hash-2", exp, "ua", "127.0.0.1")
	if err != nil || !reflect.DeepEqual(rotated.AllowedRepos, wantRepos) {
		t.Fatalf("RotateAuthSession must preserve allowed_repos: got=%+v err=%v", rotated, err)
	}
	activeSessions, err := st.ListActiveAuthSessions(ctx, userID)
	if err != nil || len(activeSessions) != 1 || !reflect.DeepEqual(activeSessions[0].AllowedRepos, wantRepos) {
		t.Fatalf("ListActiveAuthSessions allowed_repos mismatch: got=%+v err=%v", activeSessions, err)
	}
}

func assertCLIAuthAllowedRepos(ctx context.Context, t *testing.T, st *Store, userID string, wantRepos []string) {
	t.Helper()
	exp := time.Now().UTC().Add(24 * time.Hour)
	req, err := st.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		UserCode:       "ABCD-EFGH",
		DeviceCodeHash: "dev-hash-1",
		CodeChallenge:  "challenge-1234567890123456789012345678901234567890123",
		ClientName:     "cli-test",
		ExpiresAt:      exp,
	})
	if err != nil {
		t.Fatalf("CreateCLIAuthRequest: %v", err)
	}
	approved, err := st.ApproveCLIAuthRequestWithRepos(ctx, req.ID, userID, "operator", []string{"queues.read"}, wantRepos, 7, "code-hash-1", exp)
	if err != nil || !reflect.DeepEqual(approved.AllowedRepos, wantRepos) {
		t.Fatalf("ApproveCLIAuthRequestWithRepos allowed_repos mismatch: got=%+v err=%v", approved, err)
	}
	consumed, err := st.ConsumeCLIAuthRequest(ctx, req.ID)
	if err != nil || !reflect.DeepEqual(consumed.AllowedRepos, wantRepos) {
		t.Fatalf("ConsumeCLIAuthRequest allowed_repos mismatch: got=%+v err=%v", consumed, err)
	}
}
