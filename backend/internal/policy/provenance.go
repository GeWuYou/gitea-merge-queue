package policy

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// Provenance source identifiers ordered from lowest to highest precedence.
const (
	ProvenanceDefault      = "default"
	ProvenanceGlobal       = "global"
	ProvenanceRepoFile     = "repo_file"
	ProvenanceRepoOverride = "repo_override"
	ProvenanceDraft        = "draft"
)

type overrideLayer struct {
	source   string
	override *domain.RepoOverride
}

// SimulateEffective resolves the effective policy and 4-layer (+ optional draft) field provenance
// for owner/repo without mutating any state. If client is nil, the manager's forge client is used.
func (m *Manager) SimulateEffective(
	ctx context.Context,
	client forge.Client,
	owner, repo, baseBranch string,
	draft *domain.RepoOverride,
) (domain.EffectivePolicy, []domain.PolicyFieldProvenance) {
	fullName := owner + "/" + repo
	m.mu.RLock()
	gp := m.global
	dbOv, hasDBOv := m.overrides[strings.ToLower(fullName)]
	m.mu.RUnlock()

	ref := strings.TrimSpace(baseBranch)
	if ref == "" {
		ref = "main"
	}
	fc := client
	if fc == nil {
		fc = m.forge
	}
	var tomlOv *domain.RepoOverride
	if fc != nil {
		if client != nil && client != m.forge {
			// Avoid polluting or serving stale entries from m.repoCache when a caller passes an alternate forge client.
			tomlOv = newRepoConfigCache(0).Fetch(ctx, fc, owner, repo, ref)
		} else {
			tomlOv = m.repoCache.Fetch(ctx, fc, owner, repo, ref)
		}
	}

	var dbOvPtr *domain.RepoOverride
	if hasDBOv {
		cp := dbOv
		dbOvPtr = &cp
	}

	eff := domain.EffectivePolicy{GlobalPolicy: gp}
	if pool := m.ResolvePool(fullName); pool != nil {
		eff.PoolName = pool.Name
	}
	if tomlOv != nil {
		eff = eff.ApplyOverride(tomlOv)
	}
	if dbOvPtr != nil {
		eff = eff.ApplyOverride(dbOvPtr)
	}
	if draft != nil {
		eff = eff.ApplyOverride(draft)
	}

	provenance := ComputePolicyProvenance(domain.DefaultGlobalPolicy(), gp, tomlOv, dbOvPtr, draft)
	return eff, provenance
}

// ComputePolicyProvenance computes deterministic field-by-field provenance across
// defaults -> global -> repo_file -> repo_override -> optional draft layers.
func ComputePolicyProvenance(
	defaults, global domain.GlobalPolicy,
	repoFile, repoOverride, draft *domain.RepoOverride,
) []domain.PolicyFieldProvenance {
	layers := []overrideLayer{
		{source: ProvenanceRepoFile, override: repoFile},
		{source: ProvenanceRepoOverride, override: repoOverride},
		{source: ProvenanceDraft, override: draft},
	}

	out := make([]domain.PolicyFieldProvenance, 0, 36)
	out = append(out,
		provGlobalScalar("enabled", defaults.Enabled, global.Enabled),
		provPaused(layers),
		provPtrField("dry_run", defaults.DryRun, global.DryRun, layers, func(o *domain.RepoOverride) *bool { return o.DryRun }),
		provStrField("enrollment_mode", defaults.EnrollmentMode, global.EnrollmentMode, layers, func(o *domain.RepoOverride) string { return o.EnrollmentMode }),
		provStrField("merge_method", defaults.MergeMethod, global.MergeMethod, layers, func(o *domain.RepoOverride) string { return o.MergeMethod }),
		provStrField("update_style", defaults.UpdateStyle, global.UpdateStyle, layers, func(o *domain.RepoOverride) string { return o.UpdateStyle }),
		provStrField("delete_branch_after_merge", defaults.DeleteBranchAfterMerge, global.DeleteBranchAfterMerge, layers, func(o *domain.RepoOverride) string { return o.DeleteBranchAfterMerge }),
		provStrField("required_checks_mode", defaults.RequiredChecksMode, global.RequiredChecksMode, layers, func(o *domain.RepoOverride) string { return o.RequiredChecksMode }),
		provStrSliceField("explicit_required_checks", defaults.ExplicitRequiredChecks, global.ExplicitRequiredChecks, layers, func(o *domain.RepoOverride) []string { return o.ExplicitRequiredChecks }),
		provStrField("on_active_push", defaults.OnActivePush, global.OnActivePush, layers, func(o *domain.RepoOverride) string { return o.OnActivePush }),
		provPtrField("ci_timeout_min", defaults.CITimeoutMin, global.CITimeoutMin, layers, func(o *domain.RepoOverride) *int { return o.CITimeoutMin }),
		provPtrField("ci_queue_wait_timeout_min", defaults.CIQueueWaitTimeoutMin, global.CIQueueWaitTimeoutMin, layers, func(o *domain.RepoOverride) *int { return o.CIQueueWaitTimeoutMin }),
		provPtrField("ci_early_fail_fast", defaults.CIEarlyFailFast, global.CIEarlyFailFast, layers, func(o *domain.RepoOverride) *bool { return o.CIEarlyFailFast }),
		provPtrField("ci_flaky_retry_max", defaults.CIFlakyRetryMax, global.CIFlakyRetryMax, layers, func(o *domain.RepoOverride) *int { return o.CIFlakyRetryMax }),
		provPtrField("ci_flaky_retry_max_failed_jobs", defaults.CIFlakyRetryMaxFailedJobs, global.CIFlakyRetryMaxFailedJobs, layers, func(o *domain.RepoOverride) *int { return o.CIFlakyRetryMaxFailedJobs }),
		provStrSliceField("ci_flaky_retry_job_patterns", defaults.CIFlakyRetryJobPatterns, global.CIFlakyRetryJobPatterns, layers, func(o *domain.RepoOverride) []string { return o.CIFlakyRetryJobPatterns }),
		provPtrField("cancel_superseded_main_ci", defaults.CancelSupersededMainCI, global.CancelSupersededMainCI, layers, func(o *domain.RepoOverride) *bool { return o.CancelSupersededMainCI }),
		provPtrField("cancel_queued_pr_ci", defaults.CancelQueuedPRCI, global.CancelQueuedPRCI, layers, func(o *domain.RepoOverride) *bool { return o.CancelQueuedPRCI }),
		provPtrField("pr_status_comment_enabled", defaults.PRStatusCommentEnabled, global.PRStatusCommentEnabled, layers, func(o *domain.RepoOverride) *bool { return o.PRStatusCommentEnabled }),
		provPtrField("pr_commands_enabled", defaults.PRCommandsEnabled, global.PRCommandsEnabled, layers, func(o *domain.RepoOverride) *bool { return o.PRCommandsEnabled }),
		provPtrField("require_approvals_before_enqueue", defaults.RequireApprovalsBeforeEnqueue, global.RequireApprovalsBeforeEnqueue, layers, func(o *domain.RepoOverride) *bool { return o.RequireApprovalsBeforeEnqueue }),
		provPtrField("auto_ready_skip_failed_ci", defaults.AutoReadySkipFailedCI, global.AutoReadySkipFailedCI, layers, func(o *domain.RepoOverride) *bool { return o.AutoReadySkipFailedCI }),
		provPtrField("preempt_on_urgent", defaults.PreemptOnUrgent, global.PreemptOnUrgent, layers, func(o *domain.RepoOverride) *bool { return o.PreemptOnUrgent }),
		provFreezeWindowsField("freeze_windows", defaults.FreezeWindows, global.FreezeWindows, layers),
		provIntMapField("author_priority_weights", defaults.AuthorPriorityWeights, global.AuthorPriorityWeights, layers),
		provStrSliceField("bot_authors", defaults.BotAuthors, global.BotAuthors, layers, func(o *domain.RepoOverride) []string { return o.BotAuthors }),
		provStrSliceField("superseded_main_workflows", defaults.SupersededMainWorkflow, global.SupersededMainWorkflow, layers, func(o *domain.RepoOverride) []string { return o.SupersededMainWorkflow }),
		provPtrField("batch_enabled", defaults.BatchEnabled, global.BatchEnabled, layers, func(o *domain.RepoOverride) *bool { return o.BatchEnabled }),
		provPtrField("batch_max_size", defaults.BatchMaxSize, global.BatchMaxSize, layers, func(o *domain.RepoOverride) *int { return o.BatchMaxSize }),
		provPtrField("batch_min_wait_sec", defaults.BatchMinWaitSec, global.BatchMinWaitSec, layers, func(o *domain.RepoOverride) *int { return o.BatchMinWaitSec }),
		provStrField("batch_fallback_strategy", defaults.BatchFallbackStrategy, global.BatchFallbackStrategy, layers, func(o *domain.RepoOverride) string { return o.BatchFallbackStrategy }),
		provStrField("batch_commit_style", defaults.BatchCommitStyle, global.BatchCommitStyle, layers, func(o *domain.RepoOverride) string { return o.BatchCommitStyle }),
		provPtrField("speculative_depth", defaults.SpeculativeDepth, global.SpeculativeDepth, layers, func(o *domain.RepoOverride) *int { return o.SpeculativeDepth }),
		provPtrField("runner_backpressure_enabled", defaults.RunnerBackpressureEnabled, global.RunnerBackpressureEnabled, layers, func(o *domain.RepoOverride) *bool { return o.RunnerBackpressureEnabled }),
		provPtrField("runner_backpressure_waiting_threshold", defaults.RunnerBackpressureWaitingThreshold, global.RunnerBackpressureWaitingThreshold, layers, func(o *domain.RepoOverride) *int { return o.RunnerBackpressureWaitingThreshold }),
	)
	return out
}

func provGlobalScalar[T comparable](field string, defVal, globVal T) domain.PolicyFieldProvenance {
	src := ProvenanceDefault
	if globVal != defVal {
		src = ProvenanceGlobal
	}
	return domain.PolicyFieldProvenance{Field: field, Value: globVal, Source: src}
}

func provPaused(layers []overrideLayer) domain.PolicyFieldProvenance {
	val := false
	src := ProvenanceDefault
	for _, l := range layers {
		if l.override == nil {
			continue
		}
		if l.override.PausedOverride != nil {
			val = *l.override.PausedOverride
			src = l.source
		} else if l.override.Paused {
			val = true
			src = l.source
		}
	}
	return domain.PolicyFieldProvenance{Field: "paused", Value: val, Source: src}
}

func provPtrField[T comparable](
	field string,
	defVal, globVal T,
	layers []overrideLayer,
	get func(*domain.RepoOverride) *T,
) domain.PolicyFieldProvenance {
	val := globVal
	src := ProvenanceDefault
	if globVal != defVal {
		src = ProvenanceGlobal
	}
	for _, l := range layers {
		if l.override == nil {
			continue
		}
		if ptr := get(l.override); ptr != nil {
			val = *ptr
			src = l.source
		}
	}
	return domain.PolicyFieldProvenance{Field: field, Value: val, Source: src}
}

func provStrField(
	field, defVal, globVal string,
	layers []overrideLayer,
	get func(*domain.RepoOverride) string,
) domain.PolicyFieldProvenance {
	val := globVal
	src := ProvenanceDefault
	if globVal != defVal {
		src = ProvenanceGlobal
	}
	for _, l := range layers {
		if l.override == nil {
			continue
		}
		if s := get(l.override); s != "" {
			val = s
			src = l.source
		}
	}
	return domain.PolicyFieldProvenance{Field: field, Value: val, Source: src}
}

func provStrSliceField(
	field string,
	defVal, globVal []string,
	layers []overrideLayer,
	get func(*domain.RepoOverride) []string,
) domain.PolicyFieldProvenance {
	val := cloneStrings(globVal)
	src := ProvenanceDefault
	if !stringSlicesEqual(defVal, globVal) {
		src = ProvenanceGlobal
	}
	for _, l := range layers {
		if l.override == nil {
			continue
		}
		if s := get(l.override); len(s) > 0 {
			val = cloneStrings(s)
			src = l.source
		}
	}
	return domain.PolicyFieldProvenance{Field: field, Value: val, Source: src}
}

func provFreezeWindowsField(
	field string,
	defVal, globVal []domain.FreezeWindow,
	layers []overrideLayer,
) domain.PolicyFieldProvenance {
	val := cloneFreezeSlice(globVal)
	src := ProvenanceDefault
	if !freezeSlicesEqual(defVal, globVal) {
		src = ProvenanceGlobal
	}
	for _, l := range layers {
		if l.override == nil {
			continue
		}
		if len(l.override.FreezeWindows) > 0 {
			val = cloneFreezeSlice(l.override.FreezeWindows)
			src = l.source
		}
	}
	return domain.PolicyFieldProvenance{Field: field, Value: val, Source: src}
}

func provIntMapField(
	field string,
	defVal, globVal map[string]int,
	layers []overrideLayer,
) domain.PolicyFieldProvenance {
	val := cloneIntMap(globVal)
	src := ProvenanceDefault
	if !intMapsEqual(defVal, globVal) {
		src = ProvenanceGlobal
	}
	for _, l := range layers {
		if l.override == nil {
			continue
		}
		if len(l.override.AuthorPriorityWeights) > 0 {
			val = cloneIntMap(l.override.AuthorPriorityWeights)
			src = l.source
		}
	}
	return domain.PolicyFieldProvenance{Field: field, Value: val, Source: src}
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return slices.Equal(a, b)
}

func freezeSlicesEqual(a, b []domain.FreezeWindow) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func intMapsEqual(a, b map[string]int) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return maps.Equal(a, b)
}

func cloneStrings(src []string) []string {
	if len(src) == 0 {
		return []string{}
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func cloneFreezeSlice(src []domain.FreezeWindow) []domain.FreezeWindow {
	if len(src) == 0 {
		return []domain.FreezeWindow{}
	}
	out := make([]domain.FreezeWindow, len(src))
	copy(out, src)
	return out
}

func cloneIntMap(src map[string]int) map[string]int {
	if len(src) == 0 {
		return map[string]int{}
	}
	out := make(map[string]int, len(src))
	maps.Copy(out, src)
	return out
}
