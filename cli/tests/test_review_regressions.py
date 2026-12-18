# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import copy
from datetime import datetime, timedelta, timezone
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.operations import readiness


class ReviewTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.data = {'schema_version': 1, 'name': 'travel', 'infra': 'kubernetes', 'adapter': 'envoy',
                     'platform': {'mode': 'external'}, 'mas': {'mode': 'existing'},
                     'ce': {'mode': 'none'}, 'proxy': {},
                     'kubernetes': {'context': 'test', 'namespace': 'agents'}}
        self.setup = Setup(Config(self.root / 'setup.yaml', self.data))
        self.identity = {'workspace': 'default', 'mas_id': 'mas-1', 'workloads': [
            {'workload_ref': 'kubernetes:agents/Deployment:planner', 'kind': 'agent', 'agent_id': 'agent-1'},
            {'workload_ref': 'kubernetes:agents/Deployment:tools', 'kind': 'mcp_server', 'mcp_server_id': 'mcp-1'}]}
        self.source = {'metadata': {'name': 'travel-identities', 'uid': 'source-1'},
                       'data': {'adapter': 'envoy', 'identity.yaml': yaml.safe_dump(self.identity)}}
        canonical = b'{"workspace":"default","mas_id":"mas-1","workloads":[{"workload_ref":"kubernetes:agents/Deployment:planner","kind":"agent","agent_id":"agent-1"},{"workload_ref":"kubernetes:agents/Deployment:tools","kind":"mcp_server","mcp_server_id":"mcp-1"}]}'
        revision = hashlib.sha256(canonical).hexdigest()
        self.rows = [{'metadata': {'name': name, 'generation': 2},
                      'spec': {'workloadName': name, 'masUID': 'source-1', 'masID': 'mas-1', 'identityRevision': revision, 'configurationHash': 'generation-1'},
                      'status': {'phase': 'Active', 'observedGeneration': 2, 'desiredGeneration': 'generation-1', 'appliedGeneration': 'generation-1',
                                 'runtimeGate': {'revoked': False, 'generation': 'generation-1', 'expires_at': (datetime.now(timezone.utc) + timedelta(seconds=20)).isoformat()},
                                 'conditions': [{'type': 'Qualified', 'status': 'True'}]}}
                     for name in ('planner', 'tools')]

    def test_readiness_requires_complete_current_workload_bindings(self):
        self.assertTrue(readiness(self.setup.config, self.source, self.rows, self.identity))
        self.assertFalse(readiness(self.setup.config, self.source, self.rows[:1], self.identity))
        for target, field, value in [('spec', 'identityRevision', 'stale'), ('status', 'observedGeneration', 1)]:
            rows = copy.deepcopy(self.rows)
            rows[0][target][field] = value
            self.assertFalse(readiness(self.setup.config, self.source, rows, self.identity))

    def test_registration_mapping_is_checked_before_registration(self):
        data = copy.deepcopy(self.data)
        data['ce'] = {'mode': 'none'}
        data['mas'] = {'mode': 'register', 'registration_file': 'members.yaml'}
        (self.root / 'members.yaml').write_text('name: app\nagents: [{key: planner, name: Planner, workload_ref: "kubernetes:foreign/Deployment:planner"}]\n')
        with self.assertRaisesRegex(SetupError, 'scope'):
            Setup(Config(self.setup.config.path, data)).plan('register')

    def test_only_proxy_diagnostics_are_available(self):
        for action in ('logs', 'port-forward'):
            for component in ('platform', 'ce'):
                with self.subTest(action=action, component=component), self.assertRaises(SetupError), patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError):
                    self.setup.run(action, component=component, service='api', local_port=19000, remote_port=9000)
            with patch('ioc_proxy_cli.operations.execute', return_value='') as execute:
                self.setup.run(action, component='proxy', service='api', local_port=19000, remote_port=9000)
            argv = execute.call_args.args[0]
            self.assertEqual(argv[argv.index('--namespace') + 1], 'travel-system')

    def test_failed_port_forward_is_not_reported_as_success(self):
        import subprocess
        with patch('subprocess.run', return_value=subprocess.CompletedProcess(['kubectl'], 1, stdout='secret', stderr='secret')):
            with self.assertRaises(SetupError):
                self.setup.run('port-forward', service='api', local_port=19000, remote_port=9000)


if __name__ == '__main__':
    unittest.main()
