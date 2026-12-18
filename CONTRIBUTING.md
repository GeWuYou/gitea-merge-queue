# Contributing to gitea-merge-queue

Thank you for contributing!

## Local Setup

Prerequisites:
- Go 1.26+
- Bun 1.3+
- Just (optional, wraps standard commands)
- Docker (for container image verification)

```bash
just setup
just check
```

## Engineering Guidelines

1. Keep domain packages (`internal/domain`, `internal/scheduler`, `internal/policy`) free of Gin or SQL driver imports.
2. Update `openapi/openapi.yaml` first when changing HTTP endpoints, then run `just generate-api`.
3. Add or update unit/integration tests for every state machine transition or Gitea API edge case.
4. Keep commits scoped and follow Conventional Commits (`feat`, `fix`, `refactor`, `docs`, `ci`, `chore`).
