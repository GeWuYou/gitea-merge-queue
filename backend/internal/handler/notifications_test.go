package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/notify"
)

func TestNotificationChannelsCRUDTestDeliveriesAndAudit(t *testing.T) {
	fx := newSystemSettingsTestFixture(t)
	notifier := notify.NewWebhookNotifier(nil, http.DefaultClient).WithStore(fx.st)
	fx.srv.WithNotifier(notifier)
	ctx := context.Background()

	adminActor := assertNotificationChannelsRBACDenied(t, fx)
	created := assertNotificationChannelCreateAndDuplicate(t, fx)
	assertNotificationChannelUpdatePreservesSecret(t, fx, created.ID)
	assertNotificationChannelTestAndDeliveries(t, fx, created.ID)
	assertNotificationChannelMCPDeleteAndAudits(ctx, t, fx, adminActor, created.ID)
}

func assertNotificationChannelsRBACDenied(t *testing.T, fx systemSettingsTestFixture) auth.Actor {
	t.Helper()
	ctx := context.Background()
	adminUser, err := fx.st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatalf("ensure break glass user: %v", err)
	}
	adminActor := auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}
	_, viewerToken, err := fx.srv.AuthService().CreateServiceAPIToken(ctx, adminActor, "notify-viewer-tok", auth.RoleViewer, nil, 7)
	if err != nil {
		t.Fatalf("create viewer token: %v", err)
	}
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/notifications/channels"},
		{http.MethodGet, "/api/v1/notifications/deliveries"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		req.Header.Set("Authorization", "Bearer "+viewerToken)
		rec := httptest.NewRecorder()
		fx.r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s viewer got %d, want 403", ep.method, ep.path, rec.Code)
		}
	}
	return adminActor
}

func assertNotificationChannelCreateAndDuplicate(t *testing.T, fx systemSettingsTestFixture) generated.NotificationChannel {
	t.Helper()
	createBody := `{
		"name": "ops-slack",
		"kind": "slack",
		"enabled": true,
		"target_url": "` + fx.hookURL + `",
		"secret": "top-secret-token",
		"events": ["pr_ejected", "queue_paused"],
		"repo_patterns": ["acme/*"]
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/channels", strings.NewReader(createBody))
	req.Header.Set("Authorization", "Bearer admin-token-val")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	fx.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create channel got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "top-secret-token") {
		t.Fatalf("create response leaked secret: %s", rec.Body.String())
	}
	var created generated.NotificationChannel
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created channel: %v", err)
	}
	if !created.HasSecret || created.Name != "ops-slack" || created.Kind != generated.NotificationChannelKindSlack {
		t.Fatalf("unexpected created channel: %+v", created)
	}

	dupReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/channels", strings.NewReader(createBody))
	dupReq.Header.Set("Authorization", "Bearer admin-token-val")
	dupReq.Header.Set("Content-Type", "application/json")
	dupRec := httptest.NewRecorder()
	fx.r.ServeHTTP(dupRec, dupReq)
	if dupRec.Code != http.StatusConflict || !strings.Contains(dupRec.Body.String(), "notify_channel_already_exists") {
		t.Fatalf("duplicate channel got %d body=%s", dupRec.Code, dupRec.Body.String())
	}
	return created
}

func assertNotificationChannelUpdatePreservesSecret(t *testing.T, fx systemSettingsTestFixture, channelID string) {
	t.Helper()
	updateBody := `{
		"name": "ops-slack",
		"kind": "slack",
		"enabled": true,
		"target_url": "` + fx.hookURL + `",
		"events": ["pr_ejected", "queue_paused", "token_replay_detected"],
		"repo_patterns": ["acme/*"]
	}`
	upReq := httptest.NewRequest(http.MethodPut, "/api/v1/notifications/channels/"+channelID, strings.NewReader(updateBody))
	upReq.Header.Set("Authorization", "Bearer admin-token-val")
	upReq.Header.Set("Content-Type", "application/json")
	upRec := httptest.NewRecorder()
	fx.r.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("update channel got %d body=%s", upRec.Code, upRec.Body.String())
	}
	var updated generated.NotificationChannel
	if err := json.Unmarshal(upRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated channel: %v", err)
	}
	if !updated.HasSecret || len(updated.Events) != 3 {
		t.Fatalf("update did not preserve secret or update events: %+v", updated)
	}
}

func assertNotificationChannelTestAndDeliveries(t *testing.T, fx systemSettingsTestFixture, channelID string) {
	t.Helper()
	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/channels/"+channelID+"/test", nil)
	testReq.Header.Set("Authorization", "Bearer admin-token-val")
	testRec := httptest.NewRecorder()
	fx.r.ServeHTTP(testRec, testReq)
	if testRec.Code != http.StatusOK {
		t.Fatalf("test channel got %d body=%s", testRec.Code, testRec.Body.String())
	}
	var testResp generated.NotificationChannelTestResponse
	if err := json.Unmarshal(testRec.Body.Bytes(), &testResp); err != nil {
		t.Fatalf("decode test resp: %v", err)
	}
	if !testResp.Ok || testResp.ChannelID != channelID {
		t.Fatalf("expected ok=true test response, got %+v", testResp)
	}

	delivReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/deliveries?channel_id="+channelID+"&status=sent", nil)
	delivReq.Header.Set("Authorization", "Bearer admin-token-val")
	delivRec := httptest.NewRecorder()
	fx.r.ServeHTTP(delivRec, delivReq)
	if delivRec.Code != http.StatusOK {
		t.Fatalf("list deliveries got %d body=%s", delivRec.Code, delivRec.Body.String())
	}
	var delivResp generated.NotificationDeliveryListResponse
	if err := json.Unmarshal(delivRec.Body.Bytes(), &delivResp); err != nil {
		t.Fatalf("decode deliveries: %v", err)
	}
	if delivResp.Total < 1 || len(delivResp.Deliveries) < 1 || delivResp.Deliveries[0].ChannelName != "ops-slack" {
		t.Fatalf("expected at least 1 delivery for ops-slack, got %+v", delivResp)
	}
}

func assertNotificationChannelMCPDeleteAndAudits(
	ctx context.Context,
	t *testing.T,
	fx systemSettingsTestFixture,
	adminActor auth.Actor,
	channelID string,
) {
	t.Helper()
	mcpBE := handler.NewMCPBackend(fx.srv)
	adminCtx := auth.WithActor(ctx, &adminActor)
	listed, err := mcpBE.ListNotificationChannels(adminCtx)
	if err != nil || len(listed.Channels) != 1 {
		t.Fatalf("mcpBackend.ListNotificationChannels err=%v got=%+v", err, listed)
	}
	delRes, err := mcpBE.DeleteNotificationChannel(adminCtx, channelID)
	if err != nil || !delRes.Ok {
		t.Fatalf("mcpBackend.DeleteNotificationChannel err=%v res=%+v", err, delRes)
	}

	audits, _, err := fx.st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Category: string(domain.AuditCategorySystem), Limit: 20})
	if err != nil {
		t.Fatalf("list security audits: %v", err)
	}
	seen := map[domain.SecurityAuditAction]bool{}
	for _, a := range audits {
		seen[a.Action] = true
	}
	for _, want := range []domain.SecurityAuditAction{
		domain.AuditActionNotifyChannelCreated,
		domain.AuditActionNotifyChannelUpdated,
		domain.AuditActionNotifyChannelDeleted,
	} {
		if !seen[want] {
			t.Fatalf("missing security audit action %q in %+v", want, seen)
		}
	}
}

func TestPolicyApprovalGatingAndFreezeWindowsRoundTrip(t *testing.T) {
	fx := newSystemSettingsTestFixture(t)

	// Fetch current global policy.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/policies/global", nil)
	getReq.Header.Set("Authorization", "Bearer admin-token-val")
	getRec := httptest.NewRecorder()
	fx.r.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get global policy got %d", getRec.Code)
	}
	var gp generated.GlobalPolicy
	if err := json.Unmarshal(getRec.Body.Bytes(), &gp); err != nil {
		t.Fatalf("unmarshal global policy: %v", err)
	}

	reqApprovals := true
	start := "22:00"
	end := "06:00"
	reason := "Weekend release freeze"
	bypass := true
	days := []int{5, 6}
	until := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	windows := []generated.FreezeWindow{
		{
			Name:              "weekend-freeze",
			DaysOfWeek:        &days,
			StartUtc:          &start,
			EndUtc:            &end,
			Until:             &until,
			Reason:            &reason,
			AllowUrgentBypass: &bypass,
		},
	}
	gp.RequireApprovalsBeforeEnqueue = &reqApprovals
	gp.FreezeWindows = &windows

	raw, _ := json.Marshal(gp)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/policies/global", bytes.NewReader(raw))
	putReq.Header.Set("Authorization", "Bearer admin-token-val")
	putReq.Header.Set("Content-Type", "application/json")
	putRec := httptest.NewRecorder()
	fx.r.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("put global policy got %d body=%s", putRec.Code, putRec.Body.String())
	}
	var saved generated.GlobalPolicy
	if err := json.Unmarshal(putRec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("unmarshal saved policy: %v", err)
	}
	if saved.RequireApprovalsBeforeEnqueue == nil || !*saved.RequireApprovalsBeforeEnqueue {
		t.Fatalf("require_approvals_before_enqueue not persisted: %+v", saved.RequireApprovalsBeforeEnqueue)
	}
	if saved.FreezeWindows == nil || len(*saved.FreezeWindows) != 1 || (*saved.FreezeWindows)[0].Name != "weekend-freeze" {
		t.Fatalf("freeze_windows not persisted: %+v", saved.FreezeWindows)
	}
}
