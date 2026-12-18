#!/usr/bin/env python3
"""Deterministic Conventional Commits SemVer calculator for gitea-merge-queue.

Scans commits between the latest reachable stable vX.Y.Z tag and target ref
and calculates the next SemVer release tag without requiring external PATs.
"""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

STABLE_TAG_RE = re.compile(r"^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")
CONVENTIONAL_RE = re.compile(
    r"^(?P<type>[a-z][a-z0-9-]*)(?:\([^)]+\))?(?P<bang>!)?:\s+.+"
)
BREAKING_FOOTER_RE = re.compile(r"^BREAKING[ -]CHANGE:\s+", re.MULTILINE)

PATCH_TYPES = {"fix", "perf", "refactor", "security", "revert", "deps"}
MINOR_TYPES = {"feat"}


@dataclass(frozen=True)
class VersionPlan:
    should_release: bool
    last_tag: str
    next_version: str
    next_tag: str
    bump_level: str
    bump_reason: str
    commit_count: int


def run_git(repo_dir: Path, *args: str) -> str:
    proc = subprocess.run(
        ["git", *args],
        cwd=str(repo_dir),
        capture_output=True,
        text=True,
        check=True,
    )
    return proc.stdout


def parse_stable_tag(tag: str) -> tuple[int, int, int] | None:
    m = STABLE_TAG_RE.match(tag.strip())
    if not m:
        return None
    return (int(m.group(1)), int(m.group(2)), int(m.group(3)))


def find_latest_stable_tag(repo_dir: Path, ref: str) -> tuple[str, tuple[int, int, int]]:
    out = run_git(repo_dir, "tag", "--merged", ref, "--list", "v*")
    candidates: list[tuple[tuple[int, int, int], str]] = []
    for line in out.splitlines():
        tag = line.strip()
        parsed = parse_stable_tag(tag)
        if parsed is not None:
            candidates.append((parsed, tag))
    if not candidates:
        return ("", (0, 0, 0))
    candidates.sort(key=lambda item: item[0])
    ver, tag = candidates[-1]
    return (tag, ver)


def list_commits(repo_dir: Path, last_tag: str, ref: str) -> list[tuple[str, str, str]]:
    rev_range = f"{last_tag}..{ref}" if last_tag else ref
    out = run_git(repo_dir, "log", "--format=%H%x1f%s%x1f%b%x1e", rev_range)
    commits: list[tuple[str, str, str]] = []
    for rec in out.split("\x1e"):
        rec = rec.strip()
        if not rec:
            continue
        parts = rec.split("\x1f")
        sha = parts[0].strip() if len(parts) > 0 else ""
        subject = parts[1].strip() if len(parts) > 1 else ""
        body = parts[2].strip() if len(parts) > 2 else ""
        if sha:
            commits.append((sha, subject, body))
    return commits


def classify_commits(
    commits: list[tuple[str, str, str]],
) -> tuple[str, str]:
    """Returns (bump_level, reason) where bump_level is none|patch|minor|major."""
    rank = {"none": 0, "patch": 1, "minor": 2, "major": 3}
    level = "none"
    reason = "no releasable conventional commits"

    for _, subject, body in commits:
        m = CONVENTIONAL_RE.match(subject)
        ctype = m.group("type") if m else ""
        has_bang = bool(m and m.group("bang"))
        has_breaking_footer = bool(BREAKING_FOOTER_RE.search(body))

        cand_level = "none"
        cand_reason = ""
        if has_bang or has_breaking_footer:
            cand_level = "major"
            cand_reason = f"breaking change in '{subject}'"
        elif ctype in MINOR_TYPES:
            cand_level = "minor"
            cand_reason = f"feature commit '{subject}'"
        elif ctype in PATCH_TYPES:
            cand_level = "patch"
            cand_reason = f"{ctype} commit '{subject}'"

        if rank[cand_level] > rank[level]:
            level = cand_level
            reason = cand_reason

    return level, reason


def next_beta_number(repo_dir: Path, base_version: str) -> int:
    pattern = f"v{base_version}-beta.*"
    out = run_git(repo_dir, "tag", "--list", pattern)
    beta_re = re.compile(rf"^v{re.escape(base_version)}-beta\.([1-9]\d*)$")
    highest = 0
    for line in out.splitlines():
        m = beta_re.match(line.strip())
        if m:
            highest = max(highest, int(m.group(1)))
    return highest + 1


def calculate_next_version(
    repo_dir: Path,
    ref: str = "HEAD",
    channel: str = "stable",
    promote_1_0_0: bool = False,
    force_bump: str = "auto",
) -> VersionPlan:
    last_tag, (maj, min_v, pat) = find_latest_stable_tag(repo_dir, ref)
    commits = list_commits(repo_dir, last_tag, ref)
    level, reason = classify_commits(commits)

    if force_bump in {"patch", "minor"} and level == "none":
        level = force_bump
        reason = f"forced {force_bump} bump"
    elif force_bump == "minor" and level == "patch":
        level = "minor"
        reason = "forced minor bump"

    if promote_1_0_0 and maj == 0:
        next_stable = "1.0.0"
        bump_level = "major"
        reason = "explicit promotion to 1.0.0"
    else:
        if level == "none":
            return VersionPlan(
                should_release=False,
                last_tag=last_tag,
                next_version="",
                next_tag="",
                bump_level="none",
                bump_reason=reason,
                commit_count=len(commits),
            )
        if level == "major":
            if maj == 0:
                next_stable = f"0.{min_v + 1}.0"
                bump_level = "minor"
                reason = f"pre-1.0 breaking protection (minor bump): {reason}"
            else:
                next_stable = f"{maj + 1}.0.0"
                bump_level = "major"
        elif level == "minor":
            next_stable = f"{maj}.{min_v + 1}.0"
            bump_level = "minor"
        else:
            next_stable = f"{maj}.{min_v}.{pat + 1}"
            bump_level = "patch"

    if channel == "beta":
        beta_num = next_beta_number(repo_dir, next_stable)
        next_version = f"{next_stable}-beta.{beta_num}"
    else:
        next_version = next_stable

    return VersionPlan(
        should_release=True,
        last_tag=last_tag,
        next_version=next_version,
        next_tag=f"v{next_version}",
        bump_level=bump_level,
        bump_reason=reason,
        commit_count=len(commits),
    )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Calculate next SemVer tag from Conventional Commits.")
    parser.add_argument("--repo", default=".", help="Path to git repository")
    parser.add_argument("--ref", default="HEAD", help="Target git ref")
    parser.add_argument("--channel", choices=["stable", "beta"], default="stable")
    parser.add_argument("--promote-1-0-0", action="store_true", help="Promote 0.x release line to 1.0.0")
    parser.add_argument("--force-bump", choices=["auto", "patch", "minor"], default="auto")
    parser.add_argument("--github-output", default="", help="Optional GITHUB_OUTPUT file path")
    args = parser.parse_args(argv)

    plan = calculate_next_version(
        repo_dir=Path(args.repo).resolve(),
        ref=args.ref,
        channel=args.channel,
        promote_1_0_0=args.promote_1_0_0,
        force_bump=args.force_bump,
    )

    data = {
        "should_release": plan.should_release,
        "last_tag": plan.last_tag,
        "next_version": plan.next_version,
        "next_tag": plan.next_tag,
        "bump_level": plan.bump_level,
        "bump_reason": plan.bump_reason,
        "commit_count": plan.commit_count,
    }
    print(json.dumps(data, ensure_ascii=False, indent=2))

    if args.github_output:
        with open(args.github_output, "a", encoding="utf-8") as f:
            f.write(f"should_release={'true' if plan.should_release else 'false'}\n")
            f.write(f"last_tag={plan.last_tag}\n")
            f.write(f"next_version={plan.next_version}\n")
            f.write(f"next_tag={plan.next_tag}\n")
            f.write(f"bump_level={plan.bump_level}\n")
            f.write(f"bump_reason={plan.bump_reason}\n")
            f.write(f"commit_count={plan.commit_count}\n")

    return 0


if __name__ == "__main__":
    sys.exit(main())
