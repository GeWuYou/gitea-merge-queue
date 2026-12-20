#!/usr/bin/env python3
"""Scan MergeRail container images using a reviewed, expiring HIGH vulnerability allowlist."""

from __future__ import annotations

import argparse
from dataclasses import dataclass
from datetime import datetime, timezone
import html
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


ALLOWLIST_PATH = Path(__file__).resolve().parents[2] / "deployments/security/image-vulnerability-allowlist.json"
ALLOWED_COMPONENTS = frozenset({"server", "updater"})


class ScanError(ValueError):
    """A controlled diagnostic containing no scanner output or report values."""


def required_text(record: dict, key: str) -> str:
    value = record.get(key)
    if not isinstance(value, str) or not value.strip():
        raise ScanError(f"invalid or missing {key}")
    return value


def safe_text(value: str) -> str:
    """Keep report values on one line and inert in logs and Markdown summaries."""
    value = "".join(character if character.isprintable() else " " for character in value)
    return html.escape(value).replace("|", "&#124;").replace("`", "&#96;")


@dataclass(frozen=True)
class ExceptionRule:
    id: str
    component: str
    target: str
    type: str
    severity: str
    owner: str
    reason: str
    tracking: str
    expires_at: datetime
    vulnerability_ids: tuple[str, ...] = ()
    package_names: tuple[str, ...] = ()

    def matches(
        self,
        component: str,
        target: str,
        kind: str,
        severity: str,
        vulnerability: str,
        package: str,
        now: datetime,
    ) -> bool:
        return (
            (component, target, kind, severity) == (self.component, self.target, self.type, self.severity)
            and now < self.expires_at
            and (not self.vulnerability_ids or vulnerability in self.vulnerability_ids)
            and (not self.package_names or package in self.package_names)
        )


def unique_json_keys(pairs: list[tuple[str, object]]) -> dict:
    result: dict = {}
    for key, value in pairs:
        if key in result:
            raise ScanError("duplicate JSON key in allowlist")
        result[key] = value
    return result


def load_allowlist(path: Path = ALLOWLIST_PATH) -> tuple[ExceptionRule, ...]:
    data = json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique_json_keys)
    if (
        not isinstance(data, dict)
        or set(data) != {"schema_version", "exceptions"}
        or type(data["schema_version"]) is not int
        or data["schema_version"] != 1
        or not isinstance(data["exceptions"], list)
    ):
        raise ScanError("invalid allowlist schema")
    required = {"id", "component", "target", "type", "severity", "owner", "reason", "tracking", "expires_at"}
    optional = {"vulnerability_ids", "package_names"}
    identifiers: set[str] = set()
    rules: list[ExceptionRule] = []
    for entry in data["exceptions"]:
        if not isinstance(entry, dict) or not required <= entry.keys() or entry.keys() - required - optional:
            raise ScanError("invalid allowlist entry fields")
        values = {key: required_text(entry, key) for key in required}
        if any(value != value.strip() or not value.isprintable() for value in values.values()):
            raise ScanError("allowlist fields must be single-line text without surrounding whitespace")
        if values["id"] in identifiers:
            raise ScanError("duplicate allowlist id")
        identifiers.add(values["id"])
        if values["component"] not in ALLOWED_COMPONENTS or values["severity"] != "HIGH":
            raise ScanError("allowlist supports only server/updater HIGH vulnerabilities")
        for key in ("target", "type"):
            if any(character in values[key] for character in "*?[]"):
                raise ScanError("allowlist selectors must be exact, without wildcards")
        try:
            expires = datetime.fromisoformat(values.pop("expires_at"))
        except ValueError as error:
            raise ScanError("invalid allowlist expiry timestamp") from error
        if expires.tzinfo is None:
            raise ScanError("allowlist expiry must include a timezone")
        filters: dict[str, tuple[str, ...]] = {}
        for key in optional:
            if key not in entry:
                continue
            items = entry[key]
            if (
                not isinstance(items, list)
                or not items
                or any(
                    not isinstance(item, str)
                    or not item.strip()
                    or item != item.strip()
                    or not item.isprintable()
                    or any(c in item for c in "*?[]")
                    for item in items
                )
                or len(set(items)) != len(items)
            ):
                raise ScanError("invalid allowlist exact-match filter")
            filters[key] = tuple(items)
        rules.append(ExceptionRule(**values, expires_at=expires, **filters))
    return tuple(rules)


def utc_now() -> datetime:
    return datetime.now(timezone.utc)


def evaluate_report(
    report: object,
    component: str,
    now: datetime,
    rules: tuple[ExceptionRule, ...],
) -> tuple[list[str], list[str]]:
    """Return warnings and blockers; reject incomplete or unsupported scan reports."""
    if component not in ALLOWED_COMPONENTS or now.tzinfo is None:
        raise ScanError("invalid scan policy context")
    if not isinstance(report, dict) or report.get("SchemaVersion") != 2:
        raise ScanError("unsupported Trivy report schema")
    if report.get("ArtifactType") != "container_image":
        raise ScanError("expected a container image report")
    results = report.get("Results")
    if not isinstance(results, list) or not results:
        raise ScanError("missing image scan results")
    warnings: list[str] = []
    blockers: list[str] = []
    for result in results:
        if not isinstance(result, dict):
            raise ScanError("invalid scan result")
        target = required_text(result, "Target")
        # Trivy secret results have Class=secret and intentionally omit Type.
        result_type = "secret" if result.get("Class") == "secret" else required_text(result, "Type")
        for key in ("Vulnerabilities", "Secrets"):
            findings = result.get(key, [])
            if not isinstance(findings, list):
                raise ScanError(f"invalid {key} list")
            for finding in findings:
                if not isinstance(finding, dict):
                    raise ScanError("invalid scan finding")
                severity = required_text(finding, "Severity")
                # The scanner is explicitly limited to these severities. Unknown
                # shapes/severities must never silently become a clean report.
                if severity not in {"HIGH", "CRITICAL"}:
                    raise ScanError("unexpected finding severity")
                if key == "Secrets":
                    # Never print Match, Code, or other secret-bearing fields.
                    blockers.append(f"{severity} secret finding (content redacted)")
                    continue
                vulnerability = required_text(finding, "VulnerabilityID")
                package = required_text(finding, "PkgName")
                installed = required_text(finding, "InstalledVersion")
                fixed = finding.get("FixedVersion", "")
                if not isinstance(fixed, str):
                    raise ScanError("invalid FixedVersion")
                message = safe_text(
                    f"{target}: {severity} {vulnerability}; {package} {installed}; "
                    f"fixed={fixed or 'not available'}"
                )
                matched = [
                    rule
                    for rule in rules
                    if rule.matches(component, target, result_type, severity, vulnerability, package, now)
                ]
                if matched:
                    # Report every matching rule so overlaps cannot hide a later expiry.
                    details = "; ".join(
                        safe_text(
                            f"exception={rule.id}; owner={rule.owner}; reason={rule.reason}; "
                            f"tracking={rule.tracking}; expires={rule.expires_at.isoformat()}"
                        )
                        for rule in matched
                    )
                    warnings.append(f"{message}; {details}")
                else:
                    blockers.append(message)
    return warnings, blockers


def scan_image(image: str) -> object:
    with tempfile.TemporaryDirectory(prefix="mergerail-image-security-") as directory:
        report_path = Path(directory) / "report.json"
        # Exit code 0 means scanning succeeded, NOT that policy passed. Policy is applied
        # only after validating the complete report; execution failures stay fatal.
        result = subprocess.run(
            [
                "trivy",
                "image",
                "--exit-code",
                "0",
                "--severity",
                "HIGH,CRITICAL",
                "--ignore-unfixed",
                "--scanners",
                "vuln,secret",
                "--format",
                "json",
                "--output",
                str(report_path),
                image,
            ],
            capture_output=True,
            text=True,
            check=False,
        )
        if result.returncode != 0:
            # Raw scanner output can contain sensitive image references or data.
            raise ScanError(f"Trivy execution failed (exit {result.returncode}); report not accepted")
        return json.loads(report_path.read_text(encoding="utf-8"))


def publish_summary(component: str, warnings: list[str], blockers: list[str]) -> None:
    lines = [
        f"### {component.upper()} image security",
        "",
        f"Warnings: {len(warnings)}; blockers: {len(blockers)}.",
        "",
        *[f"- WARNING: {message}" for message in warnings],
        *[f"- BLOCKED: {message}" for message in blockers],
        "",
    ]
    text = "\n".join(lines)
    print(text)
    if warnings:
        print("::warning::HIGH vulnerabilities temporarily allowlisted; see summary for owners and expiry dates.")
    summary_path = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary_path:
        with Path(summary_path).open("a", encoding="utf-8") as summary:
            summary.write(text + "\n")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--component", choices=("server", "updater"))
    parser.add_argument("--check-allowlist", action="store_true", help="validate configuration without scanning")
    parser.add_argument("--allowlist", default=str(ALLOWLIST_PATH), help="path to image vulnerability allowlist JSON")
    parser.add_argument("image", nargs="?")
    args = parser.parse_args(argv)
    if args.check_allowlist:
        if args.component or args.image:
            parser.error("--check-allowlist cannot be combined with an image or component")
    elif not args.component or not args.image:
        parser.error("--component and image are required for scanning")
    try:
        rules = load_allowlist(Path(args.allowlist))
        if args.check_allowlist:
            print(f"Image vulnerability allowlist valid: {len(rules)} entries.")
            return 0
        report = scan_image(args.image)
        warnings, blockers = evaluate_report(report, args.component, utc_now(), rules)
        publish_summary(args.component, warnings, blockers)
    except ScanError as error:
        print(f"Image security check failed: {error}.", file=sys.stderr)
        return 2
    except (OSError, ValueError) as error:
        # Do not echo report contents, secret matches, or scanner stderr.
        print(f"Image security check failed ({type(error).__name__}); no scan accepted.", file=sys.stderr)
        return 2
    return 1 if blockers else 0


if __name__ == "__main__":
    sys.exit(main())
