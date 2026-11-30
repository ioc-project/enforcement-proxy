# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Old main reruns may retain SHA images, but must never rewind latest."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[3]
spec = importlib.util.spec_from_file_location('latest_publish', ROOT / 'scripts/ci/publish-native-image.py')
p = importlib.util.module_from_spec(spec)
spec.loader.exec_module(p)

SHA = 'a' * 40
DIGEST = 'sha256:' + 'b' * 64
ENV = {'GITHUB_REPOSITORY': 'ioc-project/enforcement-proxy', 'GITHUB_SHA': SHA,
       'GITHUB_EVENT_NAME': 'push', 'GITHUB_REF': 'refs/heads/main'}


class LatestPublicationTest(unittest.TestCase):
    def publish(self, head, *, update_latest=True, environment=None):
        self.events = []
        def run(command, **kwargs):
            self.events.append(command)
            if command[0] == 'skopeo':
                Path(command[command.index('--digestfile') + 1]).write_text(DIGEST)
            else:
                Path(command[command.index('--metadata-file') + 1]).write_text(json.dumps({
                    'containerimage.descriptor': {'digest': DIGEST}}))
        def query(command, **kwargs):
            self.events.append(command)
            if isinstance(head, Exception):
                raise head
            return head
        with patch.dict(os.environ, ENV if environment is None else environment, clear=True), \
                patch.object(p, 'validate_archive'), patch.object(p.subprocess, 'run', side_effect=run), \
                patch.object(p.subprocess, 'check_output', side_effect=query):
            return p.publish(Path('/unused'), 'operator', 'ghcr.io/ioc-project/ioc-operator',
                             '2026-11-27-aaaaaaa', SHA, update_latest=update_latest)

    def test_current_main_is_queried_immediately_before_latest_write(self):
        self.assertEqual(self.publish(SHA + '\n'), DIGEST)
        self.assertEqual([command[0] for command in self.events], ['skopeo', 'skopeo', 'gh', 'docker'])
        self.assertEqual(self.events[-2], ['gh', 'api', 'repos/ioc-project/enforcement-proxy/git/ref/heads/main',
                                          '--jq', '.object.sha'])
        self.assertIn('ghcr.io/ioc-project/ioc-operator:latest', self.events[-1])

    def test_old_rerun_keeps_sha_and_date_but_cannot_rewind_latest(self):
        self.assertEqual(self.publish('c' * 40), DIGEST)
        tags = self.events[-1]
        self.assertIn('ghcr.io/ioc-project/ioc-operator:sha-' + SHA, tags)
        self.assertIn('ghcr.io/ioc-project/ioc-operator:2026-11-27-aaaaaaa', tags)
        self.assertNotIn('ghcr.io/ioc-project/ioc-operator:latest', tags)

    def test_query_failure_or_malformed_head_fails_closed(self):
        for response in ('', 'null', 'bad', SHA + '\n' + SHA, subprocess.CalledProcessError(1, 'gh')):
            with self.subTest(response=response), self.assertRaises((ValueError, subprocess.CalledProcessError)):
                self.publish(response)
            self.assertEqual([command[0] for command in self.events], ['skopeo', 'skopeo', 'gh'])

    def test_latest_requires_main_push_and_exact_workflow_revision(self):
        for environment in (ENV | {'GITHUB_EVENT_NAME': 'workflow_dispatch'},
                            ENV | {'GITHUB_REF': 'refs/heads/preview'}, ENV | {'GITHUB_SHA': 'c' * 40}):
            with self.subTest(environment=environment), self.assertRaises(ValueError):
                self.publish(SHA, environment=environment)
            self.assertEqual([command[0] for command in self.events], ['skopeo', 'skopeo'])

    def test_preview_never_queries_main_or_writes_latest(self):
        self.assertEqual(self.publish(RuntimeError('must not query'), update_latest=False, environment={}), DIGEST)
        self.assertEqual([command[0] for command in self.events], ['skopeo', 'skopeo', 'docker'])
        self.assertNotIn('ghcr.io/ioc-project/ioc-operator:latest', self.events[-1])

    def test_each_image_rechecks_main_instead_of_caching_head(self):
        self.publish(SHA)
        self.assertIn('ghcr.io/ioc-project/ioc-operator:latest', self.events[-1])
        self.publish('c' * 40)
        self.assertNotIn('ghcr.io/ioc-project/ioc-operator:latest', self.events[-1])

    def test_latest_cannot_bypass_guard_as_explicit_tag(self):
        with patch.object(p.subprocess, 'run') as run, self.assertRaises(ValueError):
            p.publish(Path('/unused'), 'operator', 'registry/operator', 'latest', SHA)
        run.assert_not_called()

    def test_publication_has_read_token_without_broadening_triggers(self):
        import yaml
        ci = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text())
        job = ci['jobs']['publish']
        action = next(step for step in job['steps'] if step.get('uses') == './.github/actions/ci/publish')
        self.assertEqual(action['env']['GH_TOKEN'], '${{ github.token }}')
        self.assertEqual(action['with']['update-latest'], "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' }}")
        self.assertEqual(job['permissions']['contents'], 'read')
