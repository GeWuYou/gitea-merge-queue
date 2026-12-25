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

	// Burst of 3 status webhooks for the same repo|sha within 500ms: coalesced to 1 wakeup and 1 DB delivery.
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
	if len(spy.notified) != 1 {
		t.Fatalf("expected coalesced status burst to wake NotifyRepo once, got %d", len(spy.notified))
	}
	if len(recSpy.deliveries) != 1 {
		t.Fatalf("expected 3 burst status deliveries coalesced to 1 DB write, got %d", len(recSpy.deliveries))
	}

	// Different SHA within the same window wakes and records immediately.
	if code := sendStatus("def456"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for different SHA, got %d", code)
	}
	if len(spy.notified) != 2 || len(recSpy.deliveries) != 2 {
		t.Fatalf("expected different SHA to wake and record a new delivery, got notified=%d deliveries=%d", len(spy.notified), len(recSpy.deliveries))
	}

	// Original SHA after 500ms window elapses wakes and records again.
	now = now.Add(500 * time.Millisecond)
	if code := sendStatus("abc123"); code != http.StatusAccepted {
		t.Fatalf("expected 202 after window elapsed, got %d", code)
	}
	if len(spy.notified) != 3 || len(recSpy.deliveries) != 3 {
		t.Fatalf("expected wakeup and delivery after 500ms coalesce window elapsed, got notified=%d deliveries=%d", len(spy.notified), len(recSpy.deliveries))
	}

	// Rapid duplicate workflow_run events with same repo/sha/action also coalesce.
	sendWorkflowRun := func(action string) int {
		body := []byte(`{"action":"` + action + `","sha":"wf123","repository":{"full_name":"acme/app"},"sender":{"login":"ci-bot"}}`)
		req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
		req.Header.Set("X-Gitea-Event", "workflow_run")
		req.Header.Set("X-Gitea-Signature", sign("secret", body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := sendWorkflowRun("in_progress"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for workflow_run, got %d", code)
	}
	now = now.Add(150 * time.Millisecond)
	if code := sendWorkflowRun("in_progress"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for duplicate workflow_run, got %d", code)
	}
	if len(spy.notified) != 4 || len(recSpy.deliveries) != 4 {
		t.Fatalf("expected duplicate workflow_run coalesced, got notified=%d deliveries=%d", len(spy.notified), len(recSpy.deliveries))
	}
	if code := sendWorkflowRun("completed"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for completed workflow_run, got %d", code)
	}
	if len(spy.notified) != 5 || len(recSpy.deliveries) != 5 {
		t.Fatalf("expected distinct workflow_run action to wake immediately, got notified=%d deliveries=%d", len(spy.notified), len(recSpy.deliveries))
	}
}

func TestWebhookPRCommentCommandDispatchAndDedup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	recSpy := &spyRecorder{}
	cmdCh := make(chan PRCommentEvent, 8)
	h := NewHandler("secret", spy, httpresponse.NewWriter(nil), nil).
		WithRecorder(recSpy).
		WithRepoFilter(func(repo string) bool { return repo == "acme/managed" }).
		WithCommandHandler(func(_ context.Context, ev PRCommentEvent) {
			cmdCh <- ev
		})

	r := gin.New()
	r.POST("/webhook", h.Handle)

	send := func(event, deliveryID, body string) int {
		b := []byte(body)
		req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(b))
		req.Header.Set("X-Gitea-Event", event)
		if deliveryID != "" {
			req.Header.Set("X-Gitea-Delivery", deliveryID)
		}
		req.Header.Set("X-Gitea-Signature", sign("secret", b))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	// 1. Managed repo PR comment -> dispatched once.
	prCommentBody := `{"action":"created","is_pull":true,"repository":{"full_name":"acme/managed"},"sender":{"login":"alice"},"issue":{"number":14,"pull_request":{"merged":false}},"comment":{"id":9001,"body":"/mergerail status","user":{"login":"alice"}}}`
	if code := send("issue_comment", "deliv-1", prCommentBody); code != http.StatusAccepted {
		t.Fatalf("expected 202 for managed PR comment, got %d", code)
	}
	select {
	case ev := <-cmdCh:
		if ev.Owner != "acme" || ev.Repo != "managed" || ev.PRNumber != 14 || ev.CommentID != 9001 || ev.Author != "alice" || ev.Body != "/mergerail status" {
			t.Fatalf("unexpected PRCommentEvent: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for PRCommentEvent dispatch")
	}

	// 2. Duplicate delivery (same comment ID or delivery ID) -> 200 ignored, not dispatched twice.
	if code := send("issue_comment", "deliv-1", prCommentBody); code != http.StatusOK {
		t.Fatalf("expected 200 for duplicate delivery, got %d", code)
	}
	if code := send("issue_comment", "deliv-2", prCommentBody); code != http.StatusOK {
		t.Fatalf("expected 200 for duplicate comment id, got %d", code)
	}

	// 3. Plain issue comment (pull_request null, is_pull false) -> accepted for repo wakeup, no command dispatch.
	plainIssue := `{"action":"created","is_pull":false,"repository":{"full_name":"acme/managed"},"sender":{"login":"alice"},"issue":{"number":15,"pull_request":null},"comment":{"id":9002,"body":"/mergerail status","user":{"login":"alice"}}}`
	if code := send("issue_comment", "deliv-3", plainIssue); code != http.StatusAccepted {
		t.Fatalf("expected 202 for plain issue comment, got %d", code)
	}

	// 4. Bot self-comment on pull_request_comment -> 200 ignored.
	botComment := `{"action":"created","is_pull":true,"repository":{"full_name":"acme/managed"},"sender":{"login":"mergerail-bot"},"issue":{"number":14,"pull_request":{}},"comment":{"id":9003,"body":"/mergerail status","user":{"login":"mergerail-bot"}}}`
	if code := send("pull_request_comment", "deliv-4", botComment); code != http.StatusOK {
		t.Fatalf("expected 200 ignored for bot self-comment, got %d", code)
	}

	// 5. Unmanaged repo PR comment -> 200 ignored by repoFilter.
	unmanaged := `{"action":"created","is_pull":true,"repository":{"full_name":"acme/other"},"sender":{"login":"alice"},"issue":{"number":1,"pull_request":{}},"comment":{"id":9004,"body":"/mergerail status","user":{"login":"alice"}}}`
	if code := send("issue_comment", "deliv-5", unmanaged); code != http.StatusOK {
		t.Fatalf("expected 200 ignored for unmanaged repo, got %d", code)
	}

	select {
	case extra := <-cmdCh:
		t.Fatalf("unexpected extra command dispatch: %+v", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWebhookShutdownDrainsInFlightCommands(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})

	h := NewHandler("secret", spy, httpresponse.NewWriter(nil), nil).
		WithCommandHandler(func(_ context.Context, _ PRCommentEvent) {
			close(started)
			<-release
			close(finished)
		})

	r := gin.New()
	r.POST("/webhook", h.Handle)

	body := []byte(`{"action":"created","is_pull":true,"repository":{"full_name":"acme/app"},"sender":{"login":"alice"},"issue":{"number":42,"pull_request":{"merged":false}},"comment":{"id":777,"body":"/mergerail status","user":{"login":"alice"}}}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	req.Header.Set("X-Gitea-Event", "issue_comment")
	req.Header.Set("X-Gitea-Delivery", "drain-1")
	req.Header.Set("X-Gitea-Signature", sign("secret", body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rec.Code)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("command goroutine did not start")
	}

	shutdownDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		shutdownDone <- h.Shutdown(ctx)
	}()

	select {
	case err := <-shutdownDone:
		t.Fatalf("Shutdown returned before in-flight command completed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("Shutdown failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown timed out after releasing command")
	}

	select {
	case <-finished:
	default:
		t.Fatal("expected in-flight command finished before Shutdown returned")
	}
}

func TestWebhookOversizedPayloadReturns413AndOrdinaryPRCommentSkipsNotify(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	recSpy := &spyRecorder{}
	h := NewHandler("secret", spy, httpresponse.NewWriter(nil), nil).
		WithRecorder(recSpy).
		WithRepoFilter(func(string) bool { return true })

	r := gin.New()
	r.POST("/webhook", h.Handle)

	// Payload > 2 MiB must return 413 Request Entity Too Large (NOT 401 invalid_signature).
	oversized := bytes.Repeat([]byte("a"), (2<<20)+1024)
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(oversized))
	req.Header.Set("X-Gitea-Event", "push")
	req.Header.Set("X-Gitea-Signature", sign("secret", oversized))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >2MiB payload, got %d", rec.Code)
	}
	if len(spy.notified) != 0 {
		t.Fatalf("expected 0 wakeups for oversized payload, got %v", spy.notified)
	}

	// Ordinary non-command PR comment must NOT wake NotifyRepo.
	ordinaryComment := []byte(`{"action":"created","is_pull":true,"repository":{"full_name":"acme/app"},"sender":{"login":"alice"},"issue":{"number":14,"pull_request":{"merged":false}},"comment":{"id":999,"body":"Looks great to me!","user":{"login":"alice"}}}`)
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(ordinaryComment))
	req.Header.Set("X-Gitea-Event", "issue_comment")
	req.Header.Set("X-Gitea-Signature", sign("secret", ordinaryComment))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(spy.notified) != 0 {
		t.Fatalf("expected ordinary PR comment ignored without NotifyRepo, got code=%d notified=%v", rec.Code, spy.notified)
	}
}

func TestWebhookWorkflowRunUsesNestedHeadSHAForBurstCoalescing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	h := NewHandler("secret", spy, httpresponse.NewWriter(nil), nil).
		WithRepoFilter(func(string) bool { return true })
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }

	r := gin.New()
	r.POST("/webhook", h.Handle)

	sendWF := func(action, headSHA string) int {
		body := []byte(`{"action":"` + action + `","workflow_run":{"head_sha":"` + headSHA + `"},"repository":{"full_name":"acme/app"},"sender":{"login":"ci-bot"}}`)
		req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
		req.Header.Set("X-Gitea-Event", "workflow_run")
		req.Header.Set("X-Gitea-Signature", sign("secret", body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := sendWF("completed", "sha-pr-1"); code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", code)
	}
	now = now.Add(50 * time.Millisecond)
	// Same workflow_run.head_sha + action within coalesce window -> coalesced.
	if code := sendWF("completed", "sha-pr-1"); code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", code)
	}
	if len(spy.notified) != 1 {
		t.Fatalf("expected duplicate nested head_sha coalesced, got notified=%d", len(spy.notified))
	}
	// Different workflow_run.head_sha within same window -> MUST NOT coalesce!
	if code := sendWF("completed", "sha-pr-2"); code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", code)
	}
	if len(spy.notified) != 2 {
		t.Fatalf("expected distinct workflow_run.head_sha to wake NotifyRepo, got notified=%d", len(spy.notified))
	}
}
