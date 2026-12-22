package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestClientGetCollaboratorPermissionAndReactions(t *testing.T) {
	var gotReactionBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/collaborators/alice/permission":
			_ = json.NewEncoder(w).Encode(map[string]any{"permission": "admin"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/collaborators/bob/permission":
			_ = json.NewEncoder(w).Encode(map[string]any{"permission": "write"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/collaborators/viewer/permission":
			_ = json.NewEncoder(w).Encode(map[string]any{"permission": "read"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/collaborators/outsider/permission":
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "not a collaborator"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/collaborators/forbidden/permission":
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "forbidden"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/issues/comments/42/reactions":
			_ = json.NewDecoder(r.Body).Decode(&gotReactionBody)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"content": gotReactionBody["content"]})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := NewClient(srv.URL, "secret-token", srv.Client())
	ctx := context.Background()

	cases := []struct {
		user string
		want string
	}{
		{"alice", "admin"},
		{"bob", "write"},
		{"viewer", "read"},
		{"outsider", "none"},
		{"", "none"},
	}
	for _, tc := range cases {
		perm, err := cli.GetCollaboratorPermission(ctx, "acme", "app", tc.user)
		if err != nil {
			t.Fatalf("GetCollaboratorPermission(%q) unexpected error: %v", tc.user, err)
		}
		if perm != tc.want {
			t.Fatalf("GetCollaboratorPermission(%q) = %q, want %q", tc.user, perm, tc.want)
		}
	}

	if _, err := cli.GetCollaboratorPermission(ctx, "acme", "app", "forbidden"); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied on 403, got %v", err)
	}

	if err := cli.AddCommentReaction(ctx, "acme", "app", 42, "+1"); err != nil {
		t.Fatalf("AddCommentReaction failed: %v", err)
	}
	if gotReactionBody["content"] != "+1" {
		t.Fatalf("expected reaction payload content=+1, got %+v", gotReactionBody)
	}

	if err := cli.AddCommentReaction(ctx, "acme", "app", 0, "+1"); err == nil {
		t.Fatalf("expected error on invalid comment id")
	}
	if err := cli.AddCommentReaction(ctx, "acme", "app", 42, "  "); err == nil {
		t.Fatalf("expected error on empty reaction")
	}
}
