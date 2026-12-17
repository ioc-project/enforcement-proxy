# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Explicit onboarding ownership, CF API shapes, and managed stack isolation."""
import copy
import importlib.util
import json
from pathlib import Path
import shutil
import tempfile
import unittest
import uuid
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'qualification/docker-compose/example-mas'
SPEC = importlib.util.spec_from_file_location('example_platform_test', DEMO / 'scripts/stack.py')
platform = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(platform)
p = platform.provisioning
CONFIG = json.loads((DEMO / 'config/bootstrap.json').read_text())


class Management:
    base = 'http://management.invalid:9000'

    def __init__(self):
        self.calls, self.created = [], []
        self.detail = None
        self.response = 'normal'
        self.rewrite_agent = False
        self.workspace = 'workspace-id'
        self.cfn = 'cfn-id'
        self.output = None

    def call(self, path, method='GET', body=None, accept=()):
        self.calls.append((method, path, copy.deepcopy(body)))
        collection = '/api/workspaces/' + self.workspace + '/multi-agentic-systems'
        if path == '/api/workspaces':
            return {'workspaces': [{'id': self.workspace, 'name': 'Default Workspace', 'cfn_id': self.cfn}]}
        if path == '/api/cognition-fabric-nodes':
            return {'nodes': [{'id': 'cfn-id', 'name': 'example-node', 'status': 'online'}]}
        if method == 'POST' and path == collection:
            pending = json.loads((self.output / 'provisioning-receipt.json').read_text())
            assert pending['state'] == 'creation_pending' and pending['request'] == body
            assert set(body) == {'name', 'description', 'agents', 'mcp_servers'}
            assert all(set(a) == {'agent_id', 'name'} for a in body['agents'])
            assert set(body['mcp_servers'][0]) == {'name', 'transport', 'config'}
            self.created.append(copy.deepcopy(body))
            self.detail = dict(id='assigned-mas', name=body['name'], agents=copy.deepcopy(body['agents']), mcp_servers=[dict(id='assigned-mcp', **body['mcp_servers'][0])])
            if self.rewrite_agent:
                self.detail['agents'][0]['agent_id'] = 'rewritten-agent'
            if self.response == 'lost':
                raise p.bootstrap.Pending('response lost after creation')
            if self.response == 'malformed':
                return []
            if self.response == 'missing-id':
                return {'name': body['name']}
            if self.response == 'wrong-name':
                return {'id': 'assigned-mas', 'name': 'wrong-name'}
            return {'id': 'assigned-mas', 'name': body['name']}
        if method == 'GET' and path == collection + '/assigned-mas':
            return copy.deepcopy(self.detail)
        if path == '/api/cognition-engines':
            return {'cognition_engines': [{'id': 'ce-id', 'ce_type': CONFIG['ce_type'], 'enforcing_url': CONFIG['ce_address'], 'cfn_id': 'cfn-id', 'status': 'online'}]}
        if method == 'POST' and path == collection + '/assigned-mas/cognition-engines':
            assert body == {'ce_id': 'ce-id'} and accept == (409,)
            return {}
        raise AssertionError((method, path, body))


class ProvisionTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.output = Path(self.temp.name) / 'automatic'
        self.management = Management()
        self.management.output = self.output

    def provision(self, **kwargs):
        return p.provision(self.management, CONFIG, self.output, timeout=0, **kwargs)

    def test_create_once_uses_random_client_agent_ids_and_server_mas_mcp_ids(self):
        path = self.provision()
        ids = json.loads(path.read_text())
        self.assertEqual(ids['mas_id'], 'assigned-mas')
        self.assertEqual(ids['workloads'][2]['mcp_server_id'], 'assigned-mcp')
        for a in self.management.created[0]['agents']:
            self.assertEqual(uuid.UUID(a['agent_id']).version, 4)
        self.assertEqual(self.provision(), path)
        self.assertEqual(len(self.management.created), 1)
        self.assertFalse(any(path.endswith('/multi-agentic-systems') and method == 'GET' for method, path, _ in self.management.calls))

    def test_ambiguous_responses_leave_pending_receipt_and_never_retry_post(self):
        for response in ('lost', 'malformed', 'missing-id'):
            with self.subTest(response=response), tempfile.TemporaryDirectory() as directory:
                self.output = Path(directory)
                self.management = Management()
                self.management.output = self.output
                self.management.response = response
                with self.assertRaisesRegex(p.ProvisioningError, 'unknown'):
                    self.provision()
                with self.assertRaisesRegex(p.ProvisioningError, 'unknown'):
                    self.provision()
                self.assertEqual(len(self.management.created), 1)
                self.assertEqual(json.loads((self.output / 'provisioning-receipt.json').read_text())['state'], 'creation_pending')
                self.provision(recover_mas_id='assigned-mas')
                self.assertEqual(len(self.management.created), 1)

    def test_known_id_is_durable_before_rejecting_bad_create_name(self):
        self.management.response = 'wrong-name'
        with self.assertRaisesRegex(p.ProvisioningError, 'response name'):
            self.provision()
        receipt = json.loads((self.output / 'provisioning-receipt.json').read_text())
        self.assertEqual((receipt['state'], receipt['mas_id']), ('created', 'assigned-mas'))
        self.provision()
        self.assertEqual(len(self.management.created), 1)

    def test_server_rewriting_agent_id_is_rejected_without_recreation(self):
        self.management.rewrite_agent = True
        for _ in range(2):
            with self.assertRaisesRegex(p.ProvisioningError, 'rewrote'):
                self.provision()
        self.assertEqual(len(self.management.created), 1)

    def test_malformed_detail_is_rejected(self):
        self.provision()
        self.management.detail['agents'][0]['agent_id'] = None
        with self.assertRaises(p.ProvisioningError):
            self.provision()
        self.assertEqual(len(self.management.created), 1)

    def test_changed_canonical_artifact_is_never_overwritten(self):
        identity = self.provision()
        identity.write_text('{}')
        with self.assertRaisesRegex(p.ProvisioningError, 'changed'):
            self.provision()
        self.assertEqual(identity.read_text(), '{}')
        self.assertEqual(len(self.management.created), 1)

    def test_changed_receipt_request_is_rejected_before_any_remote_call(self):
        self.provision()
        receipt = self.output / 'provisioning-receipt.json'
        value = json.loads(receipt.read_text())
        value['request']['name'] = 'another-mas'
        receipt.write_text(json.dumps(value))
        self.management.calls.clear()
        with self.assertRaisesRegex(p.ProvisioningError, 'receipt'):
            self.provision()
        self.assertEqual(self.management.calls, [])

    def test_changed_workspace_rejects_resume_without_another_create(self):
        self.provision()
        self.management.workspace = 'another-workspace'
        with self.assertRaisesRegex(p.ProvisioningError, 'Workspace changed'):
            self.provision()
        self.assertEqual(len(self.management.created), 1)

    def test_foreign_workspace_binding_is_never_retargeted(self):
        self.management.cfn = 'foreign-cfn'
        with self.assertRaisesRegex(ValueError, 'retarget'):
            self.provision()
        self.assertEqual(self.management.created, [])
        self.assertFalse(any(method == 'PUT' for method, _, _ in self.management.calls))

    def test_unowned_artifacts_and_recovery_without_receipt_reject_create(self):
        self.output.mkdir()
        (self.output / 'identities.json').write_text('{}')
        with self.assertRaisesRegex(p.ProvisioningError, 'ownership receipt'):
            self.provision()
        self.assertEqual(self.management.calls, [])

    def test_symlink_identity_is_rejected_without_following(self):
        self.output.mkdir()
        source = Path(self.temp.name) / 'foreign.json'
        source.write_text('{}')
        (self.output / 'identities.json').symlink_to(source)
        with self.assertRaisesRegex(p.ProvisioningError, 'symlinks'):
            self.provision()
        self.assertEqual(self.management.calls, [])


class PlatformTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.demo = Path(self.temp.name)
        shutil.copytree(DEMO / 'config', self.demo / 'config')
        self.values = {'DEMO_ROOT': str(self.demo)}
        self.command, self.compose = mock.Mock(), mock.Mock()
        self.platform = platform.ExamplePlatform(self.values, {}, self.command, self.compose)
        self.ids = {'workspace': 'default', 'mas_id': 'assigned-mas', 'workloads': [
            {'workload_ref': f'compose:{platform.PROJECT}/service:{role}', 'kind': kind, key: canonical}
            for role, kind, key, canonical in [('coordinator', 'agent', 'agent_id', 'coordinator-id'), ('worker', 'agent', 'agent_id', 'worker-id'), ('mcp', 'mcp_server', 'mcp_server_id', 'mcp-id')]]}

    def test_foreign_running_or_stopped_container_blocks_all_mutation(self):
        self.compose.return_value = json.dumps({'services': {'ioc-scale-db': {'container_name': 'ioc-scale-db'}}})
        self.command.side_effect = ['ioc-scale-db\n', json.dumps([{'Name': '/ioc-scale-db', 'Config': {'Labels': {'com.docker.compose.project': 'active-noa'}}}])]
        with self.assertRaisesRegex(ValueError, 'foreign container ioc-scale-db'):
            self.platform.up()
        self.assertEqual(self.compose.call_args_list, [mock.call('config', '--format', 'json')])

    def test_supplied_ids_render_native_ce_policy_in_separate_context(self):
        self.values['RUNTIME_IDENTITY_FILE'] = '/external/identities.yaml'
        directory = self.platform.prepare_ce(self.ids)
        self.assertEqual(directory.parent, self.demo / '.local/external')
        self.assertFalse((self.demo / '.local/automatic').exists())
        policy = json.loads((directory / 'ce-config.json').read_text())
        self.assertEqual(policy['rules'][0]['sources'], ['coordinator-id'])
        self.assertEqual(policy['rules'][1]['destinations'], ['mcp-id'])
        self.assertEqual(policy['content_rules'][0]['evidence'], 'a2a_message_input')
        self.assertEqual(policy['content_rules'][0]['destinations'], ['worker-id'])
        self.assertEqual(self.values['EXAMPLE_EVENT_SERVICE'], 'assigned-mas')
        events = json.loads((directory / 'event-rules.yaml').read_text())
        self.assertEqual(events['rules'][0]['rule'], 'source.service_name == "assigned-mas"')
        self.assertEqual(self.values['DEMO_IDENTITY_DIRECTORY'], str(directory))
        self.assertFalse(self.command.called)
        self.assertFalse(self.compose.called)

    def test_different_external_ids_use_different_context_and_no_owned_receipt(self):
        first = self.platform.prepare_ce(self.ids)
        other = copy.deepcopy(self.ids)
        other['mas_id'] = 'another-mas'
        second = self.platform.prepare_ce(other)
        self.assertNotEqual(first, second)
        self.assertEqual((first / 'mas-id').read_text(), 'assigned-mas\n')

    def test_automatic_identity_requires_its_completed_unchanged_receipt(self):
        self.values['RUNTIME_IDENTITY_FILE'] = str(self.demo / '.local/automatic/identities.json')
        with self.assertRaisesRegex(ValueError, 'ownership artifacts'):
            self.platform.prepare_ce(self.ids)

    def test_supplied_ids_are_checked_against_exact_cfn_resource_ids_before_association(self):
        self.platform.prepare_ce(self.ids)
        with mock.patch.object(self.platform, 'cli', side_effect=ValueError('workload IDs differ')) as cli:
            with self.assertRaisesRegex(ValueError, 'workload IDs'):
                self.platform.associate()
        cli.assert_called_once_with('associate-ce')

    def test_automatic_ce_restart_revalidates_receipt_and_preserves_canonical_ids(self):
        management = Management()
        management.output = self.demo / '.local/automatic'
        identity = p.provision(management, CONFIG, management.output, timeout=0)
        self.values['RUNTIME_IDENTITY_FILE'] = str(identity)
        self.platform.management = management
        ids = json.loads(identity.read_text())
        directory = self.platform.prepare_ce(ids)
        self.assertEqual(directory, management.output)
        before = identity.read_bytes()
        self.platform.prepare_ce(ids)
        self.assertEqual(identity.read_bytes(), before)
        receipt = directory / 'provisioning-receipt.json'
        record = json.loads(receipt.read_text())
        record['request']['name'] = 'tampered-name'
        receipt.write_text(json.dumps(record))
        with self.assertRaisesRegex(p.ProvisioningError, 'receipt'):
            self.platform.prepare_ce(ids)

    def test_supplied_ids_associate_only_the_exact_registered_mas(self):
        self.platform.prepare_ce(self.ids)
        with mock.patch.object(self.platform, 'cli', return_value={'mas_id': 'assigned-mas'}) as cli:
            self.assertEqual(self.platform.associate(), {'mas_id': 'assigned-mas'})
        cli.assert_called_once_with('associate-ce')

    def test_start_ce_requires_prepared_context(self):
        with self.assertRaisesRegex(ValueError, 'Prepare'):
            self.platform.start_ce()
        self.assertFalse(self.compose.called)

    def test_fresh_cli_registration_renders_ce_artifacts_without_legacy_receipts(self):
        automatic = self.demo / '.local/automatic'
        automatic.mkdir(parents=True)
        identity = automatic / 'identities.json'
        identity.write_text(json.dumps(self.ids))
        receipt = self.demo / '.local/ioc-proxy-cli/management/registration.json'
        receipt.parent.mkdir(parents=True)
        receipt.write_text(json.dumps({'state': 'complete', 'identity': self.ids}))
        self.values['RUNTIME_IDENTITY_FILE'] = str(identity)
        before = identity.read_bytes()
        self.assertEqual(self.platform.prepare_ce(self.ids), automatic)
        self.assertEqual((automatic / 'mas-id').read_text(), 'assigned-mas\n')
        self.assertEqual(identity.read_bytes(), before)
        self.assertFalse((automatic / 'provisioning-receipt.json').exists())
        with mock.patch.object(self.platform, 'cli') as cli:
            self.platform.start_ce()
        self.assertEqual(cli.call_args_list, [mock.call('platform-up'), mock.call('ce-up')])
