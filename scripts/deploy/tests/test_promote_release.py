# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('promote', Path(__file__).parents[1] / 'promote_release.py')
p = importlib.util.module_from_spec(spec)
spec.loader.exec_module(p)

class PromotionTest(unittest.TestCase):
    def test_every_ci_tested_image_variant_is_promoted(self):
        from tests.tooling.ci_workflow import workflow
        ci = workflow()
        tested = {entry['tag'].split('ghcr.io/cisco-eti/', 1)[1]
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
            tested.add(ci['env'][image_var].split('ghcr.io/cisco-eti/', 1)[1])
        self.assertTrue(tested)
        self.assertEqual(set(p.IMAGES), tested)
        self.assertEqual(len(p.IMAGES), len(tested))

    def test_version_validation(self):
        for value in ('0.0.1-alpha', 'v1.2.3', '1.2.3-rc.1'):
            self.assertEqual(p.version(value), value)
        for value in ('latest', '../main', '01.2.3', '1.2.3+build', '$(command)'):
            with self.assertRaises(ValueError): p.version(value)

    def test_all_images_checked_before_any_write_and_conflicts_fail(self):
        with patch.object(p, 'digest', side_effect=['sha256:a', None, 'sha256:b', 'sha256:other']), patch.object(p, 'run') as run:
            with self.assertRaises(ValueError): p.plan(['one', 'two'], 'a'*40, '0.0.1-alpha')
            run.assert_not_called()

    def test_identical_existing_tag_is_idempotent(self):
        with patch.object(p, 'digest', side_effect=['sha256:a', 'sha256:a']):
            self.assertEqual(p.plan(['one'], 'a'*40, '0.0.1-alpha')[0]['digest'], 'sha256:a')

    def test_green_run_requires_publication_job(self):
        with patch.object(p, 'run', side_effect=['[{"databaseId":1,"status":"completed","conclusion":"success"}]', '{"jobs":[{"name":"Publish GHCR images and Helm chart","conclusion":"skipped"}]}']):
            with self.assertRaises(ValueError): p.qualified_run('a'*40)
