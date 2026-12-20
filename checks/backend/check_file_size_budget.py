#!/usr/bin/env python3
"""Enforce a 500-line ceiling with a monotonic ratchet on non-test, non-generated Go files."""

from __future__ import annotations

import argparse
import dataclasses
import json
import pathlib
import re
import sys

GENERATED_HEADER_RE = re.compile(r"^// Code generated .* DO NOT EDIT\.$", re.MULTILINE)


@dataclasses.dataclass(frozen=True)
class Violation:
    code: str
    file: str
    message: str


def repo_root_default() -> pathlib.Path:
    return pathlib.Path(__file__).resolve().parents[2]


def is_generated_go(rel_posix: str, content: str) -> bool:
    return "/generated/" in f"/{rel_posix}" or bool(GENERATED_HEADER_RE.search(content[:512]))


def check_file_size_budget(repo_root: pathlib.Path, baseline_path: pathlib.Path) -> list[Violation]:
    baseline = json.loads(baseline_path.read_text(encoding="utf-8"))
    default_max = int(baseline.get("defaultMaxLines", 500))
    overrides: dict[str, int] = {
        str(k): int(v) for k, v in (baseline.get("ratchetOverrides") or {}).items()
    }

    backend_dir = repo_root / "backend"
    seen_files: dict[str, int] = {}
    violations: list[Violation] = []

    if not backend_dir.exists():
        violations.append(
            Violation(
                code="backend-dir-missing",
                file="backend",
                message=f"expected backend directory does not exist: {backend_dir}",
            )
        )
        return violations

    for go_file in sorted(backend_dir.rglob("*.go")):
        if go_file.name.endswith("_test.go"):
            continue
        rel = go_file.relative_to(repo_root).as_posix()
        text = go_file.read_text(encoding="utf-8")
        if is_generated_go(rel, text):
            continue
        line_count = len(text.splitlines())
        seen_files[rel] = line_count

        if rel in overrides:
            limit = overrides[rel]
            if line_count > limit:
                violations.append(
                    Violation(
                        code="ratchet-exceeded",
                        file=rel,
                        message=f"{line_count} lines exceeds ratcheted limit {limit}; split helpers instead of growing monoliths",
                    )
                )
            elif line_count <= default_max:
                violations.append(
                    Violation(
                        code="stale-baseline",
                        file=rel,
                        message=f"{line_count} lines is now <= {default_max}; remove {rel} from ratchetOverrides",
                    )
                )
            elif line_count < limit:
                violations.append(
                    Violation(
                        code="baseline-loose",
                        file=rel,
                        message=f"{line_count} lines is below ratcheted limit {limit}; tighten ratchetOverrides[{rel!r}] to {line_count}",
                    )
                )
        elif line_count > default_max:
            violations.append(
                Violation(
                    code="file-too-large",
                    file=rel,
                    message=f"{line_count} lines exceeds default ceiling {default_max}; split into cohesive files",
                )
            )

    for rel in sorted(overrides):
        if rel not in seen_files:
            violations.append(
                Violation(
                    code="stale-baseline",
                    file=rel,
                    message=f"{rel} no longer exists (or is excluded); remove stale entry from ratchetOverrides",
                )
            )

    return violations


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Check backend Go file size budget and monotonic ratchet.")
    parser.add_argument("--repo-root", default=str(repo_root_default()), help="Repository root directory")
    parser.add_argument(
        "--baseline",
        default="checks/backend/file-size-baseline.json",
        help="Path to file-size-baseline.json",
    )
    args = parser.parse_args(argv)

    repo_root = pathlib.Path(args.repo_root).resolve()
    baseline_path = (
        pathlib.Path(args.baseline)
        if pathlib.Path(args.baseline).is_absolute()
        else (repo_root / args.baseline).resolve()
    )

    violations = check_file_size_budget(repo_root, baseline_path)
    if violations:
        print(f"✗ Backend file size budget failed with {len(violations)} violation(s):", file=sys.stderr)
        for v in violations:
            print(f"  [{v.code}] {v.file} — {v.message}", file=sys.stderr)
        return 1

    print("✓ Backend file size budget passed (500-line ceiling + monotonic ratchet, 0 violations)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
