# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Pinned external contracts and normal image publication, without a live sandbox."""
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml
from tests.tooling.ci_workflow import workflow as ci_workflow

ROOT = Path(__file__).resolve().parents[2]


class OpenShellContractTest(unittest.TestCase):
    def test_upstream_middleware_contract_is_unmodified(self):
        path = ROOT / 'backend/third_party/openshell/proto/supervisor_middleware.proto'
        self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(),
                         'b3c2037a6b51285b48a39025b85e79a4c717a2b95accb89cf43dbe6079831c75')
        config = yaml.safe_load((path.parents[1] / 'buf.gen.yaml').read_text())
        self.assertTrue(config['managed']['enabled'])
        self.assertIn('openshell-proto-generate', (ROOT / 'Makefile').read_text())

    def test_both_native_architectures_build_and_test_adapter(self):
        workflow = ci_workflow()
        for job in ('container-images', 'container-images-arm64'):
            images = workflow['jobs'][job]['strategy']['matrix']['image']
            image = next(item for item in images if item['name'] == 'openshell-middleware')
            self.assertEqual(image['file'], 'deployments/docker/Dockerfile.ioc-openshell-middleware')
            tests = [step for step in workflow['jobs'][job]['steps']
                     if step.get('with', {}).get('target') == 'test']
            self.assertTrue(any('openshell-middleware' in step.get('if', '') for step in tests))
        publication = workflow['jobs']['publish']['steps']
        image = next(step for step in publication if step.get('id') == 'openshell')
        self.assertIn('--name openshell-middleware', image['run'])
        self.assertIn('${OPENSHELL_MIDDLEWARE_IMAGE}', image['run'])
        self.assertNotIn('uses', image)
        exports = [step for step in workflow['jobs']['container-images']['steps']
                   if step.get('uses') == './.github/actions/export-native-image']
        self.assertTrue(any(step['with']['name'] == '${{ matrix.image.name }}' for step in exports))

    def test_same_image_resolver_supports_local_and_published_modes(self):
        script = '''set -eu
source scripts/lib/enforcement-images.sh
ENFORCEMENT_ENV_FILES=("$2")
ENFORCEMENT_LOCAL_ENV_FILES=("$2")
enforcement_resolve_images "$1"
printf '%s' "$OPENSHELL_MIDDLEWARE_IMAGE"
'''
        with tempfile.TemporaryDirectory() as directory:
            env_file = Path(directory) / 'empty.env'
            env_file.write_text('')
            environment = {key: value for key, value in os.environ.items()
                           if key not in ('OPENSHELL_MIDDLEWARE_IMAGE', 'ENFORCEMENT_OPENSHELL_TAG', 'CF_REGISTRY')}
            for mode, expected in (
                    ('local', 'ioc-enforcement-openshell-middleware:dev'),
                    ('pull', 'ghcr.io/ioc-project/ioc-scaling-enforcement-proxy-openshell-middleware:latest')):
                result = subprocess.run(['bash', '-c', script, 'images', mode, str(env_file)],
                                        cwd=ROOT, env=environment, text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout, expected)


if __name__ == '__main__':
    unittest.main()
