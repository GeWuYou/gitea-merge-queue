package policy

import (
	"context"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/forge"
)

type stubFileClient struct {
	forge.Client
	files map[string][]byte
}

func (s *stubFileClient) GetFileContent(_ context.Context, _, _, filePath, _ string) ([]byte, bool, error) {
	raw, ok := s.files[filePath]
	return raw, ok, nil
}

func TestRepoConfigPrecedence(t *testing.T) {
	ctx := context.Background()

	t.Run("mergerail.toml takes precedence over forgejo and gitea paths", func(t *testing.T) {
		c := newRepoConfigCache(time.Minute)
		cli := &stubFileClient{files: map[string][]byte{
			".mergerail.toml":           []byte("merge_method = \"squash\"\n"),
			".forgejo/merge-queue.toml": []byte("merge_method = \"rebase\"\n"),
			".gitea/merge-queue.toml":   []byte("merge_method = \"merge\"\n"),
		}}
		ov := c.Fetch(ctx, cli, "acme", "app", "main")
		if ov == nil || ov.MergeMethod != "squash" {
			t.Fatalf("expected squash from .mergerail.toml, got %+v", ov)
		}
	})

	t.Run("forgejo path takes precedence over gitea path", func(t *testing.T) {
		c := newRepoConfigCache(time.Minute)
		cli := &stubFileClient{files: map[string][]byte{
			".forgejo/merge-queue.toml": []byte("merge_method = \"rebase\"\n"),
			".gitea/merge-queue.toml":   []byte("merge_method = \"merge\"\n"),
		}}
		ov := c.Fetch(ctx, cli, "acme", "app", "main")
		if ov == nil || ov.MergeMethod != "rebase" {
			t.Fatalf("expected rebase from .forgejo/merge-queue.toml, got %+v", ov)
		}
	})

	t.Run("falls back to gitea path", func(t *testing.T) {
		c := newRepoConfigCache(time.Minute)
		cli := &stubFileClient{files: map[string][]byte{
			".gitea/merge-queue.toml": []byte("merge_method = \"merge\"\n"),
		}}
		ov := c.Fetch(ctx, cli, "acme", "app", "main")
		if ov == nil || ov.MergeMethod != "merge" {
			t.Fatalf("expected merge from .gitea/merge-queue.toml, got %+v", ov)
		}
	})
}
