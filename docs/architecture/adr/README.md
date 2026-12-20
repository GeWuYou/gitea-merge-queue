# Architecture Decision Records (ADRs)

This directory records consequential, durable architectural decisions for MergeRail. Every ADR Markdown file in `docs/architecture/adr/` MUST be listed in the table below (enforced by `checks/docs/validate_docs_indexes.py`) and linked from [docs/README.md](../../README.md).

## Index

| ID | Title | Status | Date |
| :--- | :--- | :--- | :--- |
| [ADR-001](./adr-001-sqlite-single-binary-and-ai-native.md) | Single-Binary SQLite, OpenAPI-First, and AI-Native Parity | Accepted | 2026-12-20 |
| [ADR-002](./adr-002-uuidv7-identifiers.md) | UUIDv7 Entity Primary Keys, Nullable Foreign Keys, and Identifier Governance | Accepted | 2026-12-20 |

## Authoring Convention

- File name: `adr-NNN-short-kebab-slug.md` (zero-padded 3-digit sequence).
- Required sections: **Status**, **Context**, **Decision**, **Non-Goals / Deliberate Non-Adoptions** (when applicable), and **Consequences**.
- Never rewrite historical decisions silently; add a new ADR that supersedes the prior record and update the status column above.
