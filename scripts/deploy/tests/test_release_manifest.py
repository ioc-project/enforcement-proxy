# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""CI evidence comes from publication outputs, never mutable registry tags."""
import importlib.util
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('release_manifest', Path(__file__).parents[1] / 'release_manifest.py')
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)

REPO = 'ioc-project/enforcement-proxy'
SHA = 'a' * 40
DIGEST = 'sha256:' + 'b' * 64
ENV = {'GITHUB_REPOSITORY': REPO, 'GITHUB_SHA': SHA, 'GITHUB_RUN_ID': '123', 'GITHUB_RUN_ATTEMPT': '2'}


class ReleaseManifestTest(unittest.TestCase):
    def arguments(self, output):
        args = ['release_manifest', '--output', str(output)]
        for image in m.IMAGES:
            args += ['--image', 'ghcr.io/ioc-project/' + image + '@' + DIGEST]
        return args

    def test_records_every_publication_output_and_never_replaces_evidence(self):
        with tempfile.TemporaryDirectory() as temp:
            output = Path(temp) / 'release-images.json'
            with patch.dict(os.environ, ENV), patch.object(sys, 'argv', self.arguments(output)):
                m.main()
                document = json.loads(output.read_text())
                self.assertEqual(document, m.binding(REPO, SHA, 123, 2) | {
                    'images': [{'image': 'ghcr.io/ioc-project/' + image, 'digest': DIGEST} for image in m.IMAGES]})
                with self.assertRaises(FileExistsError):
                    m.main()
                self.assertEqual(json.loads(output.read_text()), document)

    def test_missing_publication_output_does_not_create_manifest(self):
        with tempfile.TemporaryDirectory() as temp:
            output = Path(temp) / 'release-images.json'
            arguments = self.arguments(output)
            arguments[-1] = arguments[-1].split('@')[0] + '@'
            with patch.dict(os.environ, ENV), patch.object(sys, 'argv', arguments):
                with self.assertRaises(ValueError):
                    m.main()
            self.assertFalse(output.exists())

    def test_rejects_invalid_binding(self):
        for arguments in (('owner', SHA, 1, 1), (REPO, 'bad', 1, 1), (REPO, SHA, 0, 1),
                          (REPO, SHA, 1, -1), (REPO, SHA, True, 1), (REPO, SHA, 1, '2')):
            with self.subTest(arguments=arguments), self.assertRaises(ValueError):
                m.binding(*arguments)

    def test_workflow_records_all_actual_publication_outputs(self):
        from tests.tooling.ci_workflow import workflow
        steps = workflow()['jobs']['publish']['steps']
        record = next(step for step in steps if step.get('name') == 'Record exact publication digests')
        commands = record['run']
        publications = [step for step in steps if 'scripts/ci/publish-native-image.py' in step.get('run', '')
                        and '--name ' in step['run']]
        self.assertEqual(len(publications), 11)
        self.assertEqual(commands.count('--image '), 11)
        for step in publications:
            image = step['run'].split('--image "', 1)[1].split('"', 1)[0]
            self.assertIn('--image "' + image + '@${{ steps.' + step['id'] + '.outputs.digest }}"', commands)
            self.assertLess(steps.index(step), steps.index(record))
        retain = next(step for step in steps if step.get('name') == 'Retain exact publication digests')
        self.assertEqual(retain['uses'], 'actions/upload-artifact@v4')
        self.assertEqual(retain['with']['name'], 'release-images-${{ github.run_id }}-${{ github.run_attempt }}')
        self.assertEqual(retain['with']['path'], '${{ runner.temp }}/release-images.json')
        self.assertEqual(retain['with']['if-no-files-found'], 'error')
        self.assertNotIn('overwrite', retain['with'])
        self.assertLess(steps.index(record), steps.index(retain))
