package scheduler

import (
	"context"
	"strings"
	"sync"

	"github.com/GeWuYou/mergerail/internal/forge"
)

type actionRunsCacheKey struct{}

type reconcileActionRunsCache struct {
	mu      sync.Mutex
	loaded  bool
	repoKey string
	limit   int
	runs    []forge.ActionRun
	err     error
}

func withActionRunsCache(ctx context.Context) context.Context {
	if _, ok := ctx.Value(actionRunsCacheKey{}).(*reconcileActionRunsCache); ok {
		return ctx
	}
	return context.WithValue(ctx, actionRunsCacheKey{}, &reconcileActionRunsCache{})
}

func invalidateActionRunsCache(ctx context.Context) {
	cache, ok := ctx.Value(actionRunsCacheKey{}).(*reconcileActionRunsCache)
	if !ok || cache == nil {
		return
	}
	cache.mu.Lock()
	cache.loaded = false
	cache.runs = nil
	cache.err = nil
	cache.limit = 0
	cache.mu.Unlock()
}

func listActionRunsCached(ctx context.Context, fc forge.Client, owner, repo string, limit int) ([]forge.ActionRun, error) {
	if limit <= 0 {
		limit = 30
	}
	cache, ok := ctx.Value(actionRunsCacheKey{}).(*reconcileActionRunsCache)
	if !ok || cache == nil {
		return fc.ListActionRuns(ctx, owner, repo, limit)
	}
	repoKey := strings.ToLower(owner + "/" + repo)
	fetchLimit := max(limit, 50)

	cache.mu.Lock()
	if cache.loaded && cache.repoKey == repoKey && cache.limit >= limit {
		runs, err := cache.runs, cache.err
		cache.mu.Unlock()
		return runs, err
	}
	cache.mu.Unlock()

	runs, err := fc.ListActionRuns(ctx, owner, repo, fetchLimit)

	cache.mu.Lock()
	cache.loaded = true
	cache.repoKey = repoKey
	cache.limit = fetchLimit
	cache.runs = runs
	cache.err = err
	cache.mu.Unlock()
	return runs, err
}
