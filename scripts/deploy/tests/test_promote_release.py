# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('promote', Path(__file__).parents[1] / 'promote_release.py')
p = importlib.util.module_from_spec(spec)
with patch.object(sys, 'path', [str(Path(__file__).parents[1]), *sys.path]):
    spec.loader.exec_module(p)

SHA = 'a' * 40
DIGEST = 'sha256:' + 'b' * 64
REPO = 'ioc-project/enforcement-proxy'
CI = {'ci_run': 123, 'ci_attempt': 2}


def manifest():
    return {'schema_version': 1, 'repository': REPO, 'revision': SHA, **CI,
            'images': [{'image': 'ghcr.io/ioc-project/' + name, 'digest': DIGEST} for name in p.IMAGES]}


def workflow_run(**changes):
    return {'databaseId': CI['ci_run'], 'attempt': CI['ci_attempt'], 'headSha': SHA,
            'headBranch': 'main', 'event': 'push', 'status': 'completed', 'conclusion': 'success',
            'jobs': [{'name': 'Publish GHCR images and Helm chart', 'conclusion': 'success'}], **changes}

class PromotionTest(unittest.TestCase):
    def test_every_ci_tested_image_variant_is_promoted(self):
        from tests.tooling.ci_workflow import workflow
        ci = workflow()
        tested = {entry['tag'].rsplit('/', 1)[-1]
                  for job in ci['jobs'].values()
                  for entry in job.get('strategy', {}).get('matrix', {}).get('image', [])}
        steps = ci['jobs']['container-images']['steps']
        for name, target, image_var in (
            ('Build Docker operator from the shared native build', 'docker-runtime', 'OPERATOR_DOCKER_IMAGE'),
            ('Build SHADi host from the shared native build', 'shadi-runtime', 'SHADI_HOST_IMAGE'),
        ):
            step = next(s for s in steps if s.get('name') == name)
            self.assertEqual(step['if'], "matrix.image.name == 'operator'")
            self.assertEqual(step['with']['target'], target)
            self.assertEqual(step['with']['tags'], '${{ env.' + image_var + ' }}:ci-${{ github.sha }}')
            tested.add(ci['env'][image_var].rsplit('/', 1)[-1])
        self.assertTrue(tested)
        self.assertEqual(set(p.IMAGES), tested)
        self.assertEqual(len(p.IMAGES), len(tested))

    def test_version_validation(self):
        for value in ('0.0.1-alpha', 'v1.2.3', '1.2.3-rc.1'):
            self.assertEqual(p.version(value), value)
        for value in ('latest', '../main', '01.2.3', '1.2.3+build', '$(command)'):
            with self.assertRaises(ValueError): p.version(value)

    def test_all_images_checked_before_any_write_and_conflicts_fail(self):
        reads = [DIGEST, None] * (len(p.IMAGES) - 1) + [DIGEST, 'sha256:' + 'c' * 64]
        with patch.object(p, 'digest', side_effect=reads), patch.object(p, 'run') as run:
            with self.assertRaisesRegex(ValueError, 'conflicting'):
                p.plan(manifest(), SHA, '0.0.1-alpha', REPO, CI)
            run.assert_not_called()

    def test_identical_existing_tag_is_idempotent(self):
        with patch.object(p, 'digest', return_value=DIGEST):
            rows = p.plan(manifest(), SHA, '0.0.1-alpha', REPO, CI)
            self.assertEqual(len(rows), 11)
            self.assertTrue(all(row['digest'] == DIGEST for row in rows))

    def test_green_run_requires_publication_job(self):
        for conclusion in ('skipped', 'failure'):
            details = workflow_run(jobs=[{'name': 'Publish GHCR images and Helm chart', 'conclusion': conclusion}])
            with patch.object(p, 'run', side_effect=[json.dumps([workflow_run()]), json.dumps(details)]):
                with self.assertRaises(ValueError):
                    p.qualified_run(SHA, REPO)

    def test_qualifies_exact_successful_attempt(self):
        with patch.object(p, 'run', side_effect=[json.dumps([workflow_run()]), json.dumps(workflow_run())]) as run:
            self.assertEqual(p.qualified_run(SHA, REPO), CI)
        command = run.call_args.args[0]
        self.assertEqual(command[command.index('--attempt') + 1], '2')
        self.assertEqual(command[command.index('--repo') + 1], REPO)

    def test_wrong_run_attempt_revision_or_event_is_not_qualified(self):
        for key, value in (('databaseId', 124), ('attempt', 3), ('headSha', 'c' * 40),
                           ('event', 'workflow_dispatch'), ('headBranch', 'other'),
                           ('status', 'in_progress'), ('conclusion', 'failure')):
            with self.subTest(key=key), patch.object(p, 'run', side_effect=[
                    json.dumps([workflow_run()]), json.dumps(workflow_run(**{key: value}))]):
                with self.assertRaises(ValueError):
                    p.qualified_run(SHA, REPO)

    def test_incomplete_runs_wait_but_completed_failures_fail_closed(self):
        for status in ('queued', 'in_progress', 'completed'):
            with self.subTest(status=status), patch.object(p, 'run', return_value=json.dumps([
                    workflow_run(status=status, conclusion='failure')])):
                if status == 'completed':
                    with self.assertRaises(ValueError):
                        p.qualified_run(SHA, REPO)
                else:
                    self.assertIsNone(p.qualified_run(SHA, REPO))

    def test_invalid_manifest_fails_before_registry_access(self):
        bad = []
        for key, value in (('ci_run', 456), ('ci_attempt', 1), ('revision', 'c' * 40),
                           ('repository', 'other/enforcement-proxy'), ('schema_version', 2)):
            bad.append(manifest() | {key: value})
        bad.append(manifest() | {'images': manifest()['images'][:-1]})
        bad.append(manifest() | {'images': manifest()['images'] + [manifest()['images'][0]]})
        for field, value in (('digest', 'sha256:bad'), ('digest', DIGEST.upper()),
                             ('digest', None), ('image', 'ghcr.io/other/ioc-operator')):
            document = manifest()
            document['images'][0][field] = value
            bad.append(document)
        for document in bad:
            with self.subTest(document=document), patch.object(p, 'digest') as digest, patch.object(p, 'run') as run:
                with self.assertRaises(ValueError):
                    p.plan(document, SHA, '1.2.3', REPO, CI)
                digest.assert_not_called()
                run.assert_not_called()

    def test_absent_content_addressed_source_fails_before_tagging(self):
        with patch.object(p, 'digest', return_value=None), patch.object(p, 'run') as run:
            with self.assertRaisesRegex(ValueError, 'Missing CI source'):
                p.plan(manifest(), SHA, '1.2.3', REPO, CI)
            run.assert_not_called()

    def test_download_is_bound_to_selected_run_and_attempt(self):
        def download(command):
            self.assertEqual(command[:4], ['gh', 'run', 'download', '123'])
            self.assertEqual(command[command.index('--name') + 1], 'release-images-123-2')
            self.assertEqual(command[command.index('--repo') + 1], REPO)
            (Path(command[command.index('--dir') + 1]) / 'release-images.json').write_text(json.dumps(manifest()))
        with patch.object(p, 'run', side_effect=download):
            self.assertEqual(p.publication_manifest(SHA, REPO, CI), manifest())

    def test_missing_artifact_or_wrong_download_binding_never_falls_back(self):
        with patch.object(p, 'run', side_effect=subprocess.CalledProcessError(1, 'gh')):
            with self.assertRaises(subprocess.CalledProcessError):
                p.publication_manifest(SHA, REPO, CI)
        for key, value in (('ci_run', 999), ('ci_attempt', 1), ('revision', 'c' * 40)):
            def download(command):
                document = manifest() | {key: value}
                (Path(command[command.index('--dir') + 1]) / 'release-images.json').write_text(json.dumps(document))
            with self.subTest(key=key), patch.object(p, 'run', side_effect=download):
                with self.assertRaises(ValueError):
                    p.publication_manifest(SHA, REPO, CI)

    def test_promotes_manifest_content_even_after_mutable_sha_tag_changes(self):
        tagged = set()
        reads = []
        def digest(reference):
            reads.append(reference)
            if ':sha-' in reference:
                return 'sha256:' + 'c' * 64
            if '@' in reference or reference in tagged:
                return DIGEST
            return None
        def run(command):
            self.assertEqual(command[:2], ['crane', 'tag'])
            self.assertTrue(command[2].endswith('@' + DIGEST))
            tagged.add(command[2].split('@')[0] + ':' + command[3])
            return ''
        with tempfile.TemporaryDirectory() as temp:
            output = Path(temp) / 'evidence.json'
            with patch.dict(os.environ, GITHUB_REPOSITORY=REPO), patch.object(p.subprocess, 'run'), \
                    patch.object(p, 'qualified_run', return_value=CI), \
                    patch.object(p, 'publication_manifest', return_value=manifest()), \
                    patch.object(p, 'digest', side_effect=digest), patch.object(p, 'run', side_effect=run), \
                    patch.object(sys, 'argv', ['promote', '--sha', SHA, '--tag', '1.2.3', '--output', str(output)]):
                p.main()
            evidence = json.loads(output.read_text())
            self.assertEqual(evidence['ci_run'], 123)
            self.assertEqual(evidence['ci_attempt'], 2)
        self.assertEqual(len(tagged), 11)
        self.assertFalse(any(':sha-' in reference for reference in reads))
