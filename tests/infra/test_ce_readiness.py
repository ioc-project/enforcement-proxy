# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from qualification.infra.api import Setup
from qualification.infra.config import Config


class CEReadinessTest(unittest.TestCase):
    def test_custom_compose_ce_readiness_stays_inside_selected_service(self):
        with tempfile.TemporaryDirectory() as directory:
            config = Config(Path(directory) / 'setup.json', {
                'schema_version': 1, 'name': 'demo', 'adapter': 'envoy', 'infra': 'docker-compose',
                'platform': {'mode': 'external'}, 'mas': {'mode': 'existing'},
                'ce': {'mode': 'custom', 'compose_files': ['app.yaml'], 'service': 'demo-ce',
                       'readiness_via_compose': True}, 'proxy': {'project': 'demo'}})
            commands = []
            def execute(argv, **options):
                commands.append(argv)
                return ''
            def associate(config, *, health_check):
                self.assertIsNotNone(health_check)
                health_check({'id': 'ce-one'})
                return {'ce_id': 'ce-one'}
            with patch('qualification.infra.api.associate', side_effect=associate), patch('qualification.infra.operations.execute', side_effect=execute):
                result = Setup(config)._step({'operation': 'associate-ce'})
            self.assertEqual(result, {'ce_id': 'ce-one'})
            self.assertEqual(commands[0][-7:], ['exec', '-T', 'demo-ce', 'wget', '-q', '--spider', 'http://127.0.0.1:18000/readyz'])
            self.assertEqual(commands[0][:4], ['docker', 'compose', '--project-name', 'demo'])
