## Summary / 变更摘要

<!-- Briefly explain what this PR changes and why. / 简要说明本次 PR 的改动内容与动机。 -->

## Linked Issue / 关联 Issue

<!-- e.g. Closes #123 / 例如：Closes #123 -->

## Key Changes / 主要改动

- 

## Verification Evidence / 验证证据

- [ ] `just check` (`go vet`, `go test -race`, `tsc -b`, `vitest`, `vite build`)
- [ ] `cd backend && golangci-lint run ./...` (`0 issues`)
- [ ] `just check-api-generated` (if `openapi/openapi.yaml` changed)
- [ ] Visual / runtime verification notes (if UI or deployment behavior changed)

## Checklist / 提交检查清单

- [ ] Target branch is `main` via a dedicated `<type>/<topic-or-scope>` branch (never direct push to `main`)
- [ ] Commit messages follow Conventional Commits release semantics (`feat` / `fix` / `perf` / `refactor` / `docs` / `test` / `chore` / `ci`)
- [ ] `backend/internal/webui/dist/index.html` placeholder is clean (no Vite hashed assets committed)
- [ ] Affected docs (`docs/**`, `AGENTS.md`, `README*.md`) are updated in the same PR
- [ ] No secrets, tokens, or private downstream repository names are exposed
