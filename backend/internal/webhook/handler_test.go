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
	"time"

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

func TestWebhookRepoFilterIgnoresUnmanagedRepos(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	recSpy := &spyRecorder{}
	h := NewHandler("secret", spy, httpresponse.NewWriter(nil), nil).
		WithRecorder(recSpy).
		WithRepoFilter(func(repo string) bool { return repo == "acme/managed" })

	r := gin.New()
	r.POST("/webhook", h.Handle)

	// Unmanaged repo -> 200 ignored, no NotifyRepo wakeup.
	unmanaged := []byte(`{"action":"opened","repository":{"full_name":"acme/unmanaged"},"sender":{"login":"alice"}}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(unmanaged))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Signature", sign("secret", unmanaged))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(spy.notified) != 0 {
		t.Fatalf("expected unmanaged repo ignored with 200 and 0 wakeups, got code=%d notified=%v", rec.Code, spy.notified)
	}
	if len(recSpy.deliveries) != 1 || recSpy.deliveries[0].Outcome != "ignored" || recSpy.deliveries[0].Message != "repository not managed" {
		t.Fatalf("unexpected delivery record for unmanaged repo: %+v", recSpy.deliveries)
	}

	// Managed repo -> 202 accepted and wakes scheduler.
	managed := []byte(`{"action":"opened","repository":{"full_name":"acme/managed"},"sender":{"login":"alice"}}`)
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(managed))
	req.Header.Set("X-Gitea-Event", "pull_request")
	req.Header.Set("X-Gitea-Signature", sign("secret", managed))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || len(spy.notified) != 1 || spy.notified[0] != "acme/managed" {
		t.Fatalf("expected managed repo accepted, got code=%d notified=%v", rec.Code, spy.notified)
	}
}

func TestWebhookStatusBurstCoalescing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	recSpy := &spyRecorder{}
	h := NewHandler("secret", spy, httpresponse.NewWriter(nil), nil).
		WithRecorder(recSpy).
		WithRepoFilter(func(string) bool { return true })
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }

	r := gin.New()
	r.POST("/webhook", h.Handle)

	sendStatus := func(sha string) int {
		body := []byte(`{"sha":"` + sha + `","state":"success","repository":{"full_name":"acme/app"},"sender":{"login":"ci-bot"}}`)
		req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
		req.Header.Set("X-Gitea-Event", "status")
		req.Header.Set("X-Gitea-Signature", sign("secret", body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	// Burst of 3 status webhooks for the same repo|sha within 500ms: all wake NotifyRepo, only 1 DB delivery recorded.
	if code := sendStatus("abc123"); code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", code)
	}
	now = now.Add(100 * time.Millisecond)
	if code := sendStatus("ABC123"); code != http.StatusAccepted {
		t.Fatalf("expected 202 on coalesced burst, got %d", code)
	}
	now = now.Add(200 * time.Millisecond)
	if code := sendStatus("abc123"); code != http.StatusAccepted {
		t.Fatalf("expected 202 on 3rd burst event, got %d", code)
	}
	if len(spy.notified) != 3 {
		t.Fatalf("expected NotifyRepo called for all 3 status events, got %d", len(spy.notified))
	}
	if len(recSpy.deliveries) != 1 {
		t.Fatalf("expected 3 burst status deliveries coalesced to 1 DB write, got %d", len(recSpy.deliveries))
	}

	// Different SHA within the same window records immediately.
	if code := sendStatus("def456"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for different SHA, got %d", code)
	}
	if len(recSpy.deliveries) != 2 {
		t.Fatalf("expected different SHA to record a new delivery, got %d", len(recSpy.deliveries))
	}

	// Original SHA after 500ms window elapses records again.
	now = now.Add(500 * time.Millisecond)
	if code := sendStatus("abc123"); code != http.StatusAccepted {
		t.Fatalf("expected 202 after window elapsed, got %d", code)
	}
	if len(recSpy.deliveries) != 3 {
		t.Fatalf("expected delivery recorded after 500ms coalesce window elapsed, got %d", len(recSpy.deliveries))
	}
}
