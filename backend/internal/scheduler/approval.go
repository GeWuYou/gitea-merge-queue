package scheduler

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

type branchProtectionsCacheKey struct{}

type reconcileBranchProtectionsCache struct {
	mu      sync.Mutex
	loaded  bool
	repoKey string
	bps     []forge.BranchProtection
	err     error
}

func withBranchProtectionsCache(ctx context.Context) context.Context {
	if _, ok := ctx.Value(branchProtectionsCacheKey{}).(*reconcileBranchProtectionsCache); ok {
		return ctx
	}
	return context.WithValue(ctx, branchProtectionsCacheKey{}, &reconcileBranchProtectionsCache{})
}

func listBranchProtectionsCached(ctx context.Context, fc forge.Client, owner, repo string) ([]forge.BranchProtection, error) {
	cache, ok := ctx.Value(branchProtectionsCacheKey{}).(*reconcileBranchProtectionsCache)
	if !ok || cache == nil {
		return fc.ListBranchProtections(ctx, owner, repo)
	}
	repoKey := strings.ToLower(owner + "/" + repo)
	cache.mu.Lock()
	if cache.loaded && cache.repoKey == repoKey {
		bps, err := cache.bps, cache.err
		cache.mu.Unlock()
		return bps, err
	}
	cache.mu.Unlock()

	bps, err := fc.ListBranchProtections(ctx, owner, repo)
	cache.mu.Lock()
	cache.loaded = true
	cache.repoKey = repoKey
	cache.bps = bps
	cache.err = err
	cache.mu.Unlock()
	return bps, err
}

// checkPRApprovalGate enforces formal pull request approval requirements before admission/promotion
// when RequireApprovalsBeforeEnqueue is enabled and the forge client supports review inspection.
func (e *Engine) checkPRApprovalGate(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	pr forge.PullRequest,
) (bool, string) {
	if !eff.RequireApprovalsBeforeEnqueue {
		return true, ""
	}
	inspector, ok := e.forge.(forge.PullReviewInspector)
	if !ok {
		return true, ""
	}
	required := e.requiredApprovalsForBranch(ctx, owner, repo, pr.BaseBranch)
	reviews, err := inspector.ListPullReviews(ctx, owner, repo, pr.Number)
	if err != nil {
		e.logger.Warn("list pull request reviews failed during approval gate",
			"repo", owner+"/"+repo, "pr", pr.Number, "error", err)
		return false, "unable to verify pull request approvals"
	}
	return evaluatePullReviews(reviews, required)
}

func (e *Engine) requiredApprovalsForBranch(ctx context.Context, owner, repo, baseBranch string) int {
	bps, err := listBranchProtectionsCached(ctx, e.forge, owner, repo)
	if err != nil {
		e.logger.Warn("list branch protections failed during approval gate; defaulting to 1 required approval",
			"repo", owner+"/"+repo, "branch", baseBranch, "error", err)
		return 1
	}
	required := 0
	for _, bp := range bps {
		pattern := bp.RuleName
		if pattern == "" {
			pattern = bp.BranchName
		}
		if matchBranchRule(pattern, baseBranch) && bp.RequiredApprovals > required {
			required = bp.RequiredApprovals
		}
	}
	return max(required, 1)
}

type indexedPullReview struct {
	review forge.PullReview
	state  string
	index  int
}

// evaluatePullReviews computes the latest non-dismissed formal review per reviewer and checks
// that no reviewer's latest verdict is REQUEST_CHANGES and at least required reviewers APPROVED.
func evaluatePullReviews(reviews []forge.PullReview, required int) (bool, string) {
	if required < 1 {
		required = 1
	}
	latestByReviewer := make(map[string]indexedPullReview)
	for i, r := range reviews {
		if r.Dismissed {
			continue
		}
		user := strings.TrimSpace(r.User)
		if user == "" {
			continue
		}
		verdict, formal := normalizeFormalReviewState(r.State)
		if !formal {
			continue
		}
		key := strings.ToLower(user)
		cand := indexedPullReview{review: r, state: verdict, index: i}
		cur, exists := latestByReviewer[key]
		if !exists || reviewIsNewer(cand, cur) {
			latestByReviewer[key] = cand
		}
	}

	var requesters []string
	approved := 0
	for _, entry := range latestByReviewer {
		switch entry.state {
		case "REQUEST_CHANGES":
			requesters = append(requesters, strings.TrimSpace(entry.review.User))
		case "APPROVED":
			approved++
		}
	}
	if len(requesters) > 0 {
		sort.Strings(requesters)
		return false, fmt.Sprintf("PR has changes requested by %s", strings.Join(requesters, ", "))
	}
	if approved < required {
		return false, fmt.Sprintf("PR requires %d approval(s) before enqueue (%d received)", required, approved)
	}
	return true, ""
}

func normalizeFormalReviewState(raw string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "APPROVED":
		return "APPROVED", true
	case "REQUEST_CHANGES", "CHANGES_REQUESTED":
		return "REQUEST_CHANGES", true
	default:
		return "", false
	}
}

func reviewIsNewer(cand, cur indexedPullReview) bool {
	cTime, curTime := cand.review.SubmittedAt, cur.review.SubmittedAt
	if !cTime.IsZero() && !curTime.IsZero() && !cTime.Equal(curTime) {
		return cTime.After(curTime)
	}
	if !cTime.IsZero() && curTime.IsZero() {
		return true
	}
	if cTime.IsZero() && !curTime.IsZero() {
		return false
	}
	if cand.review.ID != cur.review.ID {
		return cand.review.ID > cur.review.ID
	}
	return cand.index > cur.index
}
