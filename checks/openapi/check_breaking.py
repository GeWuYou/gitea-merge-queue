#!/usr/bin/env python3
"""Check OpenAPI breaking changes against a base ref/file using pinned oasdiff."""

from __future__ import annotations

import argparse
import json
import pathlib
import subprocess
import sys
import tempfile
from typing import Any

ALLOWED_TOP_LEVEL_KEYS = frozenset({"allow"})
ALLOWED_ENTRY_KEYS = frozenset({"id", "reason", "tracking", "path", "operation"})
REQUIRED_ENTRY_KEYS = ("id", "reason", "tracking")
OPTIONAL_ENTRY_KEYS = ("path", "operation")


def repo_root_default() -> pathlib.Path:
    return pathlib.Path(__file__).resolve().parents[2]


def is_git_ref_spec(base: str) -> bool:
    if ":" not in base:
        return False
    # Avoid treating Windows drive letters or existing local files as git refs.
    if pathlib.Path(base).exists():
        return False
    ref_part, _, path_part = base.partition(":")
    return bool(ref_part) and bool(path_part) and len(ref_part) > 1


def resolve_git_ref_spec(repo_root: pathlib.Path, base: str) -> str:
    """Resolve origin/main:<path> with fallback to main:<path> if origin/main is absent."""
    ref_part, _, path_part = base.partition(":")
    candidates = [base]
    if ref_part == "origin/main":
        candidates.append(f"main:{path_part}")
    for candidate in candidates:
        proc = subprocess.run(
            ["git", "-C", str(repo_root), "cat-file", "-e", candidate],
            capture_output=True,
            text=True,
        )
        if proc.returncode == 0:
            return candidate
    raise RuntimeError(f"Base git spec ref not found (tried {', '.join(candidates)})")


def _require_non_empty_string(value: Any, label: str) -> str:
    if not isinstance(value, str) or not value.strip():
        raise ValueError(f"{label} must be a non-empty string")
    return value.strip()


def validate_approved_allowlist(data: Any, source_label: str = "approved-breaking.json") -> list[dict[str, str]]:
    """Validate strict allowlist JSON schema and return normalized entries."""
    if not isinstance(data, dict):
        raise ValueError(f"{source_label}: root must be a JSON object with an 'allow' array")
    unknown_top = sorted(set(data.keys()) - ALLOWED_TOP_LEVEL_KEYS)
    if unknown_top:
        raise ValueError(f"{source_label}: unknown top-level field(s): {', '.join(unknown_top)}")
    if "allow" not in data or not isinstance(data["allow"], list):
        raise ValueError(f"{source_label}: 'allow' must be a JSON array")

    entries: list[dict[str, str]] = []
    seen_keys: dict[tuple[str, str, str], int] = {}

    for idx, item in enumerate(data["allow"]):
        prefix = f"{source_label}: allow[{idx}]"
        if not isinstance(item, dict):
            raise ValueError(
                f"{prefix} must be a JSON object with required fields 'id', 'reason', and 'tracking' "
                f"(bare string IDs and non-object entries are not permitted)"
            )
        unknown_fields = sorted(set(item.keys()) - ALLOWED_ENTRY_KEYS)
        if unknown_fields:
            raise ValueError(f"{prefix} contains unknown field(s): {', '.join(unknown_fields)}")

        entry: dict[str, str] = {}
        for field in REQUIRED_ENTRY_KEYS:
            if field not in item:
                raise ValueError(f"{prefix} is missing required field '{field}'")
            entry[field] = _require_non_empty_string(item[field], f"{prefix}.{field}")

        for field in OPTIONAL_ENTRY_KEYS:
            if field in item:
                val = _require_non_empty_string(item[field], f"{prefix}.{field}")
                entry[field] = val.upper() if field == "operation" else val

        dedup_key = (entry["id"], entry.get("path", ""), entry.get("operation", "").upper())
        if dedup_key in seen_keys:
            prev_idx = seen_keys[dedup_key]
            raise ValueError(
                f"{prefix} duplicates allow[{prev_idx}] "
                f"(id={dedup_key[0]!r}, path={dedup_key[1]!r}, operation={dedup_key[2]!r})"
            )
        seen_keys[dedup_key] = idx
        entries.append(entry)

    return entries


def load_approved_allowlist(approved_path: pathlib.Path) -> list[dict[str, str]]:
    if not approved_path.exists():
        return []
    try:
        data = json.loads(approved_path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        raise ValueError(f"{approved_path}: invalid JSON: {exc}") from exc
    return validate_approved_allowlist(data, str(approved_path))


def is_change_approved(change: dict[str, Any], allowlist: list[dict[str, str]]) -> bool:
    cid = str(change.get("id", ""))
    cpath = str(change.get("path", ""))
    cop = str(change.get("operation", "")).upper()
    for entry in allowlist:
        if entry.get("id") and entry["id"] != cid:
            continue
        if entry.get("path") and entry["path"] != cpath:
            continue
        if entry.get("operation") and entry["operation"].upper() != cop:
            continue
        if any(entry.get(k) for k in ("id", "path", "operation")):
            return True
    return False


def evaluate_breaking_changes(
    changes: list[dict[str, Any]],
    allowlist: list[dict[str, str]],
    min_level: int = 3,
) -> tuple[list[dict[str, Any]], list[dict[str, Any]], list[dict[str, Any]]]:
    """Split oasdiff changes into (unapproved_breaking, approved_breaking, warnings)."""
    unapproved: list[dict[str, Any]] = []
    approved: list[dict[str, Any]] = []
    warnings: list[dict[str, Any]] = []
    for ch in changes:
        level = int(ch.get("level", 0) or 0)
        if level >= min_level:
            if is_change_approved(ch, allowlist):
                approved.append(ch)
            else:
                unapproved.append(ch)
        else:
            warnings.append(ch)
    return unapproved, approved, warnings


def run_oasdiff_breaking(repo_root: pathlib.Path, base_file: pathlib.Path, rev_file: pathlib.Path) -> list[dict[str, Any]]:
    tools_dir = repo_root / "backend" / "tools"
    proc = subprocess.run(
        [
            "go",
            "-C",
            str(tools_dir),
            "tool",
            "oasdiff",
            "breaking",
            "--format",
            "json",
            str(base_file),
            str(rev_file),
        ],
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"oasdiff breaking exited {proc.returncode}:\n{proc.stderr or proc.stdout}")
    out = proc.stdout.strip()
    if not out:
        return []
    parsed = json.loads(out)
    if parsed is None:
        return []
    if isinstance(parsed, list):
        return [item for item in parsed if isinstance(item, dict)]
    raise RuntimeError(f"Unexpected oasdiff JSON output type: {type(parsed).__name__}")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Check OpenAPI breaking changes against base spec.")
    parser.add_argument("--base", default="origin/main:openapi/openapi.yaml", help="Base git ref:path or local file path")
    parser.add_argument("--revision", default="openapi/openapi.yaml", help="Revision OpenAPI spec path")
    parser.add_argument("--approved", default="checks/openapi/approved-breaking.json", help="Allowlist JSON path")
    parser.add_argument("--repo-root", default=str(repo_root_default()), help="Repository root directory")
    args = parser.parse_args(argv)

    repo_root = pathlib.Path(args.repo_root).resolve()
    rev_path = (repo_root / args.revision).resolve() if not pathlib.Path(args.revision).is_absolute() else pathlib.Path(args.revision)
    approved_path = (repo_root / args.approved).resolve() if not pathlib.Path(args.approved).is_absolute() else pathlib.Path(args.approved)

    if not rev_path.exists():
        print(f"✗ Revision spec not found: {rev_path}", file=sys.stderr)
        return 1

    try:
        allowlist = load_approved_allowlist(approved_path)
    except ValueError as exc:
        print(f"✗ Invalid OpenAPI breaking allowlist: {exc}", file=sys.stderr)
        return 1

    tmp_path: pathlib.Path | None = None
    try:
        if is_git_ref_spec(args.base):
            resolved_ref = resolve_git_ref_spec(repo_root, args.base)
            show = subprocess.run(
                ["git", "-C", str(repo_root), "show", resolved_ref],
                capture_output=True,
                text=True,
            )
            if show.returncode != 0:
                print(f"✗ Failed to read {resolved_ref}: {show.stderr.strip()}", file=sys.stderr)
                return 1
            with tempfile.NamedTemporaryFile(mode="w", suffix=".yaml", encoding="utf-8", delete=False) as fh:
                fh.write(show.stdout)
                tmp_path = pathlib.Path(fh.name)
            base_file = tmp_path
            base_label = resolved_ref
        else:
            base_file = (repo_root / args.base).resolve() if not pathlib.Path(args.base).is_absolute() else pathlib.Path(args.base)
            if not base_file.exists():
                print(f"✗ Base spec file not found: {base_file}", file=sys.stderr)
                return 1
            base_label = str(base_file)

        changes = run_oasdiff_breaking(repo_root, base_file, rev_path)
    finally:
        if tmp_path is not None and tmp_path.exists():
            tmp_path.unlink()

    unapproved, approved, warnings = evaluate_breaking_changes(changes, allowlist)
    if unapproved:
        print(f"✗ OpenAPI breaking check failed ({len(unapproved)} unapproved breaking change(s) vs {base_label}):", file=sys.stderr)
        for ch in unapproved:
            print(
                f"  [level={ch.get('level')}] {ch.get('id')} {ch.get('operation', '')} {ch.get('path', '')} — {ch.get('text', '')}",
                file=sys.stderr,
            )
        return 1

    print(
        f"✓ OpenAPI breaking check passed vs {base_label} "
        f"(0 unapproved breaking, {len(approved)} approved, {len(warnings)} info/warn)"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
