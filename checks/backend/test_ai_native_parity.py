"""Unit tests for checks/backend/check_ai_native_parity.py."""

from __future__ import annotations

import importlib.util
import json
import pathlib
import sys
import tempfile
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]


def _load_module():
    path = REPO_ROOT / "checks/backend/check_ai_native_parity.py"
    spec = importlib.util.spec_from_file_location("check_ai_native_parity", path)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    sys.modules["check_ai_native_parity"] = mod
    spec.loader.exec_module(mod)
    return mod


parity_mod = _load_module()


def _write_fixture(
    root: pathlib.Path,
    *,
    operation_ids: list[str],
    mcp_tools: list[str],
    cli_commands: list[str],
    manifest: dict,
) -> pathlib.Path:
    openapi = root / "openapi" / "openapi.yaml"
    openapi.parent.mkdir(parents=True, exist_ok=True)
    lines = ["openapi: 3.1.0", "paths:"]
    for idx, op_id in enumerate(operation_ids):
        lines.extend(
            [
                f"  /api/v1/op{idx}:",
                "    get:",
                f"      operationId: {op_id}",
            ]
        )
    lines.extend(["components:", "  schemas: {}"])
    openapi.write_text("\n".join(lines) + "\n", encoding="utf-8")

    mcp_dir = root / "backend" / "internal" / "mcpserver"
    mcp_dir.mkdir(parents=True, exist_ok=True)
    tool_entries = "\n".join(f'\t\t{{Name: "{name}"}},' for name in mcp_tools)
    (mcp_dir / "tools.go").write_text(
        f"package mcpserver\nfunc toolDefinitions() []toolDefinition {{\n\treturn []toolDefinition{{\n{tool_entries}\n\t}}\n}}\n",
        encoding="utf-8",
    )
    # Test files must be ignored when scanning registered tools.
    (mcp_dir / "tools_test.go").write_text(
        'package mcpserver\nvar _ = toolDefinition{Name: "mq_test_only_tool"}\n',
        encoding="utf-8",
    )

    cli_dir = root / "backend" / "cmd" / "mergerail"
    cli_dir.mkdir(parents=True, exist_ok=True)
    cases = "\n".join(f'\tcase "{cmd}":\n\t\treturn nil' for cmd in cli_commands)
    (cli_dir / "main.go").write_text(
        f"package main\nfunc dispatchCommand(cmd string) error {{\n\tswitch cmd {{\n{cases}\n\tdefault:\n\t\treturn nil\n\t}}\n}}\n",
        encoding="utf-8",
    )

    manifest_path = root / "checks" / "backend" / "ai-native-parity.json"
    manifest_path.parent.mkdir(parents=True, exist_ok=True)
    manifest_path.write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
    return manifest_path


class AINativeParityTests(unittest.TestCase):
    def test_real_repository_passes(self) -> None:
        manifest = REPO_ROOT / "checks" / "backend" / "ai-native-parity.json"
        violations = parity_mod.check_ai_native_parity(REPO_ROOT, manifest)
        self.assertEqual(violations, [], f"unexpected violations: {violations}")
        self.assertEqual(parity_mod.main(["--repo-root", str(REPO_ROOT)]), 0)

    def test_missing_operation_id_fails(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            manifest = _write_fixture(
                root,
                operation_ids=["getHealth", "listQueues", "newUnmappedOp"],
                mcp_tools=["mq_list_queues"],
                cli_commands=["queues"],
                manifest={
                    "operations": {"listQueues": {"cli": "queues list", "mcp": "mq_list_queues"}},
                    "exemptions": {"getHealth": {"category": "probe_only", "reason": "liveness probe"}},
                },
            )
            violations = parity_mod.check_ai_native_parity(root, manifest)
            self.assertEqual([(v.code, v.target) for v in violations], [("missing-operation", "newUnmappedOp")])

    def test_stale_operation_and_exemption_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            manifest = _write_fixture(
                root,
                operation_ids=["listQueues"],
                mcp_tools=["mq_list_queues"],
                cli_commands=["queues"],
                manifest={
                    "operations": {
                        "listQueues": {"cli": "queues list", "mcp": "mq_list_queues"},
                        "deletedOp": {"cli": "queues list", "mcp": "mq_list_queues"},
                    },
                    "exemptions": {
                        "deletedExempt": {"category": "probe_only", "reason": "no longer exists"},
                    },
                },
            )
            violations = parity_mod.check_ai_native_parity(root, manifest)
            codes = {(v.code, v.target) for v in violations}
            self.assertEqual(
                codes,
                {
                    ("stale-operation", "deletedOp"),
                    ("stale-exemption", "deletedExempt"),
                },
            )

    def test_duplicate_in_operations_and_exemptions_fails(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            manifest = _write_fixture(
                root,
                operation_ids=["listQueues"],
                mcp_tools=["mq_list_queues"],
                cli_commands=["queues"],
                manifest={
                    "operations": {"listQueues": {"cli": "queues list", "mcp": "mq_list_queues"}},
                    "exemptions": {"listQueues": {"category": "probe_only", "reason": "duplicate"}},
                },
            )
            violations = parity_mod.check_ai_native_parity(root, manifest)
            self.assertEqual([(v.code, v.target) for v in violations], [("duplicate-mapping", "listQueues")])

    def test_missing_mcp_tool_name_fails_and_ignores_test_files(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            manifest = _write_fixture(
                root,
                operation_ids=["listQueues", "listOther"],
                mcp_tools=["mq_list_queues"],
                cli_commands=["queues"],
                manifest={
                    "operations": {
                        "listQueues": {"cli": "queues list", "mcp": "mq_missing_tool"},
                        "listOther": {"cli": "queues list", "mcp": "mq_test_only_tool"},
                    },
                    "exemptions": {},
                },
            )
            violations = parity_mod.check_ai_native_parity(root, manifest)
            self.assertEqual(
                {(v.code, v.target) for v in violations},
                {
                    ("unknown-mcp-tool", "listQueues"),
                    ("unknown-mcp-tool", "listOther"),
                },
            )

    def test_missing_cli_root_command_fails(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            manifest = _write_fixture(
                root,
                operation_ids=["listQueues"],
                mcp_tools=["mq_list_queues"],
                cli_commands=["overview"],
                manifest={
                    "operations": {"listQueues": {"cli": "queues list", "mcp": "mq_list_queues"}},
                    "exemptions": {},
                },
            )
            violations = parity_mod.check_ai_native_parity(root, manifest)
            self.assertEqual([(v.code, v.target) for v in violations], [("unknown-cli-command", "listQueues")])

    def test_invalid_category_and_empty_reason_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            manifest = _write_fixture(
                root,
                operation_ids=["opBadCat", "opEmptyReason"],
                mcp_tools=[],
                cli_commands=[],
                manifest={
                    "operations": {},
                    "exemptions": {
                        "opBadCat": {"category": "not_allowed", "reason": "some reason"},
                        "opEmptyReason": {"category": "probe_only", "reason": "   "},
                    },
                },
            )
            violations = parity_mod.check_ai_native_parity(root, manifest)
            self.assertEqual(
                {(v.code, v.target) for v in violations},
                {
                    ("invalid-exemption-category", "opBadCat"),
                    ("empty-exemption-reason", "opEmptyReason"),
                },
            )

    def test_missing_files_fail_closed(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            violations = parity_mod.check_ai_native_parity(root, root / "missing.json")
            self.assertEqual([v.code for v in violations], ["openapi-missing"])


if __name__ == "__main__":
    unittest.main()
