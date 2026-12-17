# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import copy
import json
from pathlib import Path
import tempfile
import unittest

import yaml

from unittest.mock import patch

from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.operations import proxy_values


class StagedEnrollmentTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.identity = {'workspace': 'default', 'mas_id': 'mas-one', 'workloads': [
            {'kind': 'agent', 'agent_id': 'agent-one', 'workload_ref': 'kubernetes:agents/Deployment:planner'}]}
        (self.root / 'identities.json').write_text(json.dumps(self.identity))
        self.values = {'operator': {'identities': {'demo-identities': {'namespace': 'agents'}}}}
        (self.root / 'values.json').write_text(json.dumps(self.values))
        self.data = {'schema_version': 1, 'name': 'demo-minikube', 'adapter': 'envoy', 'infra': 'kubernetes',
                     'mas': {'mode': 'existing', 'identity_file': 'identities.json'},
                     'platform': {'mode': 'external', 'cf_address': 'cfn:9003'}, 'ce': {'mode': 'none'},
                     'proxy': {'values_file': 'values.json'},
                     'kubernetes': {'context': 'demo', 'namespace': 'agents', 'operator_namespace': 'proxy',
                                    'release': 'demo', 'identity_source': 'demo-identities'}}
        self.config = Config(self.root / 'setup.json', self.data)

    def test_enroll_installs_without_claiming_active_before_application_activation(self):
        plan = Setup(self.config).plan('enroll')
        self.assertTrue(any(step.get('operation') == 'prepare-kubernetes' for step in plan['steps']))
        self.assertTrue(any(step.get('argv', [])[:2] == ['helm', 'upgrade'] for step in plan['steps']))
        self.assertFalse(any(step.get('operation') == 'wait-active' for step in plan['steps']))
        self.assertFalse(self.config.state.exists())

    def test_failed_reenrollment_preserves_last_applied_identity_until_retry(self):
        setup = Setup(self.config)
        selected = self.config.state / 'selected-identity.json'
        with patch('ioc_proxy_cli.operations.execute', return_value='v3.17.0'):
            setup.run('enroll')
        updated = copy.deepcopy(self.identity)
        updated['workloads'][0]['agent_id'] = 'replacement'
        (self.root / 'identities.json').write_text(json.dumps(updated))
        with patch('ioc_proxy_cli.operations.execute', side_effect=['v4.2.3', SetupError('Helm failed')]):
            with self.assertRaisesRegex(SetupError, 'Helm failed'):
                setup.run('enroll')
        self.assertEqual(json.loads(selected.read_text()), self.identity)
        with patch('ioc_proxy_cli.operations.execute', return_value='v3.17.0'):
            setup.run('enroll')
        self.assertEqual(json.loads(selected.read_text()), updated)

    def test_first_helm_timeout_after_apply_can_retire_only_the_applied_source(self):
        setup = Setup(self.config)
        source = {'metadata': {'name': 'demo-identities', 'namespace': 'proxy', 'uid': 'owned',
                  'resourceVersion': '3', 'labels': {'app.kubernetes.io/managed-by': 'Helm'},
                  'annotations': {'meta.helm.sh/release-name': 'demo', 'meta.helm.sh/release-namespace': 'proxy'}}}
        def apply_then_timeout(command, **kwargs):
            if command[:2] == ['helm', 'version']:
                return 'v4.2.3'
            values = yaml.safe_load((self.config.state / 'proxy-values.yaml').read_text())
            entry = values['operator']['identities']['demo-identities']
            source['data'] = dict(namespace=entry['namespace'], adapter=entry['adapter'])
            source['data']['identity.yaml'] = entry['identity']
            raise SetupError('Helm wait timed out')
        with patch('ioc_proxy_cli.operations.execute', side_effect=apply_then_timeout), self.assertRaises(SetupError):
            setup.run('enroll')
        self.assertFalse((self.config.state / 'selected-identity.json').exists())
        path = self.root / 'observed.json'
        foreign = copy.deepcopy(source)
        foreign['data']['identity.yaml'] = json.dumps(dict(self.identity, mas_id='foreign'))
        path.write_text(json.dumps(foreign))
        with patch('ioc_proxy_cli.operations.execute') as execute, self.assertRaisesRegex(SetupError, 'ownership|owned'):
            setup.run('retire', expected_source_file=str(path))
        execute.assert_not_called()
        foreign['data']['identity.yaml'] = json.dumps(dict(self.identity, workloads=[]))
        path.write_text(json.dumps(foreign))
        with patch('ioc_proxy_cli.operations.execute') as execute, self.assertRaisesRegex(SetupError, 'owned'):
            setup.run('retire', expected_source_file=str(path))
        execute.assert_not_called()
        path.write_text(json.dumps(source))
        with patch('ioc_proxy_cli.operations.execute') as execute:
            setup.run('retire', expected_source_file=str(path))
        command = execute.call_args.args[0]
        edits = json.loads(command[command.index('-p') + 1])
        self.assertEqual(edits[2]['value'], source['data'])
        self.assertEqual(json.loads(edits[-1]['value']), dict(self.identity, workloads=[]))
        self.assertEqual(json.loads((self.config.state / 'selected-identity.json').read_text()), self.identity)
        self.assertFalse((self.config.state / 'pending-identity.json').exists())

    def test_up_still_waits_for_active(self):
        self.assertEqual(Setup(self.config).plan('up')['steps'][-1]['operation'], 'wait-active')

    def test_explicit_helm_apply_mode_is_preserved_for_enrollment(self):
        self.config.data['proxy']['server_side'] = False
        for action in ('enroll', 'up'):
            with self.subTest(action=action):
                steps = Setup(self.config).plan(action)['steps']
                command = next(step['argv'] for step in steps if step.get('argv', [])[:2] == ['helm', 'upgrade'])
                self.assertIn('--server-side=false', command)

    def test_retire_stages_empty_bindings_before_owner_drains_apps(self):
        plan = Setup(self.config).plan('retire')
        self.assertEqual(plan['steps'][0]['operation'], 'retire-source')
        self.assertFalse(any('argv' in step for step in plan['steps']))
        self.assertFalse(any(step.get('operation') == 'wait-retired' for step in plan['steps']))

    def test_existing_source_is_updated_without_duplicate_identity_enrollment(self):
        result = proxy_values(self.config, self.identity)
        self.assertEqual(set(result['operator']['identities']), {'demo-identities'})
        self.assertEqual(result['operator']['installationID'], 'demo-minikube')
        self.assertEqual(json.loads(result['operator']['identities']['demo-identities']['identity']), self.identity)

    def test_unrelated_source_is_rejected_before_writing_runtime_values(self):
        self.values['operator']['identities']['foreign'] = {'namespace': 'other'}
        (self.root / 'values.json').write_text(json.dumps(self.values))
        from ioc_proxy_cli.errors import SetupError
        with self.assertRaises(SetupError):
            proxy_values(self.config, self.identity)
        self.assertFalse((self.config.state / 'proxy-values.yaml').exists())
