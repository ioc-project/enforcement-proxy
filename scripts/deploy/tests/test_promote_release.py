# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import importlib.util
from pathlib import Path
import re
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('promote', Path(__file__).parents[1] / 'promote_release.py')
p = importlib.util.module_from_spec(spec)
spec.loader.exec_module(p)

class PromotionTest(unittest.TestCase):
    def test_every_ci_tested_image_variant_is_promoted(self):
        workflow = (Path(__file__).parents[3] / '.github/workflows/ci.yml').read_text()
        tested = set(re.findall(r'^\s+tag:\s+ghcr\.io/cisco-eti/(\S+)\s*$', workflow, re.MULTILINE))
        # The Docker operator now shares the native operator matrix builder.
        shared = re.search(r'      - name: Build Docker operator from the shared native build\n(.*?)(?=      - name:)', workflow, re.DOTALL)
        self.assertIsNotNone(shared)
        self.assertIn("if: matrix.image.name == 'operator'", shared.group(1))
        self.assertIn('target: docker-runtime', shared.group(1))
        self.assertIn('tags: ${{ env.OPERATOR_DOCKER_IMAGE }}:ci-${{ github.sha }}', shared.group(1))
        docker_operator = re.search(r'^  OPERATOR_DOCKER_IMAGE: ghcr\.io/cisco-eti/(\S+)$', workflow, re.MULTILINE)
        self.assertIsNotNone(docker_operator)
        tested.add(docker_operator.group(1))
        host = re.search(r'      - name: Build SHADi host from the shared native build\n(.*?)(?=      - name:)', workflow, re.DOTALL)
        self.assertIsNotNone(host)
        self.assertIn("if: matrix.image.name == 'operator'", host.group(1))
        self.assertIn('target: shadi-runtime', host.group(1))
        self.assertIn('tags: ${{ env.SHADI_HOST_IMAGE }}:ci-${{ github.sha }}', host.group(1))
        host_image = re.search(r'^  SHADI_HOST_IMAGE: ghcr\.io/cisco-eti/(\S+)$', workflow, re.MULTILINE)
        self.assertIsNotNone(host_image)
        tested.add(host_image.group(1))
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
