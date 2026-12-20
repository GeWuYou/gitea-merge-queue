"""Unit tests for MergeRail repository governance checkers."""

from __future__ import annotations

from datetime import datetime, timezone
import importlib.util
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock


REPO_ROOT = Path(__file__).resolve().parents[2]


def _load(name: str, rel_path: str):
    path = REPO_ROOT / rel_path
    spec = importlib.util.spec_from_file_location(name, path)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


image_sec = _load("check_image_security", "checks/repository/check_image_security.py")
registries = _load("validate_shared_asset_registries", "checks/repository/validate_shared_asset_registries.py")
check_suite = _load("check_suite", "checks/repository/check_suite.py")
local_val = _load("local_validation", "checks/repository/local_validation.py")


class ImageSecurityTests(unittest.TestCase):
    def _sample_rule(self, **overrides):
        base = {
            "id": "exc-alpine-openssl-2026",
            "component": "server",
            "target": "mergerail:ci (alpine 3.25.0)",
            "type": "alpine",
            "severity": "HIGH",
            "owner": "security-maintainers",
            "reason": "Waiting on upstream Alpine rebuild",
            "tracking": "https://github.com/GeWuYou/mergerail/issues/1",
            "expires_at": "2030-01-01T00:00:00+00:00",
            "vulnerability_ids": ["CVE-2026-0001"],
            "package_names": ["openssl"],
        }
        base.update(overrides)
        return base

    def _sample_report(self, *, vulns=None, secrets=None):
        results = [
            {
                "Target": "mergerail:ci (alpine 3.25.0)",
                "Type": "alpine",
                "Vulnerabilities": vulns if vulns is not None else [],
            }
        ]
        if secrets is not None:
            results.append(
                {
                    "Target": "etc/config.yaml",
                    "Class": "secret",
                    "Secrets": secrets,
                }
            )
        return {"SchemaVersion": 2, "ArtifactType": "container_image", "Results": results}

    def test_repo_allowlist_is_valid(self) -> None:
        self.assertEqual(image_sec.main(["--check-allowlist"]), 0)

    def test_allowlist_rejects_invalid_component_severity_wildcards_and_naive_expiry(self) -> None:
        invalid_cases = [
            self._sample_rule(component="api"),
            self._sample_rule(severity="CRITICAL"),
            self._sample_rule(target="mergerail:*"),
            self._sample_rule(type="alp*"),
            self._sample_rule(expires_at="2030-01-01T00:00:00"),
            self._sample_rule(vulnerability_ids=["CVE-2026-*"]),
            self._sample_rule(package_names=[]),
        ]
        for entry in invalid_cases:
            with tempfile.TemporaryDirectory() as td:
                path = Path(td) / "allowlist.json"
                path.write_text(json.dumps({"schema_version": 1, "exceptions": [entry]}), encoding="utf-8")
                with self.assertRaises(image_sec.ScanError):
                    image_sec.load_allowlist(path)

    def test_allowlist_rejects_duplicate_json_keys(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            path = Path(td) / "allowlist.json"
            path.write_text('{"schema_version": 1, "schema_version": 1, "exceptions": []}', encoding="utf-8")
            with self.assertRaises(image_sec.ScanError):
                image_sec.load_allowlist(path)

    def test_evaluate_report_handles_active_expired_critical_and_redacted_secrets(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            path = Path(td) / "allowlist.json"
            path.write_text(json.dumps({"schema_version": 1, "exceptions": [self._sample_rule()]}), encoding="utf-8")
            rules = image_sec.load_allowlist(path)

        vuln_high = {
            "Severity": "HIGH",
            "VulnerabilityID": "CVE-2026-0001",
            "PkgName": "openssl",
            "InstalledVersion": "3.0.0",
            "FixedVersion": "3.0.1",
        }
        report = self._sample_report(vulns=[vuln_high])

        # Active exception downgrades HIGH to warning.
        before_expiry = datetime(2029, 12, 31, tzinfo=timezone.utc)
        warnings, blockers = image_sec.evaluate_report(report, "server", before_expiry, rules)
        self.assertEqual(len(warnings), 1)
        self.assertEqual(blockers, [])

        # Expired exception becomes a blocker.
        after_expiry = datetime(2030, 1, 2, tzinfo=timezone.utc)
        warnings, blockers = image_sec.evaluate_report(report, "server", after_expiry, rules)
        self.assertEqual(warnings, [])
        self.assertEqual(len(blockers), 1)

        # CRITICAL and Secrets always block; secret content is redacted.
        secret_value = "SUPER_SECRET_TOKEN_VALUE_12345"
        report_mixed = self._sample_report(
            vulns=[{**vuln_high, "Severity": "CRITICAL"}],
            secrets=[{"Severity": "HIGH", "Match": secret_value, "Title": secret_value}],
        )
        warnings, blockers = image_sec.evaluate_report(report_mixed, "server", before_expiry, rules)
        self.assertEqual(warnings, [])
        self.assertEqual(len(blockers), 2)
        self.assertTrue(all(secret_value not in item for item in blockers))
        self.assertIn("HIGH secret finding (content redacted)", blockers)

    def test_evaluate_report_fails_closed_on_malformed_report_or_scanner_failure(self) -> None:
        now = datetime(2026, 12, 20, tzinfo=timezone.utc)
        for bad in (
            {"SchemaVersion": 1, "ArtifactType": "container_image", "Results": []},
            {"SchemaVersion": 2, "ArtifactType": "filesystem", "Results": [{"Target": "x", "Type": "alpine"}]},
            {"SchemaVersion": 2, "ArtifactType": "container_image", "Results": []},
        ):
            with self.assertRaises(image_sec.ScanError):
                image_sec.evaluate_report(bad, "server", now, ())

        with mock.patch.object(image_sec, "scan_image", side_effect=image_sec.ScanError("trivy boom")):
            rc = image_sec.main(["--component", "server", "mergerail:ci"])
            self.assertEqual(rc, 2)


class SharedAssetRegistryTests(unittest.TestCase):
    def test_repo_registries_pass(self) -> None:
        self.assertEqual(registries.validate_registries(REPO_ROOT), [])
        self.assertEqual(registries.main(["--repo-root", str(REPO_ROOT)]), 0)

    def test_negative_cases_are_rejected(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            (root / "frontend/src/components").mkdir(parents=True)
            (root / "frontend/src/components/Good.tsx").write_text("export {}\n", encoding="utf-8")
            (root / "frontend/dist").mkdir(parents=True)
            (root / "frontend/dist/out.js").write_text("", encoding="utf-8")
            (root / "backend/internal/api/generated").mkdir(parents=True)
            (root / "backend/internal/api/generated/api.gen.go").write_text("package generated\n", encoding="utf-8")
            (root / "registries").mkdir()

            bad_frontend = {
                "schema_version": 1,
                "updated_at": "2026-12-20",
                "assets": [
                    {
                        "name": "DupAsset",
                        "type": "frontend-component",
                        "path": "frontend/src/components/Good.tsx",
                        "owner": "frontend",
                        "purpose": "Valid asset",
                        "use_when": ["UI lists"],
                        "do_not_use_when": ["Static banners"],
                    },
                    {
                        "name": "BadDist",
                        "type": "frontend-utility",
                        "path": "frontend/dist/out.js",
                        "owner": "frontend",
                        "purpose": "Forbidden dist",
                        "use_when": ["Never"],
                        "do_not_use_when": ["Always"],
                    },
                ],
            }
            bad_backend = {
                "schema_version": 1,
                "updated_at": "2026-12-20",
                "assets": [
                    {
                        "name": "DupAsset",
                        "type": "backend-contract",
                        "path": "backend/internal/api/generated/api.gen.go",
                        "owner": "backend",
                        "purpose": "Duplicate + generated",
                        "use_when": ["Never"],
                        "do_not_use_when": ["Always"],
                    },
                    {
                        "name": "MissingPath",
                        "type": "backend-runtime-helper",
                        "path": "backend/internal/missing/file.go",
                        "owner": "backend",
                        "purpose": "Missing file",
                        "use_when": ["Never"],
                        "do_not_use_when": ["Always"],
                    },
                ],
            }
            (root / "registries/frontend-shared-assets.json").write_text(json.dumps(bad_frontend), encoding="utf-8")
            (root / "registries/backend-shared-assets.json").write_text(json.dumps(bad_backend), encoding="utf-8")

            findings = [f.format(root) for f in registries.validate_registries(root)]
            joined = "\n".join(findings)
            self.assertIn("duplicate asset name 'DupAsset'", joined)
            self.assertIn("forbidden local/generated output", joined)
            self.assertIn("generated-only artifact", joined)
            self.assertIn("path does not exist: backend/internal/missing/file.go", joined)


class CheckSuiteTests(unittest.TestCase):
    def test_validate_checks_rejects_duplicate_and_out_of_order_requires(self) -> None:
        with self.assertRaises(ValueError):
            check_suite.validate_checks([
                check_suite.check("dup", "true"),
                check_suite.check("dup", "true"),
            ])
        with self.assertRaises(ValueError):
            check_suite.validate_checks([
                check_suite.check("child", "true", requires=("parent",)),
                check_suite.check("parent", "true"),
            ])

    def test_run_checks_records_report_blocks_dependents_and_writes_summary(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            report_dir = root / "reports"
            summary_file = root / "summary.md"
            checks = [
                check_suite.check("ok", sys.executable, "-c", "print('ok')"),
                check_suite.check("fail", sys.executable, "-c", "import sys; sys.exit(1)"),
                check_suite.check("blocked", sys.executable, "-c", "print('nope')", requires=("fail",)),
            ]
            with mock.patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": str(summary_file)}):
                report = check_suite.run_checks(checks, root=root, report_dir=report_dir, group="test", max_workers=2)
            self.assertTrue(report["complete"])
            self.assertFalse(report["passed"])
            statuses = {item["name"]: item["status"] for item in report["checks"]}
            self.assertEqual(statuses, {"ok": "passed", "fail": "failed", "blocked": "blocked"})
            disk_report = json.loads((report_dir / "report.json").read_text(encoding="utf-8"))
            self.assertEqual(disk_report["group"], "test")
            self.assertIn("### test", summary_file.read_text(encoding="utf-8"))


class LocalValidationTests(unittest.TestCase):
    def test_build_plan_selects_targeted_checks_and_gaps(self) -> None:
        plan = local_val.build_plan(
            REPO_ROOT,
            files=[
                "backend/internal/requestid/middleware.go",
                "frontend/src/components/data/AppDataTable.tsx",
                "docs/README.md",
                "registries/frontend-shared-assets.json",
                "Justfile",
            ],
        )
        names = {item["name"] for item in plan["checks"]}
        self.assertIn("text", names)
        self.assertIn("go-format", names)
        self.assertIn("go-test:backend/internal/requestid", names)
        self.assertIn("frontend-lint", names)
        self.assertIn("frontend-tests", names)
        self.assertIn("doc-links", names)
        self.assertIn("docs-indexes", names)
        self.assertIn("shared-asset-registries", names)
        self.assertIn("backend-file-size", names)
        self.assertTrue(any("Justfile" in gap for gap in plan["gaps"]))
        self.assertTrue(bool(plan["deferred"]))

    def test_selected_path_rejects_escape_and_text_findings_detects_crlf_and_conflicts(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            with self.assertRaises(ValueError):
                local_val.selected_path(root, "../outside.txt")
            bad = root / "bad.txt"
            bad.write_bytes(b"hello\r\n<<<<<<< HEAD\nworld\n")
            findings = local_val.text_findings(root, ["bad.txt"])
            self.assertEqual(len(findings), 2)


if __name__ == "__main__":
    unittest.main()
