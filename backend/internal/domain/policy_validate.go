package domain

import (
	"fmt"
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
		{"reconcile_active_sec", p.ReconcileActiveSec, 3, 300},
		{"reconcile_idle_sec", p.ReconcileIdleSec, 15, 3600},
		{"batch_min_wait_sec", p.BatchMinWaitSec, 0, 300},
	}
	for _, b := range bounds {
		if err := validateIntRange(b.name, b.val, b.minV, b.maxV); err != nil {
			return err
		}
	}
	if p.BatchMaxSize != 0 {
		if err := validateIntRange("batch_max_size", p.BatchMaxSize, 2, 10); err != nil {
			return err
		}
	}
	if strings.TrimSpace(p.Labels.Queue) == "" || strings.TrimSpace(p.Labels.Failed) == "" {
		return fmt.Errorf("%w: labels.queue and labels.failed are required", ErrInvalidPolicy)
	}
	return nil
}

func validateRepoOverrideBounds(o RepoOverride) error {
	if o.CITimeoutMin != nil {
		if err := validateIntRange("ci_timeout_min", *o.CITimeoutMin, 1, 360); err != nil {
			return err
		}
	}
	if o.BatchMaxSize != nil {
		if err := validateIntRange("batch_max_size", *o.BatchMaxSize, 2, 10); err != nil {
			return err
		}
	}
	if o.BatchMinWaitSec != nil {
		if err := validateIntRange("batch_min_wait_sec", *o.BatchMinWaitSec, 0, 300); err != nil {
			return err
		}
	}
	if o.SpeculativeDepth != nil {
		if err := validateSpeculativeDepthPtr(*o.SpeculativeDepth); err != nil {
			return err
		}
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
