#!/usr/bin/env python3
"""Verify every local Markdown link target across tracked *.md files exists on disk."""

from __future__ import annotations

import argparse
import dataclasses
import pathlib
import re
import subprocess
import sys
import urllib.parse

# Match inline markdown links [text](target) while skipping images ![alt](target) only if wanted (we check both!).
MD_LINK_RE = re.compile(r"\[[^\]]*\]\(([^)]+)\)")
FENCE_RE = re.compile(r"^\s*(```|~~~)")
REMOTE_SCHEMES = ("http://", "https://", "mailto:", "tel:", "data:", "javascript:")


@dataclasses.dataclass(frozen=True)
class BrokenLink:
    source: str
    line: int
    target: str
    reason: str


def repo_root_default() -> pathlib.Path:
    return pathlib.Path(__file__).resolve().parents[2]


def list_markdown_files(repo_root: pathlib.Path) -> list[pathlib.Path]:
    proc = subprocess.run(
        ["git", "-C", str(repo_root), "ls-files", "*.md"],
        capture_output=True,
        text=True,
    )
    if proc.returncode == 0:
        files = [repo_root / line.strip() for line in proc.stdout.splitlines() if line.strip()]
        return sorted(p for p in files if p.exists())
    return sorted(
        p for p in repo_root.rglob("*.md")
        if "node_modules" not in p.parts and ".git" not in p.parts
    )


def strip_inline_code(line: str) -> str:
    return re.sub(r"`[^`]*`", "", line)


def normalize_link_target(raw: str) -> str:
    target = raw.strip()
    if target.startswith("<") and target.endswith(">"):
        target = target[1:-1].strip()
    # Drop optional markdown title: (path/to/file.md "title")
    if " " in target and not target.startswith("#"):
        target = target.split()[0]
    return target


def check_markdown_file(repo_root: pathlib.Path, md_file: pathlib.Path) -> list[BrokenLink]:
    broken: list[BrokenLink] = []
    rel_src = md_file.relative_to(repo_root).as_posix()
    in_fence = False

    for lineno, line in enumerate(md_file.read_text(encoding="utf-8").splitlines(), start=1):
        if FENCE_RE.match(line):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        cleaned = strip_inline_code(line)
        for m in MD_LINK_RE.finditer(cleaned):
            raw_target = normalize_link_target(m.group(1))
            if not raw_target or raw_target.startswith("#"):
                continue
            lower = raw_target.lower()
            if lower.startswith(REMOTE_SCHEMES):
                continue
            # Strip #anchor and ?query
            path_only = raw_target.split("#", 1)[0].split("?", 1)[0]
            path_only = urllib.parse.unquote(path_only)
            if not path_only:
                continue

            if path_only.startswith("/"):
                resolved = (repo_root / path_only.lstrip("/")).resolve()
            else:
                resolved = (md_file.parent / path_only).resolve()

            try:
                resolved.relative_to(repo_root.resolve())
            except ValueError:
                broken.append(BrokenLink(rel_src, lineno, raw_target, "link escapes repository root"))
                continue

            if not resolved.exists():
                broken.append(BrokenLink(rel_src, lineno, raw_target, f"target not found ({resolved.relative_to(repo_root).as_posix()})"))

    return broken


def check_repo_doc_links(repo_root: pathlib.Path) -> tuple[int, list[BrokenLink]]:
    md_files = list_markdown_files(repo_root)
    broken: list[BrokenLink] = []
    for md in md_files:
        broken.extend(check_markdown_file(repo_root, md))
    return len(md_files), broken


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Verify local Markdown link targets exist on disk.")
    parser.add_argument("--repo-root", default=str(repo_root_default()), help="Repository root directory")
    args = parser.parse_args(argv)

    repo_root = pathlib.Path(args.repo_root).resolve()
    count, broken = check_repo_doc_links(repo_root)
    if broken:
        print(f"✗ Doc link check failed with {len(broken)} broken link(s) across {count} Markdown file(s):", file=sys.stderr)
        for item in broken:
            print(f"  [broken-doc-link] {item.source}:{item.line} -> {item.target} ({item.reason})", file=sys.stderr)
        return 1

    print(f"✓ Doc link check passed ({count} Markdown files, 0 broken local links)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
