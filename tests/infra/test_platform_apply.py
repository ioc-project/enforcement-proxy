# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import tempfile
import unittest

from qualification.infra.api import Setup
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError


class PlatformApplyTest(unittest.TestCase):
    def test_owner_chart_stages_mutable_values_without_readiness_or_scope_changes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            (root / 'chart').mkdir()
            values = root / 'values.json'
            values.write_text('{"activate": false}')
            config = Config(root / 'setup.json', {'schema_version': 1, 'name': 'demo-platform',
                'adapter': 'envoy', 'infra': 'kubernetes', 'mas': {'mode': 'existing'}, 'ce': {'mode': 'none'},
                'proxy': {}, 'kubernetes': {'context': 'demo', 'namespace': 'agents'},
                'platform': {'mode': 'managed', 'chart': 'chart', 'namespace': 'agents', 'release': 'demo',
                    'values_files': ['values.json'], 'mutable_values': True, 'server_side': False}})
            setup = Setup(config)
            plan = setup.plan('apply-platform')
            command = next(step['argv'] for step in plan['steps'] if 'argv' in step)
            self.assertNotIn('--wait', command)
            self.assertIn('--server-side=false', command)
            self.assertNotIn(str(values), command)
            setup._ownership('apply-platform')
            receipt = (config.state / 'installation.json').read_bytes()
            setup._step(plan['steps'][0])
            snapshot = Path(command[command.index('-f') + 1])
            self.assertEqual(json.loads(snapshot.read_text()), {'activate': False})
            values.write_text('{"activate": true}')
            setup._ownership('apply-platform')
            self.assertEqual((config.state / 'installation.json').read_bytes(), receipt)
            self.assertEqual(json.loads(snapshot.read_text()), {'activate': False})
            config.data['platform']['release'] = 'foreign'
            with self.assertRaisesRegex(SetupError, 'scope'):
                setup._ownership('apply-platform')
