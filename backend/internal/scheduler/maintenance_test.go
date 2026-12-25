package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

type fakeCacheMaintainer struct {
	fakeGitBuilder
	entries    map[string]gitops.CacheDirEntry
	pruned     []string
	forceGCs   []string
	evicted    []string
	shrinkOnGC map[string]int64
}

func (f *fakeCacheMaintainer) SanitizedRepoDir(owner, repo string) string {
	return owner + "__" + repo
}

func (f *fakeCacheMaintainer) PruneRepoCache(_ context.Context, owner, repo string, forceGC bool) (gitops.CacheMaintenanceResult, error) {
	dir := f.SanitizedRepoDir(owner, repo)
	f.pruned = append(f.pruned, dir)
	if forceGC {
		f.forceGCs = append(f.forceGCs, dir)
		if reduced, ok := f.shrinkOnGC[dir]; ok {
			entry := f.entries[dir]
			entry.SizeBytes = reduced
			f.entries[dir] = entry
		}
		return gitops.CacheMaintenanceResult{RanGC: true}, nil
	}
	return gitops.CacheMaintenanceResult{PrunedRefs: 2, LooseBefore: 100, RanGC: false}, nil
}

func (f *fakeCacheMaintainer) ListCacheDirs() ([]gitops.CacheDirEntry, error) {
	out := make([]gitops.CacheDirEntry, 0, len(f.entries))
	for _, e := range f.entries {
		out = append(out, e)
	}
	// Sort oldest ModTime first to match ExecBuilder.ListCacheDirs LRU order.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].ModTime.Before(out[i].ModTime) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (f *fakeCacheMaintainer) RemoveCacheDir(dirName string) error {
	f.evicted = append(f.evicted, dirName)
	delete(f.entries, dirName)
	return nil
}

func TestPruneIdleRepoCachesSkipsBusyAndEnforcesLRUSizeBudget(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, _, _, st := newTestHarness(t, gp, nil)

	ctx := context.Background()
	now := time.Now().UTC()
	for _, full := range []string{"acme/busy", "acme/idle-old", "acme/idle-new"} {
		if err := st.UpsertKnownRepo(ctx, domain.KnownRepo{
			FullName: full, DefaultBranch: "main", LastSeenAt: now,
		}); err != nil {
			t.Fatalf("UpsertKnownRepo %s: %v", full, err)
		}
	}
	// Mark acme/busy as having an active head item so maintenance must never touch or evict it.
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/busy", PRNumber: 1, BaseBranch: "main", HeadBranch: "f1", HeadSHA: "h1",
		Title: "Active PR", State: domain.StateWaitingCI,
		EnqueuedAt: now, StateEnteredAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertQueueItem busy: %v", err)
	}

	maint := &fakeCacheMaintainer{
		entries: map[string]gitops.CacheDirEntry{
			"acme__busy":     {DirName: "acme__busy", SizeBytes: 300, ModTime: now.Add(-3 * time.Hour)},
			"acme__idle-old": {DirName: "acme__idle-old", SizeBytes: 250, ModTime: now.Add(-2 * time.Hour)},
			"acme__idle-new": {DirName: "acme__idle-new", SizeBytes: 200, ModTime: now.Add(-1 * time.Hour)},
		},
		shrinkOnGC: map[string]int64{},
	}
	eng.WithGitBuilder(maint)
	eng.maxGitCacheBytes = 550 // Total is 750 -> after forceGC still 750 -> must evict acme__idle-old (250) leaving 500 <= 550.

	eng.pruneIdleRepoCaches(ctx, now)

	for _, p := range maint.pruned {
		if p == "acme__busy" {
			t.Fatalf("expected busy repo acme__busy skipped from cache maintenance")
		}
	}
	if len(maint.evicted) != 1 || maint.evicted[0] != "acme__idle-old" {
		t.Fatalf("expected only oldest idle repo acme__idle-old evicted, got %v", maint.evicted)
	}
	if _, ok := maint.entries["acme__busy"]; !ok {
		t.Fatalf("busy repo cache must never be evicted")
	}
	if _, ok := maint.entries["acme__idle-new"]; !ok {
		t.Fatalf("newer idle repo cache should remain once total <= budget")
	}
}
