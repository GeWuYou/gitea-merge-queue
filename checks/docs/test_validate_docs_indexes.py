"""Unit tests for checks/docs/validate_docs_indexes.py."""

from __future__ import annotations

import importlib.util
from pathlib import Path
import sys
import tempfile
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]


def _load_module():
    path = REPO_ROOT / "checks/docs/validate_docs_indexes.py"
    spec = importlib.util.spec_from_file_location("validate_docs_indexes", path)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    sys.modules["validate_docs_indexes"] = mod
    spec.loader.exec_module(mod)
    return mod


mod = _load_module()


class ValidateDocsIndexesTests(unittest.TestCase):
    def test_valid_docs_and_adr_indexes_pass(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            docs = root / "docs"
            adr = docs / "architecture" / "adr"
            adr.mkdir(parents=True)
            (docs / "guide.md").write_text("# Guide\n", encoding="utf-8")
            (adr / "adr-001-test.md").write_text("# ADR 001\n", encoding="utf-8")
            (adr / "README.md").write_text("# ADRs\n- [ADR 001](./adr-001-test.md)\n", encoding="utf-8")
            (docs / "README.md").write_text(
                "# Docs\n"
                "- [Guide](./guide.md)\n"
                "- [ADR Index](./architecture/adr/README.md)\n"
                "- [ADR 001](./architecture/adr/adr-001-test.md)\n",
                encoding="utf-8",
            )
            self.assertEqual(mod.validate_repo_docs_indexes(root), [])
            self.assertEqual(mod.main(["--repo-root", str(root)]), 0)

    def test_missing_index_entry_and_code_fence_links_are_detected(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            docs = root / "docs"
            adr = docs / "architecture" / "adr"
            adr.mkdir(parents=True)
            (docs / "unlisted.md").write_text("# Unlisted\n", encoding="utf-8")
            (adr / "adr-001-test.md").write_text("# ADR 001\n", encoding="utf-8")
            (adr / "README.md").write_text("# ADRs\n```md\n[ADR 001](./adr-001-test.md)\n```\n", encoding="utf-8")
            (docs / "README.md").write_text(
                "# Docs\n- [ADR Index](./architecture/adr/README.md)\n",
                encoding="utf-8",
            )
            findings = mod.validate_repo_docs_indexes(root)
            formatted = [f.format(root) for f in findings]
            self.assertIn("docs/README.md: does not index unlisted.md", formatted)
            self.assertIn("docs/README.md: does not index architecture/adr/adr-001-test.md", formatted)
            self.assertIn("docs/architecture/adr/README.md: does not index adr-001-test.md", formatted)
            self.assertEqual(mod.main(["--repo-root", str(root)]), 1)

    def test_missing_readme_and_adr_dir_fail_closed(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            (root / "docs").mkdir()
            findings = mod.validate_repo_docs_indexes(root)
            formatted = [f.format(root) for f in findings]
            self.assertIn("docs/README.md: docs tree is missing README.md", formatted)
            self.assertIn("docs/architecture/adr/README.md: ADR directory is missing", formatted)


if __name__ == "__main__":
    unittest.main()
