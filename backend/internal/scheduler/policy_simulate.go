package scheduler

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// SimulatePolicy runs a strictly read-only simulation of effective policy resolution,
// 4-layer (+ optional draft) provenance, PR enrollment eligibility, dependency cycles,
// merge freeze status, and deterministic candidate batch grouping preview.
// It performs ZERO Forge mutations and ZERO SQLite writes.
func (e *Engine) SimulatePolicy(
	ctx context.Context,
	owner, repo, baseBranch string,
	draft *domain.RepoOverride,
) (domain.PolicySimulationResult, error) {
	if draft != nil {
		if err := draft.Validate(); err != nil {
			return domain.PolicySimulationResult{}, err
		}
	}
	ctx = withActionRunsCache(ctx)
	ctx = withBranchProtectionsCache(ctx)

	fullName := owner + "/" + repo
	filterBranch := strings.TrimSpace(baseBranch)
	defaultBranch, resultBranch := e.resolveSimulationBranches(ctx, owner, repo, filterBranch)

	eff, provenance := e.policy.SimulateEffective(ctx, e.forge, owner, repo, defaultBranch, draft)
	fw, freezeActive := eff.ActiveFreezeWindow(e.now())
	freezeName := ""
	if freezeActive && fw != nil {
		freezeName = fw.Name
	}

	openPRs, err := e.forge.ListOpenPulls(ctx, owner, repo)
	if err != nil {
		return domain.PolicySimulationResult{}, fmt.Errorf("list open pulls %s: %w", fullName, err)
	}

	filteredPRs, openByNum := filterSimulationPulls(openPRs, filterBranch)
	depsByPR, cycleReasons := buildSimulationDepGraph(openByNum)
	eligiblePRs, rejectedPRs, readyForBatch := e.evaluateSimulatedPulls(
		ctx, owner, repo, defaultBranch, eff, filteredPRs, openByNum, depsByPR, cycleReasons, fw, freezeActive,
	)

	batchPreview := make([]domain.PolicySimulationBatch, 0)
	if eff.Enabled && !eff.Paused {
		batchPreview = buildSimulationBatchPreview(eff, readyForBatch)
	}

	return domain.PolicySimulationResult{
		RepoFullName:     fullName,
		BaseBranch:       resultBranch,
		EffectivePolicy:  eff,
		Provenance:       provenance,
		OpenPRsEvaluated: len(filteredPRs),
		EligiblePRs:      eligiblePRs,
		RejectedPRs:      rejectedPRs,
		BatchPreview:     batchPreview,
		FreezeActive:     freezeActive,
		FreezeWindowName: freezeName,
	}, nil
}

func (e *Engine) resolveSimulationBranches(ctx context.Context, owner, repo, filterBranch string) (string, string) {
	defaultBranch := filterBranch
	if repoInfo, err := e.forge.GetRepo(ctx, owner, repo); err == nil && strings.TrimSpace(repoInfo.DefaultBranch) != "" {
		defaultBranch = repoInfo.DefaultBranch
	}
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	resultBranch := filterBranch
	if resultBranch == "" {
		resultBranch = defaultBranch
	}
	return defaultBranch, resultBranch
}

func filterSimulationPulls(openPRs []forge.PullRequest, filterBranch string) ([]forge.PullRequest, map[int]forge.PullRequest) {
	filtered := make([]forge.PullRequest, 0, len(openPRs))
	openByNum := make(map[int]forge.PullRequest, len(openPRs))
	for _, pr := range openPRs {
		if isInternalBatchPR(pr) {
			continue
		}
		openByNum[pr.Number] = pr
		if filterBranch != "" && !strings.EqualFold(pr.BaseBranch, filterBranch) {
			continue
		}
		filtered = append(filtered, pr)
	}
	return filtered, openByNum
}

func buildSimulationDepGraph(openByNum map[int]forge.PullRequest) (map[int][]int, map[int]string) {
	depGraph := make(map[int]domain.QueueItem, len(openByNum))
	depsByPR := make(map[int][]int, len(openByNum))
	for _, pr := range openByNum {
		deps := ParseDependsOn(pr.Body, pr.Number)
		depsByPR[pr.Number] = deps
		depGraph[pr.Number] = domain.QueueItem{
			PRNumber:   pr.Number,
			BaseBranch: pr.BaseBranch,
			DependsOn:  deps,
		}
	}
	return depsByPR, detectDependencyCycles(depGraph)
}

func (e *Engine) evaluateSimulatedPulls(
	ctx context.Context,
	owner, repo, defaultBranch string,
	eff domain.EffectivePolicy,
	filteredPRs []forge.PullRequest,
	openByNum map[int]forge.PullRequest,
	depsByPR map[int][]int,
	cycleReasons map[int]string,
	fw *domain.FreezeWindow,
	freezeActive bool,
) ([]domain.PolicySimulationPR, []domain.PolicySimulationPR, []domain.QueueItem) {
	eligiblePRs := make([]domain.PolicySimulationPR, 0)
	rejectedPRs := make([]domain.PolicySimulationPR, 0)
	readyForBatch := make([]domain.QueueItem, 0)
	var runsCache repoActionRunsCache

	for _, pr := range filteredPRs {
		weight, prioLabel := eff.ResolvePriorityForPR(pr.LabelNames(), pr.Author)
		urgent := weight <= domain.PriorityUrgent
		deps := depsByPR[pr.Number]
		cycleReason, hasCycle := cycleReasons[pr.Number]

		eligible, reason := e.simulatePREligibility(ctx, owner, repo, defaultBranch, eff, pr, &runsCache)
		if hasCycle {
			eligible = false
			reason = cycleReason
		}
		simPR := domain.PolicySimulationPR{
			PRNumber:       pr.Number,
			Title:          pr.Title,
			Author:         pr.Author,
			BaseBranch:     pr.BaseBranch,
			Eligible:       eligible,
			Reason:         reason,
			PriorityWeight: weight,
			PriorityLabel:  prioLabel,
			DependsOn:      deps,
			CycleDetected:  hasCycle,
			Urgent:         urgent,
		}
		if !eligible {
			rejectedPRs = append(rejectedPRs, simPR)
			continue
		}
		eligiblePRs = append(eligiblePRs, simPR)
		if isSimulationPRBatchReady(deps, openByNum, fw, freezeActive, urgent) {
			readyForBatch = append(readyForBatch, domain.QueueItem{
				PRNumber:       pr.Number,
				BaseBranch:     pr.BaseBranch,
				Author:         pr.Author,
				PriorityWeight: weight,
				PriorityLabel:  prioLabel,
				State:          domain.StateQueued,
			})
		}
	}

	sortSimulationResults(eligiblePRs, rejectedPRs)
	return eligiblePRs, rejectedPRs, readyForBatch
}

func isSimulationPRBatchReady(deps []int, openByNum map[int]forge.PullRequest, fw *domain.FreezeWindow, freezeActive, urgent bool) bool {
	if hasOpenUnmergedDep(deps, openByNum) {
		return false
	}
	return !freezeActive || (fw != nil && fw.AllowUrgentBypass && urgent)
}

func sortSimulationResults(eligiblePRs, rejectedPRs []domain.PolicySimulationPR) {
	sort.Slice(eligiblePRs, func(i, j int) bool {
		if eligiblePRs[i].PriorityWeight != eligiblePRs[j].PriorityWeight {
			return eligiblePRs[i].PriorityWeight < eligiblePRs[j].PriorityWeight
		}
		return eligiblePRs[i].PRNumber < eligiblePRs[j].PRNumber
	})
	sort.Slice(rejectedPRs, func(i, j int) bool {
		return rejectedPRs[i].PRNumber < rejectedPRs[j].PRNumber
	})
}

func (e *Engine) simulatePREligibility(
	ctx context.Context,
	owner, repo, defaultBranch string,
	eff domain.EffectivePolicy,
	pr forge.PullRequest,
	runsCache *repoActionRunsCache,
) (bool, string) {
	if pr.Draft {
		return false, "PR is draft"
	}
	if holdLbl, hasHold := eff.HasHoldLabel(pr.LabelNames()); hasHold {
		return false, fmt.Sprintf("PR has hold label %q", holdLbl)
	}
	if eff.EffectiveEnrollmentMode() == "auto_ready" {
		if ok, reason := e.simulateAutoReadyEligibility(ctx, owner, repo, defaultBranch, eff, pr, runsCache); !ok {
			return false, reason
		}
	} else if !pr.HasLabel(eff.Labels.Queue) {
		return false, "queue label missing"
	}
	return e.checkPRApprovalGate(ctx, owner, repo, eff, pr)
}

func (e *Engine) simulateAutoReadyEligibility(
	ctx context.Context,
	owner, repo, defaultBranch string,
	eff domain.EffectivePolicy,
	pr forge.PullRequest,
	runsCache *repoActionRunsCache,
) (bool, string) {
	if isWIPTitle(pr.Title) {
		return false, "PR title indicates WIP/Draft"
	}
	if defaultBranch != "" && !strings.EqualFold(pr.BaseBranch, defaultBranch) && !pr.HasLabel(eff.Labels.Queue) {
		return false, fmt.Sprintf("PR targets non-default branch %q", pr.BaseBranch)
	}
	if eff.Labels.Failed != "" && pr.HasLabel(eff.Labels.Failed) {
		lastSHA, ok := e.lastEjectedHeadSHA(ctx, owner+"/"+repo, pr.Number)
		if !ok || lastSHA == "" || strings.EqualFold(lastSHA, pr.HeadSHA) {
			return false, fmt.Sprintf("PR has %q label on current commit", eff.Labels.Failed)
		}
	}
	if eff.AutoReadySkipFailedCI {
		if failed, failReason := e.isHeadCIDefinitivelyFailed(ctx, owner, repo, pr, runsCache); failed {
			return false, failReason
		}
	}
	return true, ""
}

func hasOpenUnmergedDep(deps []int, openByNum map[int]forge.PullRequest) bool {
	for _, depNum := range deps {
		if _, isOpen := openByNum[depNum]; isOpen {
			return true
		}
	}
	return false
}

func buildSimulationBatchPreview(eff domain.EffectivePolicy, ready []domain.QueueItem) []domain.PolicySimulationBatch {
	if len(ready) == 0 {
		return []domain.PolicySimulationBatch{}
	}
	byBase, bases := groupAndOrderSimulationReady(ready)
	maxSize := eff.EffectiveBatchMaxSize()
	if !eff.BatchEnabled {
		maxSize = 1
	}
	preview := make([]domain.PolicySimulationBatch, 0)
	for _, base := range bases {
		preview = append(preview, buildBaseSimulationBatches(eff, base, byBase[base], maxSize)...)
	}
	return preview
}

func groupAndOrderSimulationReady(ready []domain.QueueItem) (map[string][]domain.QueueItem, []string) {
	byBase := make(map[string][]domain.QueueItem)
	for _, it := range ready {
		byBase[it.BaseBranch] = append(byBase[it.BaseBranch], it)
	}
	bases := make([]string, 0, len(byBase))
	for base, list := range byBase {
		sort.Slice(list, func(i, j int) bool {
			if list[i].PriorityWeight != list[j].PriorityWeight {
				return list[i].PriorityWeight < list[j].PriorityWeight
			}
			return list[i].PRNumber < list[j].PRNumber
		})
		byBase[base] = list
		bases = append(bases, base)
	}
	sort.Slice(bases, func(i, j int) bool {
		a, b := byBase[bases[i]][0], byBase[bases[j]][0]
		if a.PriorityWeight != b.PriorityWeight {
			return a.PriorityWeight < b.PriorityWeight
		}
		if a.PRNumber != b.PRNumber {
			return a.PRNumber < b.PRNumber
		}
		return bases[i] < bases[j]
	})
	return byBase, bases
}

func buildBaseSimulationBatches(eff domain.EffectivePolicy, base string, items []domain.QueueItem, maxSize int) []domain.PolicySimulationBatch {
	remaining := append([]domain.QueueItem(nil), items...)
	preview := make([]domain.PolicySimulationBatch, 0)
	for len(remaining) > 0 {
		lane, urgent := isolatePriorityLaneCandidates(remaining)
		chunk := isolateBatchCandidatesByAuthorClass(eff, lane)
		if len(chunk) > maxSize {
			chunk = chunk[:maxSize]
		}
		kind := domain.CandidateKindSingle
		if urgent {
			kind = domain.CandidateKindPriority
		} else if eff.BatchEnabled && len(chunk) >= 2 {
			kind = domain.CandidateKindBatch
		}
		memberPRs := extractPRNumbers(chunk)
		preview = append(preview, domain.PolicySimulationBatch{
			BaseBranch:    base,
			CandidateKind: kind,
			MemberPRs:     memberPRs,
		})
		remaining = removeSimulationPRs(remaining, memberPRs)
	}
	return preview
}

func removeSimulationPRs(items []domain.QueueItem, chosenPRs []int) []domain.QueueItem {
	chosen := make(map[int]bool, len(chosenPRs))
	for _, prNum := range chosenPRs {
		chosen[prNum] = true
	}
	next := make([]domain.QueueItem, 0, len(items))
	for _, it := range items {
		if !chosen[it.PRNumber] {
			next = append(next, it)
		}
	}
	return next
}
