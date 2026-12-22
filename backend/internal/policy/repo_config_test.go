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
			".gitea/merge-queue.toml": []byte("merge_method = \"merge\"\nci_early_fail_fast = true\nci_flaky_retry_max = 2\nci_flaky_retry_max_failed_jobs = 3\nci_flaky_retry_job_patterns = [\"e2e-*\"]\nci_queue_wait_timeout_min = 90\n"),
		}}
		ov := c.Fetch(ctx, cli, "acme", "app", "main")
		if ov == nil || ov.MergeMethod != "merge" {
			t.Fatalf("expected merge from .gitea/merge-queue.toml, got %+v", ov)
		}
		if ov.CIEarlyFailFast == nil || !*ov.CIEarlyFailFast || ov.CIFlakyRetryMax == nil || *ov.CIFlakyRetryMax != 2 ||
			ov.CIFlakyRetryMaxFailedJobs == nil || *ov.CIFlakyRetryMaxFailedJobs != 3 ||
			ov.CIQueueWaitTimeoutMin == nil || *ov.CIQueueWaitTimeoutMin != 90 || len(ov.CIFlakyRetryJobPatterns) != 1 {
			t.Fatalf("expected CI resilience TOML overlay fields to parse, got %+v", ov)
		}
	})
}

func TestRepoConfigHygieneAndCommandsTOML(t *testing.T) {
	ctx := context.Background()
	c := newRepoConfigCache(time.Minute)
	tomlSrc := `
auto_ready_skip_failed_ci = true
pr_commands_enabled = false
bot_authors = ["renovate[bot]", "dependabot[bot]"]

[author_priority_weights]
"renovate[bot]" = 95
"release-bot" = 10
`
	cli := &stubFileClient{files: map[string][]byte{".mergerail.toml": []byte(tomlSrc)}}
	ov := c.Fetch(ctx, cli, "acme", "app", "main")
	if ov == nil {
		t.Fatalf("expected parsed TOML override")
	}
	if ov.AutoReadySkipFailedCI == nil || !*ov.AutoReadySkipFailedCI {
		t.Fatalf("expected auto_ready_skip_failed_ci=true, got %+v", ov.AutoReadySkipFailedCI)
	}
	if ov.PRCommandsEnabled == nil || *ov.PRCommandsEnabled {
		t.Fatalf("expected pr_commands_enabled=false, got %+v", ov.PRCommandsEnabled)
	}
	if len(ov.BotAuthors) != 2 || ov.BotAuthors[0] != "renovate[bot]" {
		t.Fatalf("unexpected bot_authors: %+v", ov.BotAuthors)
	}
	if ov.AuthorPriorityWeights["renovate[bot]"] != 95 || ov.AuthorPriorityWeights["release-bot"] != 10 {
		t.Fatalf("unexpected author_priority_weights: %+v", ov.AuthorPriorityWeights)
	}
}
