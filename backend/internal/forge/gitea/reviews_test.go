package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestListPullReviewsParse(t *testing.T) {
	var sawPath, sawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		sawQuery = r.URL.RawQuery
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id":           10,
				"user":         map[string]any{"id": 2, "login": "alice"},
				"state":        "approved",
				"dismissed":    false,
				"submitted_at": "2026-12-25T10:15:30Z",
			},
			{
				"id":           11,
				"user":         map[string]any{"id": 3, "login": "bob"},
				"state":        "REQUEST_CHANGES",
				"dismissed":    true,
				"submitted_at": "2026-12-25T11:00:00Z",
			},
			{
				"id":           12,
				"user":         nil,
				"state":        "COMMENT",
				"dismissed":    false,
				"submitted_at": "",
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-token", server.Client())
	reviews, err := client.ListPullReviews(context.Background(), "acme", "app", 42)
	if err != nil {
		t.Fatalf("ListPullReviews returned error: %v", err)
	}
	if sawPath != "/api/v1/repos/acme/app/pulls/42/reviews" || sawQuery != "limit=50&page=1" {
		t.Fatalf("unexpected request: path=%q query=%q", sawPath, sawQuery)
	}
	if len(reviews) != 3 {
		t.Fatalf("expected 3 reviews, got %d", len(reviews))
	}
	wantTime := time.Date(2026, 12, 25, 10, 15, 30, 0, time.UTC)
	if reviews[0].ID != 10 || reviews[0].User != "alice" || reviews[0].State != "APPROVED" || reviews[0].Dismissed || !reviews[0].SubmittedAt.Equal(wantTime) {
		t.Fatalf("unexpected review[0]: %+v", reviews[0])
	}
	if reviews[1].ID != 11 || reviews[1].User != "bob" || reviews[1].State != "REQUEST_CHANGES" || !reviews[1].Dismissed {
		t.Fatalf("unexpected review[1]: %+v", reviews[1])
	}
	if reviews[2].ID != 12 || reviews[2].User != "" || reviews[2].State != "COMMENT" || !reviews[2].SubmittedAt.IsZero() {
		t.Fatalf("unexpected review[2]: %+v", reviews[2])
	}
}

func TestListPullReviewsPagination(t *testing.T) {
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		switch r.URL.Query().Get("page") {
		case "1":
			batch := make([]map[string]any, 50)
			for i := range batch {
				batch[i] = map[string]any{
					"id":    i + 1,
					"user":  map[string]any{"login": "reviewer"},
					"state": "COMMENT",
				}
			}
			_ = json.NewEncoder(w).Encode(batch)
		case "2":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 51, "user": map[string]any{"login": "alice"}, "state": "APPROVED"},
			})
		default:
			t.Errorf("unexpected page query: %q", r.URL.RawQuery)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-token", server.Client())
	reviews, err := client.ListPullReviews(context.Background(), "acme", "app", 7)
	if err != nil {
		t.Fatalf("ListPullReviews failed: %v", err)
	}
	if pages != 2 || len(reviews) != 51 || reviews[50].User != "alice" || reviews[50].State != "APPROVED" {
		t.Fatalf("unexpected pagination result: pages=%d len=%d last=%+v", pages, len(reviews), reviews[len(reviews)-1])
	}
}

func TestListPullReviewsNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"pull request not found"}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-token", server.Client())
	_, err := client.ListPullReviews(context.Background(), "acme", "app", 999)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected domain.ErrNotFound, got %v", err)
	}
}
