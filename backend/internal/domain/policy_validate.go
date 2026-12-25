package domain

import (
	"fmt"
	"path"
	"strings"
)

func validatePolicyModes(enrollmentMode, mergeMethod, updateStyle, deleteBranch, requiredChecksMode, onActivePush string, allowEmpty bool) error {
	checks := []func() error{
		func() error { return validateEnrollmentMode(enrollmentMode, allowEmpty) },
		func() error { return validateMergeMethod(mergeMethod, allowEmpty) },
		func() error { return validateUpdateStyle(updateStyle, allowEmpty) },
		func() error { return validateDeleteBranch(deleteBranch, allowEmpty) },
		func() error { return validateRequiredChecksMode(requiredChecksMode, allowEmpty) },
		func() error { return validateOnActivePush(onActivePush, allowEmpty) },
	}
	for _, fn := range checks {
		if err := fn(); err != nil {
			return err
		}
	}
	return nil
}

func validateIntRange(name string, val, minVal, maxVal int) error {
	if val < minVal || val > maxVal {
		return fmt.Errorf("%w: %s must be in %d..%d", ErrInvalidPolicy, name, minVal, maxVal)
	}
	return nil
}

func validateGlobalPolicyBounds(p GlobalPolicy) error {
	bounds := []struct {
		name            string
		val, minV, maxV int
	}{
		{"max_active_push_retries", p.MaxActivePushRetries, 0, 20},
		{"ci_appear_timeout_sec", p.CIAppearTimeoutSec, 10, 1800},
		{"ci_timeout_min", p.CITimeoutMin, 1, 360},
		{"ci_queue_wait_timeout_min", p.CIQueueWaitTimeoutMin, 0, 1440},
		{"ci_flaky_retry_max", p.CIFlakyRetryMax, 0, 3},
		{"reconcile_active_sec", p.ReconcileActiveSec, 3, 300},
		{"reconcile_idle_sec", p.ReconcileIdleSec, 15, 3600},
		{"batch_min_wait_sec", p.BatchMinWaitSec, 0, 300},
	}
	for _, b := range bounds {
		if err := validateIntRange(b.name, b.val, b.minV, b.maxV); err != nil {
			return err
		}
	}
	if p.CIFlakyRetryMaxFailedJobs != 0 {
		if err := validateIntRange("ci_flaky_retry_max_failed_jobs", p.CIFlakyRetryMaxFailedJobs, 1, 5); err != nil {
			return err
		}
	}
	if err := validateJobPatterns("ci_flaky_retry_job_patterns", p.CIFlakyRetryJobPatterns); err != nil {
		return err
	}
	if p.BatchMaxSize != 0 {
		if err := validateIntRange("batch_max_size", p.BatchMaxSize, 2, 10); err != nil {
			return err
		}
	}
	if p.RunnerBackpressureWaitingThreshold != 0 {
		if err := validateIntRange("runner_backpressure_waiting_threshold", p.RunnerBackpressureWaitingThreshold, 1, 200); err != nil {
			return err
		}
	}
	if err := validateAuthorPriorityWeights("author_priority_weights", p.AuthorPriorityWeights); err != nil {
		return err
	}
	if err := validateBotAuthors("bot_authors", p.BotAuthors); err != nil {
		return err
	}
	if err := ValidateFreezeWindows(p.FreezeWindows); err != nil {
		return err
	}
	if strings.TrimSpace(p.Labels.Queue) == "" || strings.TrimSpace(p.Labels.Failed) == "" {
		return fmt.Errorf("%w: labels.queue and labels.failed are required", ErrInvalidPolicy)
	}
	return nil
}

func validateRepoOverrideBounds(o RepoOverride) error {
	intChecks := []struct {
		name      string
		val       *int
		minV, max int
	}{
		{"ci_timeout_min", o.CITimeoutMin, 1, 360},
		{"ci_queue_wait_timeout_min", o.CIQueueWaitTimeoutMin, 0, 1440},
		{"ci_flaky_retry_max", o.CIFlakyRetryMax, 0, 3},
		{"ci_flaky_retry_max_failed_jobs", o.CIFlakyRetryMaxFailedJobs, 1, 5},
		{"batch_max_size", o.BatchMaxSize, 2, 10},
		{"batch_min_wait_sec", o.BatchMinWaitSec, 0, 300},
		{"runner_backpressure_waiting_threshold", o.RunnerBackpressureWaitingThreshold, 1, 200},
	}
	for _, c := range intChecks {
		if c.val != nil {
			if err := validateIntRange(c.name, *c.val, c.minV, c.max); err != nil {
				return err
			}
		}
	}
	if err := validateJobPatterns("ci_flaky_retry_job_patterns", o.CIFlakyRetryJobPatterns); err != nil {
		return err
	}
	if err := validateAuthorPriorityWeights("author_priority_weights", o.AuthorPriorityWeights); err != nil {
		return err
	}
	if err := validateBotAuthors("bot_authors", o.BotAuthors); err != nil {
		return err
	}
	if err := ValidateFreezeWindows(o.FreezeWindows); err != nil {
		return err
	}
	if err := ValidateQueueLanes(o.Lanes); err != nil {
		return err
	}
	if o.SpeculativeDepth != nil {
		return validateSpeculativeDepthPtr(*o.SpeculativeDepth)
	}
	return nil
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

func validateJobPatterns(name string, patterns []string) error {
	for _, raw := range patterns {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if _, err := path.Match(strings.ToLower(p), ""); err != nil {
			return fmt.Errorf("%w: invalid %s glob %q: %w", ErrInvalidPolicy, name, raw, err)
		}
	}
	return nil
}

func validateAuthorPriorityWeights(name string, weights map[string]int) error {
	if len(weights) > MaxPolicyAuthorEntries {
		return fmt.Errorf("%w: %s exceeds maximum %d entries", ErrInvalidPolicy, name, MaxPolicyAuthorEntries)
	}
	seen := make(map[string]struct{}, len(weights))
	for rawKey, weight := range weights {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			return fmt.Errorf("%w: %s contains an empty author key", ErrInvalidPolicy, name)
		}
		if len(key) > MaxPolicyAuthorNameLen {
			return fmt.Errorf("%w: %s author key %q exceeds %d characters", ErrInvalidPolicy, name, key, MaxPolicyAuthorNameLen)
		}
		lower := strings.ToLower(key)
		if _, dup := seen[lower]; dup {
			return fmt.Errorf("%w: %s contains duplicate case-insensitive author %q", ErrInvalidPolicy, name, key)
		}
		seen[lower] = struct{}{}
		if weight < MinAuthorPriorityWeight || weight > MaxAuthorPriorityWeight {
			return fmt.Errorf("%w: %s[%q] must be in %d..%d", ErrInvalidPolicy, name, key, MinAuthorPriorityWeight, MaxAuthorPriorityWeight)
		}
	}
	return nil
}

func validateBotAuthors(name string, authors []string) error {
	if len(authors) > MaxPolicyAuthorEntries {
		return fmt.Errorf("%w: %s exceeds maximum %d entries", ErrInvalidPolicy, name, MaxPolicyAuthorEntries)
	}
	for _, raw := range authors {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			return fmt.Errorf("%w: %s contains an empty author entry", ErrInvalidPolicy, name)
		}
		if len(entry) > MaxPolicyAuthorNameLen {
			return fmt.Errorf("%w: %s entry %q exceeds %d characters", ErrInvalidPolicy, name, entry, MaxPolicyAuthorNameLen)
		}
	}
	return nil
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
