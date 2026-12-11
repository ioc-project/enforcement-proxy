# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import tempfile
import unittest
import yaml
from ioc_proxy_cli.cli import main
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.api import Setup


class ApplicationProfileTest(unittest.TestCase):
    def test_an_unrelated_application_needs_no_setup_scripts(self):
        from ioc_proxy_cli.application_profile import initialize_application
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            (root / 'compose.yaml').write_text('services:\n  planner:\n    image: example/planner:1\n')
            (root / 'runtime.env').write_text('CF_ENFORCEMENT_ALLOW_PLAINTEXT=true\n')
            (root / 'identities.yaml').write_text('mas_id: actual-mas\nworkloads:\n- workload_ref: compose:travel/service:planner\n  kind: agent\n  agent_id: actual-agent\n')
            profile = root / 'application.yaml'
            profile.write_text(yaml.safe_dump({'schema_version': 1, 'name': 'travel',
                'defaults': {'platform': {'mode': 'external', 'cf_address': 'cfn:9003'},
                             'mas': {'mode': 'existing', 'identity_file': 'identities.yaml'}, 'ce': {'mode': 'none'}},
                'deployments': {'docker-compose': {'proxy': {'project': 'travel', 'compose_files': ['compose.yaml'], 'env_file': 'runtime.env'}}}}))
            destination = root / 'elsewhere/setup.yaml'
            initialize_application(destination, profile=profile, adapter='envoy', infra='docker-compose')
            config = Config.load(destination)
            self.assertEqual(config.data['proxy']['compose_files'], [str(root / 'compose.yaml')])
            self.assertEqual(Setup(config).plan()['name'], 'travel')
            self.assertEqual(list(destination.parent.iterdir()), [destination])
            self.assertFalse(config.state.exists())
