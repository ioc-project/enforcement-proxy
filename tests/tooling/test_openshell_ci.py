# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Mandatory OpenShell CI wiring and source-image reuse contracts."""
import os
from pathlib import Path
import subprocess
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[2]


class OpenShellCIContractTest(unittest.TestCase):
    def test_native_openshell_suite_is_required_before_publication(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text())
        self.assertIn('openshell', workflow['jobs']['integration-suites']['strategy']['matrix']['suite'])
        self.assertIn('integration-suites', workflow['jobs']['integration']['needs'])
        self.assertIn('integration', workflow['jobs']['publish']['needs'])

    def test_large_execution_blocks_use_composites_without_moving_job_gates(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text())
        expected = {'container-images': 'native-image', 'container-images-other': 'native-image',
                    'container-images-arm64': 'native-image', 'platform-validation': 'envoy-abi',
                    'integration-fixtures': 'integration-fixtures', 'integration-suites': 'integration-suite',
                    'publish': 'publish'}
        for job, action in expected.items():
            with self.subTest(job=job):
                calls = [s for s in workflow['jobs'][job]['steps'] if s.get('uses') == './.github/actions/ci/' + action]
                self.assertEqual(len(calls), 1)
                spec = yaml.safe_load((ROOT / '.github/actions/ci' / action / 'action.yml').read_text())
                self.assertEqual(spec['runs']['using'], 'composite')
                self.assertTrue(all(s.get('shell') == 'bash' for s in spec['runs']['steps'] if 'run' in s))
        self.assertEqual(workflow['jobs']['publish']['permissions']['packages'], 'write')
        self.assertEqual(workflow['permissions'], {'contents': 'read'})

    def test_prebuilt_native_suite_never_builds_or_pulls_fallback_images(self):
        env = {k: v for k, v in os.environ.items() if k not in ('MAKEFLAGS', 'MFLAGS')}
        result = subprocess.run(['make', '--no-print-directory', '-n', 'integration-openshell',
                                 'INTEGRATION_IMAGES_PREBUILT=1'], cwd=ROOT, env=env,
                                text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('openshell_e2e.py', result.stdout)
        self.assertIn('image inspect', result.stdout)
        self.assertNotIn('docker build', result.stdout)
        self.assertNotIn('docker pull', result.stdout)
