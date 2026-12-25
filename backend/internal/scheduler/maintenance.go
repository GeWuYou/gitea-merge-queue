package scheduler

import (
	"context"
	"fmt"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/store"
)

const (
	defaultMaxDBBytes          int64 = 512 << 20
	minTerminalHistoryDays           = 365
	dbSizeCapSafetyFloor             = 7 * 24 * time.Hour
	orphanCacheEvictMinAge           = 10 * time.Minute
	dbMaintenanceTimeout             = 30 * time.Second
	gitCacheMaintenanceTimeout       = 5 * time.Minute
	perRepoCacheMaintTimeout         = 2 * time.Minute
)

func (e *Engine) effectiveMaxGitCacheBytes() int64 {
	if e.maxGitCacheBytes > 0 {
		return e.maxGitCacheBytes
	}
	return gitops.DefaultMaxCacheBytes
}

func (e *Engine) effectiveMaxDBBytes() int64 {
	if e.maxDBBytes > 0 {
		return e.maxDBBytes
	}
	return defaultMaxDBBytes
}

func (e *Engine) maybeScheduleRetentionPrune(ctx context.Context, now time.Time) {
	e.statsMu.Lock()
	shouldPrune := now.Sub(e.lastPruneAt) >= 6*time.Hour
	if shouldPrune {
		e.lastPruneAt = now
	}
	e.statsMu.Unlock()
	if !shouldPrune {
		return
	}
	webhookDays, auditDays, secAuditDays := e.resolveRetentionDays()
	e.startBg(func() { e.runPeriodicMaintenance(ctx, now, webhookDays, auditDays, secAuditDays) })
}

func (e *Engine) runPeriodicMaintenance(ctx context.Context, runNow time.Time, whDays, audDays, secDays int) {
	dbCtx, cancel := context.WithTimeout(ctx, dbMaintenanceTimeout)
	_ = e.store.PruneWebhookDeliveries(dbCtx, runNow.Add(-time.Duration(whDays)*24*time.Hour))
	_ = e.store.PruneNotificationDeliveries(dbCtx, runNow.Add(-time.Duration(whDays)*24*time.Hour))
	_ = e.store.PruneAuditEvents(dbCtx, runNow.Add(-time.Duration(audDays)*24*time.Hour))
	_ = e.store.PruneSecurityAudits(dbCtx, runNow.Add(-time.Duration(secDays)*24*time.Hour))
	_ = e.store.DeleteExpiredAuthSessions(dbCtx, runNow.Add(-14*24*time.Hour))
	_ = e.store.PruneExpiredCLIAuthRequests(dbCtx, runNow.Add(-24*time.Hour))

	if hm, ok := e.store.(store.HistoryMaintainer); ok {
		historyDays := max(audDays, minTerminalHistoryDays)
		if items, batches, err := hm.PruneTerminalQueueHistory(dbCtx, runNow.Add(-time.Duration(historyDays)*24*time.Hour)); err != nil {
			e.logger.Warn("prune terminal queue history failed", "error", err)
		} else if items > 0 || batches > 0 {
			e.logger.Info("pruned aged terminal queue history", "items", items, "batches", batches, "retention_days", historyDays)
		}

		if capRes, err := hm.EnforceDBSizeCap(dbCtx, e.effectiveMaxDBBytes(), runNow.Add(-dbSizeCapSafetyFloor)); err != nil {
			e.logger.Warn("enforce sqlite size cap failed", "error", err)
		} else if capRes.PrunedWebhooks+capRes.PrunedAudits+capRes.PrunedItems+capRes.PrunedBatches > 0 || capRes.Vacuumed {
			e.logger.Info("enforced sqlite database size cap",
				"bytes_before", capRes.TotalBytesBefore,
				"bytes_after", capRes.TotalBytesAfter,
				"pruned_webhooks", capRes.PrunedWebhooks,
				"pruned_audits", capRes.PrunedAudits,
				"pruned_items", capRes.PrunedItems,
				"pruned_batches", capRes.PrunedBatches,
				"vacuumed", capRes.Vacuumed)
			e.notify(
				domain.NotifyEventStorageCapEnforced,
				fmt.Sprintf("SQLite database size cap enforced (%d -> %d bytes)", capRes.TotalBytesBefore, capRes.TotalBytesAfter),
				map[string]any{
					"bytes_before":    capRes.TotalBytesBefore,
					"bytes_after":     capRes.TotalBytesAfter,
					"pruned_webhooks": capRes.PrunedWebhooks,
					"pruned_audits":   capRes.PrunedAudits,
					"pruned_items":    capRes.PrunedItems,
					"pruned_batches":  capRes.PrunedBatches,
					"vacuumed":        capRes.Vacuumed,
				},
			)
		}
		_ = hm.Optimize(dbCtx)
	}
	if cp, ok := e.store.(store.WALCheckpointer); ok {
		_ = cp.CheckpointWAL(dbCtx)
	}
	cancel()

	cacheCtx, cacheCancel := context.WithTimeout(ctx, gitCacheMaintenanceTimeout)
	defer cacheCancel()
	e.pruneIdleRepoCaches(cacheCtx, runNow)
}

func (e *Engine) resolveRetentionDays() (int, int, int) {
	webhookDays, auditDays, secAuditDays := 30, 90, 365
	if e.settings == nil {
		return webhookDays, auditDays, secAuditDays
	}
	cur := e.settings.Current()
	if cur.WebhookRetentionDays >= 1 {
		webhookDays = cur.WebhookRetentionDays
	}
	if cur.AuditRetentionDays >= 7 {
		auditDays = cur.AuditRetentionDays
	}
	if cur.SecurityAuditRetentionDays >= 7 {
		secAuditDays = cur.SecurityAuditRetentionDays
	}
	return webhookDays, auditDays, secAuditDays
}

func (e *Engine) pruneIdleRepoCaches(ctx context.Context, runNow time.Time) {
	maintainer, ok := e.gitBuilder.(gitops.RepoCacheMaintainer)
	if !ok {
		return
	}
	knownRepos, err := e.store.ListKnownRepos(ctx)
	if err != nil {
		e.logger.Warn("list known repos for git cache maintenance failed", "error", err)
		return
	}

	dirToRepo := make(map[string]string, len(knownRepos))
	ranGC := make(map[string]bool, len(knownRepos))

	// Pass 1: clean stale refs and run threshold-based low-memory GC serially across idle repos.
	for _, kr := range knownRepos {
		if ctx.Err() != nil {
			return
		}
		owner, repo, splitOK := splitRepoFullName(kr.FullName)
		if !splitOK {
			continue
		}
		dirName := maintainer.SanitizedRepoDir(owner, repo)
		dirToRepo[dirName] = kr.FullName
		if res, ok := e.maintainSingleIdleRepo(ctx, maintainer, owner, repo, false); ok {
			ranGC[dirName] = res.RanGC
			if res.PrunedRefs > 0 || res.RanGC {
				e.logger.Info("maintained idle repo git cache",
					"repo", kr.FullName,
					"pruned_refs", res.PrunedRefs,
					"loose_before", res.LooseBefore,
					"packs_before", res.PacksBefore,
					"ran_gc", res.RanGC)
			}
		}
	}

	e.enforceGitCacheSizeBudget(ctx, maintainer, dirToRepo, ranGC, runNow)
}

func (e *Engine) maintainSingleIdleRepo(
	ctx context.Context,
	maintainer gitops.RepoCacheMaintainer,
	owner, repo string,
	forceGC bool,
) (gitops.CacheMaintenanceResult, bool) {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	if !e.isRepoIdleForCacheMaintenance(ctx, fullName) {
		return gitops.CacheMaintenanceResult{}, false
	}
	repoCtx, cancel := context.WithTimeout(ctx, perRepoCacheMaintTimeout)
	defer cancel()
	res, err := maintainer.PruneRepoCache(repoCtx, owner, repo, forceGC)
	if err != nil {
		e.logger.Warn("idle repo git cache maintenance failed", "repo", fullName, "error", err)
		return gitops.CacheMaintenanceResult{}, false
	}
	return res, true
}

func (e *Engine) isRepoIdleForCacheMaintenance(ctx context.Context, fullName string) bool {
	items, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return false
	}
	for _, it := range items {
		if it.State.IsActive() {
			return false
		}
	}
	batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil {
		return false
	}
	return len(batches) == 0
}

func (e *Engine) enforceGitCacheSizeBudget(
	ctx context.Context,
	maintainer gitops.RepoCacheMaintainer,
	dirToRepo map[string]string,
	ranGC map[string]bool,
	runNow time.Time,
) {
	maxBytes := e.effectiveMaxGitCacheBytes()
	entries, totalBytes, ok := readCacheDirBudget(maintainer)
	if !ok || totalBytes <= maxBytes {
		return
	}

	// Pass 2: force bounded GC on remaining idle repos before evicting any directory.
	e.compactRemainingIdleRepos(ctx, maintainer, entries, dirToRepo, ranGC)

	entries, totalBytes, ok = readCacheDirBudget(maintainer)
	if !ok || totalBytes <= maxBytes {
		return
	}

	// Pass 3: LRU-evict oldest idle or orphan cache directories until within the size budget.
	e.evictCacheEntriesForBudget(ctx, maintainer, entries, dirToRepo, runNow, totalBytes, maxBytes)
}

func (e *Engine) compactRemainingIdleRepos(
	ctx context.Context,
	maintainer gitops.RepoCacheMaintainer,
	entries []gitops.CacheDirEntry,
	dirToRepo map[string]string,
	ranGC map[string]bool,
) {
	for _, entry := range entries {
		if ctx.Err() != nil || ranGC[entry.DirName] {
			continue
		}
		fullName, known := dirToRepo[entry.DirName]
		if !known {
			continue
		}
		if owner, repo, splitOK := splitRepoFullName(fullName); splitOK {
			if res, maintained := e.maintainSingleIdleRepo(ctx, maintainer, owner, repo, true); maintained && res.RanGC {
				e.logger.Info("compacted idle repo git cache for size budget", "repo", fullName)
			}
		}
	}
}

func (e *Engine) evictCacheEntriesForBudget(
	ctx context.Context,
	maintainer gitops.RepoCacheMaintainer,
	entries []gitops.CacheDirEntry,
	dirToRepo map[string]string,
	runNow time.Time,
	totalBytes, maxBytes int64,
) {
	for _, entry := range entries {
		if ctx.Err() != nil || totalBytes <= maxBytes {
			break
		}
		if fullName, known := dirToRepo[entry.DirName]; known {
			if e.evictIdleKnownRepoCache(ctx, maintainer, fullName, entry.DirName) {
				totalBytes -= entry.SizeBytes
				e.logger.Info("evicted idle repo git cache for size budget",
					"repo", fullName,
					"reclaimed_bytes", entry.SizeBytes,
					"remaining_bytes", max(0, totalBytes),
					"budget_bytes", maxBytes)
			}
			continue
		}
		if !entry.ModTime.IsZero() && runNow.Sub(entry.ModTime) < orphanCacheEvictMinAge {
			continue
		}
		if err := maintainer.RemoveCacheDir(entry.DirName); err == nil {
			totalBytes -= entry.SizeBytes
			e.logger.Info("evicted orphan git cache dir for size budget",
				"dir", entry.DirName,
				"reclaimed_bytes", entry.SizeBytes,
				"remaining_bytes", max(0, totalBytes),
				"budget_bytes", maxBytes)
		}
	}
}

func (e *Engine) evictIdleKnownRepoCache(
	ctx context.Context,
	maintainer gitops.RepoCacheMaintainer,
	fullName, dirName string,
) bool {
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	if !e.isRepoIdleForCacheMaintenance(ctx, fullName) {
		return false
	}
	if err := maintainer.RemoveCacheDir(dirName); err != nil {
		e.logger.Warn("evict repo git cache failed", "repo", fullName, "error", err)
		return false
	}
	return true
}

func readCacheDirBudget(maintainer gitops.RepoCacheMaintainer) ([]gitops.CacheDirEntry, int64, bool) {
	entries, err := maintainer.ListCacheDirs()
	if err != nil {
		return nil, 0, false
	}
	var total int64
	for _, entry := range entries {
		total += entry.SizeBytes
	}
	return entries, total, true
}
