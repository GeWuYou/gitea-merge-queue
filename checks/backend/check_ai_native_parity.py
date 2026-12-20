#!/usr/bin/env python3
"""Enforce AI-Native Parity between OpenAPI operations, mergerail CLI commands, and MCP tools.

Zero third-party dependencies (100% Python stdlib). Verifies that:
1. Every operationId in openapi/openapi.yaml is explicitly mapped in
   checks/backend/ai-native-parity.json under either `operations` or `exemptions`
   (never both, zero missing, zero stale entries).
2. Every exemption uses an allowed category and a non-empty concrete reason.
3. Every mapped MCP tool name exists in backend/internal/mcpserver/*.go (non-test).
4. Every mapped CLI root command exists in dispatchCommand() under backend/cmd/mergerail/*.go (non-test).
"""

from __future__ import annotations

import argparse
import dataclasses
import json
import pathlib
import re
import sys

ALLOWED_EXEMPTION_CATEGORIES = frozenset(
    {
        "probe_only",
        "browser_session_lifecycle",
        "webauthn_browser_ceremony",
        "cli_oauth_bootstrap",
    }
)

OPENAPI_OPERATION_ID_RE = re.compile(r"^\s+operationId:\s*([A-Za-z0-9_.-]+)\s*(?:#.*)?$")
MCP_TOOL_NAME_RE = re.compile(r'\bName:\s*"(mq_[a-z0-9_]+)"')
DISPATCH_FUNC_RE = re.compile(r"\bfunc\s+dispatchCommand\b")
CASE_LINE_RE = re.compile(r"^\s*case\s+(.+):")
QUOTED_STRING_RE = re.compile(r'"([^"]+)"')


@dataclasses.dataclass(frozen=True)
class Violation:
    code: str
    target: str
    message: str


def repo_root_default() -> pathlib.Path:
    return pathlib.Path(__file__).resolve().parents[2]


def extract_openapi_operation_ids(openapi_path: pathlib.Path) -> set[str]:
    """Extract all operationId values from the OpenAPI YAML paths section."""
    op_ids: set[str] = set()
    in_paths = False
    for raw_line in openapi_path.read_text(encoding="utf-8").splitlines():
        if raw_line and not raw_line[0].isspace():
            if raw_line.startswith("paths:"):
                in_paths = True
            elif in_paths and not raw_line.startswith("#"):
                in_paths = False
            continue
        if not in_paths:
            continue
        match = OPENAPI_OPERATION_ID_RE.match(raw_line)
        if match:
            op_ids.add(match.group(1))
    return op_ids


def extract_mcp_tool_names(mcpserver_dir: pathlib.Path) -> set[str]:
    """Scan non-test Go files in backend/internal/mcpserver for registered mq_* tool names."""
    tools: set[str] = set()
    for go_file in sorted(mcpserver_dir.glob("*.go")):
        if go_file.name.endswith("_test.go"):
            continue
        content = go_file.read_text(encoding="utf-8")
        for match in MCP_TOOL_NAME_RE.finditer(content):
            tools.add(match.group(1))
    return tools


def extract_cli_root_commands(cli_dir: pathlib.Path) -> set[str]:
    """Scan non-test Go files in backend/cmd/mergerail for commands dispatched by dispatchCommand."""
    commands: set[str] = set()
    for go_file in sorted(cli_dir.glob("*.go")):
        if go_file.name.endswith("_test.go"):
            continue
        lines = go_file.read_text(encoding="utf-8").splitlines()
        in_dispatch = False
        brace_depth = 0
        seen_open_brace = False
        for line in lines:
            if not in_dispatch:
                if DISPATCH_FUNC_RE.search(line):
                    in_dispatch = True
                    brace_depth = 0
                    seen_open_brace = False
                else:
                    continue
            code = line.split("//", 1)[0]
            if "{" in code:
                seen_open_brace = True
            brace_depth += code.count("{") - code.count("}")
            case_match = CASE_LINE_RE.match(code)
            if case_match:
                for cmd in QUOTED_STRING_RE.findall(case_match.group(1)):
                    commands.add(cmd)
            if seen_open_brace and brace_depth <= 0:
                in_dispatch = False
    return commands


def check_ai_native_parity(
    repo_root: pathlib.Path,
    manifest_path: pathlib.Path,
    openapi_path: pathlib.Path | None = None,
    mcpserver_dir: pathlib.Path | None = None,
    cli_dir: pathlib.Path | None = None,
) -> list[Violation]:
    violations: list[Violation] = []
    openapi_file = openapi_path or (repo_root / "openapi" / "openapi.yaml")
    mcp_dir = mcpserver_dir or (repo_root / "backend" / "internal" / "mcpserver")
    cmd_dir = cli_dir or (repo_root / "backend" / "cmd" / "mergerail")

    if not openapi_file.is_file():
        return [Violation("openapi-missing", str(openapi_file), "OpenAPI spec not found")]
    if not manifest_path.is_file():
        return [Violation("manifest-missing", str(manifest_path), "AI-native parity manifest not found")]
    if not mcp_dir.is_dir():
        return [Violation("mcpserver-dir-missing", str(mcp_dir), "mcpserver directory not found")]
    if not cmd_dir.is_dir():
        return [Violation("cli-dir-missing", str(cmd_dir), "cmd/mergerail directory not found")]

    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        return [Violation("manifest-invalid-json", str(manifest_path), f"failed to parse manifest: {exc}")]

    if not isinstance(manifest, dict):
        return [Violation("manifest-invalid", str(manifest_path), "manifest root must be a JSON object")]

    operations = manifest.get("operations")
    exemptions = manifest.get("exemptions")
    if not isinstance(operations, dict):
        violations.append(Violation("manifest-invalid", "operations", "`operations` must be a JSON object"))
        operations = {}
    if not isinstance(exemptions, dict):
        violations.append(Violation("manifest-invalid", "exemptions", "`exemptions` must be a JSON object"))
        exemptions = {}

    openapi_ops = extract_openapi_operation_ids(openapi_file)
    if not openapi_ops:
        violations.append(Violation("openapi-empty", str(openapi_file), "no operationId entries found in OpenAPI spec"))
        return violations

    mcp_tools = extract_mcp_tool_names(mcp_dir)
    cli_roots = extract_cli_root_commands(cmd_dir)

    op_keys = set(operations.keys())
    ex_keys = set(exemptions.keys())

    # Overlap check
    for op_id in sorted(op_keys & ex_keys):
        violations.append(
            Violation(
                code="duplicate-mapping",
                target=op_id,
                message="operationId appears in both `operations` and `exemptions`",
            )
        )

    # Coverage check (missing from manifest)
    covered = op_keys | ex_keys
    for op_id in sorted(openapi_ops - covered):
        violations.append(
            Violation(
                code="missing-operation",
                target=op_id,
                message="OpenAPI operationId is missing from ai-native-parity.json (add CLI+MCP parity or documented exemption)",
            )
        )

    # Stale entries in manifest
    for op_id in sorted(op_keys - openapi_ops):
        violations.append(
            Violation(
                code="stale-operation",
                target=op_id,
                message="manifest `operations` entry does not exist in openapi/openapi.yaml",
            )
        )
    for op_id in sorted(ex_keys - openapi_ops):
        violations.append(
            Violation(
                code="stale-exemption",
                target=op_id,
                message="manifest `exemptions` entry does not exist in openapi/openapi.yaml",
            )
        )

    # Validate operations entries against real MCP tools and CLI root commands
    for op_id in sorted(op_keys):
        entry = operations[op_id]
        if not isinstance(entry, dict):
            violations.append(Violation("invalid-operation-entry", op_id, "operation entry must be a JSON object"))
            continue
        cli_cmd = entry.get("cli")
        mcp_tool = entry.get("mcp")
        if not isinstance(cli_cmd, str) or not cli_cmd.strip():
            violations.append(Violation("missing-cli-mapping", op_id, "operation entry requires a non-empty `cli` command"))
        else:
            cli_root = cli_cmd.strip().split()[0]
            if cli_root not in cli_roots:
                violations.append(
                    Violation(
                        code="unknown-cli-command",
                        target=op_id,
                        message=f"mapped CLI root command {cli_root!r} (from {cli_cmd!r}) not found in dispatchCommand()",
                    )
                )
        if not isinstance(mcp_tool, str) or not mcp_tool.strip():
            violations.append(Violation("missing-mcp-mapping", op_id, "operation entry requires a non-empty `mcp` tool name"))
        else:
            tool_name = mcp_tool.strip()
            if tool_name not in mcp_tools:
                violations.append(
                    Violation(
                        code="unknown-mcp-tool",
                        target=op_id,
                        message=f"mapped MCP tool {tool_name!r} not found in backend/internal/mcpserver/*.go",
                    )
                )

    # Validate exemption entries
    for op_id in sorted(ex_keys):
        entry = exemptions[op_id]
        if not isinstance(entry, dict):
            violations.append(Violation("invalid-exemption", op_id, "exemption entry must be a JSON object"))
            continue
        category = entry.get("category")
        reason = entry.get("reason")
        if not isinstance(category, str) or category not in ALLOWED_EXEMPTION_CATEGORIES:
            violations.append(
                Violation(
                    code="invalid-exemption-category",
                    target=op_id,
                    message=f"exemption category {category!r} must be one of {sorted(ALLOWED_EXEMPTION_CATEGORIES)}",
                )
            )
        if not isinstance(reason, str) or not reason.strip():
            violations.append(
                Violation(
                    code="empty-exemption-reason",
                    target=op_id,
                    message="exemption requires a non-empty concrete `reason`",
                )
            )

    return violations


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Verify 100% AI-Native Parity (OpenAPI <-> CLI + MCP).")
    parser.add_argument("--repo-root", default=str(repo_root_default()), help="Repository root directory")
    parser.add_argument(
        "--manifest",
        default="checks/backend/ai-native-parity.json",
        help="Path to ai-native-parity.json",
    )
    args = parser.parse_args(argv)

    repo_root = pathlib.Path(args.repo_root).resolve()
    manifest_path = (
        pathlib.Path(args.manifest)
        if pathlib.Path(args.manifest).is_absolute()
        else (repo_root / args.manifest).resolve()
    )

    violations = check_ai_native_parity(repo_root, manifest_path)
    if violations:
        print(f"✗ AI-Native Parity check failed with {len(violations)} violation(s):", file=sys.stderr)
        for v in violations:
            print(f"  [{v.code}] {v.target} — {v.message}", file=sys.stderr)
        return 1

    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    op_count = len(manifest.get("operations", {}))
    ex_count = len(manifest.get("exemptions", {}))
    print(
        f"✓ AI-Native Parity passed ({op_count} operational endpoints mapped to CLI+MCP, {ex_count} documented exemptions, 0 violations)"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
