#!/usr/bin/env python3
"""Unified MergeRail repository governance and Compose check runner.

Runs fixed project checks to completion, isolates process groups, writes an atomic
JSON report under .artifacts/checks/<group>/report.json, and appends Markdown
summaries to GITHUB_STEP_SUMMARY when running in GitHub Actions.
"""

from __future__ import annotations

import argparse
from concurrent.futures import FIRST_COMPLETED, Future, ThreadPoolExecutor, wait
from dataclasses import dataclass, field
import json
import os
from pathlib import Path
import shlex
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time


ROOT = Path(__file__).resolve().parents[2]
GIT_ENV_STRIP = frozenset({"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY"})


@dataclass(frozen=True)
class Check:
    name: str
    command: tuple[str, ...]
    cwd: str = "."
    requires: tuple[str, ...] = ()
    env: dict[str, str] = field(default_factory=dict)
    exclusive: bool = False


def check(
    name: str,
    *command: str,
    cwd: str = ".",
    requires: tuple[str, ...] = (),
    env: dict[str, str] | None = None,
    exclusive: bool = False,
) -> Check:
    return Check(name, command, cwd, tuple(requires), env or {}, exclusive)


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
            pgid = os.getpgid(process.pid)
            os.killpg(pgid, signal.SIGTERM)
        else:
            process.terminate()
    except (ProcessLookupError, PermissionError, OSError):
        return
    try:
        process.wait(timeout=3)
    except subprocess.TimeoutExpired:
        try:
            if os.name == "posix":
                pgid = os.getpgid(process.pid)
                os.killpg(pgid, signal.SIGKILL)
            else:
                process.kill()
        except (ProcessLookupError, PermissionError, OSError):
            pass
        try:
            process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            pass


def groups() -> dict[str, list[Check]]:
    python = sys.executable
    return {
        "governance": [
            check("doc-links", python, "-B", "checks/docs/check_doc_links.py"),
            check("docs-indexes", python, "-B", "checks/docs/validate_docs_indexes.py"),
            check("shared-asset-registries", python, "-B", "checks/repository/validate_shared_asset_registries.py"),
            check("backend-file-size", python, "-B", "checks/backend/check_file_size_budget.py"),
            check("ai-native-parity", python, "-B", "checks/backend/check_ai_native_parity.py"),
            check("sql-migrations", python, "-B", "checks/backend/check_sql_migrations.py"),
            check("image-security-allowlist", python, "-B", "checks/repository/check_image_security.py", "--check-allowlist"),
            check("backend-check-tests", python, "-B", "-m", "unittest", "checks/backend/test_checks.py"),
            check("ai-native-parity-tests", python, "-B", "-m", "unittest", "checks/backend/test_ai_native_parity.py"),
            check("openapi-breaking-tests", python, "-B", "-m", "unittest", "checks/openapi/test_check_breaking.py"),
            check("semver-tests", python, "-B", "-m", "unittest", "scripts/test_calc_next_version.py"),
            check("docs-check-tests", python, "-B", "-m", "unittest", "checks/docs/test_validate_docs_indexes.py"),
            check("repository-check-tests", python, "-B", "-m", "unittest", "checks/repository/test_repository_checks.py"),
        ],
        "identifiers": [
            check("backend-identifiers", "go", "run", "./cmd/id-check", cwd="backend"),
            check("frontend-identifiers", "bun", "run", "identifiers:check", cwd="frontend"),
        ],
        "compose": [
            check(
                "compose-standalone",
                python,
                "-B",
                "checks/repository/check_suite.py",
                "--validate-compose",
                "deployments/docker-compose.standalone.yml",
            ),
            check(
                "compose-forge-sidecar",
                python,
                "-B",
                "checks/repository/check_suite.py",
                "--validate-compose",
                "deployments/docker-compose.forge-sidecar.yml",
            ),
        ],
    }


def validate_checks(checks: list[Check]) -> None:
    seen: set[str] = set()
    for item in checks:
        if item.name in seen or not item.command or not set(item.requires) <= seen:
            raise ValueError("Check names must be unique and prerequisites must precede their consumers")
        seen.add(item.name)


def validate_compose_file(root: Path, compose_rel: str) -> int:
    compose_path = (root / compose_rel).resolve()
    if not compose_path.is_file():
        print(f"Compose manifest not found: {compose_rel}", file=sys.stderr)
        return 1
    if shutil.which("docker") is None:
        print("Missing docker CLI required for compose validation.", file=sys.stderr)
        return 1
    env = {
        **clean_environment(),
        "MERGERAIL_UPDATE_EXECUTOR_TOKEN": "compose-validation-dummy-token",
        "MERGERAIL_UPDATER_CLEANUP_DEFAULT": "true",
    }
    # Supply an isolated temporary project directory containing an empty .env so
    # `env_file: [.env]` validates cleanly without mutating the repository tree.
    with tempfile.TemporaryDirectory(prefix="mergerail-compose-check-") as temp_dir:
        (Path(temp_dir) / ".env").write_text("", encoding="utf-8")
        proc = subprocess.run(
            [
                "docker",
                "compose",
                "--project-directory",
                temp_dir,
                "-f",
                str(compose_path),
                "--profile",
                "self-update",
                "config",
                "-q",
            ],
            cwd=root,
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
    if proc.stdout:
        print(proc.stdout, end="")
    if proc.stderr:
        print(proc.stderr, end="", file=sys.stderr)
    if proc.returncode == 0:
        print(f"✓ Compose config valid: {compose_rel}")
    return proc.returncode


def _execute_check(
    item: Check,
    *,
    root: Path,
    report_dir: Path,
    group: str,
    deadline: float | None,
    live_stdout: bool,
    active_processes: set[subprocess.Popen[str]],
    process_lock: threading.Lock,
    print_lock: threading.Lock,
) -> tuple[dict, bool]:
    """Execute one check command cleanly with watchdog and process-group teardown."""
    record: dict = {"name": item.name, "command": list(item.command), "cwd": item.cwd, "duration_seconds": 0}
    log_path = report_dir / f"{item.name}.log"
    record["log"] = str(log_path)
    header = f"\n[{group}/{item.name}] {shlex.join(item.command)}"
    if live_stdout:
        print(header, flush=True)
    else:
        with print_lock:
            print(f"[start {group}/{item.name}] {shlex.join(item.command)}", flush=True)
    started = time.monotonic()
    process: subprocess.Popen[str] | None = None
    watchdog: threading.Timer | None = None
    expired = threading.Event()
    interrupted = False
    buffered_lines: list[str] = []
    try:
        with log_path.open("w", encoding="utf-8") as output:
            process = subprocess.Popen(
                item.command,
                cwd=root / item.cwd,
                env={**clean_environment(), **item.env, "PYTHONDONTWRITEBYTECODE": "1"},
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
                errors="replace",
                start_new_session=(os.name == "posix"),
            )
            with process_lock:
                active_processes.add(process)
            if deadline is not None:
                def expire() -> None:
                    expired.set()
                    if process is not None:
                        stop_process_group(process)

                watchdog = threading.Timer(max(0.0, deadline - time.monotonic()), expire)
                watchdog.daemon = True
                watchdog.start()
            assert process.stdout is not None
            for line in process.stdout:
                output.write(line)
                if live_stdout:
                    print(line, end="", flush=True)
                else:
                    buffered_lines.append(line)
            code = process.wait()
            record.update(
                status="passed" if code == 0 and not expired.is_set() else "failed",
                exit_code=code,
            )
            if expired.is_set():
                record["reason"] = "check group deadline exceeded"
    except (OSError, subprocess.SubprocessError) as error:
        record.update(status="failed", reason=str(error))
        if live_stdout:
            print(str(error), file=sys.stderr)
        else:
            buffered_lines.append(str(error) + "\n")
    except KeyboardInterrupt:
        interrupted = True
        record.update(status="cancelled", reason="run interrupted")
    finally:
        if watchdog is not None:
            watchdog.cancel()
            if watchdog.ident is not None:
                watchdog.join()
        if process is not None:
            with process_lock:
                active_processes.discard(process)
            stop_process_group(process)
            if process.stdout is not None:
                process.stdout.close()
        if expired.is_set() and record.get("status") != "cancelled":
            record.update(status="failed", reason="check group deadline exceeded")
        record["duration_seconds"] = round(time.monotonic() - started, 3)
        if not live_stdout:
            with print_lock:
                print(header, flush=True)
                for line in buffered_lines:
                    print(line, end="", flush=True)
    return record, interrupted


def run_checks(
    checks: list[Check],
    *,
    root: Path,
    report_dir: Path,
    group: str,
    timeout_seconds: float | None = None,
    max_workers: int = 1,
) -> dict:
    validate_checks(checks)
    if timeout_seconds is not None and timeout_seconds <= 0:
        raise ValueError("Check group timeout must be positive")
    if max_workers < 1:
        raise ValueError("Check worker count must be positive")
    deadline = time.monotonic() + timeout_seconds if timeout_seconds is not None else None
    report_dir.mkdir(parents=True, exist_ok=True)
    rev_proc = subprocess.run(
        ["git", "rev-parse", "HEAD"],
        cwd=root,
        capture_output=True,
        text=True,
        env=clean_environment(),
        check=False,
    )
    revision = rev_proc.stdout.strip() if rev_proc.returncode == 0 else ""
    report: dict = {"schema_version": 1, "group": group, "revision": revision, "complete": False, "checks": []}
    report_file = report_dir / "report.json"

    def save() -> None:
        temporary = report_file.with_suffix(".tmp")
        temporary.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
        temporary.replace(report_file)

    save()
    outcomes: dict[str, str] = {}
    records: dict[int, dict] = {}
    interrupted = False
    active_processes: set[subprocess.Popen[str]] = set()
    process_lock = threading.Lock()
    print_lock = threading.Lock()

    def record_outcome(index: int, name: str, record: dict) -> None:
        outcomes[name] = record["status"]
        records[index] = record
        report["checks"] = [records[idx] for idx in sorted(records)]
        save()

    if max_workers == 1:
        for index, item in enumerate(checks):
            record: dict = {"name": item.name, "command": list(item.command), "cwd": item.cwd, "duration_seconds": 0}
            blocked = [name for name in item.requires if outcomes[name] != "passed"]
            if interrupted:
                record.update(status="cancelled", reason="run interrupted")
            elif deadline is not None and time.monotonic() >= deadline:
                record.update(status="blocked", reason="check group deadline exceeded")
            elif blocked:
                record.update(status="blocked", reason="prerequisites: " + ", ".join(blocked))
            else:
                record, item_interrupted = _execute_check(
                    item,
                    root=root,
                    report_dir=report_dir,
                    group=group,
                    deadline=deadline,
                    live_stdout=True,
                    active_processes=active_processes,
                    process_lock=process_lock,
                    print_lock=print_lock,
                )
                if item_interrupted:
                    interrupted = True
            record_outcome(index, item.name, record)
    else:
        pending = list(enumerate(checks))
        running: dict[Future[tuple[dict, bool]], tuple[int, Check]] = {}
        try:
            with ThreadPoolExecutor(max_workers=max_workers) as pool:
                while pending or running:
                    progress = True
                    while progress:
                        progress = False
                        next_pending: list[tuple[int, Check]] = []
                        for index, item in pending:
                            if interrupted:
                                record_outcome(
                                    index,
                                    item.name,
                                    {
                                        "name": item.name,
                                        "command": list(item.command),
                                        "cwd": item.cwd,
                                        "duration_seconds": 0,
                                        "status": "cancelled",
                                        "reason": "run interrupted",
                                    },
                                )
                                progress = True
                            elif any(req in outcomes and outcomes[req] != "passed" for req in item.requires):
                                blocked = [req for req in item.requires if outcomes.get(req) != "passed"]
                                record_outcome(
                                    index,
                                    item.name,
                                    {
                                        "name": item.name,
                                        "command": list(item.command),
                                        "cwd": item.cwd,
                                        "duration_seconds": 0,
                                        "status": "blocked",
                                        "reason": "prerequisites: " + ", ".join(blocked),
                                    },
                                )
                                progress = True
                            elif (
                                deadline is not None
                                and time.monotonic() >= deadline
                                and all(req in outcomes for req in item.requires)
                            ):
                                record_outcome(
                                    index,
                                    item.name,
                                    {
                                        "name": item.name,
                                        "command": list(item.command),
                                        "cwd": item.cwd,
                                        "duration_seconds": 0,
                                        "status": "blocked",
                                        "reason": "check group deadline exceeded",
                                    },
                                )
                                progress = True
                            else:
                                next_pending.append((index, item))
                        pending = next_pending
                    running_exclusive = any(item.exclusive for _, item in running.values())
                    if not running_exclusive and not interrupted:
                        remaining: list[tuple[int, Check]] = []
                        for index, item in pending:
                            if all(req in outcomes for req in item.requires) and len(running) < max_workers:
                                if item.exclusive and running:
                                    remaining.append((index, item))
                                    continue
                                if any(active.exclusive for _, active in running.values()):
                                    remaining.append((index, item))
                                    continue
                                future = pool.submit(
                                    _execute_check,
                                    item,
                                    root=root,
                                    report_dir=report_dir,
                                    group=group,
                                    deadline=deadline,
                                    live_stdout=False,
                                    active_processes=active_processes,
                                    process_lock=process_lock,
                                    print_lock=print_lock,
                                )
                                running[future] = (index, item)
                            else:
                                remaining.append((index, item))
                        pending = remaining
                    if not running:
                        continue
                    done, _ = wait(running, return_when=FIRST_COMPLETED)
                    for future in done:
                        index, item = running.pop(future)
                        record, item_interrupted = future.result()
                        if item_interrupted:
                            interrupted = True
                        record_outcome(index, item.name, record)
        except KeyboardInterrupt:
            interrupted = True
            with process_lock:
                for process in list(active_processes):
                    stop_process_group(process)
            for index, item in pending:
                if index not in records:
                    record_outcome(
                        index,
                        item.name,
                        {
                            "name": item.name,
                            "command": list(item.command),
                            "cwd": item.cwd,
                            "duration_seconds": 0,
                            "status": "cancelled",
                            "reason": "run interrupted",
                        },
                    )

    report["complete"] = not interrupted
    report["passed"] = bool(checks) and not interrupted and all(value == "passed" for value in outcomes.values())
    save()
    summary = "\n".join(
        f"- {r['status']}: {r['name']} ({r['duration_seconds']}s)"
        + (f" — {r['reason']}" if "reason" in r else "")
        for r in report["checks"]
    )
    print(f"\n{group} results\n{summary}\nReport: {report_file}", flush=True)
    summary_path = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary_path:
        with open(summary_path, "a", encoding="utf-8") as output:
            output.write(f"\n### {group}\n\n{summary}\n")
    return report


def main(argv: list[str] | None = None) -> int:
    all_groups = groups()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--group", choices=tuple(all_groups), default="governance")
    parser.add_argument("--plan", action="store_true", help="print check plan as JSON without executing")
    parser.add_argument("--workers", type=int, default=None, help="override parallel worker count")
    parser.add_argument("--timeout", type=float, default=None, help="optional group timeout in seconds")
    parser.add_argument("--report-dir", default=None, help="override output directory for report.json and logs")
    parser.add_argument("--validate-compose", default=None, help="validate a single Compose file with dummy env")
    args = parser.parse_args(argv)

    if args.validate_compose is not None:
        return validate_compose_file(ROOT, args.validate_compose)

    checks = all_groups[args.group]
    validate_checks(checks)
    if args.plan:
        print(
            json.dumps(
                [
                    {"name": c.name, "command": list(c.command), "cwd": c.cwd, "requires": list(c.requires)}
                    for c in checks
                ],
                indent=2,
            )
        )
        return 0

    def interrupt(_signal: int, _frame: object) -> None:
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, interrupt)
    workers = args.workers if args.workers is not None else (4 if args.group == "governance" else 1)
    report_dir = Path(args.report_dir) if args.report_dir else (ROOT / ".artifacts" / "checks" / args.group)
    report = run_checks(
        checks,
        root=ROOT,
        report_dir=report_dir,
        group=args.group,
        timeout_seconds=args.timeout,
        max_workers=workers,
    )
    return 0 if report["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
