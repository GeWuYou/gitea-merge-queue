#!/usr/bin/env python3
"""Validate MergeRail's curated shared-asset registries (stdlib JSON, zero pip deps)."""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import json
from pathlib import Path, PurePosixPath
import re
import sys
from typing import Any, Iterable


REPO_ROOT = Path(__file__).resolve().parents[2]
REGISTRY_REL_PATHS = (
    "registries/frontend-shared-assets.json",
    "registries/backend-shared-assets.json",
)
REQUIRED_FIELDS = {
    "name",
    "type",
    "path",
    "owner",
    "purpose",
    "use_when",
    "do_not_use_when",
}
OPTIONAL_FIELDS = {"examples", "related_assets", "validation_commands"}
ALLOWED_TYPES = {
    "frontend-component",
    "frontend-utility",
    "frontend-page-pattern",
    "frontend-contract",
    "backend-runtime-helper",
    "backend-contract",
    "cross-boundary-contract",
    "governance-validator",
}
FORBIDDEN_PARTS = {
    ".artifacts",
    ".venv",
    "venv",
    "node_modules",
    "dist",
    "build",
    "coverage",
    "tmp",
    "__pycache__",
}
GENERATED_MARKERS = ("/generated/", "/zz_generated.", ".gen.go", "/schema.d.ts")


@dataclass(frozen=True)
class Finding:
    path: Path
    message: str

    def format(self, repo_root: Path = REPO_ROOT) -> str:
        try:
            display_path = self.path.relative_to(repo_root)
        except ValueError:
            display_path = self.path
        return f"{display_path.as_posix()}: {self.message}"


def _unique_json_keys(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    result: dict[str, Any] = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON key {key!r}")
        result[key] = value
    return result


def normalize_path(value: str) -> str:
    return value.strip().replace("\\", "/")


def resolve_repo_path(repo_root: Path, value: str) -> Path:
    normalized = normalize_path(value)
    parts = PurePosixPath(normalized).parts
    if not normalized or normalized.startswith("/") or re.match(r"^[A-Za-z]:", normalized):
        raise ValueError("path must be repository-relative")
    if ".." in parts:
        raise ValueError("path must not contain '..'")
    return repo_root.joinpath(*parts)


def is_forbidden_output(value: str) -> bool:
    normalized = normalize_path(value)
    parts = set(PurePosixPath(normalized).parts)
    return bool(parts & FORBIDDEN_PARTS)


def is_generated_only(value: str) -> bool:
    normalized = f"/{normalize_path(value).lower()}"
    parts = PurePosixPath(normalized).parts
    return "generated" in parts or any(marker in normalized for marker in GENERATED_MARKERS)


def validate_nonempty_string(asset: dict[str, Any], field: str, registry: Path) -> list[Finding]:
    value = asset.get(field)
    if not isinstance(value, str) or not value.strip():
        return [Finding(registry, f"asset {asset.get('name', '<unknown>')!r} field {field!r} must be a non-empty string")]
    return []


def validate_string_list(asset: dict[str, Any], field: str, registry: Path, *, allow_empty: bool = False) -> list[Finding]:
    value = asset.get(field)
    if not isinstance(value, list) or (not allow_empty and not value):
        qualifier = "a list" if allow_empty else "a non-empty list"
        return [Finding(registry, f"asset {asset.get('name', '<unknown>')!r} field {field!r} must be {qualifier}")]
    return [
        Finding(registry, f"asset {asset.get('name', '<unknown>')!r} field {field!r} contains an empty or non-string item")
        for item in value
        if not isinstance(item, str) or not item.strip()
    ]


def validate_registered_path(repo_root: Path, registry: Path, name: Any, field: str, value: Any) -> list[Finding]:
    if not isinstance(value, str) or not value.strip():
        return [Finding(registry, f"asset {name!r} field {field!r} must be a non-empty string")]
    normalized = normalize_path(value)
    try:
        absolute = resolve_repo_path(repo_root, normalized)
    except ValueError as exc:
        return [Finding(registry, f"asset {name!r} field {field!r}: {exc}")]

    findings: list[Finding] = []
    if is_forbidden_output(normalized):
        findings.append(Finding(registry, f"asset {name!r} field {field!r} points at forbidden local/generated output {normalized!r}"))
    if is_generated_only(normalized):
        findings.append(Finding(registry, f"asset {name!r} field {field!r} points at a generated-only artifact {normalized!r}"))
    if not absolute.exists():
        findings.append(Finding(registry, f"asset {name!r} field {field!r} path does not exist: {normalized}"))
    return findings


def validate_asset(repo_root: Path, registry: Path, asset: Any, seen_names: set[str]) -> list[Finding]:
    if not isinstance(asset, dict):
        return [Finding(registry, "each asset entry must be an object")]

    findings: list[Finding] = []
    missing = sorted(REQUIRED_FIELDS - asset.keys())
    unknown = sorted(asset.keys() - REQUIRED_FIELDS - OPTIONAL_FIELDS)
    name = asset.get("name")
    if missing:
        findings.append(Finding(registry, f"asset {name!r} missing required fields: {', '.join(missing)}"))
    if unknown:
        findings.append(Finding(registry, f"asset {name!r} has unsupported fields: {', '.join(unknown)}"))

    findings.extend(validate_nonempty_string(asset, "name", registry))
    if isinstance(name, str) and name.strip():
        if name != name.strip():
            findings.append(Finding(registry, f"asset name {name!r} must not have surrounding whitespace"))
        elif name in seen_names:
            findings.append(Finding(registry, f"duplicate asset name {name!r}"))
        else:
            seen_names.add(name)

    asset_type = asset.get("type")
    if asset_type not in ALLOWED_TYPES:
        findings.append(Finding(registry, f"asset {name!r} has invalid type {asset_type!r}"))
    for field in ("owner", "purpose"):
        findings.extend(validate_nonempty_string(asset, field, registry))
    for field in ("use_when", "do_not_use_when"):
        findings.extend(validate_string_list(asset, field, registry))
    for field in ("related_assets", "validation_commands"):
        if field in asset:
            findings.extend(validate_string_list(asset, field, registry))

    findings.extend(validate_registered_path(repo_root, registry, name, "path", asset.get("path")))
    if "examples" in asset:
        findings.extend(validate_string_list(asset, "examples", registry))
        examples = asset.get("examples")
        if isinstance(examples, list):
            for example in examples:
                findings.extend(validate_registered_path(repo_root, registry, name, "examples", example))
    return findings


def validate_registry(repo_root: Path, path: Path, seen_names: set[str]) -> list[Finding]:
    if not path.is_file():
        return [Finding(path, "registry file is missing")]
    try:
        data = json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=_unique_json_keys)
    except (OSError, ValueError) as exc:
        return [Finding(path, f"cannot load JSON: {exc}")]
    if not isinstance(data, dict):
        return [Finding(path, "registry root must be a JSON object")]

    findings: list[Finding] = []
    if set(data) != {"schema_version", "updated_at", "assets"}:
        findings.append(Finding(path, "registry root must contain only schema_version, updated_at, and assets"))
    if type(data.get("schema_version")) is not int or data.get("schema_version") != 1:
        findings.append(Finding(path, "schema_version must be 1"))
    updated_at = data.get("updated_at")
    if not isinstance(updated_at, str) or re.fullmatch(r"\d{4}-\d{2}-\d{2}", updated_at) is None:
        findings.append(Finding(path, "updated_at must be a YYYY-MM-DD string"))
    assets = data.get("assets")
    if not isinstance(assets, list) or not assets:
        findings.append(Finding(path, "assets must be a non-empty list"))
        return findings
    for asset in assets:
        findings.extend(validate_asset(repo_root, path, asset, seen_names))
    return findings


def validate_registries(repo_root: Path = REPO_ROOT, paths: Iterable[Path] | None = None) -> list[Finding]:
    registry_paths = tuple(repo_root / rel for rel in REGISTRY_REL_PATHS) if paths is None else tuple(paths)
    findings: list[Finding] = []
    seen_names: set[str] = set()
    for path in registry_paths:
        findings.extend(validate_registry(repo_root, path, seen_names))
    return findings


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo-root", default=str(REPO_ROOT), help="Repository root directory")
    args = parser.parse_args(argv)

    repo_root = Path(args.repo_root).resolve()
    findings = validate_registries(repo_root)
    if findings:
        for finding in findings:
            print(finding.format(repo_root), file=sys.stderr)
        return 1
    print("Shared asset registry validation passed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
