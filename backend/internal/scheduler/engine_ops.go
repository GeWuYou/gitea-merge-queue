package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

// RepoDiagnostic summarizes live Gitea branch protection and queue status for a repository.
type RepoDiagnostic struct {
	FullName                   string            `json:"full_name"`
	DefaultBranch              string            `json:"default_branch"`
	DefaultMergeStyle          string            `json:"default_merge_style"`
	Managed                    bool              `json:"managed"`
	Paused                     bool              `json:"paused"`
	DryRun                     bool              `json:"dry_run"`
	PoolName                   string            `json:"pool_name"`
	EnrollmentMode             string            `json:"enrollment_mode"`
	HasBranchProtection        bool              `json:"has_branch_protection"`
	StatusCheckEnabled         bool              `json:"status_check_enabled"`
	BlockOnOutdatedBranch      bool              `json:"block_on_outdated_branch"`
	BlockAdminMergeOverride    bool              `json:"block_admin_merge_override"`
	RequiredApprovals          int               `json:"required_approvals"`
	AllowFastForwardOnlyMerge  bool              `json:"allow_fast_forward_only_merge"`
	AllowManualMerge           bool              `json:"allow_manual_merge"`
	AutodetectManualMerge      bool              `json:"autodetect_manual_merge"`
	BatchCompatible            bool              `json:"batch_compatible"`
	BatchIncompatibility       string            `json:"batch_incompatibility_reason,omitempty"`
	BatchIncompatibilityCode   string            `json:"batch_incompatibility_code,omitempty"`
	BatchIncompatibilityParams map[string]string `json:"batch_incompatibility_params,omitempty"`
	RepoConfigError            string            `json:"repo_config_error,omitempty"`
	StatusCheckContexts        []string          `json:"status_check_contexts"`
	HTMLURL                    string            `json:"html_url"`
}

// NotifyAllActive schedules reconciliation for repositories with open items or active batches.
func (e *Engine) NotifyAllActive() {
	items, err := e.store.ListOpenQueueItems(e.baseCtx)
	if err != nil {
		e.logger.Warn("list open queue items for reconciliation failed", "error", err)
	}
	batches, err := e.store.ListActiveBatches(e.baseCtx)
	if err != nil {
		e.logger.Warn("list active batches for reconciliation failed", "error", err)
	}
	seen := make(map[string]struct{})
	notify := func(fullName string) {
		k := strings.ToLower(fullName)
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		if owner, repo, ok := splitRepoFullName(fullName); ok {
			e.NotifyRepo(owner, repo)
		}
	}
	for _, it := range items {
		notify(it.RepoFullName)
	}
	for _, batch := range batches {
		notify(batch.RepoFullName)
	}
}

// NotifyAllKnown schedules reconciliation for all active queue repos and known allowed repos.
func (e *Engine) NotifyAllKnown() {
	e.NotifyAllActive()
	repos, err := e.store.ListKnownRepos(e.baseCtx)
	if err != nil {
		return
	}
	gp := e.policy.Global()
	for _, r := range repos {
		if !gp.IsRepoAllowed(r.FullName) {
			continue
		}
		if owner, repo, ok := splitRepoFullName(r.FullName); ok {
			e.NotifyRepo(owner, repo)
		}
	}
}

// ManualEject ejects a tracked PR from the queue by operator action.
func (e *Engine) ManualEject(ctx context.Context, owner, repo string, prNumber int, reason string) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	item, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	if err != nil {
		return err
	}
	if item == nil {
		return domain.ErrNotFound
	}
	if item.State == domain.StateMerging && item.MergeAttemptMethod != "" {
		return fmt.Errorf("%w: PR #%d has a pending merge intent", domain.ErrVersionConflict, prNumber)
	}
	if item.BatchID != "" {
		batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		for _, batch := range batches {
			if batch.ID == item.BatchID && batch.State == domain.BatchMerging && batch.LastError != "" {
				return fmt.Errorf("%w: candidate for PR #%d has a pending merge intent", domain.ErrVersionConflict, prNumber)
			}
		}
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Manually ejected via merge queue console"
	}
	eff := e.policy.Effective(ctx, owner, repo, item.BaseBranch)
	e.eject(ctx, owner, repo, eff, *item, domain.EjectManual, reason, item.LastCIURL)
	return nil
}

// ManualRetry clears the failed label, re-enrolls an open PR (adding the queue label in label mode),
// and triggers an immediate reconciliation.
func (e *Engine) ManualRetry(ctx context.Context, owner, repo string, prNumber int) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	if existing, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber); err != nil {
		return err
	} else if existing != nil {
		return domain.ErrAlreadyQueued
	}

	pr, err := e.forge.GetPull(ctx, owner, repo, prNumber)
	if err != nil {
		return err
	}
	if pr.Merged || pr.State != "open" {
		return domain.ErrPRNotOpen
	}

	eff := e.policy.Effective(ctx, owner, repo, pr.BaseBranch)
	if !eff.DryRun {
		if err := e.syncManualRetryLabels(ctx, owner, repo, prNumber, pr, eff); err != nil {
			return err
		}
	}

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: fullName,
		PRNumber:     prNumber,
		Kind:         string(domain.QueueEventManualRetry),
		HeadSHA:      pr.HeadSHA,
		Actor:        auth.ActorUsername(ctx),
		Message:      fmt.Sprintf("Manually retried PR #%d via console", prNumber),
		MessageKey:   "event_msg.manual_retry",
		MessageParams: map[string]string{
			"pr": strconv.Itoa(prNumber),
		},
	})
	e.markManualRetryBypass(fullName, prNumber, pr.HeadSHA)
	e.NotifyRepo(owner, repo)
	return nil
}

func (e *Engine) syncManualRetryLabels(
	ctx context.Context,
	owner, repo string,
	prNumber int,
	pr forge.PullRequest,
	eff domain.EffectivePolicy,
) error {
	if eff.Labels.Failed != "" && pr.HasLabel(eff.Labels.Failed) {
		e.removeLabelByName(ctx, owner, repo, prNumber, eff.Labels.Failed)
	}
	if eff.EffectiveEnrollmentMode() != "label" || eff.Labels.Queue == "" || pr.HasLabel(eff.Labels.Queue) {
		return nil
	}
	queueID := e.ensureLabelID(ctx, owner, repo, eff.Labels.Queue, "#1d76db", "Enroll pull request into automated merge queue")
	if queueID <= 0 {
		return nil
	}
	if err := e.forge.AddIssueLabels(ctx, owner, repo, prNumber, []int64{queueID}); err != nil {
		return fmt.Errorf("add queue label on retry: %w", err)
	}
	return nil
}

// ManualPromote raises a queued PR to top priority weight (-10) without preempting an active head.
func (e *Engine) ManualPromote(ctx context.Context, owner, repo string, prNumber int) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	item, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	if err != nil {
		return err
	}
	if item == nil {
		return domain.ErrNotFound
	}
	item.PriorityWeight = -10
	item.PriorityLabel = "manual/promoted"
	item.UpdatedAt = e.now()
	if err := e.store.UpdateQueueItem(ctx, *item); err != nil {
		return err
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: fullName,
		PRNumber:     prNumber,
		Kind:         string(domain.QueueEventPromotedPriority),
		FromState:    string(item.State),
		ToState:      string(item.State),
		HeadSHA:      item.HeadSHA,
		Actor:        auth.ActorUsername(ctx),
		Message:      fmt.Sprintf("Manually promoted PR #%d to top of waiting queue", prNumber),
		MessageKey:   "event_msg.manual_promote",
		MessageParams: map[string]string{
			"pr": strconv.Itoa(prNumber),
		},
	})
	e.NotifyRepo(owner, repo)
	return nil
}

// RemoveRepoCache best-effort deletes the local git workspace cache for an unlinked repository.
func (e *Engine) RemoveRepoCache(owner, repo string) {
	cleaner, ok := e.gitBuilder.(gitops.RepoCacheCleaner)
	if !ok {
		return
	}
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()
	if err := cleaner.RemoveRepoCache(owner, repo); err != nil {
		e.logger.Warn("remove repo git cache failed", "repo", fullName, "error", err)
	}
}

// SyncRepoLabels ensures standard merge-queue labels exist on owner/repo.
func (e *Engine) SyncRepoLabels(ctx context.Context, owner, repo string) (created []string, existing []string, err error) {
	gp := e.policy.Global()
	desired := []struct {
		name, color, desc string
	}{
		{gp.Labels.Queue, "#1d76db", "Enroll pull request into automated merge queue"},
		{gp.Labels.Failed, "#d93f0b", "Pull request was ejected from merge queue"},
		{"priority/urgent", "#b60205", "Highest merge queue priority"},
		{"priority/high", "#fbca04", "High merge queue priority"},
		{"priority/low", "#c2e0c6", "Low merge queue priority"},
	}
	current, err := e.forge.ListLabels(ctx, owner, repo)
	if err != nil {
		return nil, nil, err
	}
	have := make(map[string]bool, len(current))
	for _, l := range current {
		have[strings.ToLower(l.Name)] = true
	}
	created = make([]string, 0)
	existing = make([]string, 0)
	for _, d := range desired {
		if strings.TrimSpace(d.name) == "" {
			continue
		}
		if have[strings.ToLower(d.name)] {
			existing = append(existing, d.name)
			continue
		}
		if _, cErr := e.forge.CreateLabel(ctx, owner, repo, d.name, d.color, d.desc); cErr != nil {
			return created, existing, fmt.Errorf("create label %q: %w", d.name, cErr)
		}
		created = append(created, d.name)
	}
	return created, existing, nil
}

// InspectRepoDiagnostic fetches and audits a single repository's settings and branch protections.
func (e *Engine) InspectRepoDiagnostic(ctx context.Context, owner, repo string) (RepoDiagnostic, error) {
	r, err := e.forge.GetRepo(ctx, owner, repo)
	if err != nil {
		return RepoDiagnostic{}, err
	}
	return e.buildRepoDiagnostic(ctx, e.policy.Global(), r), nil
}

// RepoDiagnostics inspects accessible repositories and audits their Gitea Branch Protection rules.
func (e *Engine) RepoDiagnostics(ctx context.Context) ([]RepoDiagnostic, error) {
	repos, err := e.forge.ListAccessibleRepos(ctx)
	if err != nil {
		return nil, err
	}
	gp := e.policy.Global()
	out := make([]RepoDiagnostic, 0, len(repos))
	unprotected := 0
	for _, r := range repos {
		if _, _, ok := splitRepoFullName(r.FullName); !ok {
			continue
		}
		diag := e.buildRepoDiagnostic(ctx, gp, r)
		if diag.Managed && !diag.HasBranchProtection {
			unprotected++
		}
		out = append(out, diag)
	}
	e.statsMu.Lock()
	e.unprotectedRepos = unprotected
	e.statsMu.Unlock()
	return out, nil
}

func (e *Engine) buildRepoDiagnostic(ctx context.Context, gp domain.GlobalPolicy, r forge.Repository) RepoDiagnostic {
	_ = e.store.UpsertKnownRepo(ctx, domain.KnownRepo{
		FullName:          r.FullName,
		DefaultBranch:     r.DefaultBranch,
		DefaultMergeStyle: r.DefaultMergeStyle,
		HTMLURL:           r.HTMLURL,
		LastSeenAt:        e.now(),
	})
	owner, repo, _ := splitRepoFullName(r.FullName)
	eff := e.policy.Effective(ctx, owner, repo, r.DefaultBranch)
	diag := RepoDiagnostic{
		FullName:                  r.FullName,
		DefaultBranch:             r.DefaultBranch,
		DefaultMergeStyle:         r.DefaultMergeStyle,
		Managed:                   gp.IsRepoAllowed(r.FullName),
		Paused:                    eff.Paused,
		DryRun:                    eff.DryRun,
		PoolName:                  eff.PoolName,
		EnrollmentMode:            eff.EffectiveEnrollmentMode(),
		AllowFastForwardOnlyMerge: r.AllowFastForwardOnlyMerge,
		AllowManualMerge:          r.AllowManualMerge,
		AutodetectManualMerge:     r.AutodetectManualMerge,
		RepoConfigError:           e.policy.RepoConfigError(owner, repo, r.DefaultBranch),
		StatusCheckContexts:       []string{},
		HTMLURL:                   r.HTMLURL,
	}
	bps, bpErr := e.forge.ListBranchProtections(ctx, owner, repo)
	if bpErr != nil {
		diag.BatchCompatible = false
		diag.BatchIncompatibility = "unable to inspect branch protections"
		diag.BatchIncompatibilityCode = domain.BatchIncompatBranchProtUnreadable
		return diag
	}
	applyBranchProtectionDiagnostics(&diag, r, bps, eff.EffectiveBatchCommitStyle())
	return diag
}

func applyBranchProtectionDiagnostics(diag *RepoDiagnostic, r forge.Repository, bps []forge.BranchProtection, batchCommitStyle string) {
	for _, bp := range bps {
		pattern := bp.RuleName
		if pattern == "" {
			pattern = bp.BranchName
		}
		if !matchBranchRule(pattern, r.DefaultBranch) {
			continue
		}
		diag.HasBranchProtection = true
		if bp.EnableStatusCheck {
			diag.StatusCheckEnabled = true
			diag.StatusCheckContexts = append(diag.StatusCheckContexts, bp.StatusCheckContexts...)
		}
		if bp.BlockOnOutdatedBranch {
			diag.BlockOnOutdatedBranch = true
		}
		if bp.BlockAdminMergeOverride {
			diag.BlockAdminMergeOverride = true
		}
		if bp.RequiredApprovals > diag.RequiredApprovals {
			diag.RequiredApprovals = bp.RequiredApprovals
		}
	}
	diag.BatchCompatible, diag.BatchIncompatibility, diag.BatchIncompatibilityCode, diag.BatchIncompatibilityParams, _ = evaluateBatchCompatibilityDetails(r, bps, r.DefaultBranch, batchCommitStyle)
}
