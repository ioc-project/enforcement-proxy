# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError


class ConditionalRetirementTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        root = Path(self.temporary.name)
        self.setup = Setup(Config(root / 'setup.json', {
            'schema_version': 1, 'name': 'demo', 'adapter': 'envoy', 'infra': 'kubernetes',
            'platform': {'mode': 'external'}, 'mas': {'mode': 'existing'}, 'proxy': {},
            'ce': {'mode': 'none'}, 'kubernetes': {'context': 'demo', 'namespace': 'apps'}}))
        self.identity = {'workspace': 'default', 'mas_id': 'mas', 'workloads': [
            {'workload_ref': 'kubernetes:apps/Deployment:agent', 'kind': 'agent', 'agent_id': 'agent'}]}
        self.setup.config.state.mkdir(parents=True)
        (self.setup.config.state / 'selected-identity.json').write_text(json.dumps(self.identity))
        self.source = {'metadata': {'name': 'demo-identities', 'namespace': 'demo-system',
            'uid': 'original', 'resourceVersion': '7', 'annotations': {
                'meta.helm.sh/release-name': 'demo-proxy', 'meta.helm.sh/release-namespace': 'demo-system'},
            'labels': {'app.kubernetes.io/managed-by': 'Helm'}},
            'data': {'namespace': 'apps', 'adapter': 'envoy', 'identity.yaml': json.dumps(self.identity)}}

    def test_reenrollment_handles_helm4_field_ownership_without_force(self):
        command = ['helm', 'upgrade', 'demo-proxy', '--install']
        step = {'argv': command, 'component': 'proxy'}
        for version, extra in [('v3.17.1', []), ('v4.2.3+g43e8b7f', ['--server-side=false'])]:
            with self.subTest(version=version), patch('ioc_proxy_cli.operations.execute',
                                                       side_effect=[version, '']) as run:
                self.setup._step(step)
                self.assertEqual(run.call_args_list[0].args[0], ['helm', 'version', '--template', '{{.Version}}'])
                self.assertEqual(run.call_args.args[0], [*command, *extra])
        for flag in ['--server-side=true', '--server-side=false']:
            with patch('ioc_proxy_cli.operations.execute') as run:
                self.setup._step(dict(step, argv=[*command, flag]))
                self.assertEqual(run.call_count, 1)
                self.assertEqual(run.call_args.args[0], [*command, flag])
        with patch('ioc_proxy_cli.operations.execute', return_value='unknown') as run:
            with self.assertRaisesRegex(SetupError, 'Helm version'):
                self.setup._step(step)
            self.assertEqual(run.call_count, 1)

    def test_retirement_uses_exact_observed_uid_version_and_source_data(self):
        from ioc_proxy_cli.operations import retire_source
        with patch('ioc_proxy_cli.operations.execute', return_value='{}') as execute:
            retire_source(self.setup.config, self.source)
        command = execute.call_args.args[0]
        self.assertIn('patch', command)
        edits = json.loads(command[command.index('-p') + 1])
        self.assertEqual(edits[:2], [
            {'op': 'test', 'path': '/metadata/uid', 'value': 'original'},
            {'op': 'test', 'path': '/metadata/resourceVersion', 'value': '7'}])
        self.assertEqual(edits[2], {'op': 'test', 'path': '/data', 'value': self.source['data']})
        self.assertEqual(json.loads(edits[-1]['value']), dict(self.identity, workloads=[]))

    def test_foreign_identity_or_owner_never_reaches_patch(self):
        from ioc_proxy_cli.operations import retire_source
        for kind in ('identity', 'release'):
            with self.subTest(kind=kind), patch('ioc_proxy_cli.operations.execute') as execute:
                source = json.loads(json.dumps(self.source))
                if kind == 'identity':
                    source['data']['identity.yaml'] = json.dumps(dict(self.identity, mas_id='foreign'))
                else:
                    source['metadata']['annotations']['meta.helm.sh/release-name'] = 'foreign'
                with self.assertRaises(SetupError):
                    retire_source(self.setup.config, source)
                execute.assert_not_called()

    def test_atomic_precondition_failure_is_not_retried_or_overwritten(self):
        from ioc_proxy_cli.operations import retire_source
        with patch('ioc_proxy_cli.operations.execute', side_effect=SetupError('changed')) as execute:
            with self.assertRaises(SetupError):
                retire_source(self.setup.config, self.source)
        self.assertEqual(execute.call_count, 1)
