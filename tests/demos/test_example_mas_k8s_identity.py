# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Offline strict owner input and real management API request-shape contracts."""
from copy import deepcopy
import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock
import uuid
import yaml

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'qualification/mini-kube/example-mas'


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


identity = module('example_k8s_identity_test', DEMO / 'scripts/identity.py')
provisioner = module('example_k8s_provision_test', DEMO / 'bootstrap/provision.py')
cli_runtime = module('example_k8s_cli_test', DEMO / 'scripts/cli_runtime.py')
with mock.patch.dict(sys.modules, {'identity': identity, 'cli_runtime': cli_runtime}):
    onboarding = module('example_k8s_onboarding_test', DEMO / 'scripts/onboarding.py')
    activation = module('example_k8s_activation_test', DEMO / 'scripts/activation.py')
CONFIG = json.loads((DEMO / 'config/bootstrap.json').read_text())


def canonical():
    return {'workspace': 'default', 'mas_id': 'mas/opaque', 'workloads': [
        {'workload_ref': f'kubernetes:{identity.NAMESPACE}/Deployment:{identity.PREFIX}-{role}',
         'kind': kind, 'agent_id' if kind == 'agent' else 'mcp_server_id': role + '-canonical'}
        for role, kind in identity.ROLES.items()]}


class ManagementDouble:
    """CFN creates MAS/MCP IDs and preserves the requested client agent UUIDs."""
    base = 'http://127.0.0.1:19001'

    def __init__(self):
        self.calls = []
        self.detail = None
        self.lose_creation = False
        self.rewrite_agent = False

    def call(self, path, method='GET', body=None, accept=()):
        self.calls.append((method, path, deepcopy(body)))
        collection = '/api/workspaces/default-id/multi-agentic-systems'
        if (method, path) == ('GET', '/api/workspaces'):
            return {'workspaces': [{'name': 'Default Workspace', 'id': 'default-id', 'cfn_id': 'real-cfn'}]}
        if (method, path) == ('GET', '/api/cognition-fabric-nodes'):
            return {'nodes': [{'name': 'example-mas-minikube', 'id': 'real-cfn', 'status': 'online'}]}
        if (method, path) == ('POST', collection):
            assert set(body) == {'name', 'description', 'agents', 'mcp_servers'}
            assert len(body['agents']) == 2 and len(body['mcp_servers']) == 1
            assert all(set(item) == {'agent_id', 'name'} for item in body['agents'])
            assert 'id' not in body['mcp_servers'][0]
            self.detail = {'id': 'server-mas', 'name': body['name'], 'agents': deepcopy(body['agents']),
                           'mcp_servers': [{'id': 'server-mcp', **deepcopy(body['mcp_servers'][0])}]}
            if self.rewrite_agent:
                self.detail['agents'][0]['agent_id'] = str(uuid.uuid4())
            if self.lose_creation:
                raise provisioner.bootstrap.Pending('response lost after server creation')
            return {'id': self.detail['id'], 'name': self.detail['name']}
        if (method, path) == ('GET', collection + '/server-mas'):
            return deepcopy(self.detail)
        raise AssertionError(f'unexpected CFN request {method} {path}')


class CanonicalIdentityTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.path = Path(self.directory.name) / 'owner.yaml'

    def test_adapter_selection_preserves_all_canonical_ids_without_registry_reads(self):
        self.path.write_text(yaml.safe_dump(canonical()))
        before = self.path.read_bytes()
        with mock.patch('urllib.request.urlopen', side_effect=AssertionError('runtime registry read')):
            ids = identity.load(self.path)
            envoy, openshell = (identity.entry(ids, adapter) for adapter in ('envoy', 'openshell'))
        self.assertEqual(envoy['identity'], openshell['identity'])
        self.assertEqual(json.loads(envoy['identity']), canonical())
        self.assertEqual(self.path.read_bytes(), before)

    def test_same_id_string_across_resource_kinds_is_valid(self):
        ids = canonical()
        ids['workloads'][2]['mcp_server_id'] = ids['workloads'][0]['agent_id']
        self.assertEqual(identity.validate(ids), ids)

    def test_complete_exact_schema_and_default_workspace_fail_closed(self):
        invalid = []
        for key, value in [('workspace', 'foreign'), ('mas_id', '${UNSET}'), ('mas_id', ' padded'),
                           ('mas_id', 'bad\u0085control'), ('workloads', []), ('extra', True)]:
            ids = canonical(); ids[key] = value; invalid.append(ids)
        ids = canonical(); ids['workloads'][1]['agent_id'] = ids['workloads'][0]['agent_id']; invalid.append(ids)
        ids = canonical(); ids['workloads'][2]['agent_id'] = 'wrong-kind'; invalid.append(ids)
        ids = canonical(); ids['workloads'][1]['workload_ref'] += '-extra'; invalid.append(ids)
        ids = canonical(); ids['workloads'][1] = deepcopy(ids['workloads'][0]); invalid.append(ids)
        ids = canonical(); ids['workloads'][0]['workload_ref'] = ids['workloads'][0]['workload_ref'].replace('ioc-example-mas-demo', 'other'); invalid.append(ids)
        for ids in invalid:
            with self.subTest(ids=ids):
                self.path.write_text(yaml.safe_dump(ids))
                with self.assertRaises(ValueError):
                    identity.load(self.path)
        self.path.write_text(yaml.safe_dump(canonical()) + '\nmas_id: duplicate\n')
        with self.assertRaises(ValueError):
            identity.load(self.path)
        with self.assertRaises(ValueError):
            identity.load('relative.yaml')
        with self.assertRaises(ValueError):
            identity.entry(canonical(), 'unsupported')

    def test_ce_rules_bind_the_same_typed_ids_for_both_adapters(self):
        raw = json.dumps({'rules': [{'sources': ['coordinator'], 'destinations': ['worker']}],
                          'content_rules': [{'destinations': ['mcp'], 'pattern': 'worker'}]})
        result = json.loads(identity.policy(raw, canonical()))
        self.assertEqual(result['rules'][0]['sources'], ['coordinator-canonical'])
        self.assertEqual(result['rules'][0]['destinations'], ['worker-canonical'])
        self.assertEqual(result['content_rules'][0]['destinations'], ['mcp-canonical'])
        self.assertEqual(result['content_rules'][0]['pattern'], 'worker')
        with self.assertRaises(ValueError):
            identity.policy('{"rules":[{"sources":["llm"]}]}', canonical())


class ProvisioningTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.output = Path(self.directory.name) / 'owned'
        self.management = ManagementDouble()

    def provision(self, **kwargs):
        return provisioner.provision(self.management, CONFIG, self.output,
            cfn_name='example-mas-minikube', timeout=0, **kwargs)

    def creates(self):
        return [c for c in self.management.calls if c[0] == 'POST']

    def test_create_once_real_response_ids_survive_new_forward_port(self):
        path = self.provision()
        ids = identity.load(path)
        self.assertEqual(ids['mas_id'], 'server-mas')
        self.assertEqual(ids['workloads'][2]['mcp_server_id'], 'server-mcp')
        for item in ids['workloads'][:2]:
            self.assertEqual(uuid.UUID(item['agent_id']).version, 4)
        before = path.read_bytes()
        self.management.base = 'http://127.0.0.1:22002'
        self.assertEqual(self.provision(), path)
        self.assertEqual(len(self.creates()), 1)
        self.assertEqual(path.read_bytes(), before)
        receipt = json.loads((self.output / 'provisioning-receipt.json').read_text())
        self.assertEqual(receipt['management_origin'], provisioner.DEFAULT_ORIGIN)
        self.assertEqual(receipt['platform'], 'kubernetes')
        self.assertEqual(receipt['scope'], identity.NAMESPACE)

    def test_ambiguous_create_requires_owned_exact_id_recovery_without_second_post(self):
        self.management.lose_creation = True
        with self.assertRaisesRegex(ValueError, 'outcome unknown'):
            self.provision()
        with self.assertRaisesRegex(ValueError, 'outcome unknown'):
            self.provision()
        path = self.provision(recover_mas_id='server-mas')
        self.assertEqual(identity.load(path)['mas_id'], 'server-mas')
        self.assertEqual(len(self.creates()), 1)

    def test_recovery_cannot_adopt_unowned_same_name_or_changed_records(self):
        self.management.lose_creation = True
        with self.assertRaises(ValueError):
            self.provision()
        self.management.detail['name'] = 'unowned'
        with self.assertRaisesRegex(ValueError, 'exact recorded'):
            self.provision(recover_mas_id='server-mas')
        receipt = json.loads((self.output / 'provisioning-receipt.json').read_text())
        self.assertEqual(receipt['state'], 'creation_pending')
        self.assertNotIn('mas_id', receipt)
        self.assertEqual(len(self.creates()), 1)

    def test_server_rewritten_agent_uuid_cannot_be_published(self):
        self.management.rewrite_agent = True
        with self.assertRaisesRegex(ValueError, 'rewrote'):
            self.provision()
        self.assertFalse((self.output / 'identities.json').exists())
        self.assertEqual(len(self.creates()), 1)

    def test_foreign_origin_changed_artifact_and_unowned_output_are_rejected(self):
        path = self.provision()
        with self.assertRaisesRegex(ValueError, 'different inputs'):
            self.provision(management_origin=provisioner.DEFAULT_ORIGIN.replace('ioc-example-mas/', 'other/'))
        path.write_text('{}')
        with self.assertRaisesRegex(ValueError, 'changed'):
            self.provision()
        self.assertEqual(len(self.creates()), 1)

    def test_exact_recovery_needs_a_receipt_and_symlinks_are_rejected(self):
        with self.assertRaisesRegex(ValueError, 'ownership receipt'):
            self.provision(recover_mas_id='server-mas')
        (self.output / 'identities.json').symlink_to('/tmp/unowned-identity-target')
        with self.assertRaisesRegex(ValueError, 'symlinks'):
            self.provision()
        self.assertEqual(self.creates(), [])


if __name__ == '__main__':
    unittest.main()
