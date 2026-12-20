package domain

import "fmt"

// Speculative train depth limits.
const (
	MinSpeculativeDepth = 1
	MaxSpeculativeDepth = 4
)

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

// EffectiveSpeculativeDepth returns the normalized speculative train depth (default 1, range 1..4).
func (p GlobalPolicy) EffectiveSpeculativeDepth() int {
	if p.SpeculativeDepth < MinSpeculativeDepth {
		return MinSpeculativeDepth
	}
	if p.SpeculativeDepth > MaxSpeculativeDepth {
		return MaxSpeculativeDepth
	}
	return p.SpeculativeDepth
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

func validateSpeculativeDepth(v int) error {
	if v != 0 && (v < MinSpeculativeDepth || v > MaxSpeculativeDepth) {
		return fmt.Errorf("%w: speculative_depth must be in %d..%d", ErrInvalidPolicy, MinSpeculativeDepth, MaxSpeculativeDepth)
	}
	return nil
}

func validateSpeculativeDepthPtr(v int) error {
	if v < MinSpeculativeDepth || v > MaxSpeculativeDepth {
		return fmt.Errorf("%w: speculative_depth must be in %d..%d", ErrInvalidPolicy, MinSpeculativeDepth, MaxSpeculativeDepth)
	}
	return nil
}
