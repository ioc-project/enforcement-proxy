# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Documentation contracts."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
from scripts.docs import generate_docs
from scripts.docs import check_docs_beads_consistency as check
from scripts.docs import publish_docs_to_confluence as publish


class DocumentationTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        (self.root / ".beads").mkdir()
        (self.root / "docs/decisions").mkdir(parents=True)
        (self.root / "scripts/docs").mkdir(parents=True)
        shutil.copy(generate_docs.__file__, self.root / "scripts/docs/generate_docs.py")
        (self.root / "docs/decisions/0001-test.md").write_text(
            "# 0001 — Test\n\n**Status:** Proposed — 2026-09-17.\n\n"
            "## Context\n\nPreviously Accepted alternatives remain historical.\n")
        self.rows = [
            dict(id="test-input", title="Input agreement", status="open", priority=1,
                 issue_type="decision", updated_at="2026-09-17T00:00:00Z"),
            dict(id="test-adapter", title="Adapter proof", status="open", priority=1,
                 issue_type="task", updated_at="2026-09-17T00:00:00Z",
                 dependencies=[dict(type="blocks", depends_on_id="test-input")]),
        ]
        self.save()

    def save(self):
        (self.root / ".beads/issues.jsonl").write_text(
            "".join(json.dumps(x) + "\n" for x in self.rows))

    def run_generator(self, *args):
        return subprocess.run([sys.executable, str(self.root / "scripts/docs/generate_docs.py"), *args],
                              text=True, capture_output=True)

    def test_proposal_is_not_promoted_by_historical_accepted_text(self):
        output = generate_docs.render(self.root)
        index = output[self.root / "docs/decisions/README.md"]
        self.assertIn("[0001 — Test](0001-test.md) | Proposed", index)
        self.assertNotIn("[0001 — Test](0001-test.md) | Accepted", index)

    def test_check_detects_stale_input_without_rewriting(self):
        self.assertEqual(self.run_generator().returncode, 0)
        self.assertEqual(self.run_generator("--check").returncode, 0)
        path = self.root / "docs/actions.md"
        before = path.read_bytes()
        self.rows[0]["title"] = "Changed agreement"
        self.save()
        result = self.run_generator("--check")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(path.read_bytes(), before)
        self.assertEqual(self.run_generator().returncode, 0)
        self.assertEqual(self.run_generator("--check").returncode, 0)

    def test_blockers_and_deferred_work_are_not_ready(self):
        def ready_section():
            text = generate_docs.render(self.root)[self.root / "docs/actions.md"]
            return text.split("## Ready Work")[1].split("## In Progress")[0]

        self.assertNotIn("Adapter proof", ready_section())
        self.rows[0]["status"] = "closed"
        self.save()
        self.assertIn("Adapter proof", ready_section())
        self.rows[1]["status"] = "deferred"
        self.save()
        self.assertNotIn("Adapter proof", ready_section())

    def test_checker_rejects_broken_same_page_anchor(self):
        self.run_generator()
        (self.root / "docs/link.md").write_text("# Example\n\n[broken](#missing)\n")
        errors = []
        with patch.object(check, "ROOT", self.root), patch.object(check, "DOCS", self.root / "docs"), \
                patch.dict(sys.modules, {"generate_docs": generate_docs}):
            check.validate_docs(errors)
        self.assertTrue(any("broken anchor #missing" in error for error in errors), errors)

    def test_checker_covers_cli_demo_and_test_guides_and_their_inbound_anchors(self):
        self.run_generator()
        for directory in ('cli', 'demos', 'tests'):
            (self.root / directory).mkdir()
            (self.root / directory / 'README.md').write_text('# Setup guide\n')
        (self.root / 'README.md').write_text('\n'.join(
            f'[{directory}]({directory}/README.md#setup-guide)' for directory in ('cli', 'demos', 'tests')))
        errors = []
        with patch.object(check, 'ROOT', self.root), patch.object(check, 'DOCS', self.root / 'docs'), \
                patch.dict(sys.modules, {'generate_docs': generate_docs}):
            check.validate_docs(errors)
            self.assertEqual([error for error in errors if error.startswith(('README.md:', 'cli/', 'demos/', 'tests/'))], [])
            errors.clear()
            for directory in ('cli', 'demos', 'tests'):
                (self.root / directory / 'README.md').write_text('# Setup guide\n[missing](absent.md)\n')
            check.validate_docs(errors)
        for directory in ('cli', 'demos', 'tests'):
            self.assertTrue(any(directory + '/README.md: broken link absent.md' in error for error in errors), errors)

    def test_cli_site_links_are_validated_after_generation_by_the_strict_site_build(self):
        self.run_generator()
        (self.root / 'cli/docs').mkdir(parents=True)
        # A clean checkout does not contain these generated site pages.
        (self.root / 'cli/docs/index.md').write_text('[Install](guide/installation.md)\n')
        (self.root / 'cli/README.md').write_text('[Missing](absent.md)\n')
        errors = []
        with patch.object(check, 'ROOT', self.root), patch.object(check, 'DOCS', self.root / 'docs'), \
                patch.dict(sys.modules, {'generate_docs': generate_docs}):
            check.validate_docs(errors)
        self.assertEqual([error for error in errors if error.startswith('cli/')],
                         ['cli/README.md: broken link absent.md'])


class ConfluenceClientTests(unittest.TestCase):
    def test_v2_page_lookup_falls_back_to_legacy_title_search(self):
        target = publish.parse_space_url("https://cisco-eti.atlassian.net/wiki/spaces/IST")
        client = publish.ConfluenceClient(target, "token")
        existing = {
            "id": "123",
            "title": "Spec — SLIM mediation",
            "version": {"number": 4},
            "body": {"storage": {"value": "<p>old</p>"}},
            "ancestors": [{"id": "22"}],
        }

        with patch.object(client, "get_json", return_value={"results": []}), patch.object(
            client, "legacy_get_json", return_value={"results": [existing]}
        ):
            got = client.find_page_v2("456", existing["title"])

        self.assertEqual(got, existing)


if __name__ == "__main__":
    unittest.main()
