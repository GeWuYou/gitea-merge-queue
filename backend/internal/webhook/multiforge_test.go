package webhook

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/gin-gonic/gin"
)

func TestGitHubWebhookVerificationCommentsAndCheckRunCoalescing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "mergerail-bot"}
	recSpy := &spyRecorder{}
	cmdCh := make(chan PRCommentEvent, 4)
	h := NewHandler("gh-secret", spy, httpresponse.NewWriter(nil), nil).
		WithRecorder(recSpy).
		WithRepoFilter(func(string) bool { return true }).
		WithCommandHandler(func(_ context.Context, ev PRCommentEvent) { cmdCh <- ev })
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }

	r := gin.New()
	r.POST("/webhook", h.Handle)

	// 1. Invalid GitHub HMAC signature -> 401.
	prBody := []byte(`{"action":"opened","repository":{"full_name":"acme/app"},"sender":{"login":"alice"}}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(prBody))
	req.Header.Set("X-GitHub-Event", "pull_request")
	req.Header.Set("X-GitHub-Delivery", "gh-dlv-bad")
	req.Header.Set("X-Hub-Signature-256", "sha256=deadbeef")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad GitHub signature, got %d", rec.Code)
	}

	// 2. Valid GitHub PR comment slash command -> 202 and dispatches PRCommentEvent.
	commentBody := []byte(`{"action":"created","repository":{"full_name":"acme/app"},"sender":{"login":"alice"},"issue":{"number":33,"pull_request":{"url":"https://api.github.com/repos/acme/app/pulls/33"}},"comment":{"id":4001,"body":"/mergerail queue","user":{"login":"alice"}}}`)
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(commentBody))
	req.Header.Set("X-GitHub-Event", "issue_comment")
	req.Header.Set("X-GitHub-Delivery", "gh-dlv-cmd")
	req.Header.Set("X-Hub-Signature-256", "sha256="+sign("gh-secret", commentBody))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for GitHub command comment, got %d", rec.Code)
	}
	select {
	case ev := <-cmdCh:
		if ev.Owner != "acme" || ev.Repo != "app" || ev.PRNumber != 33 || ev.CommentID != 4001 || ev.Author != "alice" {
			t.Fatalf("unexpected GitHub PRCommentEvent: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for GitHub command dispatch")
	}

	// 3. GitHub check_run burst coalescing on check_run.head_sha + action.
	sendCheckRun := func(action, sha, dlv string) int {
		b := []byte(`{"action":"` + action + `","check_run":{"head_sha":"` + sha + `"},"repository":{"full_name":"acme/app"},"sender":{"login":"github-actions[bot]"}}`)
		rq := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(b))
		rq.Header.Set("X-GitHub-Event", "check_run")
		rq.Header.Set("X-GitHub-Delivery", dlv)
		rq.Header.Set("X-Hub-Signature-256", "sha256="+sign("gh-secret", b))
		rc := httptest.NewRecorder()
		r.ServeHTTP(rc, rq)
		return rc.Code
	}
	if code := sendCheckRun("completed", "sha-a", "gh-cr-1"); code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", code)
	}
	notifiedBefore := len(spy.notified)
	now = now.Add(100 * time.Millisecond)
	if code := sendCheckRun("completed", "sha-a", "gh-cr-2"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for coalesced check_run, got %d", code)
	}
	if len(spy.notified) != notifiedBefore {
		t.Fatalf("expected duplicate check_run coalesced, got %d vs %d", len(spy.notified), notifiedBefore)
	}
	if code := sendCheckRun("completed", "sha-b", "gh-cr-3"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for distinct SHA check_run, got %d", code)
	}
	if len(spy.notified) != notifiedBefore+1 {
		t.Fatalf("expected distinct check_run head_sha to wake repo, got %d", len(spy.notified))
	}
}

func TestGitLabWebhookTokenVerificationAndMRNotes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "gl-bot"}
	cmdCh := make(chan PRCommentEvent, 4)
	h := NewHandler("gl-secret-token", spy, httpresponse.NewWriter(nil), nil).
		WithRepoFilter(func(string) bool { return true }).
		WithCommandHandler(func(_ context.Context, ev PRCommentEvent) { cmdCh <- ev })

	r := gin.New()
	r.POST("/webhook", h.Handle)

	sendGL := func(event, uuid, token string, body []byte) int {
		req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
		req.Header.Set("X-Gitlab-Event", event)
		if uuid != "" {
			req.Header.Set("X-Gitlab-Event-UUID", uuid)
		}
		req.Header.Set("X-Gitlab-Token", token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	mrBody := []byte(`{"object_kind":"merge_request","project":{"path_with_namespace":"org/team/app"},"user":{"username":"alice"},"object_attributes":{"action":"open","iid":12}}`)
	if code := sendGL("Merge Request Hook", "gl-uuid-1", "wrong-token", mrBody); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid X-Gitlab-Token, got %d", code)
	}
	if code := sendGL("Merge Request Hook", "gl-uuid-2", "gl-secret-token", mrBody); code != http.StatusAccepted {
		t.Fatalf("expected 202 for valid GitLab MR webhook, got %d", code)
	}
	if len(spy.notified) != 1 || spy.notified[0] != "org/team/app" {
		t.Fatalf("expected org/team/app notified, got %v", spy.notified)
	}

	noteBody := []byte(`{"object_kind":"note","project":{"path_with_namespace":"org/team/app"},"user":{"username":"alice"},"merge_request":{"iid":12},"object_attributes":{"id":8801,"noteable_type":"MergeRequest","note":"/mergerail status"}}`) //nolint:misspell // GitLab webhook API field name
	if code := sendGL("Note Hook", "gl-uuid-3", "gl-secret-token", noteBody); code != http.StatusAccepted {
		t.Fatalf("expected 202 for GitLab MR command note, got %d", code)
	}
	select {
	case ev := <-cmdCh:
		if ev.Owner != "org/team" || ev.Repo != "app" || ev.PRNumber != 12 || ev.CommentID != 8801 || ev.Author != "alice" || ev.Body != "/mergerail status" {
			t.Fatalf("unexpected GitLab PRCommentEvent: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for GitLab MR note command")
	}

	botNote := []byte(`{"object_kind":"note","project":{"path_with_namespace":"org/team/app"},"user":{"username":"gl-bot"},"merge_request":{"iid":12},"object_attributes":{"id":8802,"noteable_type":"MergeRequest","note":"/mergerail status"}}`) //nolint:misspell // GitLab webhook API field name
	if code := sendGL("Note Hook", "gl-uuid-4", "gl-secret-token", botNote); code != http.StatusOK {
		t.Fatalf("expected 200 ignored for GitLab bot self-note, got %d", code)
	}
}

func TestGitLabWebhookPipelineCoalescingAndReplay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	spy := &spyNotifier{bot: "gl-bot"}
	cmdCh := make(chan PRCommentEvent, 4)
	h := NewHandler("gl-secret-token", spy, httpresponse.NewWriter(nil), nil).
		WithRepoFilter(func(string) bool { return true }).
		WithCommandHandler(func(_ context.Context, ev PRCommentEvent) { cmdCh <- ev })
	now := time.Date(2026, 12, 25, 13, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }

	r := gin.New()
	r.POST("/webhook", h.Handle)

	sendPipe := func(status, sha string) int {
		b := []byte(`{"object_kind":"pipeline","project":{"path_with_namespace":"org/team/app"},"user":{"username":"ci"},"object_attributes":{"id":90,"sha":"` + sha + `","status":"` + status + `"}}`)
		rq := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(b))
		rq.Header.Set("X-Gitlab-Event", "Pipeline Hook")
		rq.Header.Set("X-Gitlab-Token", "gl-secret-token")
		rc := httptest.NewRecorder()
		r.ServeHTTP(rc, rq)
		return rc.Code
	}
	if code := sendPipe("running", "pipe-sha-1"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for pipeline hook, got %d", code)
	}
	now = now.Add(120 * time.Millisecond)
	if code := sendPipe("running", "pipe-sha-1"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for coalesced pipeline hook, got %d", code)
	}
	if len(spy.notified) != 1 {
		t.Fatalf("expected duplicate GitLab pipeline coalesced to 1 wakeup, got %d", len(spy.notified))
	}
	if code := sendPipe("success", "pipe-sha-1"); code != http.StatusAccepted {
		t.Fatalf("expected 202 for pipeline status change, got %d", code)
	}
	if len(spy.notified) != 2 {
		t.Fatalf("expected distinct pipeline status to wake repo, got %d", len(spy.notified))
	}

	noteBody := `{"object_kind":"note","project":{"path_with_namespace":"org/team/app"},"user":{"username":"alice"},"merge_request":{"iid":12},"object_attributes":{"id":8801,"noteable_type":"MergeRequest","note":"/mergerail status"}}` //nolint:misspell // GitLab webhook API field name
	if err := h.ReplayDelivery(context.Background(), domain.WebhookDelivery{
		ID:          99,
		DeliveryID:  "gl-uuid-replay",
		Event:       "note",
		PayloadJSON: noteBody,
	}); err != nil {
		t.Fatalf("ReplayDelivery for GitLab MR note failed: %v", err)
	}
	select {
	case ev := <-cmdCh:
		if ev.PRNumber != 12 || ev.CommentID != 8801 {
			t.Fatalf("unexpected replayed GitLab event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replayed GitLab MR command")
	}
}
