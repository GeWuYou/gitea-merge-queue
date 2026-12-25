package handler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/scheduler"
)

// GetDiagnosticBrief returns an AI-ready operational summary combining policy, pools, queues, analytics, and recommendations.
func (s *Server) GetDiagnosticBrief(ctx context.Context, request generated.GetDiagnosticBriefRequestObject) (generated.GetDiagnosticBriefResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)

	window := "7d"
	if request.Params.Window != nil && strings.TrimSpace(string(*request.Params.Window)) != "" {
		window = strings.TrimSpace(string(*request.Params.Window))
	}
	repoFilter := ""
	if request.Params.Repo != nil {
		repoFilter = strings.TrimSpace(*request.Params.Repo)
	}
	brief, err := s.computeDiagnosticBrief(ctx, window, repoFilter)
	if err != nil {
		return nil, err
	}
	return generated.GetDiagnosticBrief200JSONResponse(brief), nil
}

func (s *Server) computeDiagnosticBrief(ctx context.Context, window, repoFilter string) (generated.DiagnosticBriefResponse, error) {
	analyticsResp, err := s.computeAnalytics(ctx, window, repoFilter, 0)
	if err != nil {
		return generated.DiagnosticBriefResponse{}, err
	}
	queues, err := s.computeLiveQueues(ctx, repoFilter)
	if err != nil {
		return generated.DiagnosticBriefResponse{}, err
	}
	diags, acceptedWebhook, err := s.loadDiagnosticRepoEvidence(ctx, repoFilter)
	if err != nil {
		return generated.DiagnosticBriefResponse{}, err
	}
	repoDTOs := make([]generated.RepoDiagnostic, 0, len(diags))
	for _, d := range diags {
		repoDTOs = append(repoDTOs, s.toRepoDiagnosticDTO(d))
	}

	poolViews, err := s.buildDiagnosticPoolViews(ctx)
	if err != nil {
		return generated.DiagnosticBriefResponse{}, err
	}

	botLogin := ""
	if u, ok := s.engine.BotUser(); ok {
		botLogin = u.Login
	}

	gp := s.policy.Global()
	now := time.Now().UTC()
	runnerTopo := s.currentRunnerTopologyDTO()
	apiTokens, _ := s.store.ListAPITokens(ctx, "")
	recs := buildDiagnosticRecommendations(gp, analyticsResp, diags, runnerTopo)
	recs = appendExpiringTokenRecommendations(recs, apiTokens, now)

	return generated.DiagnosticBriefResponse{
		GeneratedAt:         now,
		Version:             s.version,
		BotLogin:            botLogin,
		ForgeType:           s.forgeType,
		ForgeURL:            s.rewritePublicURL(s.forgeURL),
		Window:              analyticsResp.Window,
		GlobalPolicy:        toGlobalPolicyDTO(gp),
		Pools:               poolViews,
		LiveQueues:          queues,
		Repos:               repoDTOs,
		RepoWebhookEvidence: buildWebhookEvidenceDTO(acceptedWebhook, now),
		RunnerTopology:      &runnerTopo,
		AnalyticsSummary:    analyticsResp.Summary,
		EjectionReasons:     analyticsResp.EjectionReasons,
		Recommendations:     recs,
	}, nil
}

func (s *Server) loadDiagnosticRepoEvidence(ctx context.Context, repoFilter string) ([]scheduler.RepoDiagnostic, *domain.WebhookDelivery, error) {
	if repoFilter == "" {
		// Keep local queue and analytics data available if the Forge is unreachable.
		diags, _ := s.engine.RepoDiagnostics(ctx)
		return diags, nil, nil
	}
	owner, repo, ok := strings.Cut(repoFilter, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return nil, nil, nil
	}
	var diags []scheduler.RepoDiagnostic
	if diagnostic, err := s.engine.InspectRepoDiagnostic(ctx, owner, repo); err == nil {
		diags = []scheduler.RepoDiagnostic{diagnostic}
	}
	acceptedWebhook, err := s.store.LatestAcceptedWebhookDelivery(ctx, repoFilter)
	if err != nil {
		return nil, nil, fmt.Errorf("read repository webhook evidence: %w", err)
	}
	return diags, acceptedWebhook, nil
}

func (s *Server) buildDiagnosticPoolViews(ctx context.Context) ([]generated.PoolStatus, error) {
	openItems, err := s.store.ListOpenQueueItems(ctx)
	if err != nil {
		return nil, err
	}
	activeBatches, err := s.store.ListActiveBatches(ctx)
	if err != nil {
		return nil, err
	}
	pools := s.policy.Pools()
	resolvePool := func(repo string) *domain.RunnerPool { return policy.ResolveRunnerPool(pools, repo) }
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
	return poolViews, nil
}

func buildWebhookEvidenceDTO(acceptedWebhook *domain.WebhookDelivery, now time.Time) *generated.RepoWebhookEvidence {
	if acceptedWebhook == nil || acceptedWebhook.CreatedAt.IsZero() || acceptedWebhook.CreatedAt.After(now) {
		return nil
	}
	event := acceptedWebhook.EventType
	if event == "" {
		event = acceptedWebhook.Event
	}
	return &generated.RepoWebhookEvidence{
		RepoFullName: acceptedWebhook.RepoFullName,
		Event:        event,
		ReceivedAt:   acceptedWebhook.CreatedAt,
		Stale:        acceptedWebhook.CreatedAt.Before(now.Add(-24 * time.Hour)),
	}
}

func buildDiagnosticRecommendations(
	gp domain.GlobalPolicy,
	analytics generated.AnalyticsResponse,
	diags []scheduler.RepoDiagnostic,
	runnerTopo generated.RunnerTopologyResponse,
) []generated.DiagnosticRecommendation {
	recs := make([]generated.DiagnosticRecommendation, 0)

	if gp.DryRun {
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityWarning,
			Code:            "dry_run_active",
			Title:           "Global dry-run mode is active",
			Message:         "Merge queue is running in dry-run mode; branches are not updated and pull requests are not merged automatically.",
			SuggestedAction: "Set global dry_run=false via `mergerail policy set --dry-run false` once verification is complete.",
		})
	}
	if !gp.CancelQueuedPRCI {
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityInfo,
			Code:            "queued_pr_ci_cancellation_disabled",
			Title:           "Preempted queued PR CI cancellation is disabled",
			Message:         "Waiting PRs continue consuming CI runner slots while an active head or batch is already testing on the same base branch.",
			SuggestedAction: "Enable `cancel_queued_pr_ci` via `mergerail policy set --cancel-queued-pr-ci true` to prioritize active queue verification.",
		})
	}
	if analytics.Webhook.InvalidSig24H > 0 {
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityAction,
			Code:            "webhook_signature_failures",
			Title:           "Webhook HMAC signature failures detected",
			Message:         fmt.Sprintf("%d webhook delivery(ies) failed HMAC verification in the last 24h.", analytics.Webhook.InvalidSig24H),
			SuggestedAction: "Verify that your forge webhook secret matches MERGERAIL_WEBHOOK_SECRET on the MergeRail server.",
		})
	}
	if analytics.Summary.MergedExternally > 0 &&
		(analytics.Summary.AutomationRate == nil || *analytics.Summary.AutomationRate < 80) {
		rate := float32(0)
		if analytics.Summary.AutomationRate != nil {
			rate = *analytics.Summary.AutomationRate
		}
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityWarning,
			Code:            "external_bypass_detected",
			Title:           "Pull requests are bypassing the merge queue",
			Message:         fmt.Sprintf("%d PR(s) were merged externally vs %d merged by queue (automation rate %.1f%%).", analytics.Summary.MergedExternally, analytics.Summary.MergedByQueue, rate),
			SuggestedAction: "Route PR merges through the merge queue (prefer auto_ready mode and block admin merge override on protected branches).",
		})
	}

	recs = appendRepoDiagnosticRecommendations(recs, gp, diags)
	recs = appendRunnerDiagnosticRecommendations(recs, gp, runnerTopo)

	if gp.BatchEnabled && analytics.Summary.MergedByQueue >= 10 && intValPtr(analytics.Summary.BatchesMerged) == 0 {
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityInfo,
			Code:            "batch_zero_hits",
			Title:           "Speculative batching is enabled with zero merged batches",
			Message:         fmt.Sprintf("%d PR(s) merged in window %s while batches_merged=0; PRs are arriving serially or at depth <= 2 outside batch_min_wait_sec (%ds).", analytics.Summary.MergedByQueue, analytics.Window, gp.BatchMinWaitSec),
			SuggestedAction: "Increase `batch_min_wait_sec` (e.g. 45s) for rapid bursts, or enable speculative pipelining (`merge_method=fast-forward-only`, `speculative_depth=2`) when your runner pool has spare capacity.",
		})
	}
	return recs
}

func appendRepoDiagnosticRecommendations(
	recs []generated.DiagnosticRecommendation,
	gp domain.GlobalPolicy,
	diags []scheduler.RepoDiagnostic,
) []generated.DiagnosticRecommendation {
	for _, d := range diags {
		if !d.Managed {
			continue
		}
		repoName := d.FullName
		if d.DryRun && !gp.DryRun {
			recs = append(recs, generated.DiagnosticRecommendation{
				Severity:        generated.DiagnosticRecommendationSeverityWarning,
				Code:            "dry_run_active",
				Repo:            &repoName,
				Title:           "Repository dry-run override is active",
				Message:         fmt.Sprintf("%s has dry_run=true in its repository override; PRs will not be merged.", d.FullName),
				SuggestedAction: fmt.Sprintf("Disable dry-run override for %s when ready for automated merges.", d.FullName),
			})
		}
		if !d.HasBranchProtection {
			recs = append(recs, generated.DiagnosticRecommendation{
				Severity:        generated.DiagnosticRecommendationSeverityAction,
				Code:            "missing_branch_protection",
				Repo:            &repoName,
				Title:           "Default branch lacks branch protection",
				Message:         fmt.Sprintf("%s (%s) has no matching Gitea branch protection rule; required status checks and outdated-branch blocking cannot be enforced.", d.FullName, d.DefaultBranch),
				SuggestedAction: fmt.Sprintf("Configure a branch protection rule for %s on %s with status checks and BlockOnOutdatedBranch enabled.", d.DefaultBranch, d.FullName),
			})
		} else if !d.BlockOnOutdatedBranch {
			recs = append(recs, generated.DiagnosticRecommendation{
				Severity:        generated.DiagnosticRecommendationSeverityWarning,
				Code:            "outdated_branch_not_blocked",
				Repo:            &repoName,
				Title:           "Branch protection does not block outdated PR branches",
				Message:         fmt.Sprintf("%s (%s) allows merging stale PRs without rebasing/updating onto the latest base commit.", d.FullName, d.DefaultBranch),
				SuggestedAction: fmt.Sprintf("Enable block_on_outdated_branch on %s's branch protection rule.", d.FullName),
			})
		}
		if !gp.BatchEnabled && d.BatchCompatible {
			recs = append(recs, generated.DiagnosticRecommendation{
				Severity:        generated.DiagnosticRecommendationSeverityInfo,
				Code:            "batch_disabled_on_compatible_repo",
				Repo:            &repoName,
				Title:           "Speculative batching is disabled on a compatible repository",
				Message:         fmt.Sprintf("%s satisfies all speculative batch prerequisites (FF-only, manual merge, autodetect) while batch_enabled=false.", d.FullName),
				SuggestedAction: "Enable speculative batching via `mergerail policy set --batch-enabled true --batch-max-size 3 --batch-min-wait 45` to coalesce bursts into single CI runs.",
			})
		}
	}
	return recs
}
