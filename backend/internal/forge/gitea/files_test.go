package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestCapabilitiesGiteaAndForgejo(t *testing.T) {
	giteaCli := NewClient("https://gitea.example.com", "tok", nil)
	giteaCaps := giteaCli.Capabilities()
	if giteaCaps.ProviderType != forge.TypeGitea || !giteaCaps.SupportsVerifiedFF ||
		giteaCaps.PRRefFormat != "refs/pull/%d/head" || giteaCaps.GitAuthUsername != "x-access-token" {
		t.Fatalf("unexpected gitea capabilities: %+v", giteaCaps)
	}

	forgejoCli := NewClientForType(forge.TypeForgejo, "https://codeberg.org", "tok", nil)
	forgejoCaps := forgejoCli.Capabilities()
	if forgejoCaps.ProviderType != forge.TypeForgejo || !forgejoCaps.SupportsVerifiedFF ||
		forgejoCaps.PRRefFormat != "refs/pull/%d/head" || forgejoCaps.GitAuthUsername != "x-access-token" {
		t.Fatalf("unexpected forgejo capabilities: %+v", forgejoCaps)
	}
}

func TestListPullFilesPaginationAndNotFound(t *testing.T) {
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/repos/acme/app/pulls/999/files" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"pull request not found"}`))
			return
		}
		if r.URL.Path != "/api/v1/repos/acme/app/pulls/12/files" {
			t.Errorf("unexpected path: %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		pages++
		switch r.URL.Query().Get("page") {
		case "1":
			batch := make([]map[string]any, 50)
			for i := range batch {
				batch[i] = map[string]any{"filename": fmt.Sprintf("pkg/file_%02d.go", i+1)}
			}
			_ = json.NewEncoder(w).Encode(batch)
		case "2":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"filename": "pkg/file_51.go"},
				{"filename": "pkg/file_01.go"}, // duplicate skipped
				{"filename": ""},               // empty skipped
			})
		default:
			t.Errorf("unexpected page query: %q", r.URL.RawQuery)
		}
	}))
	defer server.Close()

	cli := NewClient(server.URL, "tok", server.Client())
	files, err := cli.ListPullFiles(context.Background(), "acme", "app", 12)
	if err != nil {
		t.Fatalf("ListPullFiles failed: %v", err)
	}
	if pages != 2 || len(files) != 51 || files[0] != "pkg/file_01.go" || files[50] != "pkg/file_51.go" {
		t.Fatalf("unexpected files result: pages=%d len=%d first=%q last=%q", pages, len(files), files[0], files[len(files)-1])
	}

	if _, err := cli.ListPullFiles(context.Background(), "acme", "app", 999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
