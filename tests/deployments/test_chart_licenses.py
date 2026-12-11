# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
CHARTS = (
    ROOT / 'deployments/helm/ioc-enforcement-proxy',
    ROOT / 'cli/src/ioc_proxy_cli/assets/proxy/deployments/helm/ioc-enforcement-proxy',
    ROOT / 'cli/src/ioc_proxy_cli/assets/platform/helm',
)


class ChartLicenseTest(unittest.TestCase):
    @unittest.skipUnless(shutil.which('helm'), 'Helm is required to inspect packaged archives')
    def test_archives_contain_the_unmodified_repository_license(self):
        expected = (ROOT / 'LICENSE.txt').read_bytes()
        for chart in CHARTS:
            with self.subTest(chart=chart), tempfile.TemporaryDirectory() as directory:
                result = subprocess.run(['helm', 'package', str(chart), '--destination', directory],
                                        capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                metadata = yaml.safe_load((chart / 'Chart.yaml').read_text())
                archive = Path(directory) / f"{metadata['name']}-{metadata['version']}.tgz"
                with tarfile.open(archive) as bundle:
                    license_file = bundle.extractfile(metadata['name'] + '/LICENSE.txt')
                    self.assertIsNotNone(license_file)
                    self.assertEqual(license_file.read(), expected)
