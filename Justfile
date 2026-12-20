set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

default: help

# List available recipes.
help:
    @just --list

# Download Go modules, tools, and install locked frontend workspace dependencies.
setup:
    cd backend && go mod download
    go -C backend/tools mod download
    bun install --frozen-lockfile

# Generate Go strict server/models and TypeScript API types from openapi/openapi.yaml.
generate-api:
    mkdir -p backend/internal/api/generated backend/api/generated
    cp openapi/openapi.yaml backend/api/generated/openapi.yaml
    go -C backend/tools tool oapi-codegen -config ../../openapi/oapi-codegen.yaml -o ../internal/api/generated/api.gen.go ../../openapi/openapi.yaml
    bun run generate:api

# Verify generated OpenAPI Go and TypeScript artifacts are up to date.
check-api-generated: generate-api
    git diff --exit-code -- backend/internal/api/generated/api.gen.go backend/api/generated/openapi.yaml frontend/src/api/generated/schema.d.ts

# Validate static OpenAPI contract structure and operation invariants.
check-openapi:
    cd backend && go run ./cmd/openapi-check -spec ../openapi/openapi.yaml

# Check OpenAPI breaking changes against origin/main using pinned oasdiff.
check-api-breaking base="origin/main:openapi/openapi.yaml":
    python3 checks/openapi/check_breaking.py --base "{{base}}"

# Enforce 500-line ceiling and monotonic ratchet on backend Go source files.
check-backend-size:
    python3 checks/backend/check_file_size_budget.py

# Enforce 100% AI-Native Parity between OpenAPI operations, mergerail CLI, and MCP tools.
check-ai-native-parity:
    python3 -B checks/backend/check_ai_native_parity.py

# Enforce forward-only immutable SQLite migrations and SQL sprintf injection guard.
check-sql-migrations:
    python3 checks/backend/check_sql_migrations.py

# Run Go AST SQL safety guard (SQL001/SQL002) and unit tests.
check-sql:
    cd backend && go run ./cmd/sql-check
    cd backend && go test -count=1 ./internal/sqlguard/...

# Enforce UUIDv7 identifier standard across SQLite, Go AST, OpenAPI, frontend, and E2E (ID001-ID010, ID101-ID104).
check-identifiers:
    python3 -B checks/repository/check_suite.py --group identifiers

# Scan Go backend packages for known reachable vulnerabilities via pinned govulncheck.
check-security:
    cd backend && go -C tools tool govulncheck -C .. ./...

# Verify all local Markdown link targets across tracked *.md files exist on disk.
check-doc-links:
    python3 checks/docs/check_doc_links.py

# Run unified repository governance suite (docs, registries, size budget, SQL, allowlist, unit tests).
check-governance:
    python3 -B checks/repository/check_suite.py --group governance

# Validate Docker Compose manifests (standalone + forge-sidecar, including self-update profile).
check-compose:
    python3 -B checks/repository/check_suite.py --group compose

# Preview bounded local validation checks for current or specified working-tree files.
check-local-plan *args:
    @python3 -B checks/repository/local_validation.py --plan {{args}}

# Execute bounded local validation checks for current or specified working-tree files.
check-local *args:
    python3 -B checks/repository/local_validation.py --execute {{args}}

# Configure opt-in git hooks (profile: light or standard).
install-git-hooks profile="light":
    bash scripts/install-git-hooks.sh --install --profile "{{profile}}"

# Verify configured git hooks path and executable permissions.
check-git-hooks profile="":
    #!/usr/bin/env bash
    set -euo pipefail
    if [[ -n "{{profile}}" ]]; then
      bash scripts/install-git-hooks.sh --check --profile "{{profile}}"
    else
      bash scripts/install-git-hooks.sh --check
    fi

# Run real-backend Chromium Playwright smoke & WCAG 2.2 AA accessibility suite cleanly.
check-e2e-smoke:
    #!/usr/bin/env bash
    set -euo pipefail
    tmp_dir="$(mktemp -d)"
    cleanup() {
      git checkout -- backend/internal/webui/dist/index.html
      find backend/internal/webui/dist -mindepth 1 ! -name 'index.html' ! -name '.gitkeep' -exec rm -rf {} +
      rm -rf "$tmp_dir"
    }
    trap cleanup EXIT
    (cd frontend && bun run build)
    find backend/internal/webui/dist -mindepth 1 ! -name 'index.html' ! -name '.gitkeep' -exec rm -rf {} +
    cp -r frontend/dist/. backend/internal/webui/dist/
    (cd backend && CGO_ENABLED=0 go build -o "${tmp_dir}/mergeraild" ./cmd/mergeraild)
    git checkout -- backend/internal/webui/dist/index.html
    find backend/internal/webui/dist -mindepth 1 ! -name 'index.html' ! -name '.gitkeep' -exec rm -rf {} +
    bun run e2e:typecheck
    MERGERAIL_E2E_BIN="${tmp_dir}/mergeraild" bun run test:e2e

# Run Go backend in development mode.
dev-backend:
    cd backend && go run ./cmd/mergeraild

# Run React frontend dev server (proxies /api and /webhook to :8090).
dev-web:
    cd frontend && bun run dev

# Build React frontend and sync assets into backend embedded webui directory.
build-web:
    cd frontend && bun run build
    rm -rf backend/internal/webui/dist/*
    cp -r frontend/dist/. backend/internal/webui/dist/

# Build static Go binary with embedded React SPA.
build: build-web
    mkdir -p backend/bin
    cd backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/mergeraild ./cmd/mergeraild

# Build standalone AI-native CLI & stdio MCP server binary with version metadata.
build-cli:
    mkdir -p backend/bin
    tag="$(git describe --tags --exact-match 2>/dev/null || true)"; \
    if [ -z "$tag" ]; then \
      last_tag="$(git describe --tags --abbrev=0 2>/dev/null || true)"; \
      short_sha="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"; \
      if [ -n "$last_tag" ]; then tag="${last_tag}+local.${short_sha}"; else tag="dev"; fi; \
    fi; \
    commit="$(git rev-parse HEAD 2>/dev/null || echo unknown)"; \
    built="$(date -u +%Y-%m-%dT%H:%M:%SZ)"; \
    cd backend && CGO_ENABLED=0 go build -trimpath \
      -ldflags="-s -w -X main.version=${tag} -X main.gitCommit=${commit} -X main.buildTime=${built}" \
      -o bin/mergerail ./cmd/mergerail

# Build and install the native mergerail CLI binary into dir (default: ~/.local/bin).
install-cli dir="$HOME/.local/bin": build-cli
    mkdir -p "{{dir}}"
    install -m 0755 backend/bin/mergerail "{{dir}}/mergerail"
    "{{dir}}/mergerail" version

# Run pinned golangci-lint formatting check and strict static analysis on backend.
lint-backend:
    #!/usr/bin/env bash
    set -euo pipefail
    cd backend
    bin="$(go -C tools tool -n golangci-lint)"
    diff_out="$("$bin" fmt --diff)"
    if [ -n "$diff_out" ]; then
      printf '%s\n' "$diff_out" >&2
      exit 1
    fi
    "$bin" run ./...

# Run Go unit and race tests.
test-backend:
    cd backend && go vet ./...
    cd backend && go test -race -count=1 ./...

# Run full frontend governance, lint, typecheck, unit tests, build, and bundle budget checks.
check-frontend:
    cd frontend && bun run check:all

# Full local validation gate (backend + frontend + binary build).
check: test-backend check-frontend build build-cli

# Build container image locally.
docker-build tag="mergerail:local":
    docker build -t {{tag}} .
