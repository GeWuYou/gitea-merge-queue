#!/usr/bin/env python3
"""Enforce forward-only immutable SQL migrations and forbid fmt.Sprintf SQL interpolation."""

from __future__ import annotations

import argparse
import dataclasses
import hashlib
import pathlib
import re
import subprocess
import sys

MIGRATIONS_REL = "backend/internal/store/sqlite/migrations"
SQLITE_STORE_REL = "backend/internal/store/sqlite"
PREFIX_RE = re.compile(r"^(\d+)_.*\.sql$")
LEGACY_DUPLICATE_ALLOWLIST = frozenset({"006_merge_attempt.sql", "006_passkeys.sql"})

# Matches Query/QueryRow/Exec (with or without Context) calling fmt.Sprintf directly
INLINE_SPRINTF_SQL_RE = re.compile(
    r"\b(?:Query|QueryRow|Exec)(?:Context)?\s*\((?:[^;{}]*?)fmt\.Sprintf\s*\(",
    re.DOTALL,
)
SPRINTF_ASSIGN_RE = re.compile(r"\b([A-Za-z_][A-Za-z0-9_]*)\s*:?=\s*fmt\.Sprintf\s*\(")
SQL_CALL_RE = re.compile(r"\b(?:Query|QueryRow|Exec)(?:Context)?\s*\(([^;{}]*?)\)", re.DOTALL)


@dataclasses.dataclass(frozen=True)
class Violation:
    code: str
    file: str
    message: str


def repo_root_default() -> pathlib.Path:
    return pathlib.Path(__file__).resolve().parents[2]


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def resolve_base_ref(repo_root: pathlib.Path, base_ref: str) -> str | None:
    candidates = [base_ref]
    if base_ref == "origin/main":
        candidates.append("main")
    for cand in candidates:
        proc = subprocess.run(
            ["git", "-C", str(repo_root), "rev-parse", "--verify", "--quiet", f"{cand}^{{commit}}"],
            capture_output=True,
            text=True,
        )
        if proc.returncode == 0:
            return cand
    return None


def load_published_migrations(repo_root: pathlib.Path, base_ref: str) -> dict[str, bytes]:
    ls = subprocess.run(
        ["git", "-C", str(repo_root), "ls-tree", "-r", "--name-only", base_ref, "--", MIGRATIONS_REL],
        capture_output=True,
        text=True,
    )
    if ls.returncode != 0:
        raise RuntimeError(f"git ls-tree failed for {base_ref}: {ls.stderr.strip()}")
    published: dict[str, bytes] = {}
    for rel in sorted(line.strip() for line in ls.stdout.splitlines() if line.strip().endswith(".sql")):
        show = subprocess.run(
            ["git", "-C", str(repo_root), "show", f"{base_ref}:{rel}"],
            capture_output=True,
        )
        if show.returncode != 0:
            raise RuntimeError(f"git show failed for {base_ref}:{rel}: {show.stderr.decode(errors='replace')}")
        published[pathlib.PurePosixPath(rel).name] = show.stdout
    return published


def check_migrations_against_published(
    current: dict[str, bytes],
    published: dict[str, bytes],
) -> list[Violation]:
    violations: list[Violation] = []

    # 1. Verify every published migration still exists verbatim.
    for name, old_bytes in sorted(published.items()):
        rel = f"{MIGRATIONS_REL}/{name}"
        if name not in current:
            violations.append(
                Violation(
                    code="migration-deleted",
                    file=rel,
                    message=f"published migration {name} was deleted or renamed; SQLite migrations are forward-only",
                )
            )
            continue
        if sha256_bytes(current[name]) != sha256_bytes(old_bytes):
            violations.append(
                Violation(
                    code="migration-modified",
                    file=rel,
                    message=f"published migration {name} was modified after release; create a new numbered migration instead",
                )
            )

    # 2. Validate numeric prefixes & reject any NEW duplicate prefixes or back-inserted numbers.
    prefix_to_files: dict[int, list[str]] = {}
    published_max = 0
    for name in published:
        m = PREFIX_RE.match(name)
        if m:
            published_max = max(published_max, int(m.group(1)))

    for name in sorted(current):
        rel = f"{MIGRATIONS_REL}/{name}"
        m = PREFIX_RE.match(name)
        if not m:
            violations.append(
                Violation(
                    code="migration-naming",
                    file=rel,
                    message=f"migration {name} must start with numeric prefix '<NNN>_'",
                )
            )
            continue
        num = int(m.group(1))
        prefix_to_files.setdefault(num, []).append(name)
        if name not in published and published_max > 0 and num < published_max:
            violations.append(
                Violation(
                    code="migration-reordered",
                    file=rel,
                    message=f"new migration {name} uses prefix {num:03d} < highest published prefix {published_max:03d}",
                )
            )

    for num, names in sorted(prefix_to_files.items()):
        if len(names) <= 1:
            continue
        if set(names) == LEGACY_DUPLICATE_ALLOWLIST:
            continue
        violations.append(
            Violation(
                code="migration-duplicate-prefix",
                file=f"{MIGRATIONS_REL}/{names[-1]}",
                message=f"duplicate numeric migration prefix {num:03d}: {', '.join(names)}",
            )
        )

    return violations


def strip_go_comments(src: str) -> str:
    # Remove /* ... */ and // ... comments while keeping newlines for line accuracy.
    out = re.sub(r"/\*.*?\*/", lambda m: "\n" * m.group(0).count("\n"), src, flags=re.DOTALL)
    out = re.sub(r"//[^\n]*", "", out)
    return out


def check_sqlite_sprintf_sql(sqlite_dir: pathlib.Path, repo_root: pathlib.Path) -> list[Violation]:
    violations: list[Violation] = []
    if not sqlite_dir.exists():
        return violations
    for go_file in sorted(sqlite_dir.glob("*.go")):
        if go_file.name.endswith("_test.go"):
            continue
        rel = go_file.relative_to(repo_root).as_posix()
        cleaned = strip_go_comments(go_file.read_text(encoding="utf-8"))

        for m in INLINE_SPRINTF_SQL_RE.finditer(cleaned):
            line = cleaned.count("\n", 0, m.start()) + 1
            violations.append(
                Violation(
                    code="sql-sprintf-injection",
                    file=f"{rel}:{line}",
                    message="fmt.Sprintf must not be passed into Query*/Exec* calls; use static SQL with ? placeholders",
                )
            )

        sprintf_vars = {m.group(1) for m in SPRINTF_ASSIGN_RE.finditer(cleaned)}
        if sprintf_vars:
            var_pat = re.compile(r"\b(" + "|".join(re.escape(v) for v in sorted(sprintf_vars)) + r")\b")
            for m in SQL_CALL_RE.finditer(cleaned):
                args_str = m.group(1)
                if "fmt.Sprintf" in args_str:
                    continue
                # Check first 2 arguments (ctx, query or query) for sprintf-derived variables.
                first_args = ",".join(args_str.split(",")[:2])
                vm = var_pat.search(first_args)
                if vm:
                    line = cleaned.count("\n", 0, m.start()) + 1
                    violations.append(
                        Violation(
                            code="sql-sprintf-injection",
                            file=f"{rel}:{line}",
                            message=f"fmt.Sprintf-built variable {vm.group(1)!r} passed into Query*/Exec*; use static SQL with ? placeholders",
                        )
                    )

    return violations


def run_checks(repo_root: pathlib.Path, base_ref: str) -> list[Violation]:
    mig_dir = repo_root / MIGRATIONS_REL
    current = {
        p.name: p.read_bytes()
        for p in sorted(mig_dir.glob("*.sql"))
    } if mig_dir.exists() else {}

    resolved = resolve_base_ref(repo_root, base_ref)
    published = load_published_migrations(repo_root, resolved) if resolved else {}

    violations = check_migrations_against_published(current, published)
    violations.extend(check_sqlite_sprintf_sql(repo_root / SQLITE_STORE_REL, repo_root))
    return violations


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Check SQLite migration immutability and SQL safety.")
    parser.add_argument("--repo-root", default=str(repo_root_default()), help="Repository root directory")
    parser.add_argument("--base-ref", default="origin/main", help="Git ref with published migrations")
    args = parser.parse_args(argv)

    repo_root = pathlib.Path(args.repo_root).resolve()
    violations = run_checks(repo_root, args.base_ref)
    if violations:
        print(f"✗ SQL migration & safety check failed with {len(violations)} violation(s):", file=sys.stderr)
        for v in violations:
            print(f"  [{v.code}] {v.file} — {v.message}", file=sys.stderr)
        return 1

    print("✓ SQL migration immutability and SQLite query safety check passed (0 violations)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
