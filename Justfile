set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

default: help

# List available recipes.
help:
    @just --list

# Download Go modules, tools, and install locked frontend workspace dependencies.
setup:
    cd backend && go mod download
    go -C backend/tools mod download
    bun install

# Generate Go strict server/models and TypeScript API types from openapi/openapi.yaml.
generate-api:
    mkdir -p backend/internal/api/generated backend/api/generated
    cp openapi/openapi.yaml backend/api/generated/openapi.yaml
    go -C backend/tools tool oapi-codegen -config ../../openapi/oapi-codegen.yaml -o ../internal/api/generated/api.gen.go ../../openapi/openapi.yaml
    bun run generate:api

# Verify generated OpenAPI Go and TypeScript artifacts are up to date.
check-api-generated: generate-api
    git diff --exit-code -- backend/internal/api/generated/api.gen.go backend/api/generated/openapi.yaml frontend/src/api/generated/schema.d.ts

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

# Build standalone AI-native CLI & stdio MCP server binary.
build-cli:
    mkdir -p backend/bin
    cd backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/mergerail ./cmd/mergerail

# Run Go unit and race tests.
test-backend:
    cd backend && go vet ./...
    cd backend && go test -race -count=1 ./...

# Run frontend governance check, typecheck, unit tests, and production build.
check-frontend:
    cd frontend && bun run governance:check
    cd frontend && bun run typecheck
    cd frontend && bun run test
    cd frontend && bun run build

# Full local validation gate (backend + frontend + binary build).
check: test-backend check-frontend build build-cli

# Build container image locally.
docker-build tag="mergerail:local":
    docker build -t {{tag}} .
