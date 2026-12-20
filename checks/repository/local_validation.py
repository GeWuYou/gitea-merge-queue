#!/usr/bin/env python3
"""Bounded working-tree validation planner and runner for MergeRail.

Inspects changed (or explicitly specified) files and selects targeted Go package tests,
frontend companion tests/lint, and Python governance checks while reporting explicit
coverage gaps and deferred full-CI gates.
"""

from __future__ import annotations

import argparse
from dataclasses import asdict, dataclass, field
import json
import os
from pathlib import Path, PurePosixPath
import re
import shlex
import shutil
import signal
import subprocess
import sys
import time


DEFERRED = [
    "full Go race test suite, golangci-lint, and govulncheck",
    "full frontend check:all (typecheck, deadcode, dupcode, build, bundle budget)",
    "OpenAPI codegen freshness and breaking-change diff",
    "Playwright E2E smoke and accessibility suite",
    "container image build and Trivy vulnerability scan",
]
JS_EXTS = (".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs")
FRONTEND_TEST_RE = re.compile(r"\.(?:test|spec)\.[cm]?[jt]sx?$")
EXCLUDED_PARTS = frozenset({
    ".git",
    "node_modules",
    ".artifacts",
    "dist",
    "coverage",
    "__pycache__",
    "venv",
    ".venv",
})
BINARY_EXTS = frozenset({
    ".png",
    ".jpg",
    ".jpeg",
    ".gif",
    ".webp",
    ".ico",
    ".woff",
    ".woff2",
    ".ttf",
    ".otf",
    ".pdf",
    ".zip",
    ".gz",
    ".tar",
    ".db",
})
GIT_ENV_STRIP = frozenset({"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY"})
CONFLICT_MARKER_RE = re.compile(rb"^(?:<{7}(?: .*)?|={7}|>{7}(?: .*)?)$", re.MULTILINE)


def clean_environment() -> dict[str, str]:
    env = dict(os.environ)
    for key in GIT_ENV_STRIP:
        env.pop(key, None)
    return env


def stop_process_group(process: subprocess.Popen[str]) -> None:
    if process.poll() is not None:
        return
    try:
        if os.name == "posix":
            os.killpg(os.getpgid(process.pid), signal.SIGTERM)
        else:
            process.terminate()
    except (ProcessLookupError, PermissionError, OSError):
        return
    try:
        process.wait(timeout=3)
    except subprocess.TimeoutExpired:
        try:
            if os.name == "posix":
                os.killpg(os.getpgid(process.pid), signal.SIGKILL)
            else:
                process.kill()
        except (ProcessLookupError, PermissionError, OSError):
            pass
        try:
            process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            pass


def git(root: Path, *args: str) -> bytes:
    proc = subprocess.run(
        ["git", "-C", str(root), *args],
        capture_output=True,
        env=clean_environment(),
        check=True,
    )
    return proc.stdout


def repository() -> Path:
    raw = subprocess.check_output(
        ["git", "rev-parse", "--show-toplevel"],
        env=clean_environment(),
        text=True,
    ).strip()
    return Path(raw).resolve()


def nul_paths(raw: bytes) -> list[str]:
    return [chunk.decode("utf-8", errors="surrogateescape") for chunk in raw.split(b"\0") if chunk]


def selected_path(root: Path, name: str) -> Path:
    path = PurePosixPath(name)
    if (
        not name
        or path.is_absolute()
        or "\\" in name
        or ":" in name
        or "\0" in name
        or any(part in {".", "..", *EXCLUDED_PARTS} for part in name.split("/"))
    ):
        raise ValueError(f"Expected a repository-relative source file: {name!r}")
    target = root / name
    if not target.resolve().is_relative_to(root.resolve()) or target.is_symlink():
        raise ValueError(f"Selected path escapes the repository or is a symlink: {name!r}")
    if target.exists() and not target.is_file():
        raise ValueError(f"Selected path is not a file: {name!r}")
    return target


def read_selection(file: str | None) -> list[str] | None:
    if file is None:
        return None
    value = json.loads(Path(file).read_text(encoding="utf-8"))
    if not isinstance(value, list) or not all(isinstance(item, str) for item in value):
        raise ValueError("Selection must be a JSON array of repository-relative file paths")
    return value


def working_files(root: Path) -> list[str]:
    staged = nul_paths(git(root, "diff", "--cached", "--name-only", "--no-renames", "-z"))
    working = nul_paths(git(root, "diff", "--name-only", "--no-renames", "-z"))
    untracked = nul_paths(git(root, "ls-files", "--others", "--exclude-standard", "-z"))
    filtered = [
        name
        for name in set(staged + working + untracked)
        if not any(part in EXCLUDED_PARTS for part in name.split("/"))
    ]
    return sorted(filtered)


def is_frontend_test(name: str) -> bool:
    return name.startswith("frontend/") and bool(FRONTEND_TEST_RE.search(name))


def is_python_test(name: str) -> bool:
    return name.endswith(".py") and PurePosixPath(name).name.startswith("test_")


def is_text_path(name: str) -> bool:
    return PurePosixPath(name).suffix.lower() not in BINARY_EXTS


@dataclass
class Check:
    name: str
    command: list[str]
    cwd: str = "."
    files: list[str] = field(default_factory=list)
    reason: str = "selected files"


def _discover_python_companions(root: Path, name: str) -> list[str]:
    posix = PurePosixPath(name)
    if is_python_test(name):
        return [name]
    candidates = [str(posix.with_name("test_" + posix.name))]
    directory_suites = {
        "checks/backend": "checks/backend/test_checks.py",
        "checks/openapi": "checks/backend/test_checks.py",
        "checks/docs": "checks/docs/test_validate_docs_indexes.py",
        "checks/repository": "checks/repository/test_repository_checks.py",
    }
    parent = str(posix.parent)
    if parent in directory_suites:
        candidates.append(directory_suites[parent])
    if name == "checks/docs/check_doc_links.py":
        candidates.append("checks/backend/test_checks.py")
    return [cand for cand in dict.fromkeys(candidates) if selected_path(root, cand).is_file()]


def build_plan(root: Path, files: list[str] | None = None, tests: list[str] | None = None) -> dict:
    selection = sorted(set(working_files(root) if files is None else files))
    extra = sorted(set(tests or []))
    present = [name for name in selection if selected_path(root, name).is_file()]
    if files is not None:
        for name in set(selection) - set(present):
            try:
                git(root, "cat-file", "-e", "HEAD:" + name)
            except subprocess.CalledProcessError as error:
                raise ValueError(f"Selected file is missing and is not a HEAD deletion: {name!r}") from error

    checks: list[Check] = []
    gaps: list[str] = []
    python = sys.executable

    if present:
        checks.append(Check("text", [], files=present, reason="working-file conflict markers and LF line endings"))

    # Go formatting and targeted package tests.
    go_files = [
        name
        for name in present
        if name.startswith("backend/") and name.endswith(".go") and "/generated/" not in f"/{name}"
    ]
    if go_files:
        checks.append(
            Check(
                "go-format",
                ["gofmt", "-l", *[name.removeprefix("backend/") for name in go_files]],
                cwd="backend",
                files=go_files,
                reason="changed Go sources must be gofmt-formatted",
            )
        )

    go_packages = sorted(
        {str(PurePosixPath(name).parent) for name in selection if name.startswith("backend/") and name.endswith(".go")}
    )
    for package in go_packages:
        pkg_dir = root / package
        if pkg_dir.is_dir() and any(pkg_dir.glob("*.go")):
            module = pkg_dir
            while module != root / "backend" and not (module / "go.mod").is_file():
                module = module.parent
            rel_pkg = "." if pkg_dir == module else "./" + pkg_dir.relative_to(module).as_posix()
            checks.append(
                Check(
                    "go-test:" + package,
                    ["go", "test", "-count=1", rel_pkg],
                    cwd=module.relative_to(root).as_posix(),
                    reason="directly affected Go package; race/lint deferred to CI",
                )
            )
            if not any(pkg_dir.glob("*_test.go")):
                gaps.append(f"No Go tests in {package}; inspect consumers and report missing behavior evidence.")
        else:
            gaps.append(f"Removed Go package {package}; inspect consumers in CI.")

    # Frontend targeted lint, stylelint, and companion Vitest tests.
    fe_lint_files = [
        name
        for name in present
        if name.startswith(("frontend/src/", "frontend/checks/", "frontend/scripts/")) and name.endswith(JS_EXTS)
    ]
    if fe_lint_files:
        checks.append(
            Check(
                "frontend-lint",
                ["bunx", "eslint", "--max-warnings=0", *[name.removeprefix("frontend/") for name in fe_lint_files]],
                cwd="frontend",
                files=fe_lint_files,
                reason="targeted ESLint on changed frontend TypeScript/JS files",
            )
        )

    fe_css_files = [name for name in present if name.startswith("frontend/src/") and name.endswith(".css")]
    if fe_css_files:
        checks.append(
            Check(
                "frontend-stylelint",
                ["bunx", "stylelint", *[name.removeprefix("frontend/") for name in fe_css_files]],
                cwd="frontend",
                files=fe_css_files,
                reason="targeted Stylelint on changed frontend stylesheets",
            )
        )

    chosen_tests: dict[str, str] = {}
    for name in extra:
        if not selected_path(root, name).is_file() or not (is_frontend_test(name) or is_python_test(name)):
            raise ValueError(f"Explicit test must be an existing frontend or Python unit test: {name!r}")
        chosen_tests[name] = "explicit test selection"

    for name in selection:
        if is_frontend_test(name):
            if selected_path(root, name).is_file():
                chosen_tests.setdefault(name, "changed frontend unit test")
        elif name.startswith("frontend/src/") and name.endswith(JS_EXTS):
            stem = str(PurePosixPath(name).with_suffix(""))
            candidates = [f"{stem}{marker}{suffix}" for marker in (".test", ".spec") for suffix in JS_EXTS]
            found = [cand for cand in candidates if selected_path(root, cand).is_file()]
            for cand in found:
                chosen_tests.setdefault(cand, "same-directory frontend companion test")
            if not found:
                gaps.append(f"No companion test for {name}; inspect consumers or pass --tests-json.")
        elif name.endswith(".py"):
            found = _discover_python_companions(root, name)
            for cand in found:
                chosen_tests.setdefault(cand, "changed Python test or governance suite companion")
            if not found:
                gaps.append(f"No companion test for {name}; add unit tests or report missing coverage.")

    fe_tests = sorted(name for name in chosen_tests if is_frontend_test(name))
    if fe_tests:
        checks.append(
            Check(
                "frontend-tests",
                ["bunx", "vitest", "run", *[name.removeprefix("frontend/") for name in fe_tests]],
                cwd="frontend",
                files=fe_tests,
                reason="changed/companion frontend unit tests",
            )
        )

    for name in sorted(name for name in chosen_tests if is_python_test(name)):
        checks.append(
            Check(
                "python-test:" + name,
                [python, "-B", "-m", "unittest", name],
                files=[name],
                reason=chosen_tests[name],
            )
        )

    # Dedicated repository governance validators triggered by relevant paths.
    if any(name.endswith(".md") or name == "checks/docs/check_doc_links.py" for name in selection):
        checks.append(
            Check(
                "doc-links",
                [python, "-B", "checks/docs/check_doc_links.py"],
                reason="Markdown or link checker changed; scan all tracked local Markdown links",
            )
        )
    if any((name.startswith("docs/") and name.endswith(".md")) or name == "checks/docs/validate_docs_indexes.py" for name in selection):
        checks.append(
            Check(
                "docs-indexes",
                [python, "-B", "checks/docs/validate_docs_indexes.py"],
                reason="docs Markdown or index validator changed",
            )
        )
    if any(name.startswith("registries/") or name == "checks/repository/validate_shared_asset_registries.py" for name in selection):
        checks.append(
            Check(
                "shared-asset-registries",
                [python, "-B", "checks/repository/validate_shared_asset_registries.py"],
                reason="shared asset registry or validator changed",
            )
        )
    if any(
        name.startswith("deployments/security/") or name == "checks/repository/check_image_security.py"
        for name in selection
    ):
        checks.append(
            Check(
                "image-security-allowlist",
                [python, "-B", "checks/repository/check_image_security.py", "--check-allowlist"],
                reason="image security allowlist or checker changed",
            )
        )
    if any(name.startswith("deployments/docker-compose") for name in selection):
        checks.append(
            Check(
                "compose",
                [python, "-B", "checks/repository/check_suite.py", "--group", "compose"],
                reason="Docker Compose manifest changed",
            )
        )
    if any(
        name.startswith("backend/internal/store/sqlite/") or name == "checks/backend/check_sql_migrations.py"
        for name in selection
    ):
        checks.append(
            Check(
                "sql-migrations",
                [python, "-B", "checks/backend/check_sql_migrations.py"],
                reason="SQLite store or migration checker changed",
            )
        )
    if any(
        (name.startswith("backend/") and name.endswith(".go"))
        or name in {"checks/backend/check_file_size_budget.py", "checks/backend/file-size-baseline.json"}
        for name in selection
    ):
        checks.append(
            Check(
                "backend-file-size",
                [python, "-B", "checks/backend/check_file_size_budget.py"],
                reason="backend Go source or size baseline changed",
            )
        )

    # Broad-impact and unmapped change gaps.
    broad_names = {"Justfile", "bun.lock", "package.json", "go.mod", "go.sum"}
    for name in selection:
        base = PurePosixPath(name).name
        if (
            base in broad_names
            or base.startswith(("tsconfig", "Dockerfile"))
            or ".config." in name
            or name.startswith(("openapi/", "checks/openapi/", ".github/workflows/"))
        ):
            gaps.append(f"Broad impact: {name}; run scoped CI/contract checks before merge.")
        elif name.endswith((".sh", ".sql")) or name.startswith((".githooks-light/", ".githooks-standard/")):
            gaps.append(f"No automatic behavior-test mapping for {name}; verify script/hook behavior explicitly.")

    return {
        "scope": "local-working-tree",
        "files": selection,
        "tests": chosen_tests,
        "checks": [asdict(item) for item in checks],
        "gaps": gaps,
        "deferred": DEFERRED,
        "notice": "Local evidence only; full CI acceptance remains required.",
    }


def text_findings(root: Path, names: list[str]) -> list[str]:
    findings: list[str] = []
    for name in names:
        if not is_text_path(name):
            continue
        content = selected_path(root, name).read_bytes()
        if b"\x00" in content[:8192]:
            continue
        if CONFLICT_MARKER_RE.search(content):
            findings.append(f"{name}: unresolved merge conflict marker")
        if b"\r" in content:
            findings.append(f"{name}: CRLF line ending detected (use LF)")
    return findings


def _run_subprocess(argv: list[str], cwd: Path, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
    print(shlex.join(argv), flush=True)
    process = subprocess.Popen(
        argv,
        cwd=cwd,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        errors="replace",
        start_new_session=(os.name == "posix"),
    )
    try:
        stdout, stderr = process.communicate()
        return subprocess.CompletedProcess(argv, process.returncode, stdout, stderr)
    finally:
        stop_process_group(process)
        if process.stdout is not None:
            process.stdout.close()
        if process.stderr is not None:
            process.stderr.close()


def _write_report(path: Path, report: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    tmp.replace(path)


def execute(root: Path, plan: dict, report_path: str | None = None) -> int:
    failed = False
    report = {
        "schema_version": 1,
        "status": "incomplete",
        "scope": "local-working-tree",
        "plan": plan,
        "checks": [{**item, "status": "not_run"} for item in plan["checks"]],
        "notice": plan["notice"],
    }
    out_path = Path(report_path).resolve() if report_path else None
    started = time.monotonic()
    if out_path:
        _write_report(out_path, report)

    env = {**clean_environment(), "PYTHONDONTWRITEBYTECODE": "1"}
    for item, evidence in zip(plan["checks"], report["checks"]):
        check_started = time.monotonic()
        evidence["status"] = "running"
        if out_path:
            _write_report(out_path, report)
        print(f"[{item['name']}] {item['reason']}", flush=True)
        try:
            if item["name"] == "text":
                findings = text_findings(root, item["files"])
                if findings:
                    raise RuntimeError("\n".join(findings))
            else:
                command = list(item["command"])
                if shutil.which(command[0]) is None:
                    raise RuntimeError(f"Missing {command[0]}; prepare toolchain via `just setup`.")
                if command[0] in {"bun", "bunx"} and not (root / "node_modules").is_dir():
                    raise RuntimeError("Missing frontend dependencies; run `bun install --frozen-lockfile`.")
                result = _run_subprocess(command, root / item["cwd"], env)
                if result.stdout:
                    print(result.stdout, end="", flush=True)
                if result.stderr:
                    print(result.stderr, end="", file=sys.stderr, flush=True)
                if result.returncode != 0 or (item["name"] == "go-format" and result.stdout.strip()):
                    raise RuntimeError(f"Check exited with status {result.returncode}")
                if item["name"].startswith("go-test:") and "[no test files]" in result.stdout:
                    raise RuntimeError("Selected Go package has no test files; behavior remains unverified.")
            evidence["status"] = "passed"
            print(f"passed: {item['name']}", flush=True)
        except (OSError, RuntimeError) as error:
            failed = True
            evidence.update(status="failed", error=str(error))
            print(f"failed: {item['name']}: {error}", file=sys.stderr, flush=True)
        finally:
            evidence["elapsed_seconds"] = round(time.monotonic() - check_started, 3)
            if out_path:
                _write_report(out_path, report)

    if not plan["checks"]:
        print("No local checks planned (working tree has no changed files).")
    report["status"] = "failed" if failed else ("unverified" if plan["gaps"] else "passed")
    report["elapsed_seconds"] = round(time.monotonic() - started, 3)
    if out_path:
        _write_report(out_path, report)
    print(plan["notice"])
    return int(failed)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--files-json", help="JSON array of repository-relative file paths")
    parser.add_argument("--tests-json", help="JSON array of explicit frontend/Python test paths")
    parser.add_argument("--report", help="Write atomic JSON execution evidence to this path")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--execute", action="store_true", help="execute planned local checks")
    mode.add_argument("--plan", action="store_true", help="print plan without executing (default)")
    parser.add_argument("--json", action="store_true", help="machine-readable JSON preview (default for --plan)")
    parser.add_argument("files", nargs="*", help="optional explicit repository-relative file paths")
    args = parser.parse_args(argv)

    if args.execute and args.json:
        parser.error("--json is a preview mode; omit --execute")
    if args.report and not args.execute:
        parser.error("--report requires --execute")
    if args.files_json and args.files:
        parser.error("use either --files-json or positional files, not both")

    try:
        root = repository()
        explicit_files = read_selection(args.files_json) if args.files_json else (args.files or None)
        plan = build_plan(root, explicit_files, read_selection(args.tests_json))
        print(json.dumps(plan, ensure_ascii=True, indent=2), flush=True)
        return execute(root, plan, args.report) if args.execute else 0
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"Local validation failed: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("Local validation interrupted.", file=sys.stderr)
        return 130


if __name__ == "__main__":
    raise SystemExit(main())
