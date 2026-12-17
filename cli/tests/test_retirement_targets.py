# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config, document, initialize
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.operations import dependency_steps
from ioc_proxy_cli.state import save, write_private


class RetirementTargetsTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        root = Path(directory.name)
        initialize(root / 'setup.yaml', 'envoy', 'kubernetes', name='travel', context='test-cluster')
        self.config = Config.load(root / 'setup.yaml')
        self.config.data['platform']['cf_address'] = 'cfn:9003'
        save(self.config.identity_path, {'workspace': 'default', 'mas_id': 'mas-1', 'workloads': [
            {'workload_ref': 'kubernetes:travel/Deployment:planner', 'kind': 'agent', 'agent_id': 'agent-1'}]})
        write_private(root / 'chart/Chart.yaml', 'apiVersion: v2\nname: custom\nversion: 0.1.0\n')
        write_private(root / 'workloads.yaml', 'apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: engine}\n')
        self.setup = Setup(self.config)

    def select(self, component, source):
        options = {'mode': 'custom' if component == 'ce' else 'managed',
                   'namespace': 'cognition' if component == 'ce' else 'fabric'}
        options[source] = './chart' if source == 'chart' else ['workloads.yaml']
        if component == 'platform':
            options['env_file'] = 'setup.inputs/platform.env'
            options['cf_address'] = 'cfn:9003'
        self.config.data[component] = options
        return options

    def test_missing_targets_reject_installation_and_doctor_without_side_effects(self):
        for component in ('ce', 'platform'):
            for source in ('chart', 'manifests'):
                options = self.select(component, source)
                for targets in (None, []):
                    if targets is not None:
                        options['workloads'] = targets
                    with self.subTest(component=component, source=source, targets=targets), \
                         patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError('native command before validation')), \
                         patch.object(self.setup, '_step') as step, \
                         patch('ioc_proxy_cli.api.shutil.which', return_value='/mock/tool'):
                        for action in ('up', component + '-up'):
                            for dry_run in (True, False):
                                with self.assertRaisesRegex(SetupError, component + r'\.workloads'):
                                    self.setup.run(action, dry_run=dry_run)
                        self.assertFalse(self.setup.doctor()['ready'])
                        step.assert_not_called()
                        self.assertFalse(self.config.state.exists())
                self.config.data[component]['mode'] = 'none' if component == 'ce' else 'external'

    def test_targets_must_be_a_list_of_exact_resource_names(self):
        invalid = ('deployment/engine', {'deployment': 'engine'}, True, [None], [''],
                   ['deployment'], ['deployment/'], ['/engine'], ['deployment/*'],
                   ['deployment/engine', '--all'], ['--selector=app=engine'],
                   ['deployment/engine --all'], ['deployment/engine/extra'])
        for component in ('ce', 'platform'):
            for source in ('chart', 'manifests'):
                options = self.select(component, source)
                for targets in invalid:
                    options['workloads'] = targets
                    for stop in (True, False):
                        with self.subTest(component=component, source=source, targets=targets, stop=stop):
                            with self.assertRaisesRegex(SetupError, component + r'\.workloads'):
                                dependency_steps(self.config, component, stop=stop)

    def test_valid_installation_and_retirement_use_unchanged_receipt_and_exact_targets(self):
        for component in ('ce', 'platform'):
            for source in ('chart', 'manifests'):
                with self.subTest(component=component, source=source):
                    options = self.select(component, source)
                    options['workloads'] = ['deployment.apps/engine', 'statefulset/cache']
                    def run(argv, **kwargs):
                        return 'v3.17.0' if argv[:2] == ['helm', 'version'] else '{}'
                    with patch('ioc_proxy_cli.operations.execute', side_effect=run) as execute, \
                         patch('ioc_proxy_cli.operations.retire_source', return_value={}), \
                         patch('ioc_proxy_cli.operations.wait_bindings', return_value={}), \
                         patch('ioc_proxy_cli.api.associate', return_value={}), \
                         patch.object(self.setup, '_wait_platform'):
                        self.setup.up()
                        receipt = self.config.state / 'installation.json'
                        before = receipt.read_bytes()
                        self.assertEqual(document(receipt)[component]['workloads'], options['workloads'])
                        install = next(step['argv'] for step in dependency_steps(self.config, component) if 'argv' in step)
                        self.assertIn(install, [call.args[0] for call in execute.call_args_list])
                        self.setup.run('down' if component == 'ce' else 'platform-stop')
                        self.assertEqual(execute.call_args.args[0], [
                            'kubectl', '--context', 'test-cluster', '--namespace', options['namespace'],
                            'scale', *options['workloads'], '--replicas=0'])
                        self.assertEqual(receipt.read_bytes(), before)
                        options['workloads'] = ['deployment/foreign']
                        execute.reset_mock()
                        with self.assertRaisesRegex(SetupError, 'scope'):
                            self.setup.run('down' if component == 'ce' else 'platform-stop')
                        execute.assert_not_called()
                    # Each subcase represents a separate owned installation.
                    receipt.unlink()
                    self.config.data[component]['mode'] = 'none' if component == 'ce' else 'external'

    def test_generated_recipes_do_not_require_custom_targets(self):
        self.config.data['platform']['mode'] = 'managed'
        self.config.data['ce']['mode'] = 'managed'
        for component in ('ce', 'platform'):
            for stop in (True, False):
                self.assertTrue(dependency_steps(self.config, component, stop=stop))


if __name__ == '__main__':
    unittest.main()
