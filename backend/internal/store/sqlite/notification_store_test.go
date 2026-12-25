package sqlite_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestNotificationChannelsCRUDAndValidation(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	allEvents := domain.AllNotifyEvents()
	if len(allEvents) != 11 {
		t.Fatalf("expected 11 canonical notify events, got %d: %v", len(allEvents), allEvents)
	}
	settings := domain.DefaultSystemSettings()
	settings.NotifyEvents = allEvents
	if err := settings.Validate(); err != nil {
		t.Fatalf("SystemSettings.Validate rejected canonical events: %v", err)
	}

	created := mustCreateTestChannel(ctx, t, st, domain.NotificationChannel{
		Name:         "Ops Slack",
		Kind:         domain.NotifyKindSlack,
		Enabled:      true,
		TargetURL:    "https://hooks.slack.com/services/T000/B000/XXX",
		Secret:       "slack-secret",
		Config:       map[string]any{"username": "MergeRail"},
		Events:       []string{domain.NotifyEventPREjected, domain.NotifyEventQueueStuck, domain.NotifyEventQueuePaused},
		RepoPatterns: []string{"acme/*", "platform/core"},
	})
	if !businessid.Valid(created.ID) {
		t.Fatalf("expected canonical UUIDv7 channel ID, got %q", created.ID)
	}
	if !created.HasSecret || created.Secret != "slack-secret" {
		t.Fatalf("expected HasSecret=true and secret preserved, got %+v", created)
	}
	if redacted := created.Redacted(); redacted.Secret != "" || !redacted.HasSecret {
		t.Fatalf("Redacted() should clear secret and keep HasSecret=true, got %+v", redacted)
	}

	smtpCh := mustCreateTestChannel(ctx, t, st, domain.NotificationChannel{
		Name:      "Alert Email",
		Kind:      domain.NotifyKindSMTP,
		Enabled:   false,
		TargetURL: "smtp.example.com:587",
		Secret:    "smtp-pass",
		Config: map[string]any{
			"from":     "mergerail@example.com",
			"to":       []string{"oncall@example.com", "ops@example.com"},
			"username": "mailer",
			"starttls": true,
		},
		Events: allEvents,
	})

	assertChannelReadAndList(ctx, t, st, created, smtpCh)
	assertChannelUpdateAndDelete(ctx, t, st, created)
	assertInvalidNotificationChannels(ctx, t, st)
}

func mustCreateTestChannel(ctx context.Context, t *testing.T, st *sqlite.Store, ch domain.NotificationChannel) domain.NotificationChannel {
	t.Helper()
	created, err := st.CreateNotificationChannel(ctx, ch)
	if err != nil {
		t.Fatalf("CreateNotificationChannel(%s) failed: %v", ch.Name, err)
	}
	return created
}

func assertChannelReadAndList(ctx context.Context, t *testing.T, st *sqlite.Store, slackCh, smtpCh domain.NotificationChannel) {
	t.Helper()
	// Case-insensitive unique name constraint on create.
	if _, err := st.CreateNotificationChannel(ctx, domain.NotificationChannel{
		Name:      "ops slack",
		Kind:      domain.NotifyKindDiscord,
		Enabled:   true,
		TargetURL: "https://discord.com/api/webhooks/1/2",
		Events:    []string{domain.NotifyEventPREjected},
	}); !errors.Is(err, domain.ErrNotificationChannelAlreadyExists) {
		t.Fatalf("expected ErrNotificationChannelAlreadyExists, got %v", err)
	}

	got, err := st.GetNotificationChannel(ctx, slackCh.ID)
	if err != nil || got == nil {
		t.Fatalf("GetNotificationChannel failed: ch=%v err=%v", got, err)
	}
	if got.Name != "Ops Slack" || len(got.RepoPatterns) != 2 || got.Config["username"] != "MergeRail" {
		t.Fatalf("unexpected fetched channel: %+v", got)
	}
	if missing, err := st.GetNotificationChannel(ctx, "01900000-0000-7000-8000-999999999999"); err != nil || missing != nil {
		t.Fatalf("expected (nil, nil) for missing channel, got (%v, %v)", missing, err)
	}

	list, err := st.ListNotificationChannels(ctx)
	if err != nil {
		t.Fatalf("ListNotificationChannels failed: %v", err)
	}
	if len(list) != 2 || list[0].ID != smtpCh.ID || list[1].ID != slackCh.ID {
		t.Fatalf("expected channels ordered by lower(name), got %+v", list)
	}
}

func assertChannelUpdateAndDelete(ctx context.Context, t *testing.T, st *sqlite.Store, created domain.NotificationChannel) {
	t.Helper()
	updated, err := st.UpdateNotificationChannel(ctx, domain.NotificationChannel{
		ID:           created.ID,
		Name:         "Ops Slack Primary",
		Kind:         domain.NotifyKindSlack,
		Enabled:      false,
		TargetURL:    "https://hooks.slack.com/services/T000/B000/YYY",
		Secret:       "",
		Config:       map[string]any{"username": "MergeRailBot"},
		Events:       []string{domain.NotifyEventBreakGlassUsed, domain.NotifyEventTokenReplayDetected},
		RepoPatterns: []string{},
	})
	if err != nil {
		t.Fatalf("UpdateNotificationChannel failed: %v", err)
	}
	if updated.Name != "Ops Slack Primary" || updated.Enabled || updated.HasSecret {
		t.Fatalf("unexpected updated channel: %+v", updated)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("expected created_at preserved: got %v want %v", updated.CreatedAt, created.CreatedAt)
	}

	// Update conflict against another channel's name.
	if _, err := st.UpdateNotificationChannel(ctx, domain.NotificationChannel{
		ID:        created.ID,
		Name:      "alert email",
		Kind:      domain.NotifyKindSlack,
		TargetURL: "https://hooks.slack.com/services/T000/B000/YYY",
	}); !errors.Is(err, domain.ErrNotificationChannelAlreadyExists) {
		t.Fatalf("expected ErrNotificationChannelAlreadyExists on rename collision, got %v", err)
	}

	if _, err := st.UpdateNotificationChannel(ctx, domain.NotificationChannel{
		ID:        "01900000-0000-7000-8000-999999999999",
		Name:      "Ghost",
		Kind:      domain.NotifyKindSlack,
		TargetURL: "https://hooks.slack.com/services/T000/B000/ZZZ",
	}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on update missing channel, got %v", err)
	}
	if err := st.DeleteNotificationChannel(ctx, created.ID); err != nil {
		t.Fatalf("DeleteNotificationChannel failed: %v", err)
	}
	if err := st.DeleteNotificationChannel(ctx, created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}

func assertInvalidNotificationChannels(ctx context.Context, t *testing.T, st *sqlite.Store) {
	t.Helper()
	invalidCases := []domain.NotificationChannel{
		{Name: "", Kind: domain.NotifyKindSlack, TargetURL: "https://example.com/hook"},
		{Name: "bad-kind", Kind: "pagerduty", TargetURL: "https://example.com/hook"},
		{Name: "bad-url", Kind: domain.NotifyKindGenericWebhook, TargetURL: "ftp://example.com/hook"},
		{Name: "bad-event", Kind: domain.NotifyKindSlack, TargetURL: "https://example.com/hook", Events: []string{"unknown_event"}},
		{Name: "bad-glob", Kind: domain.NotifyKindSlack, TargetURL: "https://example.com/hook", RepoPatterns: []string{"acme/[bad"}},
		{Name: "tg-no-chat", Kind: domain.NotifyKindTelegram, Secret: "123:abc"},
		{Name: "tg-no-token", Kind: domain.NotifyKindTelegram, Config: map[string]any{"chat_id": "-100123"}},
		{Name: "smtp-bad-host", Kind: domain.NotifyKindSMTP, TargetURL: "smtp.example.com", Config: map[string]any{"from": "a@b.com", "to": "c@d.com"}},
		{Name: "smtp-no-to", Kind: domain.NotifyKindSMTP, TargetURL: "smtp.example.com:587", Config: map[string]any{"from": "a@b.com"}},
	}
	for _, tc := range invalidCases {
		if _, err := st.CreateNotificationChannel(ctx, tc); !errors.Is(err, domain.ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy for %+v, got %v", tc, err)
		}
	}
}

func TestNotificationDeliveriesListFilterAndPrune(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "deliveries.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	ch := mustCreateTestChannel(ctx, t, st, domain.NotificationChannel{
		Name:      "Primary Webhook",
		Kind:      domain.NotifyKindGenericWebhook,
		Enabled:   true,
		TargetURL: "https://hooks.example.com/notify",
		Events:    []string{domain.NotifyEventPREjected},
	})
	now := time.Now().UTC().Truncate(time.Second)
	seedNotificationDeliveries(ctx, t, st, ch, now)

	page1, total, err := st.ListNotificationDeliveries(ctx, domain.NotificationDeliveryFilter{Limit: 2, Offset: 0})
	if err != nil || total != 3 || len(page1) != 2 {
		t.Fatalf("page1 failed: total=%d len=%d err=%v", total, len(page1), err)
	}
	if page1[0].Event != domain.NotifyEventStorageCapEnforced || page1[1].Event != domain.NotifyEventCITimeoutSpike {
		t.Fatalf("unexpected order on page1: %+v", page1)
	}

	page2, total, err := st.ListNotificationDeliveries(ctx, domain.NotificationDeliveryFilter{Limit: 2, Offset: 2})
	if err != nil || total != 3 || len(page2) != 1 || page2[0].Event != domain.NotifyEventPREjected {
		t.Fatalf("unexpected page2: total=%d items=%+v err=%v", total, page2, err)
	}

	failed, total, err := st.ListNotificationDeliveries(ctx, domain.NotificationDeliveryFilter{
		ChannelID:    ch.ID,
		Status:       string(domain.NotifyDeliveryStatusFailed),
		RepoFullName: "ACME/WEB",
	})
	if err != nil || total != 1 || len(failed) != 1 || failed[0].Attempts != 3 || failed[0].HTTPStatus != 503 {
		t.Fatalf("unexpected filtered deliveries: total=%d items=%+v err=%v", total, failed, err)
	}

	if err := st.PruneNotificationDeliveries(ctx, now.Add(-24*time.Hour)); err != nil {
		t.Fatalf("PruneNotificationDeliveries failed: %v", err)
	}
	remaining, total, err := st.ListNotificationDeliveries(ctx, domain.NotificationDeliveryFilter{})
	if err != nil || total != 2 || len(remaining) != 2 {
		t.Fatalf("expected 2 deliveries remaining after prune, got total=%d items=%+v err=%v", total, remaining, err)
	}
}

func seedNotificationDeliveries(ctx context.Context, t *testing.T, st *sqlite.Store, ch domain.NotificationChannel, now time.Time) {
	t.Helper()
	records := []domain.NotificationDelivery{
		{
			ChannelID:    ch.ID,
			ChannelName:  ch.Name,
			ChannelKind:  ch.Kind,
			Event:        domain.NotifyEventPREjected,
			RepoFullName: "acme/api",
			Status:       domain.NotifyDeliveryStatusSent,
			HTTPStatus:   200,
			Attempts:     1,
			CreatedAt:    now.Add(-48 * time.Hour),
		},
		{
			ChannelID:    ch.ID,
			ChannelName:  ch.Name,
			ChannelKind:  ch.Kind,
			Event:        domain.NotifyEventCITimeoutSpike,
			RepoFullName: "acme/web",
			Status:       domain.NotifyDeliveryStatusFailed,
			HTTPStatus:   503,
			Attempts:     3,
			ErrorMessage: "webhook returned HTTP 503",
			CreatedAt:    now.Add(-2 * time.Hour),
		},
		{
			ChannelID:    "",
			ChannelName:  "legacy_webhook",
			ChannelKind:  domain.NotifyKindGenericWebhook,
			Event:        domain.NotifyEventStorageCapEnforced,
			RepoFullName: "",
			Status:       domain.NotifyDeliveryStatusSent,
			HTTPStatus:   204,
			Attempts:     1,
			CreatedAt:    now.Add(-10 * time.Minute),
		},
	}
	for _, rec := range records {
		if err := st.AppendNotificationDelivery(ctx, rec); err != nil {
			t.Fatalf("AppendNotificationDelivery failed: %v", err)
		}
	}
}
