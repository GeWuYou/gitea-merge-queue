package handler

import (
	"context"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/scheduler"
)

// GetOverview returns the dashboard overview summary, queue counts, and runner pool utilization.
func (s *Server) GetOverview(ctx context.Context, _ generated.GetOverviewRequestObject) (generated.GetOverviewResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	ov, err := s.computeOverview(ctx)
	if err != nil {
		return nil, err
	}
	return generated.GetOverview200JSONResponse(ov), nil
}

func (s *Server) computeOverview(ctx context.Context) (generated.OverviewResponse, error) {
	gp := s.policy.Global()
	pools := s.policy.Pools()
	openItems, err := s.store.ListOpenQueueItems(ctx)
	if err != nil {
		return generated.OverviewResponse{}, err
	}
	activeBatches, err := s.store.ListActiveBatches(ctx)
	if err != nil {
		return generated.OverviewResponse{}, err
	}
	resolvePool := func(repo string) *domain.RunnerPool { return policy.ResolveRunnerPool(pools, repo) }
	since := time.Now().UTC().Add(-24 * time.Hour)
	mergedDirect, _ := s.store.CountEventsSince(ctx, string(domain.QueueEventMerged), since)
	mergedReconciled, _ := s.store.CountEventsSince(ctx, string(domain.QueueEventMergeReconciled), since)
	merged24h := mergedDirect + mergedReconciled
	ejected24h, _ := s.store.CountEventsSince(ctx, string(domain.QueueEventEjected), since)
	whStats, _ := s.store.GetWebhookStats(ctx, since)
	knownRepos, _ := s.store.ListKnownRepos(ctx)
	managedRepos := 0
	for _, kr := range knownRepos {
		if gp.IsRepoAllowed(kr.FullName) {
			managedRepos++
		}
	}
	rt := s.engine.RuntimeSnapshot()

	activeHeads := 0
	totalQueued := 0
	for _, it := range openItems {
		if it.State.IsActive() {
			activeHeads++
		} else {
			totalQueued++
		}
	}

	poolViews := make([]generated.PoolStatus, 0, len(pools))
	for i := range pools {
		p := pools[i]
		patterns := p.RepoPatterns
		if patterns == nil {
			patterns = []string{}
		}
		poolViews = append(poolViews, generated.PoolStatus{
			Name:         p.Name,
			MaxActive:    p.MaxActive,
			ActiveCount:  scheduler.CountPoolActive(openItems, activeBatches, &p, resolvePool),
			QueuedCount:  scheduler.CountPoolQueued(openItems, &p, resolvePool),
			Enabled:      p.Enabled,
			RepoPatterns: patterns,
		})
	}

	botLogin := ""
	if u, ok := s.engine.BotUser(); ok {
		botLogin = u.Login
	}
	return generated.OverviewResponse{
		Version:            s.version,
		BotLogin:           botLogin,
		ForgeType:          s.forgeType,
		ForgeURL:           s.rewritePublicURL(s.forgeURL),
		GlobalEnabled:      gp.Enabled,
		GlobalDryRun:       gp.DryRun,
		ActiveHeads:        activeHeads,
		TotalQueued:        totalQueued,
		Merged24H:          merged24h,
		Ejected24H:         ejected24h,
		UptimeSec:          intPtr(rt.UptimeSec),
		ManagedRepos:       intPtr(managedRepos),
		WebhookReceived24H: intPtr(whStats.Received),
		Pools:              poolViews,
	}, nil
}
