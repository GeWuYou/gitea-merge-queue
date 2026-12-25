package domain

import (
	"fmt"
	"path"
	"strings"
	"time"
)

// PriorityUrgent is the maximum priority weight considered urgent (e.g. priority/urgent=0, manual promote=-10).
const PriorityUrgent = 0

// DefaultPriorityWeight is assigned to PRs without an explicit priority label or author rule.
const DefaultPriorityWeight = 50

// DefaultBotPriorityWeight is assigned to configured bot_authors without a higher-precedence label or author weight.
// Lower weights have higher scheduling priority, so 90 deprioritizes bots below normal PRs (50) and priority/low (80).
const DefaultBotPriorityWeight = 90

const (
	// MinAuthorPriorityWeight is the lowest allowed priority weight in author_priority_weights
	// (manual promote uses -10 so operators can always override configured weights).
	MinAuthorPriorityWeight = 0
	// MaxAuthorPriorityWeight is the highest allowed priority weight in author_priority_weights.
	MaxAuthorPriorityWeight = 1000
	// MaxPolicyAuthorEntries bounds author_priority_weights and bot_authors list sizes.
	MaxPolicyAuthorEntries = 50
	// MaxPolicyAuthorNameLen bounds individual author login strings.
	MaxPolicyAuthorNameLen = 128
)

// LabelConfig configures the labels used by the merge queue.
type LabelConfig struct {
	Queue  string `json:"queue" yaml:"queue" toml:"queue"`
	Failed string `json:"failed" yaml:"failed" toml:"failed"`
	Paused string `json:"paused" yaml:"paused" toml:"paused"`
}

// GlobalPolicy holds instance-wide default runtime policy (hot-reloadable with CAS version).
type GlobalPolicy struct {
	Version                            int             `json:"version" yaml:"-"`
	Enabled                            bool            `json:"enabled" yaml:"enabled"`
	DryRun                             bool            `json:"dry_run" yaml:"dry_run"`
	EnrollmentMode                     string          `json:"enrollment_mode" yaml:"enrollment_mode"`
	MergeMethod                        string          `json:"merge_method" yaml:"merge_method"`
	UpdateStyle                        string          `json:"update_style" yaml:"update_style"`
	DeleteBranchAfterMerge             string          `json:"delete_branch_after_merge" yaml:"delete_branch_after_merge"`
	RequiredChecksMode                 string          `json:"required_checks_mode" yaml:"required_checks_mode"`
	ExplicitRequiredChecks             []string        `json:"explicit_required_checks" yaml:"explicit_required_checks"`
	OnActivePush                       string          `json:"on_active_push" yaml:"on_active_push"`
	MaxActivePushRetries               int             `json:"max_active_push_retries" yaml:"max_active_push_retries"`
	CIAppearTimeoutSec                 int             `json:"ci_appear_timeout_sec" yaml:"ci_appear_timeout_sec"`
	CITimeoutMin                       int             `json:"ci_timeout_min" yaml:"ci_timeout_min"`
	CIQueueWaitTimeoutMin              int             `json:"ci_queue_wait_timeout_min" yaml:"ci_queue_wait_timeout_min"`
	CIEarlyFailFast                    bool            `json:"ci_early_fail_fast" yaml:"ci_early_fail_fast"`
	CIFlakyRetryMax                    int             `json:"ci_flaky_retry_max" yaml:"ci_flaky_retry_max"`
	CIFlakyRetryMaxFailedJobs          int             `json:"ci_flaky_retry_max_failed_jobs" yaml:"ci_flaky_retry_max_failed_jobs"`
	CIFlakyRetryJobPatterns            []string        `json:"ci_flaky_retry_job_patterns" yaml:"ci_flaky_retry_job_patterns"`
	ReconcileActiveSec                 int             `json:"reconcile_active_sec" yaml:"reconcile_active_sec"`
	ReconcileIdleSec                   int             `json:"reconcile_idle_sec" yaml:"reconcile_idle_sec"`
	CancelSupersededMainCI             bool            `json:"cancel_superseded_main_ci" yaml:"cancel_superseded_main_ci"`
	CancelQueuedPRCI                   bool            `json:"cancel_queued_pr_ci" yaml:"cancel_queued_pr_ci"`
	PRStatusCommentEnabled             bool            `json:"pr_status_comment_enabled" yaml:"pr_status_comment_enabled"`
	PRCommandsEnabled                  bool            `json:"pr_commands_enabled" yaml:"pr_commands_enabled"`
	RequireApprovalsBeforeEnqueue      bool            `json:"require_approvals_before_enqueue" yaml:"require_approvals_before_enqueue" toml:"require_approvals_before_enqueue"`
	AutoReadySkipFailedCI              bool            `json:"auto_ready_skip_failed_ci" yaml:"auto_ready_skip_failed_ci"`
	PreemptOnUrgent                    bool            `json:"preempt_on_urgent" yaml:"preempt_on_urgent" toml:"preempt_on_urgent"`
	FreezeWindows                      []FreezeWindow  `json:"freeze_windows,omitempty" yaml:"freeze_windows,omitempty" toml:"freeze_windows,omitempty"`
	SupersededMainWorkflow             []string        `json:"superseded_main_workflows" yaml:"superseded_main_workflows"`
	BatchEnabled                       bool            `json:"batch_enabled" yaml:"batch_enabled"`
	BatchMaxSize                       int             `json:"batch_max_size" yaml:"batch_max_size"`
	BatchMinWaitSec                    int             `json:"batch_min_wait_sec" yaml:"batch_min_wait_sec"`
	BatchFallbackStrategy              string          `json:"batch_fallback_strategy" yaml:"batch_fallback_strategy"`
	BatchCommitStyle                   string          `json:"batch_commit_style" yaml:"batch_commit_style"`
	SpeculativeDepth                   int             `json:"speculative_depth" yaml:"speculative_depth"`
	RunnerBackpressureEnabled          bool            `json:"runner_backpressure_enabled" yaml:"runner_backpressure_enabled"`
	RunnerBackpressureWaitingThreshold int             `json:"runner_backpressure_waiting_threshold" yaml:"runner_backpressure_waiting_threshold"`
	Naming                             NamingTemplates `json:"naming,omitempty" yaml:"naming,omitempty"`
	Labels                             LabelConfig     `json:"labels" yaml:"labels"`
	HoldLabels                         []string        `json:"hold_labels" yaml:"hold_labels"`
	PriorityWeights                    map[string]int  `json:"priority_weights" yaml:"priority_weights"`
	AuthorPriorityWeights              map[string]int  `json:"author_priority_weights" yaml:"author_priority_weights"`
	BotAuthors                         []string        `json:"bot_authors" yaml:"bot_authors"`
	RepoAllowlist                      []string        `json:"repo_allowlist" yaml:"repo_allowlist"`
	RepoDenylist                       []string        `json:"repo_denylist" yaml:"repo_denylist"`
	UpdatedAt                          time.Time       `json:"updated_at,omitempty" yaml:"-"`
}

// RunnerPool groups repositories sharing CI runner capacity under a dynamic max_active quota.
type RunnerPool struct {
	Name         string    `json:"name" yaml:"name"`
	MaxActive    int       `json:"max_active" yaml:"max_active"`
	RepoPatterns []string  `json:"repo_patterns" yaml:"repo_patterns"`
	Enabled      bool      `json:"enabled" yaml:"enabled"`
	UpdatedAt    time.Time `json:"updated_at,omitempty" yaml:"-"`
}

// RepoOverride stores per-repository overrides (nil/empty fields inherit from lower layers).
type RepoOverride struct {
	RepoFullName                       string          `json:"repo_full_name" yaml:"repo_full_name" toml:"-"`
	Paused                             bool            `json:"paused" yaml:"paused" toml:"paused"`
	PausedOverride                     *bool           `json:"paused_override,omitempty" yaml:"paused_override,omitempty" toml:"-"`
	DryRun                             *bool           `json:"dry_run,omitempty" yaml:"dry_run,omitempty" toml:"dry_run"`
	EnrollmentMode                     string          `json:"enrollment_mode,omitempty" yaml:"enrollment_mode,omitempty" toml:"enrollment_mode"`
	MergeMethod                        string          `json:"merge_method,omitempty" yaml:"merge_method,omitempty" toml:"merge_method"`
	UpdateStyle                        string          `json:"update_style,omitempty" yaml:"update_style,omitempty" toml:"update_style"`
	DeleteBranchAfterMerge             string          `json:"delete_branch_after_merge,omitempty" yaml:"delete_branch_after_merge,omitempty" toml:"delete_branch_after_merge"`
	RequiredChecksMode                 string          `json:"required_checks_mode,omitempty" yaml:"required_checks_mode,omitempty" toml:"required_checks_mode"`
	ExplicitRequiredChecks             []string        `json:"explicit_required_checks,omitempty" yaml:"explicit_required_checks,omitempty" toml:"explicit_required_checks"`
	OnActivePush                       string          `json:"on_active_push,omitempty" yaml:"on_active_push,omitempty" toml:"on_active_push"`
	CITimeoutMin                       *int            `json:"ci_timeout_min,omitempty" yaml:"ci_timeout_min,omitempty" toml:"ci_timeout_min"`
	CIQueueWaitTimeoutMin              *int            `json:"ci_queue_wait_timeout_min,omitempty" yaml:"ci_queue_wait_timeout_min,omitempty" toml:"ci_queue_wait_timeout_min"`
	CIEarlyFailFast                    *bool           `json:"ci_early_fail_fast,omitempty" yaml:"ci_early_fail_fast,omitempty" toml:"ci_early_fail_fast"`
	CIFlakyRetryMax                    *int            `json:"ci_flaky_retry_max,omitempty" yaml:"ci_flaky_retry_max,omitempty" toml:"ci_flaky_retry_max"`
	CIFlakyRetryMaxFailedJobs          *int            `json:"ci_flaky_retry_max_failed_jobs,omitempty" yaml:"ci_flaky_retry_max_failed_jobs,omitempty" toml:"ci_flaky_retry_max_failed_jobs"`
	CIFlakyRetryJobPatterns            []string        `json:"ci_flaky_retry_job_patterns,omitempty" yaml:"ci_flaky_retry_job_patterns,omitempty" toml:"ci_flaky_retry_job_patterns"`
	CancelSupersededMainCI             *bool           `json:"cancel_superseded_main_ci,omitempty" yaml:"cancel_superseded_main_ci,omitempty" toml:"cancel_superseded_main_ci"`
	CancelQueuedPRCI                   *bool           `json:"cancel_queued_pr_ci,omitempty" yaml:"cancel_queued_pr_ci,omitempty" toml:"cancel_queued_pr_ci"`
	PRStatusCommentEnabled             *bool           `json:"pr_status_comment_enabled,omitempty" yaml:"pr_status_comment_enabled,omitempty" toml:"pr_status_comment_enabled"`
	PRCommandsEnabled                  *bool           `json:"pr_commands_enabled,omitempty" yaml:"pr_commands_enabled,omitempty" toml:"pr_commands_enabled"`
	RequireApprovalsBeforeEnqueue      *bool           `json:"require_approvals_before_enqueue,omitempty" yaml:"require_approvals_before_enqueue,omitempty" toml:"require_approvals_before_enqueue"`
	AutoReadySkipFailedCI              *bool           `json:"auto_ready_skip_failed_ci,omitempty" yaml:"auto_ready_skip_failed_ci,omitempty" toml:"auto_ready_skip_failed_ci"`
	PreemptOnUrgent                    *bool           `json:"preempt_on_urgent,omitempty" yaml:"preempt_on_urgent,omitempty" toml:"preempt_on_urgent"`
	FreezeWindows                      []FreezeWindow  `json:"freeze_windows,omitempty" yaml:"freeze_windows,omitempty" toml:"freeze_windows,omitempty"`
	Lanes                              []QueueLane     `json:"lanes,omitempty" yaml:"lanes,omitempty" toml:"lanes,omitempty"`
	AuthorPriorityWeights              map[string]int  `json:"author_priority_weights,omitempty" yaml:"author_priority_weights,omitempty" toml:"author_priority_weights"`
	BotAuthors                         []string        `json:"bot_authors,omitempty" yaml:"bot_authors,omitempty" toml:"bot_authors"`
	SupersededMainWorkflow             []string        `json:"superseded_main_workflows,omitempty" yaml:"superseded_main_workflows,omitempty" toml:"superseded_main_workflows"`
	BatchEnabled                       *bool           `json:"batch_enabled,omitempty" yaml:"batch_enabled,omitempty" toml:"batch_enabled"`
	BatchMaxSize                       *int            `json:"batch_max_size,omitempty" yaml:"batch_max_size,omitempty" toml:"batch_max_size"`
	BatchMinWaitSec                    *int            `json:"batch_min_wait_sec,omitempty" yaml:"batch_min_wait_sec,omitempty" toml:"batch_min_wait_sec"`
	BatchFallbackStrategy              string          `json:"batch_fallback_strategy,omitempty" yaml:"batch_fallback_strategy,omitempty" toml:"batch_fallback_strategy"`
	BatchCommitStyle                   string          `json:"batch_commit_style,omitempty" yaml:"batch_commit_style,omitempty" toml:"batch_commit_style"`
	SpeculativeDepth                   *int            `json:"speculative_depth,omitempty" yaml:"speculative_depth,omitempty" toml:"speculative_depth"`
	RunnerBackpressureEnabled          *bool           `json:"runner_backpressure_enabled,omitempty" yaml:"runner_backpressure_enabled,omitempty" toml:"runner_backpressure_enabled"`
	RunnerBackpressureWaitingThreshold *int            `json:"runner_backpressure_waiting_threshold,omitempty" yaml:"runner_backpressure_waiting_threshold,omitempty" toml:"runner_backpressure_waiting_threshold"`
	Naming                             NamingTemplates `json:"naming,omitempty" yaml:"naming,omitempty" toml:"naming"`
	UpdatedAt                          time.Time       `json:"updated_at,omitempty" yaml:"-" toml:"-"`
}

// EffectivePolicy is the resolved policy for a specific repository after 3-layer merge.
type EffectivePolicy struct {
	GlobalPolicy
	Paused   bool
	PoolName string
	Lanes    []QueueLane
}

// DefaultGlobalPolicy returns safe, personal-runner-friendly defaults.
func DefaultGlobalPolicy() GlobalPolicy {
	return GlobalPolicy{
		Version:                            1,
		Enabled:                            true,
		DryRun:                             true,
		EnrollmentMode:                     "label",
		MergeMethod:                        "auto",
		UpdateStyle:                        "merge",
		DeleteBranchAfterMerge:             "repo_default",
		RequiredChecksMode:                 "branch_protection",
		ExplicitRequiredChecks:             []string{},
		OnActivePush:                       "reverify",
		MaxActivePushRetries:               2,
		CIAppearTimeoutSec:                 120,
		CITimeoutMin:                       40,
		CIQueueWaitTimeoutMin:              0,
		CIEarlyFailFast:                    false,
		CIFlakyRetryMax:                    0,
		CIFlakyRetryMaxFailedJobs:          2,
		CIFlakyRetryJobPatterns:            []string{},
		ReconcileActiveSec:                 15,
		ReconcileIdleSec:                   180,
		CancelSupersededMainCI:             true,
		CancelQueuedPRCI:                   false,
		PRCommandsEnabled:                  true,
		AutoReadySkipFailedCI:              false,
		SupersededMainWorkflow:             []string{"ci.yml", "ci.yaml"},
		BatchEnabled:                       false,
		BatchMaxSize:                       3,
		BatchMinWaitSec:                    15,
		BatchFallbackStrategy:              "bisect",
		BatchCommitStyle:                   "merge",
		SpeculativeDepth:                   1,
		RunnerBackpressureEnabled:          false,
		RunnerBackpressureWaitingThreshold: 4,
		Labels: LabelConfig{
			Queue:  "merge-queue",
			Failed: "merge-queue:failed",
			Paused: "merge-queue:paused",
		},
		HoldLabels: []string{"do-not-merge", "wip", "hold"},
		PriorityWeights: map[string]int{
			"priority/urgent": 0,
			"priority/high":   10,
			"ci":              20,
			"chore/infra":     20,
			"priority/low":    80,
		},
		AuthorPriorityWeights: map[string]int{},
		BotAuthors:            []string{},
		RepoAllowlist:         []string{"*"},
		RepoDenylist:          []string{},
	}
}

// Validate validates a GlobalPolicy against strict domain invariants.
func (p GlobalPolicy) Validate() error {
	if err := validatePolicyModes(
		p.EnrollmentMode,
		p.MergeMethod,
		p.UpdateStyle,
		p.DeleteBranchAfterMerge,
		p.RequiredChecksMode,
		p.OnActivePush,
		false,
	); err != nil {
		return err
	}
	if err := validateGlobalPolicyBounds(p); err != nil {
		return err
	}
	if err := validateBatchFallbackStrategy(p.BatchFallbackStrategy, true); err != nil {
		return err
	}
	if err := validateBatchCommitStyle(p.BatchCommitStyle, true); err != nil {
		return err
	}
	if err := validateSpeculativeDepth(p.SpeculativeDepth); err != nil {
		return err
	}
	return ValidateNamingTemplates(p.Naming)
}

// Validate validates a RunnerPool.
func (p RunnerPool) Validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%w: pool name is required", ErrInvalidPolicy)
	}
	if p.MaxActive < 1 || p.MaxActive > 100 {
		return fmt.Errorf("%w: pool max_active must be in 1..100", ErrInvalidPolicy)
	}
	return nil
}

// Validate validates a RepoOverride.
func (o RepoOverride) Validate() error {
	if err := validatePolicyModes(
		o.EnrollmentMode,
		o.MergeMethod,
		o.UpdateStyle,
		o.DeleteBranchAfterMerge,
		o.RequiredChecksMode,
		o.OnActivePush,
		true,
	); err != nil {
		return err
	}
	if err := validateRepoOverrideBounds(o); err != nil {
		return err
	}
	if err := validateBatchFallbackStrategy(o.BatchFallbackStrategy, true); err != nil {
		return err
	}
	if err := validateBatchCommitStyle(o.BatchCommitStyle, true); err != nil {
		return err
	}
	return ValidateNamingTemplates(o.Naming)
}

// ApplyOverride layers a RepoOverride onto an EffectivePolicy.
func (e EffectivePolicy) ApplyOverride(o *RepoOverride) EffectivePolicy {
	if o == nil {
		return e
	}
	e.applyCoreOverride(o)
	e.applyBatchAndNamingOverride(o)
	return e
}

func (e *EffectivePolicy) applyCoreOverride(o *RepoOverride) {
	if o.PausedOverride != nil {
		e.Paused = *o.PausedOverride
	} else if o.Paused {
		e.Paused = true
	}
	overridePtr(&e.DryRun, o.DryRun)
	overrideString(&e.EnrollmentMode, o.EnrollmentMode)
	overrideString(&e.MergeMethod, o.MergeMethod)
	overrideString(&e.UpdateStyle, o.UpdateStyle)
	overrideString(&e.DeleteBranchAfterMerge, o.DeleteBranchAfterMerge)
	overrideString(&e.RequiredChecksMode, o.RequiredChecksMode)
	if len(o.ExplicitRequiredChecks) > 0 {
		e.ExplicitRequiredChecks = append([]string(nil), o.ExplicitRequiredChecks...)
	}
	overrideString(&e.OnActivePush, o.OnActivePush)
	overridePtr(&e.CITimeoutMin, o.CITimeoutMin)
	overridePtr(&e.CIQueueWaitTimeoutMin, o.CIQueueWaitTimeoutMin)
	overridePtr(&e.CIEarlyFailFast, o.CIEarlyFailFast)
	overridePtr(&e.CIFlakyRetryMax, o.CIFlakyRetryMax)
	overridePtr(&e.CIFlakyRetryMaxFailedJobs, o.CIFlakyRetryMaxFailedJobs)
	if len(o.CIFlakyRetryJobPatterns) > 0 {
		e.CIFlakyRetryJobPatterns = append([]string(nil), o.CIFlakyRetryJobPatterns...)
	}
	overridePtr(&e.CancelSupersededMainCI, o.CancelSupersededMainCI)
	overridePtr(&e.CancelQueuedPRCI, o.CancelQueuedPRCI)
	overridePtr(&e.PRStatusCommentEnabled, o.PRStatusCommentEnabled)
	overridePtr(&e.PRCommandsEnabled, o.PRCommandsEnabled)
	overridePtr(&e.RequireApprovalsBeforeEnqueue, o.RequireApprovalsBeforeEnqueue)
	overridePtr(&e.AutoReadySkipFailedCI, o.AutoReadySkipFailedCI)
	overridePtr(&e.PreemptOnUrgent, o.PreemptOnUrgent)
	if len(o.FreezeWindows) > 0 {
		e.FreezeWindows = cloneFreezeWindows(o.FreezeWindows)
	}
	if len(o.Lanes) > 0 {
		e.Lanes = CloneQueueLanes(o.Lanes)
	}
	if len(o.AuthorPriorityWeights) > 0 {
		e.AuthorPriorityWeights = cloneIntMap(o.AuthorPriorityWeights)
	}
	if len(o.BotAuthors) > 0 {
		e.BotAuthors = append([]string(nil), o.BotAuthors...)
	}
	if len(o.SupersededMainWorkflow) > 0 {
		e.SupersededMainWorkflow = append([]string(nil), o.SupersededMainWorkflow...)
	}
}

func (e *EffectivePolicy) applyBatchAndNamingOverride(o *RepoOverride) {
	overridePtr(&e.BatchEnabled, o.BatchEnabled)
	overridePtr(&e.BatchMaxSize, o.BatchMaxSize)
	overridePtr(&e.BatchMinWaitSec, o.BatchMinWaitSec)
	overrideString(&e.BatchFallbackStrategy, o.BatchFallbackStrategy)
	overrideString(&e.BatchCommitStyle, o.BatchCommitStyle)
	overridePtr(&e.SpeculativeDepth, o.SpeculativeDepth)
	overridePtr(&e.RunnerBackpressureEnabled, o.RunnerBackpressureEnabled)
	overridePtr(&e.RunnerBackpressureWaitingThreshold, o.RunnerBackpressureWaitingThreshold)
	if !o.Naming.IsZero() {
		e.Naming = e.Naming.Overlay(o.Naming)
	}
}

func overrideString(dst *string, val string) {
	if val != "" {
		*dst = val
	}
}

func overridePtr[T any](dst *T, val *T) {
	if val != nil {
		*dst = *val
	}
}

// MatchRepoPattern checks if repoFullName ("owner/repo") matches a glob pattern (case-insensitive).
func MatchRepoPattern(pattern, repoFullName string) bool {
	p := strings.ToLower(strings.TrimSpace(pattern))
	r := strings.ToLower(strings.TrimSpace(repoFullName))
	if p == "" {
		return false
	}
	if p == "*" || p == "*/*" {
		return true
	}
	ok, err := path.Match(p, r)
	return err == nil && ok
}

// IsRepoAllowed returns true if repoFullName matches RepoAllowlist and not RepoDenylist.
func (p GlobalPolicy) IsRepoAllowed(repoFullName string) bool {
	for _, deny := range p.RepoDenylist {
		if MatchRepoPattern(deny, repoFullName) {
			return false
		}
	}
	if len(p.RepoAllowlist) == 0 {
		return true
	}
	for _, allow := range p.RepoAllowlist {
		if MatchRepoPattern(allow, repoFullName) {
			return true
		}
	}
	return false
}

// ResolvePriority returns the lowest priority weight among labels attached to a PR.
func (p GlobalPolicy) ResolvePriority(labels []string) (int, string) {
	bestWeight := DefaultPriorityWeight
	bestLabel := ""
	for _, lbl := range labels {
		if w, ok := p.PriorityWeights[lbl]; ok {
			if bestLabel == "" || w < bestWeight {
				bestWeight = w
				bestLabel = lbl
			}
		}
	}
	return bestWeight, bestLabel
}

// EffectiveCIFlakyRetryMaxFailedJobs returns the normalized maximum failed job count
// eligible for automatic flaky rerun (default 2, range 1..5).
func (p GlobalPolicy) EffectiveCIFlakyRetryMaxFailedJobs() int {
	if p.CIFlakyRetryMaxFailedJobs < 1 || p.CIFlakyRetryMaxFailedJobs > 5 {
		return 2
	}
	return p.CIFlakyRetryMaxFailedJobs
}

// EffectiveRunnerBackpressureWaitingThreshold returns the normalized queued-job threshold
// for adaptive runner backpressure (default 4, range 1..200).
func (p GlobalPolicy) EffectiveRunnerBackpressureWaitingThreshold() int {
	if p.RunnerBackpressureWaitingThreshold < 1 || p.RunnerBackpressureWaitingThreshold > 200 {
		return 4
	}
	return p.RunnerBackpressureWaitingThreshold
}

// EffectiveEnrollmentMode returns the normalized enrollment mode ("label" or "auto_ready").
func (p GlobalPolicy) EffectiveEnrollmentMode() string {
	if strings.TrimSpace(p.EnrollmentMode) == "" {
		return "label"
	}
	return p.EnrollmentMode
}

// EffectiveNaming returns the effective template string for a naming slot.
func (p GlobalPolicy) EffectiveNaming(slot NamingSlot) string {
	if v := p.Naming.Get(slot); v != nil {
		return *v
	}
	return DefaultNamingTemplate(slot)
}

// HasHoldLabel reports whether any PR label matches a configured hold label or the paused label.
func (p GlobalPolicy) HasHoldLabel(prLabels []string) (string, bool) {
	for _, lbl := range prLabels {
		if p.Labels.Paused != "" && strings.EqualFold(lbl, p.Labels.Paused) {
			return lbl, true
		}
		for _, hold := range p.HoldLabels {
			if strings.TrimSpace(hold) != "" && strings.EqualFold(lbl, hold) {
				return lbl, true
			}
		}
	}
	return "", false
}
