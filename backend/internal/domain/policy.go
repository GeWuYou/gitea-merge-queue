package domain

import (
	"fmt"
	"path"
	"strings"
	"time"
)

const DefaultPriorityWeight = 50

// LabelConfig configures the labels used by the merge queue.
type LabelConfig struct {
	Queue  string `json:"queue" yaml:"queue" toml:"queue"`
	Failed string `json:"failed" yaml:"failed" toml:"failed"`
	Paused string `json:"paused" yaml:"paused" toml:"paused"`
}

// GlobalPolicy holds instance-wide default runtime policy (hot-reloadable with CAS version).
type GlobalPolicy struct {
	Version                int            `json:"version" yaml:"-"`
	Enabled                bool           `json:"enabled" yaml:"enabled"`
	DryRun                 bool           `json:"dry_run" yaml:"dry_run"`
	EnrollmentMode         string         `json:"enrollment_mode" yaml:"enrollment_mode"`
	MergeMethod            string         `json:"merge_method" yaml:"merge_method"`
	UpdateStyle            string         `json:"update_style" yaml:"update_style"`
	DeleteBranchAfterMerge string         `json:"delete_branch_after_merge" yaml:"delete_branch_after_merge"`
	RequiredChecksMode     string         `json:"required_checks_mode" yaml:"required_checks_mode"`
	ExplicitRequiredChecks []string       `json:"explicit_required_checks" yaml:"explicit_required_checks"`
	OnActivePush           string         `json:"on_active_push" yaml:"on_active_push"`
	MaxActivePushRetries   int            `json:"max_active_push_retries" yaml:"max_active_push_retries"`
	CIAppearTimeoutSec     int            `json:"ci_appear_timeout_sec" yaml:"ci_appear_timeout_sec"`
	CITimeoutMin           int            `json:"ci_timeout_min" yaml:"ci_timeout_min"`
	ReconcileActiveSec     int            `json:"reconcile_active_sec" yaml:"reconcile_active_sec"`
	ReconcileIdleSec       int            `json:"reconcile_idle_sec" yaml:"reconcile_idle_sec"`
	CancelSupersededMainCI bool           `json:"cancel_superseded_main_ci" yaml:"cancel_superseded_main_ci"`
	CancelQueuedPRCI       bool           `json:"cancel_queued_pr_ci" yaml:"cancel_queued_pr_ci"`
	PRStatusCommentEnabled bool           `json:"pr_status_comment_enabled" yaml:"pr_status_comment_enabled"`
	SupersededMainWorkflow []string       `json:"superseded_main_workflows" yaml:"superseded_main_workflows"`
	BatchEnabled           bool           `json:"batch_enabled" yaml:"batch_enabled"`
	BatchMaxSize           int            `json:"batch_max_size" yaml:"batch_max_size"`
	BatchMinWaitSec        int            `json:"batch_min_wait_sec" yaml:"batch_min_wait_sec"`
	BatchFallbackStrategy  string         `json:"batch_fallback_strategy" yaml:"batch_fallback_strategy"`
	BatchCommitStyle       string         `json:"batch_commit_style" yaml:"batch_commit_style"`
	Labels                 LabelConfig    `json:"labels" yaml:"labels"`
	HoldLabels             []string       `json:"hold_labels" yaml:"hold_labels"`
	PriorityWeights        map[string]int `json:"priority_weights" yaml:"priority_weights"`
	RepoAllowlist          []string       `json:"repo_allowlist" yaml:"repo_allowlist"`
	RepoDenylist           []string       `json:"repo_denylist" yaml:"repo_denylist"`
	UpdatedAt              time.Time      `json:"updated_at,omitempty" yaml:"-"`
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
	RepoFullName           string    `json:"repo_full_name" yaml:"repo_full_name" toml:"-"`
	Paused                 bool      `json:"paused" yaml:"paused" toml:"paused"`
	DryRun                 *bool     `json:"dry_run,omitempty" yaml:"dry_run,omitempty" toml:"dry_run"`
	EnrollmentMode         string    `json:"enrollment_mode,omitempty" yaml:"enrollment_mode,omitempty" toml:"enrollment_mode"`
	MergeMethod            string    `json:"merge_method,omitempty" yaml:"merge_method,omitempty" toml:"merge_method"`
	UpdateStyle            string    `json:"update_style,omitempty" yaml:"update_style,omitempty" toml:"update_style"`
	DeleteBranchAfterMerge string    `json:"delete_branch_after_merge,omitempty" yaml:"delete_branch_after_merge,omitempty" toml:"delete_branch_after_merge"`
	RequiredChecksMode     string    `json:"required_checks_mode,omitempty" yaml:"required_checks_mode,omitempty" toml:"required_checks_mode"`
	ExplicitRequiredChecks []string  `json:"explicit_required_checks,omitempty" yaml:"explicit_required_checks,omitempty" toml:"explicit_required_checks"`
	OnActivePush           string    `json:"on_active_push,omitempty" yaml:"on_active_push,omitempty" toml:"on_active_push"`
	CITimeoutMin           *int      `json:"ci_timeout_min,omitempty" yaml:"ci_timeout_min,omitempty" toml:"ci_timeout_min"`
	CancelSupersededMainCI *bool     `json:"cancel_superseded_main_ci,omitempty" yaml:"cancel_superseded_main_ci,omitempty" toml:"cancel_superseded_main_ci"`
	CancelQueuedPRCI       *bool     `json:"cancel_queued_pr_ci,omitempty" yaml:"cancel_queued_pr_ci,omitempty" toml:"cancel_queued_pr_ci"`
	PRStatusCommentEnabled *bool     `json:"pr_status_comment_enabled,omitempty" yaml:"pr_status_comment_enabled,omitempty" toml:"pr_status_comment_enabled"`
	SupersededMainWorkflow []string  `json:"superseded_main_workflows,omitempty" yaml:"superseded_main_workflows,omitempty" toml:"superseded_main_workflows"`
	BatchEnabled           *bool     `json:"batch_enabled,omitempty" yaml:"batch_enabled,omitempty" toml:"batch_enabled"`
	BatchMaxSize           *int      `json:"batch_max_size,omitempty" yaml:"batch_max_size,omitempty" toml:"batch_max_size"`
	BatchMinWaitSec        *int      `json:"batch_min_wait_sec,omitempty" yaml:"batch_min_wait_sec,omitempty" toml:"batch_min_wait_sec"`
	BatchFallbackStrategy  string    `json:"batch_fallback_strategy,omitempty" yaml:"batch_fallback_strategy,omitempty" toml:"batch_fallback_strategy"`
	BatchCommitStyle       string    `json:"batch_commit_style,omitempty" yaml:"batch_commit_style,omitempty" toml:"batch_commit_style"`
	UpdatedAt              time.Time `json:"updated_at,omitempty" yaml:"-" toml:"-"`
}

// EffectivePolicy is the resolved policy for a specific repository after 3-layer merge.
type EffectivePolicy struct {
	GlobalPolicy
	Paused   bool
	PoolName string
}

// DefaultGlobalPolicy returns safe, personal-runner-friendly defaults.
func DefaultGlobalPolicy() GlobalPolicy {
	return GlobalPolicy{
		Version:                1,
		Enabled:                true,
		DryRun:                 true,
		EnrollmentMode:         "label",
		MergeMethod:            "auto",
		UpdateStyle:            "merge",
		DeleteBranchAfterMerge: "repo_default",
		RequiredChecksMode:     "branch_protection",
		ExplicitRequiredChecks: []string{},
		OnActivePush:           "reverify",
		MaxActivePushRetries:   2,
		CIAppearTimeoutSec:     120,
		CITimeoutMin:           40,
		ReconcileActiveSec:     15,
		ReconcileIdleSec:       180,
		CancelSupersededMainCI: true,
		CancelQueuedPRCI:       false,
		SupersededMainWorkflow: []string{"ci.yml", "ci.yaml"},
		BatchEnabled:           false,
		BatchMaxSize:           3,
		BatchMinWaitSec:        15,
		BatchFallbackStrategy:  "bisect",
		BatchCommitStyle:       "merge",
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
		RepoAllowlist: []string{"*"},
		RepoDenylist:  []string{},
	}
}

// Validate validates a GlobalPolicy against strict domain invariants.
func (p GlobalPolicy) Validate() error {
	if err := validateEnrollmentMode(p.EnrollmentMode, false); err != nil {
		return err
	}
	if err := validateMergeMethod(p.MergeMethod, false); err != nil {
		return err
	}
	if err := validateUpdateStyle(p.UpdateStyle, false); err != nil {
		return err
	}
	if err := validateDeleteBranch(p.DeleteBranchAfterMerge, false); err != nil {
		return err
	}
	if err := validateRequiredChecksMode(p.RequiredChecksMode, false); err != nil {
		return err
	}
	if err := validateOnActivePush(p.OnActivePush, false); err != nil {
		return err
	}
	if p.MaxActivePushRetries < 0 || p.MaxActivePushRetries > 20 {
		return fmt.Errorf("%w: max_active_push_retries must be in 0..20", ErrInvalidPolicy)
	}
	if p.CIAppearTimeoutSec < 10 || p.CIAppearTimeoutSec > 1800 {
		return fmt.Errorf("%w: ci_appear_timeout_sec must be in 10..1800", ErrInvalidPolicy)
	}
	if p.CITimeoutMin < 1 || p.CITimeoutMin > 360 {
		return fmt.Errorf("%w: ci_timeout_min must be in 1..360", ErrInvalidPolicy)
	}
	if p.ReconcileActiveSec < 3 || p.ReconcileActiveSec > 300 {
		return fmt.Errorf("%w: reconcile_active_sec must be in 3..300", ErrInvalidPolicy)
	}
	if p.ReconcileIdleSec < 15 || p.ReconcileIdleSec > 3600 {
		return fmt.Errorf("%w: reconcile_idle_sec must be in 15..3600", ErrInvalidPolicy)
	}
	if p.BatchMaxSize != 0 && (p.BatchMaxSize < 2 || p.BatchMaxSize > 10) {
		return fmt.Errorf("%w: batch_max_size must be in 2..10", ErrInvalidPolicy)
	}
	if p.BatchMinWaitSec < 0 || p.BatchMinWaitSec > 300 {
		return fmt.Errorf("%w: batch_min_wait_sec must be in 0..300", ErrInvalidPolicy)
	}
	if err := validateBatchFallbackStrategy(p.BatchFallbackStrategy, true); err != nil {
		return err
	}
	if err := validateBatchCommitStyle(p.BatchCommitStyle, true); err != nil {
		return err
	}
	if strings.TrimSpace(p.Labels.Queue) == "" || strings.TrimSpace(p.Labels.Failed) == "" {
		return fmt.Errorf("%w: labels.queue and labels.failed are required", ErrInvalidPolicy)
	}
	return nil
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
	if err := validateEnrollmentMode(o.EnrollmentMode, true); err != nil {
		return err
	}
	if err := validateMergeMethod(o.MergeMethod, true); err != nil {
		return err
	}
	if err := validateUpdateStyle(o.UpdateStyle, true); err != nil {
		return err
	}
	if err := validateDeleteBranch(o.DeleteBranchAfterMerge, true); err != nil {
		return err
	}
	if err := validateRequiredChecksMode(o.RequiredChecksMode, true); err != nil {
		return err
	}
	if err := validateOnActivePush(o.OnActivePush, true); err != nil {
		return err
	}
	if o.CITimeoutMin != nil && (*o.CITimeoutMin < 1 || *o.CITimeoutMin > 360) {
		return fmt.Errorf("%w: ci_timeout_min must be in 1..360", ErrInvalidPolicy)
	}
	if o.BatchMaxSize != nil && (*o.BatchMaxSize < 2 || *o.BatchMaxSize > 10) {
		return fmt.Errorf("%w: batch_max_size must be in 2..10", ErrInvalidPolicy)
	}
	if o.BatchMinWaitSec != nil && (*o.BatchMinWaitSec < 0 || *o.BatchMinWaitSec > 300) {
		return fmt.Errorf("%w: batch_min_wait_sec must be in 0..300", ErrInvalidPolicy)
	}
	if err := validateBatchFallbackStrategy(o.BatchFallbackStrategy, true); err != nil {
		return err
	}
	if err := validateBatchCommitStyle(o.BatchCommitStyle, true); err != nil {
		return err
	}
	return nil
}

// ApplyOverride layers a RepoOverride onto an EffectivePolicy.
func (e EffectivePolicy) ApplyOverride(o *RepoOverride) EffectivePolicy {
	if o == nil {
		return e
	}
	if o.Paused {
		e.Paused = true
	}
	if o.DryRun != nil {
		e.DryRun = *o.DryRun
	}
	if o.EnrollmentMode != "" {
		e.EnrollmentMode = o.EnrollmentMode
	}
	if o.MergeMethod != "" {
		e.MergeMethod = o.MergeMethod
	}
	if o.UpdateStyle != "" {
		e.UpdateStyle = o.UpdateStyle
	}
	if o.DeleteBranchAfterMerge != "" {
		e.DeleteBranchAfterMerge = o.DeleteBranchAfterMerge
	}
	if o.RequiredChecksMode != "" {
		e.RequiredChecksMode = o.RequiredChecksMode
	}
	if len(o.ExplicitRequiredChecks) > 0 {
		e.ExplicitRequiredChecks = append([]string(nil), o.ExplicitRequiredChecks...)
	}
	if o.OnActivePush != "" {
		e.OnActivePush = o.OnActivePush
	}
	if o.CITimeoutMin != nil {
		e.CITimeoutMin = *o.CITimeoutMin
	}
	if o.CancelSupersededMainCI != nil {
		e.CancelSupersededMainCI = *o.CancelSupersededMainCI
	}
	if o.CancelQueuedPRCI != nil {
		e.CancelQueuedPRCI = *o.CancelQueuedPRCI
	}
	if o.PRStatusCommentEnabled != nil {
		e.PRStatusCommentEnabled = *o.PRStatusCommentEnabled
	}
	if len(o.SupersededMainWorkflow) > 0 {
		e.SupersededMainWorkflow = append([]string(nil), o.SupersededMainWorkflow...)
	}
	if o.BatchEnabled != nil {
		e.BatchEnabled = *o.BatchEnabled
	}
	if o.BatchMaxSize != nil {
		e.BatchMaxSize = *o.BatchMaxSize
	}
	if o.BatchMinWaitSec != nil {
		e.BatchMinWaitSec = *o.BatchMinWaitSec
	}
	if o.BatchFallbackStrategy != "" {
		e.BatchFallbackStrategy = o.BatchFallbackStrategy
	}
	if o.BatchCommitStyle != "" {
		e.BatchCommitStyle = o.BatchCommitStyle
	}
	return e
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

// EffectiveEnrollmentMode returns the normalized enrollment mode ("label" or "auto_ready").
func (p GlobalPolicy) EffectiveEnrollmentMode() string {
	if strings.TrimSpace(p.EnrollmentMode) == "" {
		return "label"
	}
	return p.EnrollmentMode
}

// EffectiveBatchMaxSize returns the normalized maximum batch size (default 3).
func (p GlobalPolicy) EffectiveBatchMaxSize() int {
	if p.BatchMaxSize < 2 || p.BatchMaxSize > 10 {
		return 3
	}
	return p.BatchMaxSize
}

// EffectiveBatchFallbackStrategy returns the normalized fallback strategy ("bisect" or "serial").
func (p GlobalPolicy) EffectiveBatchFallbackStrategy() string {
	if p.BatchFallbackStrategy == "serial" {
		return "serial"
	}
	return "bisect"
}

// EffectiveBatchCommitStyle returns the normalized batch commit style ("merge" or "squash").
func (p GlobalPolicy) EffectiveBatchCommitStyle() string {
	if p.BatchCommitStyle == "squash" {
		return "squash"
	}
	return "merge"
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

func validateEnrollmentMode(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "label", "auto_ready":
		return nil
	default:
		return fmt.Errorf("%w: invalid enrollment_mode %q", ErrInvalidPolicy, v)
	}
}

func validateMergeMethod(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "auto", "merge", "squash", "rebase", "rebase-merge", "fast-forward-only":
		return nil
	default:
		return fmt.Errorf("%w: invalid merge_method %q", ErrInvalidPolicy, v)
	}
}

func validateUpdateStyle(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "merge", "rebase":
		return nil
	default:
		return fmt.Errorf("%w: invalid update_style %q", ErrInvalidPolicy, v)
	}
}

func validateDeleteBranch(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "repo_default", "true", "false":
		return nil
	default:
		return fmt.Errorf("%w: invalid delete_branch_after_merge %q", ErrInvalidPolicy, v)
	}
}

func validateRequiredChecksMode(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "branch_protection", "explicit", "any_success":
		return nil
	default:
		return fmt.Errorf("%w: invalid required_checks_mode %q", ErrInvalidPolicy, v)
	}
}

func validateOnActivePush(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "reverify", "requeue_tail", "eject":
		return nil
	default:
		return fmt.Errorf("%w: invalid on_active_push %q", ErrInvalidPolicy, v)
	}
}

func validateBatchFallbackStrategy(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "bisect", "serial":
		return nil
	default:
		return fmt.Errorf("%w: invalid batch_fallback_strategy %q", ErrInvalidPolicy, v)
	}
}

func validateBatchCommitStyle(v string, allowEmpty bool) error {
	if allowEmpty && v == "" {
		return nil
	}
	switch v {
	case "merge", "squash":
		return nil
	default:
		return fmt.Errorf("%w: invalid batch_commit_style %q", ErrInvalidPolicy, v)
	}
}
