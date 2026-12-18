# Phase 2 Conflict Resolver Extension Contract

In MVP (`v0.1.x`), any merge conflict (`409 Conflict` / `422` from `POST /pulls/{index}/update` or confirmed `mergeable == false`) cleanly ejects the PR with a structured comment.

`backend/internal/resolver/port.go` defines the pluggable extension boundary for Phase 2 automated conflict resolution (e.g., an external worker on a dev workstation or isolated container running a bare mirror + `git worktree` + AI CLI):

```go
type ConflictResolver interface {
    Name() string
    CanResolve(ctx context.Context, req Request) (bool, string)
    Resolve(ctx context.Context, req Request) (Result, error)
}
```

## Safety Guardrails for Future Implementations

1. **Strict File & Size Allowlist**: Only attempt mechanical, deterministic conflicts (e.g., `.po` catalogs, baseline JSON files, import/registry lists) bounded by maximum conflicted files and diff lines.
2. **Mandatory Local Validation**: Verify zero conflict markers (`git diff --check`) and pass repository fast checks before pushing `[mq-auto-resolve]` commits back to the PR head branch.
3. **Full Remote CI Mandatory**: Resolved PRs always return to `WAITING_CI` and must pass all required Gitea CI checks. Maximum 1 automated attempt per PR cycle.
