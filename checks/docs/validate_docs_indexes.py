#!/usr/bin/env python3
"""Ensure every maintained Markdown document in docs/ and docs/architecture/adr/ is indexed."""

from __future__ import annotations

import argparse
from dataclasses import dataclass
from pathlib import Path, PurePosixPath
import re
import sys
from typing import Iterable
from urllib.parse import unquote


REPO_ROOT = Path(__file__).resolve().parents[2]
MARKDOWN_LINK = re.compile(r"\[[^\]]*\]\(([^)]+)\)")
FENCE_RE = re.compile(r"^\s*(```|~~~)")
REMOTE_SCHEMES = ("http://", "https://", "mailto:", "tel:", "data:", "javascript:")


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


def indexed_markdown_paths(index: Path) -> set[str]:
    links: set[str] = set()
    in_fence = False
    for line in index.read_text(encoding="utf-8").splitlines():
        if FENCE_RE.match(line):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        cleaned = re.sub(r"`[^`]*`", "", line)
        for raw_target in MARKDOWN_LINK.findall(cleaned):
            target = raw_target.strip()
            if target.startswith("<") and target.endswith(">"):
                target = target[1:-1].strip()
            if " " in target and not target.startswith("#"):
                target = target.split()[0]
            target = unquote(target.split("#", 1)[0].split("?", 1)[0])
            if not target or target.lower().startswith(REMOTE_SCHEMES):
                continue
            normalized = PurePosixPath(target.replace("\\", "/"))
            resolved = (index.parent / Path(*normalized.parts)).resolve()
            if resolved.suffix.lower() == ".md":
                links.add(resolved.as_posix())
    return links


def validate_docs_root(root: Path, *, recursive: bool = True) -> list[Finding]:
    index = root / "README.md"
    if not index.is_file():
        return [Finding(index, "docs tree is missing README.md")]
    linked = indexed_markdown_paths(index)
    findings: list[Finding] = []
    iterator = root.rglob("*.md") if recursive else root.glob("*.md")
    for document in sorted(iterator):
        if document == index:
            continue
        if document.resolve().as_posix() not in linked:
            findings.append(Finding(index, f"does not index {document.relative_to(root).as_posix()}"))
    return findings


def validate_repo_docs_indexes(repo_root: Path = REPO_ROOT) -> list[Finding]:
    findings: list[Finding] = []
    docs_root = repo_root / "docs"
    findings.extend(validate_docs_root(docs_root, recursive=True))
    adr_root = docs_root / "architecture" / "adr"
    if adr_root.exists():
        findings.extend(validate_docs_root(adr_root, recursive=False))
    else:
        findings.append(Finding(adr_root / "README.md", "ADR directory is missing"))
    return findings


def validate_docs_indexes(roots: Iterable[Path]) -> list[Finding]:
    return [finding for root in roots for finding in validate_docs_root(root)]


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo-root", default=str(REPO_ROOT), help="Repository root directory")
    args = parser.parse_args(argv)

    repo_root = Path(args.repo_root).resolve()
    findings = validate_repo_docs_indexes(repo_root)
    if findings:
        for finding in findings:
            print(finding.format(repo_root), file=sys.stderr)
        return 1
    print("Documentation index validation passed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
