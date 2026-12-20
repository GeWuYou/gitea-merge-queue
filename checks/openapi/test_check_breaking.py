"""Unit tests for strict OpenAPI breaking-change allowlist schema and classification."""

from __future__ import annotations

import importlib.util
import io
import json
import pathlib
import sys
import tempfile
import unittest
from contextlib import redirect_stderr

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]


def _load_check_breaking():
    path = REPO_ROOT / "checks/openapi/check_breaking.py"
    spec = importlib.util.spec_from_file_location("check_breaking_strict_test", path)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    sys.modules["check_breaking_strict_test"] = mod
    spec.loader.exec_module(mod)
    return mod


breaking_mod = _load_check_breaking()


class ApprovedBreakingAllowlistSchemaTests(unittest.TestCase):
    def _write_json(self, root: pathlib.Path, payload: object) -> pathlib.Path:
        path = root / "approved-breaking.json"
        path.write_text(json.dumps(payload, indent=2), encoding="utf-8")
        return path

    def test_valid_empty_and_populated_allowlist(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            empty_path = self._write_json(root, {"allow": []})
            self.assertEqual(breaking_mod.load_approved_allowlist(empty_path), [])

            valid_path = self._write_json(
                root,
                {
                    "allow": [
                        {
                            "id": "endpoint-removed",
                            "path": "/api/v1/legacy",
                            "operation": "delete",
                            "reason": "Legacy endpoint replaced by /api/v1/queues.",
                            "tracking": "PR #123",
                        },
                        {
                            "id": "response-property-type-changed",
                            "reason": "Intentional UUIDv7 migration.",
                            "tracking": "ADR-002",
                        },
                    ]
                },
            )
            entries = breaking_mod.load_approved_allowlist(valid_path)
            self.assertEqual(len(entries), 2)
            self.assertEqual(entries[0]["operation"], "DELETE")
            self.assertEqual(entries[0]["path"], "/api/v1/legacy")
            self.assertNotIn("path", entries[1])
            self.assertNotIn("operation", entries[1])

    def test_rejects_bare_string_ids(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            path = self._write_json(pathlib.Path(td), {"allow": ["endpoint-removed"]})
            with self.assertRaisesRegex(ValueError, "must be a JSON object"):
                breaking_mod.load_approved_allowlist(path)

    def test_rejects_missing_or_empty_required_fields(self) -> None:
        invalid_entries = [
            {"id": "endpoint-removed", "tracking": "PR #1"},
            {"id": "endpoint-removed", "reason": "Cleanup"},
            {"reason": "Cleanup", "tracking": "PR #1"},
            {"id": "endpoint-removed", "reason": "   ", "tracking": "PR #1"},
            {"id": "endpoint-removed", "reason": "Cleanup", "tracking": ""},
            {"id": 123, "reason": "Cleanup", "tracking": "PR #1"},
        ]
        for entry in invalid_entries:
            with self.subTest(entry=entry):
                with tempfile.TemporaryDirectory() as td:
                    path = self._write_json(pathlib.Path(td), {"allow": [entry]})
                    with self.assertRaises(ValueError):
                        breaking_mod.load_approved_allowlist(path)

    def test_rejects_unknown_fields_and_invalid_optional_fields(self) -> None:
        invalid_payloads = [
            {"allow": [], "extra": True},
            {
                "allow": [
                    {
                        "id": "endpoint-removed",
                        "reason": "Cleanup",
                        "tracking": "PR #1",
                        "approved_by": "someone",
                    }
                ]
            },
            {
                "allow": [
                    {
                        "id": "endpoint-removed",
                        "reason": "Cleanup",
                        "tracking": "PR #1",
                        "path": "",
                    }
                ]
            },
            {
                "allow": [
                    {
                        "id": "endpoint-removed",
                        "reason": "Cleanup",
                        "tracking": "PR #1",
                        "operation": 200,
                    }
                ]
            },
        ]
        for payload in invalid_payloads:
            with self.subTest(payload=payload):
                with tempfile.TemporaryDirectory() as td:
                    path = self._write_json(pathlib.Path(td), payload)
                    with self.assertRaises(ValueError):
                        breaking_mod.load_approved_allowlist(path)

    def test_rejects_duplicate_entries(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            path = self._write_json(
                pathlib.Path(td),
                {
                    "allow": [
                        {
                            "id": "endpoint-removed",
                            "path": "/api/v1/legacy",
                            "operation": "get",
                            "reason": "First entry",
                            "tracking": "PR #1",
                        },
                        {
                            "id": "endpoint-removed",
                            "path": "/api/v1/legacy",
                            "operation": "GET",
                            "reason": "Duplicate with different case",
                            "tracking": "PR #2",
                        },
                    ]
                },
            )
            with self.assertRaisesRegex(ValueError, "duplicates"):
                breaking_mod.load_approved_allowlist(path)

    def test_main_returns_nonzero_on_invalid_allowlist(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            spec = root / "openapi.yaml"
            spec.write_text("openapi: 3.0.3\n", encoding="utf-8")
            bad_allow = self._write_json(root, {"allow": ["bare-id"]})
            stderr = io.StringIO()
            with redirect_stderr(stderr):
                rc = breaking_mod.main(
                    [
                        "--repo-root",
                        str(root),
                        "--base",
                        str(spec),
                        "--revision",
                        str(spec),
                        "--approved",
                        str(bad_allow),
                    ]
                )
            self.assertEqual(rc, 1)
            self.assertIn("Invalid OpenAPI breaking allowlist", stderr.getvalue())


class BreakingClassificationTests(unittest.TestCase):
    def test_approved_vs_unapproved_breaking_and_warnings(self) -> None:
        allowlist = breaking_mod.validate_approved_allowlist(
            {
                "allow": [
                    {
                        "id": "endpoint-removed",
                        "path": "/api/v1/legacy",
                        "operation": "DELETE",
                        "reason": "Deprecated endpoint removed.",
                        "tracking": "PR #99",
                    },
                    {
                        "id": "request-parameter-min-set",
                        "reason": "Global pagination floor.",
                        "tracking": "PR #100",
                    },
                ]
            }
        )
        changes = [
            {"id": "endpoint-removed", "level": 3, "path": "/api/v1/legacy", "operation": "DELETE"},
            {"id": "endpoint-removed", "level": 3, "path": "/api/v1/legacy", "operation": "GET"},
            {"id": "endpoint-removed", "level": 3, "path": "/api/v1/other", "operation": "DELETE"},
            {"id": "request-parameter-min-set", "level": 3, "path": "/api/v1/events", "operation": "GET"},
            {"id": "response-property-removed", "level": 3, "path": "/api/v1/repos", "operation": "GET"},
            {"id": "optional-param-added", "level": 2, "path": "/api/v1/repos", "operation": "GET"},
        ]

        unapproved, approved, warnings = breaking_mod.evaluate_breaking_changes(changes, allowlist)
        self.assertEqual(len(approved), 2)
        self.assertEqual({(c["id"], c["path"], c["operation"]) for c in approved}, {
            ("endpoint-removed", "/api/v1/legacy", "DELETE"),
            ("request-parameter-min-set", "/api/v1/events", "GET"),
        })
        self.assertEqual(len(unapproved), 3)
        self.assertEqual({(c["id"], c["path"], c["operation"]) for c in unapproved}, {
            ("endpoint-removed", "/api/v1/legacy", "GET"),
            ("endpoint-removed", "/api/v1/other", "DELETE"),
            ("response-property-removed", "/api/v1/repos", "GET"),
        })
        self.assertEqual(len(warnings), 1)
        self.assertEqual(warnings[0]["id"], "optional-param-added")


if __name__ == "__main__":
    unittest.main()
