# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import copy
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import tempfile
import threading
import unittest

from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import Management, register, associate, bind_workspace


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        values = {
            '/api/workspaces': {'workspaces': [{'id': 'ws-1', 'name': 'Default Workspace', 'cfn_id': self.server.bound_node}]},
            '/api/cognition-fabric-nodes': {'nodes': [{'id': 'node-1', 'name': 'travel-cfn', 'status': 'online'}]},
            '/api/cognition-engines': {'cognition_engines': [{'id': 'ce-1', 'ce_type': 'CASA', 'enforcing_url': 'ce:18001', 'health_url': 'http://127.0.0.1:' + str(self.server.server_port) + '/api/ce-health', 'cfn_id': 'node-1', 'status': 'online'}]},
        }
        value = values.get(self.path, self.server.detail)
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(value).encode())

    def do_POST(self):
        value = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        self.server.posts.append((self.path, value))
        if getattr(self.server, 'conflict', False):
            self.send_response(409)
            self.end_headers()
            return
        if self.path.endswith('/cognition-engines'):
            response = {'ce_id': value['ce_id']}
        else:
            self.server.detail = dict(value, id='mas-1', mcp_servers=[dict(s, id='mcp-' + str(i)) for i, s in enumerate(value['mcp_servers'])])
            if self.server.ambiguous:
                self.connection.shutdown(2)
                return
            response = {'id': 'mas-1'}
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(response).encode())

    def do_PUT(self):
        value = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        self.server.bound_node = value['cfn_id']
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{}')


class ManagementTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        self.server.posts, self.server.detail, self.server.ambiguous = [], {}, False
        self.server.bound_node = 'node-1'
        thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.client = Management('http://127.0.0.1:' + str(self.server.server_port))
        self.config = Config(self.root / 'setup.yaml', {
            'schema_version': 1, 'name': 'travel', 'adapter': 'envoy', 'infra': 'docker-compose',
            'platform': {'mode': 'external', 'management_url': self.client.base, 'cfn_id': 'node-1'},
            'mas': {'mode': 'register', 'registration_file': 'members.yaml'},
            'ce': {'mode': 'none'}, 'proxy': {'project': 'travel'},
        })
        (self.root / 'members.yaml').write_text('''name: travel
agents:
  - key: planner
    name: Planner
    workload_ref: compose:travel/service:planner
mcp_servers:
  - key: tools
    name: Tools
    workload_ref: compose:travel/service:tools
    transport: streamable-http
    config: {url: "http://tools:8001/mcp"}
  - key: files
    name: Files
    workload_ref: compose:travel/service:files
    transport: streamable-http
    config: {url: "http://files:8001/mcp"}
providers:
  - key: model
    name: Model
    setting: AI_GATEWAY_BASE_URL
''')

    def test_python_registration_reuses_logical_ids(self):
        from ioc_proxy_cli.api import Setup
        from ioc_proxy_cli.local import gateway_input
        path = self.root / 'ioc.yaml'
        path.write_text(f"""version: 2
name: radar
runtime: {{type: python}}
fabric: {{management_url: {self.client.base}, enforcement_address: cfn:9003, cfn_id: node-1}}
mas: {{mode: register}}
agents: [{{key: supervisor}}, {{key: researcher}}]
providers:
  - {{key: llm, setting: OPENAI_BASE_URL, url: https://model.test/v1}}
mcp_servers:
  - {{key: tools, url: https://tools.test/mcp}}
""")
        first = Setup(path).run('register')
        self.assertEqual(first, Setup(path).run('register'))
        self.assertEqual(len(self.server.posts), 1)
        data = gateway_input(Config.load(path), first)
        self.assertEqual(sorted(data['Agents']), ['researcher', 'supervisor'])
        self.assertEqual(data['MCPID'], 'mcp-0')

    def test_shared_registration_keeps_keys_on_retry_and_blocks_changes(self):
        from unittest.mock import patch
        from ioc_proxy_cli.api import Setup
        path = self.root / 'ioc.yaml'
        (self.root / 'compose.yaml').write_text('services: {app: {image: radar}}')
        header = f"""version: 2
name: radar
runtime: {{type: docker-compose, file: compose.yaml}}
fabric: {{management_url: {self.client.base}, enforcement_address: cfn:9003, cfn_id: node-1}}
mas: {{mode: register}}
agents:
"""
        entries = [f'  - {{key: {k}, name: {k.title()}, service: app}}\n'
                   for k in ('supervisor', 'researcher', 'analyst')]
        path.write_text(header + ''.join(entries))
        setup = Setup(path)
        self.assertIn('blocked', setup.plan())
        with self.assertRaises(SetupError):
            setup.up()
        self.assertFalse(self.server.posts)
        self.assertFalse(setup.config.state.exists())
        with patch('ioc_proxy_cli.operations.docker_engine_id', return_value='engine'):
            first = setup.run('register')['results'][0]['identity']
            path.write_text(header + ''.join(reversed(entries)))
            self.assertEqual(first, Setup(path).run('register')['results'][0]['identity'])
            path.write_text(header + ''.join(entries).replace('analyst', 'other'))
            with self.assertRaisesRegex(SetupError, 'different inputs'):
                Setup(path).run('register')
        self.assertEqual(len(self.server.posts), 1)
        agents = self.server.posts[0][1]['agents']
        self.assertEqual(len(agents), 3)
        self.assertEqual(len(first['workloads']), 1)
        self.assertEqual(first['workloads'][0]['agent_ids'], {a['name'].lower(): a['agent_id'] for a in agents})
        self.assertEqual(first, setup.identity())

    def test_single_file_registration_reuses_receipt(self):
        path = self.root / 'ioc.yaml'
        path.write_text(f"""version: 2
name: travel
fabric:
  management_url: {self.client.base}
  enforcement_address: cfn:9003
  cfn_id: node-1
runtime: {{type: docker-compose, file: compose.yaml}}
mas: {{mode: register}}
agents:
  - {{name: Planner, service: planner}}
mcp_servers:
  - name: Tools
    service: tools
    transport: streamable-http
    config: {{url: http://tools:8001/mcp}}
providers:
  - {{name: Model, setting: AI_GATEWAY_BASE_URL}}
""")
        first = register(Config.load(path))
        self.assertEqual(first, register(Config.load(path)))
        self.assertEqual(len(self.server.posts), 1)
        self.assertEqual(first['workloads'][1]['mcp_server_id'], 'mcp-0')
        self.assertEqual(first['external_destinations'][0]['setting'], 'AI_GATEWAY_BASE_URL')

    def test_registration_creates_once_and_keeps_mcp_resource_ids(self):
        first = register(self.config, self.client)
        second = register(self.config, self.client)
        self.assertEqual(first, second)
        self.assertEqual(len(self.server.posts), 1)
        self.assertEqual(first['mas_id'], 'mas-1')
        self.assertEqual([w['mcp_server_id'] for w in first['workloads'] if w['kind'] == 'mcp_server'], ['mcp-0', 'mcp-1'])
        self.assertEqual(len(first['external_destinations']), 1)
        self.assertTrue(self.config.identity_path.exists())
        self.assertEqual(self.config.identity_path.stat().st_mode & 0o777, 0o600)

    def test_ambiguous_creation_requires_exact_recovery_without_reposting(self):
        self.server.ambiguous = True
        with self.assertRaisesRegex(SetupError, 'unknown'):
            register(self.config, self.client)
        with self.assertRaisesRegex(SetupError, 'recover'):
            register(self.config, self.client)
        self.assertEqual(len(self.server.posts), 1)
        self.server.ambiguous = False
        result = register(self.config, self.client, recover_id='mas-1')
        self.assertEqual(result['mas_id'], 'mas-1')
        self.assertEqual(len(self.server.posts), 1)

    def test_definite_conflict_can_resume_same_request_after_owner_resolves_it(self):
        self.server.conflict = True
        with self.assertRaises(SetupError) as caught:
            register(self.config, self.client)
        self.assertEqual(caught.exception.code, 'management_conflict')
        rejected = self.server.posts[0]
        self.server.conflict = False
        result = register(self.config, self.client)
        self.assertEqual(result['mas_id'], 'mas-1')
        self.assertEqual(self.server.posts, [rejected, rejected])

    def test_json_identity_output_is_readable_by_native_demo_consumers(self):
        self.config.data['mas']['identity_file'] = 'identities.json'
        identity = register(self.config, self.client)
        self.assertEqual(json.loads(self.config.identity_path.read_text()), identity)

    def test_previous_default_state_blocks_duplicate_registration(self):
        previous_state = '.ioc-scaling/' + self.config.data['name']
        previous = Config(self.config.path, dict(self.config.data, state_directory=previous_state))
        identity = register(previous, self.client)
        with self.assertRaisesRegex(SetupError, 'state_directory'):
            register(self.config, self.client)
        self.assertEqual(len(self.server.posts), 1)
        self.assertEqual(register(previous, self.client), identity)
        self.assertEqual(len(self.server.posts), 1)

    def test_repeated_registration_preserves_existing_identity_bytes(self):
        identity = register(self.config, self.client)
        original = json.dumps(identity, separators=(',', ':')) + '\n'
        self.config.identity_path.write_text(original)
        register(self.config, self.client)
        self.assertEqual(self.config.identity_path.read_text(), original)

    def test_stable_management_origin_preserves_registration_across_forward_addresses(self):
        self.client.origin = 'kubernetes:demo/namespace:agents/service:management:9000'
        first = register(self.config, self.client)
        self.client.base = self.client.base.replace('127.0.0.1', 'localhost')
        self.assertEqual(register(self.config, self.client), first)
        self.assertEqual(len(self.server.posts), 1)
        self.client.origin = 'kubernetes:other/namespace:agents/service:management:9000'
        with self.assertRaisesRegex(SetupError, 'different inputs'):
            register(self.config, self.client)
        self.assertEqual(len(self.server.posts), 1)

    def test_changed_member_manifest_does_not_create_another_mas(self):
        register(self.config, self.client)
        path = self.root / 'members.yaml'
        path.write_text(path.read_text().replace('Planner', 'Another planner'))
        with self.assertRaisesRegex(SetupError, 'different'):
            register(self.config, self.client)
        self.assertEqual(len(self.server.posts), 1)

    def test_wrong_cfn_is_rejected_before_registration(self):
        value = copy.deepcopy(self.config.data)
        value['platform']['cfn_id'] = 'other-node'
        with self.assertRaisesRegex(SetupError, 'bound'):
            register(Config(self.config.path, value), self.client)
        self.assertEqual(self.server.posts, [])

    def test_new_platform_can_bind_its_exact_named_cfn_before_registration(self):
        self.server.bound_node = None
        self.config.data['platform'].update(cfn_id='', cfn_name='travel-cfn')
        result = bind_workspace(self.config, self.client)
        self.assertTrue(result['changed'])
        self.assertEqual(self.server.bound_node, 'node-1')
        self.assertFalse(bind_workspace(self.config, self.client)['changed'])
        self.assertEqual(register(self.config, self.client)['mas_id'], 'mas-1')

    def test_association_uses_exact_online_ce_and_mas(self):
        identity = register(self.config, self.client)
        self.config.data['ce'] = {'mode': 'existing', 'ce_id': 'ce-1'}
        result = associate(self.config, self.client, identity)
        self.assertEqual(result['ce_id'], 'ce-1')
        self.assertEqual(self.server.posts[-1], ('/api/workspaces/ws-1/multi-agentic-systems/mas-1/cognition-engines', {'ce_id': 'ce-1'}))

    def test_unhealthy_ce_is_not_associated_despite_online_registry_status(self):
        identity = register(self.config, self.client)
        self.config.data['ce'] = {'mode': 'existing', 'ce_id': 'ce-1', 'readiness_url': 'http://127.0.0.1:1/readyz'}
        with self.assertRaisesRegex(SetupError, 'health|ready'):
            associate(self.config, self.client, identity)
        self.assertEqual(len(self.server.posts), 1)

    def test_association_rejects_changed_mas_members_before_remote_mutation(self):
        identity = register(self.config, self.client)
        self.config.data['ce'] = {'mode': 'existing', 'ce_id': 'ce-1'}
        self.server.detail['agents'][0]['agent_id'] = 'foreign-agent'
        with self.assertRaisesRegex(SetupError, 'members'):
            associate(self.config, self.client, identity)
        self.assertEqual(len(self.server.posts), 1)

    def test_management_request_cannot_escape_to_another_origin(self):
        for path in ('https://evil.test/api/workspaces', '//evil.test/api/workspaces', '/api/../secrets'):
            with self.subTest(path=path), self.assertRaises(SetupError):
                self.client.call(path)


if __name__ == '__main__':
    unittest.main()
