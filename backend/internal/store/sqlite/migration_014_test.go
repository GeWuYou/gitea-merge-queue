package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestMigration014_LocalizedMessageFieldsRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "m014.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	now := time.Now().UTC().Truncate(time.Second)
	assertMigration014AuditEvents(ctx, t, st, now)
	assertMigration014SecurityAudits(ctx, t, st, now)
	assertMigration014QueueItem(ctx, t, st, now)
	assertMigration014QueueBatch(ctx, t, st, now)
}

func assertMigration014AuditEvents(ctx context.Context, t *testing.T, st *Store, now time.Time) {
	t.Helper()
	if err := st.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  "acme/app",
		PRNumber:      42,
		Kind:          string(domain.QueueEventMerged),
		FromState:     string(domain.StateMerging),
		ToState:       string(domain.StateMerged),
		HeadSHA:       "abcdef123456",
		Message:       "Merged PR #42 (merge_sha=abcdef1)",
		MessageKey:    "event_msg.merged",
		MessageParams: map[string]string{"pr": "42", "sha": "abcdef1"},
		CreatedAt:     now,
	}); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}
	events, _, err := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", Limit: 10})
	if err != nil || len(events) != 1 {
		t.Fatalf("ListEvents: len=%d err=%v", len(events), err)
	}
	if events[0].MessageKey != "event_msg.merged" || events[0].MessageParams["pr"] != "42" || events[0].MessageParams["sha"] != "abcdef1" {
		t.Fatalf("unexpected AuditEvent localized fields: key=%q params=%v", events[0].MessageKey, events[0].MessageParams)
	}
}

func assertMigration014SecurityAudits(ctx context.Context, t *testing.T, st *Store, now time.Time) {
	t.Helper()
	if err := st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryPolicy,
		Action:        domain.AuditActionPolicyPoolUpdated,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorUser,
		ActorName:     "alice",
		TargetType:    "pool",
		TargetID:      "default",
		Summary:       `Saved runner pool "default" (max_active=2, enabled=true)`,
		SummaryKey:    "audit_summary.pool_updated",
		SummaryParams: map[string]string{"pool": "default", "max_active": "2", "enabled": "true"},
		CreatedAt:     now,
	}); err != nil {
		t.Fatalf("AppendSecurityAudit: %v", err)
	}
	if err := st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryAccess,
		Action:     domain.AuditActionLogout,
		Result:     domain.AuditResultSuccess,
		ActorType:  domain.AuditActorUser,
		ActorName:  "legacy",
		TargetType: "session",
		Summary:    "Legacy logout entry",
		CreatedAt:  now.Add(-time.Second),
	}); err != nil {
		t.Fatalf("AppendSecurityAudit legacy: %v", err)
	}
	audits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Limit: 10})
	if err != nil || len(audits) != 2 {
		t.Fatalf("ListSecurityAudits: len=%d err=%v", len(audits), err)
	}
	if audits[0].SummaryKey != "audit_summary.pool_updated" || audits[0].SummaryParams["pool"] != "default" {
		t.Fatalf("unexpected SecurityAuditLog localized fields: key=%q params=%v", audits[0].SummaryKey, audits[0].SummaryParams)
	}
	if audits[1].SummaryKey != "" || len(audits[1].SummaryParams) != 0 || audits[1].Summary != "Legacy logout entry" {
		t.Fatalf("unexpected legacy SecurityAuditLog: %+v", audits[1])
	}
}

func assertMigration014QueueItem(ctx context.Context, t *testing.T, st *Store, now time.Time) {
	t.Helper()
	item, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:        "acme/app",
		PRNumber:            7,
		Title:               "feat: localize",
		BaseBranch:          "main",
		HeadSHA:             "h7",
		State:               domain.StateWaitingCI,
		LastError:           "Merge rejected",
		LastErrorKey:        "queue_err.merge_rejected",
		LastErrorParams:     map[string]string{"detail": "405"},
		LastCISummary:       "Waiting for CI",
		LastCISummaryKey:    "ci.waiting_verified_actions_run",
		LastCISummaryParams: map[string]string{"check": "test"},
		EnqueuedAt:          now,
		StateEnteredAt:      now,
	})
	if err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}
	gotItem, err := st.GetOpenQueueItem(ctx, "acme/app", item.PRNumber)
	if err != nil || gotItem == nil {
		t.Fatalf("GetOpenQueueItem: item=%v err=%v", gotItem, err)
	}
	if gotItem.LastErrorKey != "queue_err.merge_rejected" || gotItem.LastErrorParams["detail"] != "405" ||
		gotItem.LastCISummaryKey != "ci.waiting_verified_actions_run" || gotItem.LastCISummaryParams["check"] != "test" {
		t.Fatalf("unexpected QueueItem localized fields: %+v", gotItem)
	}
}

func assertMigration014QueueBatch(ctx context.Context, t *testing.T, st *Store, now time.Time) {
	t.Helper()
	batch, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:        "acme/app",
		BaseBranch:          "main",
		BaseSHA:             "b0",
		State:               domain.BatchWaitingCI,
		MemberPRs:           []int{7},
		LastError:           "Merge write pending candidate PR readback",
		LastErrorKey:        "queue_err.merge_write_pending_candidate_readback",
		LastCISummary:       "Waiting for batch PR #10 CI",
		LastCISummaryKey:    "ci.batch_waiting_ci",
		LastCISummaryParams: map[string]string{"ref": "B-1", "pr": "10"},
		CreatedAt:           now,
		StateEnteredAt:      now,
		UpdatedAt:           now,
	})
	if err != nil {
		t.Fatalf("CreateBatch: %v", err)
	}
	activeBatches, err := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if err != nil || len(activeBatches) != 1 || activeBatches[0].ID != batch.ID {
		t.Fatalf("ListActiveBatchesByRepo: %+v err=%v", activeBatches, err)
	}
	b := activeBatches[0]
	if b.LastErrorKey != "queue_err.merge_write_pending_candidate_readback" || b.LastCISummaryKey != "ci.batch_waiting_ci" || b.LastCISummaryParams["pr"] != "10" {
		t.Fatalf("unexpected QueueBatch localized fields: %+v", b)
	}
}
