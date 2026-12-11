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
                     'ce': {'mode': 'managed', 'namespace': 'agents'}, 'proxy': {},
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

    def test_retirement_rejects_changed_ce_and_platform_scope(self):
        self.setup._ownership('up')
        for section, field, value in [('ce', 'namespace', 'foreign'), ('ce', 'project', 'foreign'), ('platform', 'compose_files', ['foreign.yaml']), ('ce', 'workloads', ['deployment/foreign'])]:
            changed = copy.deepcopy(self.data)
            changed[section][field] = value
            with self.subTest(section=section, field=field), self.assertRaisesRegex(SetupError, 'scope'):
                Setup(Config(self.setup.config.path, changed))._ownership('down')

    def test_readiness_requires_complete_current_workload_bindings(self):
        self.assertTrue(readiness(self.setup.config, self.source, self.rows, self.identity))
        self.assertFalse(readiness(self.setup.config, self.source, self.rows[:1], self.identity))
        for target, field, value in [('spec', 'identityRevision', 'stale'), ('status', 'observedGeneration', 1)]:
            rows = copy.deepcopy(self.rows)
            rows[0][target][field] = value
            self.assertFalse(readiness(self.setup.config, self.source, rows, self.identity))

    def test_registration_mapping_is_checked_before_platform_startup(self):
        data = copy.deepcopy(self.data)
        data['ce'] = {'mode': 'none'}
        data['mas'] = {'mode': 'register', 'registration_file': 'members.yaml'}
        (self.root / 'members.yaml').write_text('name: app\nagents: [{key: planner, name: Planner, workload_ref: "kubernetes:foreign/Deployment:planner"}]\n')
        with self.assertRaisesRegex(SetupError, 'scope'):
            Setup(Config(self.setup.config.path, data)).plan('register')

    def test_platform_timeout_is_independent_of_proxy_timeout(self):
        for configured, expected in ((None, 990), (1200, 1290)):
            if configured is not None:
                self.data['platform']['timeout'] = configured
            with self.subTest(timeout=configured), patch('ioc_proxy_cli.operations.execute') as execute:
                self.setup._step({'argv': ['helm', 'upgrade', 'travel-platform'], 'component': 'platform'})
                self.assertEqual(execute.call_args.kwargs['timeout'], expected)
        for invalid in (0, -1, True, '900'):
            self.data['platform']['timeout'] = invalid
            with self.subTest(invalid=invalid), self.assertRaisesRegex(SetupError, 'platform.timeout'):
                self.setup.config.validate()

    def test_kubernetes_inspection_uses_component_namespace(self):
        self.data['platform']['namespace'] = 'fabric'
        self.data['ce']['namespace'] = 'cognition'
        for action in ('logs', 'port-forward'):
            for component, namespace in (('proxy', 'travel-system'), ('platform', 'fabric'), ('ce', 'cognition')):
                with self.subTest(action=action, component=component), patch('ioc_proxy_cli.operations.execute', return_value='') as execute:
                    self.setup.run(action, component=component, service='api', local_port=19000, remote_port=9000)
                argv = execute.call_args.args[0]
                self.assertEqual(argv[argv.index('--namespace') + 1], namespace)

    def test_failed_port_forward_is_not_reported_as_success(self):
        import subprocess
        with patch('subprocess.run', return_value=subprocess.CompletedProcess(['kubectl'], 1, stdout='secret', stderr='secret')):
            with self.assertRaises(SetupError):
                self.setup.run('port-forward', service='api', local_port=19000, remote_port=9000)


if __name__ == '__main__':
    unittest.main()
