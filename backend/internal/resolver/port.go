// Package resolver defines the pluggable merge conflict resolution port.
package resolver

import "context"

// Request describes a merge conflict encountered on an active head PR.
type Request struct {
	RepoFullName string
	PRNumber     int
	BaseBranch   string
	HeadBranch   string
	BaseSHA      string
	HeadSHA      string
}

// Result reports the outcome of an automated conflict resolution attempt.
type Result struct {
	Resolved  bool
	NewHead   string
	Summary   string
	SkippedBy string
}

// ConflictResolver is the Phase 2 extension port for pluggable conflict resolution
// (e.g., an isolated git worktree + AI CLI worker).
type ConflictResolver interface {
	Name() string
	CanResolve(ctx context.Context, req Request) (bool, string)
	Resolve(ctx context.Context, req Request) (Result, error)
}

// NoopResolver disables automated conflict resolution (MVP default).
type NoopResolver struct{}

// Name returns the identifier for the no-op resolver.
func (NoopResolver) Name() string { return "noop" }

// CanResolve always reports that automated conflict resolution is disabled.
func (NoopResolver) CanResolve(_ context.Context, _ Request) (bool, string) {
	return false, "automated conflict resolution is disabled"
}

// Resolve always returns an unresolved result without modifying the PR.
func (NoopResolver) Resolve(_ context.Context, _ Request) (Result, error) {
	return Result{Resolved: false, SkippedBy: "noop"}, nil
}
