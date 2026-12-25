package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/gin-gonic/gin"
)

func TestWebhookDeliveryTelemetryRedactionAndTruncation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	recSpy := &spyRecorder{}
	h := NewHandler("top-secret", spy, httpresponse.NewWriter(nil), nil).WithRecorder(recSpy)

	r := gin.New()
	r.POST("/webhook", h.Handle)

	// 1. Valid delivery with sensitive fields -> redacted, delivery_id & http_status captured.
	sensitiveBody := []byte(`{"action":"opened","secret":"s3cr3t","nested":{"access_token":"tok123","password":"pw","authorization":"Bearer xyz","private_key":"pem"},"repository":{"full_name":"acme/app"},"sender":{"login":"alice"}}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(sensitiveBody))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Delivery", "dlv-redact-1")
	req.Header.Set("X-Gitea-Signature", sign("top-secret", sensitiveBody))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rec.Code)
	}
	if len(recSpy.deliveries) != 1 {
		t.Fatalf("expected 1 delivery, got %d", len(recSpy.deliveries))
	}
	d := recSpy.deliveries[0]
	if d.DeliveryID != "dlv-redact-1" || d.HTTPStatus != http.StatusAccepted || d.DurationMS < 0 {
		t.Fatalf("unexpected delivery metadata: %+v", d)
	}
	for _, leak := range []string{"s3cr3t", "tok123", `"pw"`, "Bearer xyz", `"pem"`} {
		if strings.Contains(d.PayloadJSON, leak) {
			t.Fatalf("expected sensitive value %s redacted from payload_json: %s", leak, d.PayloadJSON)
		}
	}
	if !strings.Contains(d.PayloadJSON, "[REDACTED]") || !strings.Contains(d.PayloadJSON, "acme/app") {
		t.Fatalf("expected redacted markers and non-sensitive fields preserved: %s", d.PayloadJSON)
	}

	// 2. Invalid signature -> payload_json omitted.
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(sensitiveBody))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Delivery", "dlv-badsig-1")
	req.Header.Set("X-Gitea-Signature", "invalid-sig")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
	badSig := recSpy.deliveries[1]
	if badSig.DeliveryID != "dlv-badsig-1" || badSig.HTTPStatus != http.StatusUnauthorized || badSig.PayloadJSON != "" {
		t.Fatalf("expected empty payload_json on invalid_signature, got %+v", badSig)
	}

	// 3. Payload > 32 KiB -> stored as valid truncated JSON envelope.
	bigText := strings.Repeat("x", maxStoredPayloadBytes+1024)
	largeBody := []byte(`{"action":"opened","description":"` + bigText + `","repository":{"full_name":"acme/app"},"sender":{"login":"alice"}}`)
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(largeBody))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Delivery", "dlv-big-1")
	req.Header.Set("X-Gitea-Signature", sign("top-secret", largeBody))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for valid 33KiB payload, got %d", rec.Code)
	}
	bigDelivery := recSpy.deliveries[2]
	var env struct {
		Truncated bool `json:"_truncated"`
		Bytes     int  `json:"bytes"`
	}
	if err := json.Unmarshal([]byte(bigDelivery.PayloadJSON), &env); err != nil || !env.Truncated || env.Bytes != len(largeBody) {
		t.Fatalf("expected truncated JSON envelope for >32KiB payload, got %q err=%v", bigDelivery.PayloadJSON, err)
	}
}

func TestWebhookReplayDelivery(t *testing.T) {
	ctx := context.Background()
	spy := &spyNotifier{bot: "mergerail-bot"}
	cmdCh := make(chan PRCommentEvent, 4)
	h := NewHandler("secret", spy, httpresponse.NewWriter(nil), nil).
		WithRepoFilter(func(repo string) bool { return repo == "acme/managed" }).
		WithCommandHandler(func(_ context.Context, ev PRCommentEvent) { cmdCh <- ev })

	// 1. Missing payload -> error.
	if err := h.ReplayDelivery(ctx, domain.WebhookDelivery{ID: 1, Event: "pull_request"}); err == nil {
		t.Fatal("expected error for empty payload_json")
	}

	// 2. Truncated payload -> error.
	if err := h.ReplayDelivery(ctx, domain.WebhookDelivery{ID: 2, Event: "pull_request", PayloadJSON: `{"_truncated":true,"bytes":50000}`}); err == nil {
		t.Fatal("expected error for truncated payload_json")
	}

	// 3. Invalid JSON -> error.
	if err := h.ReplayDelivery(ctx, domain.WebhookDelivery{ID: 3, Event: "pull_request", PayloadJSON: `{not-json`}); err == nil {
		t.Fatal("expected error for invalid JSON payload_json")
	}

	// 4. Missing repository -> error.
	if err := h.ReplayDelivery(ctx, domain.WebhookDelivery{ID: 4, Event: "pull_request", PayloadJSON: `{"action":"opened"}`}); err == nil {
		t.Fatal("expected error when repository is missing")
	}

	// 5. Unmanaged repository -> error from repoFilter.
	if err := h.ReplayDelivery(ctx, domain.WebhookDelivery{
		ID:          5,
		Event:       "pull_request",
		PayloadJSON: `{"action":"opened","repository":{"full_name":"acme/unmanaged"}}`,
	}); err == nil {
		t.Fatal("expected error when repoFilter rejects repository")
	}

	// 6. Bot self-event -> returns nil without notifying.
	if err := h.ReplayDelivery(ctx, domain.WebhookDelivery{
		ID:          6,
		Event:       "pull_request",
		EventType:   "pull_request_label",
		PayloadJSON: `{"action":"label_updated","repository":{"full_name":"acme/managed"},"sender":{"login":"mergerail-bot"}}`,
	}); err != nil {
		t.Fatalf("expected bot self-event replay ignored cleanly, got %v", err)
	}
	if len(spy.notified) != 0 {
		t.Fatalf("expected 0 notifications for bot self-event, got %v", spy.notified)
	}

	// 7. Valid PR comment command replay -> dispatches command and notifies repo.
	if err := h.ReplayDelivery(ctx, domain.WebhookDelivery{
		ID:          7,
		Event:       "issue_comment",
		PayloadJSON: `{"action":"created","is_pull":true,"repository":{"full_name":"acme/managed"},"sender":{"login":"alice"},"issue":{"number":21,"pull_request":{}},"comment":{"id":555,"body":"/mergerail retry","user":{"login":"alice"}}}`,
	}); err != nil {
		t.Fatalf("ReplayDelivery comment command failed: %v", err)
	}
	select {
	case ev := <-cmdCh:
		if ev.PRNumber != 21 || ev.Body != "/mergerail retry" {
			t.Fatalf("unexpected replayed PRCommentEvent: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replayed command dispatch")
	}
	if len(spy.notified) != 1 || spy.notified[0] != "acme/managed" {
		t.Fatalf("expected acme/managed notified on replay, got %v", spy.notified)
	}
}
