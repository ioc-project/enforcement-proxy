# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import copy
import json
from pathlib import Path
import tempfile
import unittest

from unittest.mock import patch

from ioc_scaling.errors import SetupError
from ioc_scaling.api import Setup
from ioc_scaling.config import Config
from ioc_scaling.operations import proxy_values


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
        with patch('ioc_scaling.operations.execute'):
            setup.run('enroll')
        updated = copy.deepcopy(self.identity)
        updated['workloads'][0]['agent_id'] = 'replacement'
        (self.root / 'identities.json').write_text(json.dumps(updated))
        with patch('ioc_scaling.operations.execute', side_effect=SetupError('Helm failed')):
            with self.assertRaisesRegex(SetupError, 'Helm failed'):
                setup.run('enroll')
        self.assertEqual(json.loads(selected.read_text()), self.identity)
        with patch('ioc_scaling.operations.execute'):
            setup.run('enroll')
        self.assertEqual(json.loads(selected.read_text()), updated)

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
        from ioc_scaling.errors import SetupError
        with self.assertRaises(SetupError):
            proxy_values(self.config, self.identity)
        self.assertFalse((self.config.state / 'proxy-values.yaml').exists())
