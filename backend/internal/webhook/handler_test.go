package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/gin-gonic/gin"
)

type spyRecorder struct {
	deliveries []domain.WebhookDelivery
}

func (s *spyRecorder) AppendWebhookDelivery(_ context.Context, d domain.WebhookDelivery) error {
	s.deliveries = append(s.deliveries, d)
	return nil
}

type spyNotifier struct {
	notified []string
	bot      string
}

func (s *spyNotifier) NotifyRepo(owner, repo string) {
	s.notified = append(s.notified, owner+"/"+repo)
}
func (s *spyNotifier) BotLogin() string { return s.bot }

func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestWebhookSignatureAndSelfLoopFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "merge-queue-bot"}
	recSpy := &spyRecorder{}
	h := NewHandler("top-secret", spy, httpresponse.NewWriter(nil), nil).WithRecorder(recSpy)

	r := gin.New()
	r.POST("/webhook", h.Handle)

	payload := []byte(`{"action":"label_updated","repository":{"full_name":"gewuyou/CoreGrid"},"sender":{"login":"gewuyou"}}`)

	// Invalid signature -> 401.
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Signature", "deadbeef")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Valid signature from human -> 202 and notifies repo.
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Event-Type", "pull_request_label")
	req.Header.Set("X-Gitea-Signature", sign("top-secret", payload))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || len(spy.notified) != 1 || spy.notified[0] != "gewuyou/CoreGrid" {
		t.Fatalf("expected 202 and CoreGrid notified, got code=%d notified=%v", rec.Code, spy.notified)
	}

	// Self-loop label event from bot -> 200 ignored, no extra notification.
	botPayload := []byte(`{"action":"label_updated","repository":{"full_name":"gewuyou/CoreGrid"},"sender":{"login":"merge-queue-bot"}}`)
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(botPayload))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Event-Type", "pull_request_label")
	req.Header.Set("X-Gitea-Signature", sign("top-secret", botPayload))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(spy.notified) != 1 {
		t.Fatalf("expected bot label event ignored, got code=%d notified=%v", rec.Code, spy.notified)
	}
	if len(recSpy.deliveries) != 3 ||
		recSpy.deliveries[0].Outcome != "invalid_signature" ||
		recSpy.deliveries[1].Outcome != "accepted" ||
		recSpy.deliveries[2].Outcome != "ignored" {
		t.Fatalf("unexpected recorded webhook deliveries: %+v", recSpy.deliveries)
	}
}

func TestWebhookForgejoHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	recSpy := &spyRecorder{}
	h := NewHandler("forgejo-secret", spy, httpresponse.NewWriter(nil), nil).WithRecorder(recSpy)

	r := gin.New()
	r.POST("/webhook", h.Handle)

	payload := []byte(`{"action":"synchronized","repository":{"full_name":"acme/app"},"sender":{"login":"alice"}}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
	req.Header.Set("X-Forgejo-Event", "pull_request")
	req.Header.Set("X-Forgejo-Event-Type", "pull_request_sync")
	req.Header.Set("X-Forgejo-Signature", sign("forgejo-secret", payload))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || len(spy.notified) != 1 || spy.notified[0] != "acme/app" {
		t.Fatalf("expected Forgejo webhook accepted and acme/app notified, got code=%d notified=%v", rec.Code, spy.notified)
	}
	if len(recSpy.deliveries) != 1 || recSpy.deliveries[0].Event != "pull_request" || recSpy.deliveries[0].EventType != "pull_request_sync" {
		t.Fatalf("unexpected Forgejo delivery record: %+v", recSpy.deliveries)
	}
}
