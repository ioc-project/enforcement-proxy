# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise exact-revision artifact loading without Docker or network access."""
import gzip
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]

class ImageLoaderTest(unittest.TestCase):
    def run_loader(self, missing=None, sha='a' * 40):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            calls = path / 'calls'
            docker = path / 'docker'
            docker.write_text('#!/bin/sh\necho "$*" >> "$CALLS"\nif [ "$1" = load ]; then cat >/dev/null; fi\n')
            docker.chmod(0o755)
            for name in ('operator', 'sidecar', 'wasm', 'shadi-verifier', 'shadi-host', 'slim-mcp-host', 'openshell-middleware', 'fixtures'):
                if name != missing:
                    (path / (name + '.tar.gz')).write_bytes(gzip.compress(b'fixture archive'))
            env = dict(os.environ, PATH=str(path)+os.pathsep+os.environ['PATH'], CALLS=str(calls), CI_IMAGE_SHA=sha, REGISTRY='registry')
            for name in ('OPERATOR_DOCKER', 'SIDECAR', 'WASM', 'SHADI_VERIFIER', 'SHADI_HOST', 'SLIM_MCP_HOST', 'OPENSHELL_MIDDLEWARE'):
                env[name+'_IMAGE'] = 'registry/'+name.lower()
            result = subprocess.run(['bash', str(ROOT/'scripts/ci/load-integration-images.sh'), str(path)], env=env, capture_output=True, text=True)
            return result, calls.read_text().splitlines() if calls.exists() else []

    def test_loads_and_checks_exact_commit_before_tagging(self):
        result, calls = self.run_loader()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls.count('load'), 8)
        checks = [x for x in calls if x.startswith('image inspect ')]
        self.assertEqual(len(checks), 10)
        self.assertTrue(all(x.endswith(':ci-'+'a'*40) for x in checks))
        self.assertEqual(len([x for x in calls if x.startswith('tag ')]), 10)

    def test_missing_artifact_fails_without_fallback_or_tagging(self):
        result, calls = self.run_loader(missing='operator')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(x.startswith(('tag ', 'build ', 'pull ')) for x in calls))

    def test_invalid_revision_never_calls_docker(self):
        result, calls = self.run_loader(sha='latest')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(calls, [])
