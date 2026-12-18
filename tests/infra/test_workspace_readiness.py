# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import unittest
from unittest.mock import patch
from qualification.infra.api import Setup
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError


class WorkspaceReadinessTest(unittest.TestCase):
    def test_bind_waits_for_selected_node_without_repeating_permanent_conflicts(self):
        config = Config(Path('/tmp/setup.json'), {'schema_version': 1, 'name': 'demo', 'adapter': 'envoy',
            'infra': 'docker-compose', 'platform': {'mode': 'external', 'timeout': 2},
            'mas': {'mode': 'existing'}, 'ce': {'mode': 'none'}, 'proxy': {}})
        result = {'workspace_id': 'ws', 'cfn_id': 'node', 'changed': False}
        with patch('qualification.infra.api.bind_workspace', side_effect=[SetupError('waiting', 'node_not_ready'), result]), \
             patch('qualification.infra.api.time.sleep'):
            self.assertEqual(Setup(config)._step({'operation': 'bind-workspace'}), result)
        with patch('qualification.infra.api.bind_workspace', side_effect=SetupError('wrong CFN binding')) as bind, \
             patch('qualification.infra.api.time.sleep') as sleep:
            with self.assertRaises(SetupError):
                Setup(config)._step({'operation': 'bind-workspace'})
            self.assertEqual(bind.call_count, 1)
            sleep.assert_not_called()
