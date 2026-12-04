# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Retired selections fail before owner reads, enrollment or business requests."""
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]


class RetiredAdapterTest(unittest.TestCase):
    def test_public_demo_launchers_reject_shadi_before_loading_owner(self):
        for name in ('noa', 'example-mas'):
            for infra in ('docker', 'mini-kube'):
                with self.subTest(name=name, infra=infra):
                    result = subprocess.run(
                        ['bash', str(ROOT / 'scripts/demos/demo.sh'), name, 'up', 'shadi', infra],
                        cwd=ROOT, env=os.environ | {'PYTHON': sys.executable,
                            'DEMO_ENV_FILE': '/missing/owner.env', 'EXAMPLE_ENV_FILE': '/missing/owner.env'},
                        text=True, capture_output=True, timeout=20)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    self.assertIn('envoy', result.stderr)
                    self.assertIn('openshell', result.stderr)
                    self.assertNotIn('Copy ', result.stderr)

    def test_envoy_verifier_rejects_retired_and_unpublished_baseline_before_output(self):
        path = ROOT / 'demos/docker-compose/noa/verification/verify.py'
        spec = importlib.util.spec_from_file_location('retired_noa_verification', path)
        verifier = importlib.util.module_from_spec(spec)
        with patch.object(sys, 'path', [str(path.parent), *sys.path]):
            spec.loader.exec_module(verifier)
        for adapter in ('shadi', 'none', 'unknown'):
            with self.subTest(adapter=adapter), patch.dict(os.environ, NOA_ADAPTER=adapter), \
                    patch.object(verifier.Path, 'mkdir') as mkdir, patch.object(verifier, 'request') as request:
                with self.assertRaisesRegex(ValueError, 'requires Envoy'):
                    verifier.main()
                mkdir.assert_not_called()
                request.assert_not_called()

    def test_example_application_rejects_retired_transports_and_integration_facts(self):
        for infra in ('docker-compose', 'mini-kube'):
            path = ROOT / 'demos' / infra / 'example-mas/application/example_mas/config.py'
            spec = importlib.util.spec_from_file_location('retired_example_config', path)
            module = importlib.util.module_from_spec(spec)
            with patch.dict(sys.modules, {spec.name: module}):
                spec.loader.exec_module(module)
            for overrides in ({'EXAMPLE_TRANSPORT': 'slim'}, {'EXAMPLE_TRANSPORT': 'shadi'},
                              {'SHADI_HOST_SERVICE': 'retired-host'}, {'IOC_SHADI_TELEMETRY_SOCKET': '/retired.sock'}):
                with self.subTest(infra=infra, overrides=overrides), \
                        patch.dict(os.environ, {'EXAMPLE_ROLE': 'coordinator', **overrides}, clear=True):
                    with self.assertRaisesRegex(ValueError, '[Rr]etired'):
                        module.Config.from_env()


if __name__ == '__main__':
    unittest.main()
