#!/usr/bin/env python3
"""Unit tests for scripts/calc_next_version.py."""

from __future__ import annotations

import subprocess
import tempfile
import unittest
from pathlib import Path

from scripts.calc_next_version import calculate_next_version


class CalcNextVersionTest(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory()
        self.repo = Path(self._tmp.name)
        self._git("init", "-b", "main")
        self._git("config", "user.name", "Test Bot")
        self._git("config", "user.email", "bot@example.com")
        self._commit("feat: initial release", "README.md", "v0.1.0\n")
        self._git("tag", "-a", "v0.1.0", "-m", "v0.1.0")

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def _git(self, *args: str) -> str:
        proc = subprocess.run(
            ["git", *args],
            cwd=str(self.repo),
            capture_output=True,
            text=True,
            check=True,
        )
        return proc.stdout

    def _commit(self, msg: str, filename: str, content: str) -> None:
        (self.repo / filename).write_text(content, encoding="utf-8")
        self._git("add", filename)
        self._git("commit", "-m", msg)

    def test_docs_only_does_not_release_by_default(self) -> None:
        self._commit("docs: clarify setup", "README.md", "updated\n")
        plan = calculate_next_version(self.repo)
        self.assertFalse(plan.should_release)
        self.assertEqual(plan.last_tag, "v0.1.0")

        forced = calculate_next_version(self.repo, force_bump="patch")
        self.assertTrue(forced.should_release)
        self.assertEqual(forced.next_tag, "v0.1.1")

    def test_fix_bumps_patch(self) -> None:
        self._commit("fix(scheduler): handle empty checks", "a.txt", "1\n")
        plan = calculate_next_version(self.repo)
        self.assertTrue(plan.should_release)
        self.assertEqual(plan.next_tag, "v0.1.1")
        self.assertEqual(plan.bump_level, "patch")

    def test_feat_bumps_minor(self) -> None:
        self._commit("fix: small fix", "a.txt", "1\n")
        self._commit("feat(ui): redesign dashboard", "b.txt", "2\n")
        plan = calculate_next_version(self.repo)
        self.assertTrue(plan.should_release)
        self.assertEqual(plan.next_tag, "v0.2.0")
        self.assertEqual(plan.bump_level, "minor")

    def test_pre_1_0_breaking_stays_minor_unless_promoted(self) -> None:
        self._commit("feat!: change config schema", "a.txt", "1\n")
        plan = calculate_next_version(self.repo)
        self.assertEqual(plan.next_tag, "v0.2.0")

        promoted = calculate_next_version(self.repo, promote_1_0_0=True)
        self.assertEqual(promoted.next_tag, "v1.0.0")

    def test_beta_channel_increments_beta_number(self) -> None:
        self._commit("feat: self-update sidecar", "a.txt", "1\n")
        plan1 = calculate_next_version(self.repo, channel="beta")
        self.assertEqual(plan1.next_tag, "v0.2.0-beta.1")
        self._git("tag", "-a", "v0.2.0-beta.1", "-m", "beta 1")
        plan2 = calculate_next_version(self.repo, channel="beta")
        self.assertEqual(plan2.next_tag, "v0.2.0-beta.2")


if __name__ == "__main__":
    unittest.main()
