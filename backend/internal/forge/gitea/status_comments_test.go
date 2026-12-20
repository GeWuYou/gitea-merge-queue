package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/mergerail/internal/forge"
)

func handleStatusCommentTestRequest(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/issues/7/comments":
		if r.URL.RawQuery != "" {
			t.Errorf("unexpected query for the full comment list: %q", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode([]any{
			map[string]any{"id": 11, "body": "owned", "user": map[string]any{"id": 23}},
			map[string]any{"id": 12, "body": "unknown author", "user": nil},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/issues/7/comments":
		handleStatusCommentCreateTestRequest(t, w, r)
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/repos/acme/app/issues/comments/11":
		var payload struct{ Body string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Body != "edited" {
			t.Errorf("unexpected patch body: %+v, %v", payload, err)
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func handleStatusCommentCreateTestRequest(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	var payload struct{ Body string }
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		t.Error(err)
	}
	switch payload.Body {
	case "create":
		w.WriteHeader(http.StatusCreated)
	case "unconfirmed":
		w.WriteHeader(http.StatusBadGateway)
	case "denied":
		w.WriteHeader(http.StatusForbidden)
	default:
		t.Errorf("unexpected create body %q", payload.Body)
	}
}

func TestStatusCommentRoutesAndOwnershipData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handleStatusCommentTestRequest(t, w, r)
	}))
	defer server.Close()
	c := NewClient(server.URL, "local-fixture", server.Client())
	ctx := context.Background()

	comments, err := c.ListIssueComments(ctx, "acme", "app", 7)
	if err != nil || len(comments) != 2 || comments[0] != (forge.IssueComment{ID: 11, UserID: 23, Body: "owned"}) || comments[1].UserID != 0 {
		t.Fatalf("unexpected list: %+v, %v", comments, err)
	}
	if err := c.CreateStatusComment(ctx, "acme", "app", 7, "create"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateStatusComment(ctx, "acme", "app", 7, "unconfirmed"); !errors.Is(err, forge.ErrCommentCreateUnconfirmed) {
		t.Fatalf("expected unconfirmed outcome, got %v", err)
	}
	if err := c.CreateStatusComment(ctx, "acme", "app", 7, "denied"); err == nil || errors.Is(err, forge.ErrCommentCreateUnconfirmed) {
		t.Fatalf("expected definitive rejection, got %v", err)
	}
	if err := c.EditIssueComment(ctx, "acme", "app", 11, "edited"); err != nil {
		t.Fatal(err)
	}
}
