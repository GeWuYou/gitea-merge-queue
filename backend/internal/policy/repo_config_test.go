package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/forge"
)

type stubFileClient struct {
	forge.Client
	files map[string][]byte
	err   error
	calls int
}

func (s *stubFileClient) GetFileContent(_ context.Context, _, _, filePath, _ string) ([]byte, bool, error) {
	s.calls++
	if s.err != nil {
		return nil, false, s.err
	}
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

func TestRepoConfigCacheStaleOnErrorAndPeekExpiry(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	c := newRepoConfigCache(time.Minute)
	c.now = func() time.Time { return now }
	cli := &stubFileClient{files: map[string][]byte{".mergerail.toml": []byte("merge_method = \"squash\"\n")}}

	ov := c.Fetch(ctx, cli, "acme", "app", "main")
	if ov == nil || ov.MergeMethod != "squash" {
		t.Fatalf("expected initial squash config, got %+v", ov)
	}
	now = now.Add(2 * time.Minute)
	cli.err = errors.New("http 503 service unavailable")
	if stale := c.Fetch(ctx, cli, "acme", "app", "main"); stale == nil || stale.MergeMethod != "squash" {
		t.Fatalf("expected stale cached config on transient fetch error, got %+v", stale)
	}
	if peeked := c.Peek("acme", "app", "main"); peeked != nil {
		t.Fatalf("expected Peek to return nil after TTL expiry, got %+v", peeked)
	}
	if coldErr := c.Fetch(ctx, cli, "acme", "cold", "main"); coldErr != nil {
		t.Fatalf("expected nil on cold 5xx, got %+v", coldErr)
	}
	cli.err = nil
	if recovered := c.Fetch(ctx, cli, "acme", "cold", "main"); recovered == nil || recovered.MergeMethod != "squash" {
		t.Fatalf("expected immediate retry after cold 5xx (no cached nil), got %+v", recovered)
	}
}

func TestRepoConfigCache404AndParseErrors(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	c := newRepoConfigCache(time.Minute)
	c.now = func() time.Time { return now }
	cli := &stubFileClient{files: map[string][]byte{}}

	if ov := c.Fetch(ctx, cli, "acme", "missing", "main"); ov != nil {
		t.Fatalf("expected nil for 404, got %+v", ov)
	}
	callsAfterFirst := cli.calls
	if ov := c.Fetch(ctx, cli, "acme", "missing", "main"); ov != nil || cli.calls != callsAfterFirst {
		t.Fatalf("expected 404 nil result to be cached within TTL, calls=%d -> %d", callsAfterFirst, cli.calls)
	}

	badSyntax := &stubFileClient{files: map[string][]byte{".mergerail.toml": []byte("merge_method = [broken\n")}}
	if ov := c.Fetch(ctx, badSyntax, "acme", "broken", "main"); ov != nil {
		t.Fatalf("expected nil for broken TOML, got %+v", ov)
	}
	if errMsg := c.ConfigError("acme", "broken", "main"); !strings.Contains(errMsg, ".mergerail.toml") {
		t.Fatalf("expected ConfigError to surface broken .mergerail.toml, got %q", errMsg)
	}

	badVal := &stubFileClient{files: map[string][]byte{".mergerail.toml": []byte("merge_method = \"octopus\"\n")}}
	if ov := c.Fetch(ctx, badVal, "acme", "invalid", "main"); ov != nil {
		t.Fatalf("expected nil for invalid policy TOML, got %+v", ov)
	}
	if errMsg := c.ConfigError("acme", "invalid", "main"); !strings.Contains(errMsg, "merge_method") {
		t.Fatalf("expected ConfigError to surface validation error, got %q", errMsg)
	}
}

func TestRepoConfigApprovalsAndFreezeWindowsTOML(t *testing.T) {
	ctx := context.Background()
	c := newRepoConfigCache(time.Minute)
	tomlSrc := `
require_approvals_before_enqueue = true

[[freeze_windows]]
name = "Friday Deploy Freeze"
days_of_week = [5]
start_utc = "22:00"
end_utc = "06:00"
reason = "No weekend deploys"
allow_urgent_bypass = true
`
	cli := &stubFileClient{files: map[string][]byte{".mergerail.toml": []byte(tomlSrc)}}
	ov := c.Fetch(ctx, cli, "acme", "app", "main")
	if ov == nil {
		t.Fatalf("expected parsed TOML override, err=%q", c.ConfigError("acme", "app", "main"))
	}
	if ov.RequireApprovalsBeforeEnqueue == nil || !*ov.RequireApprovalsBeforeEnqueue {
		t.Fatalf("expected require_approvals_before_enqueue=true, got %+v", ov.RequireApprovalsBeforeEnqueue)
	}
	if len(ov.FreezeWindows) != 1 || ov.FreezeWindows[0].Name != "Friday Deploy Freeze" || !ov.FreezeWindows[0].AllowUrgentBypass {
		t.Fatalf("unexpected freeze_windows: %+v", ov.FreezeWindows)
	}
}
