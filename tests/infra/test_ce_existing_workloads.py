# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import unittest
from unittest.mock import patch
from qualification.infra.api import Setup
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError


class ExistingCEWorkloadsTest(unittest.TestCase):
    def setUp(self):
        self.setup = Setup(Config(Path('/tmp/setup.json'), {
            'schema_version': 1, 'name': 'demo-ce', 'adapter': 'envoy', 'infra': 'kubernetes',
            'platform': {'mode': 'external'}, 'mas': {'mode': 'existing'}, 'proxy': {},
            'kubernetes': {'context': 'demo', 'namespace': 'apps'},
            'ce': {'mode': 'custom', 'release': 'demo', 'namespace': 'apps',
                   'workloads': ['deployment/demo-ce']}}))

    def test_ce_only_start_never_updates_application_chart_or_registers_mas(self):
        steps = self.setup.plan('ce-up')['steps']
        self.assertEqual(steps[0]['operation'], 'verify-ce-workloads')
        commands = [step['argv'] for step in steps if 'argv' in step]
        self.assertEqual(len(commands), 2)
        self.assertTrue(all(command[0] == 'kubectl' for command in commands))
        self.assertIn('scale', commands[0])
        self.assertIn('deployment/demo-ce', commands[0])
        self.assertIn('--replicas=1', commands[0])
        self.assertIn('rollout', commands[1])

    def test_foreign_ce_owner_is_rejected_before_scaling(self):
        owned = {'metadata': {'namespace': 'apps', 'annotations': {
            'meta.helm.sh/release-name': 'demo', 'meta.helm.sh/release-namespace': 'apps'},
            'labels': {'app.kubernetes.io/managed-by': 'Helm'}}}
        with patch('qualification.infra.operations.execute', return_value=json.dumps(owned)):
            self.setup._step({'operation': 'verify-ce-workloads'})
        owned['metadata']['annotations']['meta.helm.sh/release-name'] = 'foreign'
        with patch('qualification.infra.operations.execute', return_value=json.dumps(owned)):
            with self.assertRaises(SetupError):
                self.setup._step({'operation': 'verify-ce-workloads'})

    def test_only_scalable_workloads_and_explicit_release_are_accepted(self):
        for target in ('daemonset/demo', 'pod/demo', 'deployment/--all'):
            self.setup.config.data['ce']['workloads'] = [target]
            with self.assertRaises(SetupError):
                self.setup.plan('ce-up')
