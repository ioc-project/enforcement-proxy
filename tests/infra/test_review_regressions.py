# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import copy
from datetime import datetime, timedelta, timezone
import hashlib
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from qualification.infra.api import Setup
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError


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

    def test_platform_timeout_is_independent_of_proxy_timeout(self):
        for configured, expected in ((None, 990), (1200, 1290)):
            if configured is not None:
                self.data['platform']['timeout'] = configured
            with self.subTest(timeout=configured), patch('qualification.infra.operations.execute') as execute:
                self.setup._step({'argv': ['helm', 'upgrade', 'travel-platform'], 'component': 'platform'})
                self.assertEqual(execute.call_args.kwargs['timeout'], expected)
        for invalid in (0, -1, True, '900'):
            self.data['platform']['timeout'] = invalid
            with self.subTest(invalid=invalid), self.assertRaisesRegex(SetupError, 'platform.timeout'):
                self.setup.config.validate()
