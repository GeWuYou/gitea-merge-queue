# MergeRail Documentation Index

This directory is the canonical home for MergeRail architecture, operations, security, UI, and extension documentation. Every Markdown document under `docs/` MUST be linked from this index (enforced by `checks/docs/validate_docs_indexes.py` and `checks/docs/check_doc_links.py`).

## Architecture & Decisions

- [Architecture Overview](./architecture.md) — Layered Go + embedded React architecture, serial/speculative batch/train state machines, dual-engine reconciliation, telemetry, and SSE invalidation stream.
- [Reference & Naming Registry](./naming.md) — Authoritative generated registry for internal reference prefixes (`B-`/`A-`), candidate kinds, frozen wire identifiers, Forge reference hygiene, and configurable naming slots.
- [Identifier Standard & Governance Gates](./identifiers.md) — Canonical lowercase RFC 9562 UUIDv7 policy across SQLite, Go, OpenAPI, React, and E2E tests, plus `just check-identifiers` rules (`ID001`–`ID010`, `ID101`–`ID104`).
- [Architecture Decision Records (ADR Index)](./architecture/adr/README.md) — Index of accepted and superseded architectural decisions.
- [ADR-001: Single-Binary SQLite, OpenAPI-First, and AI-Native Parity](./architecture/adr/adr-001-sqlite-single-binary-and-ai-native.md) — Rationale for MergeRail's pure-Go SQLite single-binary architecture, OpenAPI contract source of truth, AI-Native CLI + MCP parity invariant, and deliberate non-adoption of Ent/PostgreSQL/Turborepo.
- [ADR-002: UUIDv7 Entity Primary Keys, Nullable Foreign Keys, and Identifier Governance](./architecture/adr/adr-002-uuidv7-identifiers.md) — Migration `013_uuidv7_identifiers` design, true nullable foreign keys, keyset cursor & i18n error contract extensions, and automated `check-identifiers` enforcement.

## Operations, Security & Setup

- [Forge Setup Guide (Gitea & Forgejo)](./forge-setup.md) — Forge webhook, PAT/service-account, OAuth2, and repository merge-setting configuration.
- [Dynamic Runtime Tuning & Scaling](./dynamic-tuning.md) — Global policy, runner pool quotas, per-repo overrides, and `.gitea/merge-queue.toml` precedence.
- [Security, Dual-Token Authentication & Capability RBAC](./security-and-auth.md) — Dual-token session model, Gitea OAuth2 + PKCE, Passkeys, Service API Tokens, R1 3-role × 11-capability RBAC, CSRF, and reverse-proxy hardening.
- [One-Click Self-Update Architecture & Security Guide](./self-update.md) — Minimal-privilege `mergerail-updater` sidecar protocol, release manifest verification, and rollback safety.

## UI & Extensions

- [Observability, Dashboard & Responsive UI Contract](./observability-and-ui.md) — Prometheus `/metrics` catalog, ECharts design system, semantic token rules, and mobile/tablet responsive invariants.
- [Phase 2 Conflict Resolver Extension Contract](./conflict-resolver-spec.md) — Extension port specification for automated conflict resolution providers.

## Related Repository Authorities

- [AGENTS.md](../AGENTS.md) — Contributor & AI agent guide, AI-Native Parity Hard Invariant, and validation commands.
- [CONTRIBUTING.md](../CONTRIBUTING.md) — Contribution guidelines and PR workflow.
- [Frontend Shared Assets Registry](../registries/frontend-shared-assets.json) — Curated reusable frontend UI components and design-token contracts.
- [Backend Shared Assets Registry](../registries/backend-shared-assets.json) — Curated reusable Go backend runtime helpers and domain/auth contracts.
