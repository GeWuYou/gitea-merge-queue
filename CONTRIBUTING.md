# Contributing to gitea-merge-queue

Thank you for contributing! This repository follows a strict PR-based workflow aligned with `GFramework`.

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

## Branch, Commit & Pull Request Workflow

1. **Always use a Pull Request** — Direct pushes to `main` are blocked by the GitHub `main` Ruleset.
   - Sync `main` from `origin/main` first, then branch off `<type>/<topic-or-scope>` (e.g. `feat/queue-eta`, `fix/refresh-race`, `docs/setup-guide`).
2. **Conventional Commits** — Follow `<type>(<scope>): <summary>`:
   - `feat`: user-facing capability (`minor` bump)
   - `fix` / `perf` / `refactor`: bug fix or non-feature code improvement (`patch` bump)
   - `docs` / `test` / `chore` / `build` / `ci` / `style`: maintenance (does not trigger a release)
3. **Required CI Gate (`CI Result`)** — All PRs must be up-to-date with `main` and pass the **`CI Result`** aggregator check (`Governance & Secret Scan`, `Backend`, `Frontend`, and `Docker`).
4. **Clean Review & Auto-Delete** — Resolve all review threads before merging; merged head branches are deleted automatically.

## Engineering Guidelines

1. Keep domain packages (`internal/domain`, `internal/scheduler`, `internal/policy`) free of Gin or SQL driver imports.
2. Update `openapi/openapi.yaml` first when changing HTTP endpoints, then run `just generate-api` and verify `just check-api-generated`.
3. Add or update unit/integration tests for every state machine transition, auth/RBAC boundary, or Gitea API edge case.
4. Restore the tracked placeholder `backend/internal/webui/dist/index.html` after local `just check` / `just build-web` so hashed Vite bundles never enter Git.
5. Keep issues, PRs, commits, and documentation product-neutral and free of secrets or credentials.
