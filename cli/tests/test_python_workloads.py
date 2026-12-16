# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from copy import deepcopy
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli import operations, workloads
from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import document
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.local import gateway_input


class PythonWorkloads(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        env = patch.dict(os.environ, IOC_CF_ENFORCEMENT_ADDRESS='cf:9003',
                         MODEL_URL='https://model.example/v1', TOOLS_URL='https://tools.example/mcp',
                         IOC_PROXY_CLI_TOKEN='never-in-workloads')
        env.start()
        self.addCleanup(env.stop)
        self.source = document(Path(__file__).parents[1] / 'examples/radar-python.yaml')
        (self.root / 'compose.yaml').write_text('services: {app: {image: example}}')
        self.compose = {'type': 'docker-compose', 'file': 'compose.yaml', 'project': 'demo'}
        self.kube = {'type': 'kubernetes', 'context': 'offline', 'namespace': 'sample'}
        self.dep = {'name': 'radar', 'deployment': 'radar', 'container': 'app', 'uid': 1001}

    def setup_for(self, runtime, rows, source=None):
        path = self.root / 'ioc.yaml'
        path.write_text(yaml.safe_dump(dict(source or self.source, runtime=runtime, workloads=rows)))
        return Setup(path)

    def test_same_membership_for_all_targets(self):
        for runtime, row in ((self.source['runtime'], {'name': 'radar'}),
                             (self.compose, {'name': 'radar', 'service': 'app'}), (self.kube, self.dep)):
            setup = self.setup_for(runtime, [row])
            self.assertEqual(setup.plan()['infra'], runtime['type'])
            self.assertEqual(setup.plan(), setup.up(dry_run=True))
            self.assertEqual(list(setup.config.shared_agents.values()), [['analyst', 'researcher', 'supervisor']])
            self.assertFalse(setup.config.state.exists())
            source = deepcopy(self.source)
            source['mas'] = {'mode': 'register'}
            source['fabric'] = {'cfn_name': 'fixture', 'management_url': 'https://cf.example'}
            for group in ('agents', 'mcp_servers', 'providers'):
                for entry in source[group]:
                    entry.pop('id')
            registering = self.setup_for(runtime, [row], source)
            self.assertEqual(registering.config.shared_agents, setup.config.shared_agents)
            self.assertIn('register', registering.plan()['steps'])

    def test_compose_separate_mounts_and_networks(self):
        rows = [{'name': 'one', 'service': 'api'}, {'name': 'two', 'service': 'worker'}]
        for i, a in enumerate(self.source['agents']):
            a['workload'] = 'one' if i == 0 else 'two'
        setup = self.setup_for(self.compose, rows)
        target = setup.config.data['proxy']['target']
        services = {'api': {'networks': {'app': {}}}, 'worker': {}}
        rendered = workloads.compose_override(setup.config, setup.identity(), 'a' * 32, self.root, services)
        self.assertNotIn('never-in-workloads', json.dumps(rendered))
        self.assertEqual(len(rendered['services']), 4)
        for name, row in target['workloads'].items():
            app = rendered['services'][row['service']]
            gateway = rendered['services'][next(iter(app['depends_on']))]
            self.assertEqual(gateway['networks'], ['app' if name == 'one' else 'default'])
            self.assertTrue(app['volumes'][0]['read_only'])
            directory = Path(app['volumes'][0]['source'])
            self.assertEqual(sorted(document(directory / 'input.json')['Agents']), row['keys'])
            self.assertEqual(str(directory), gateway['volumes'][0]['source'])
            self.assertNotIn('ports', gateway)
        services['api']['environment'] = {'IOC_PYTHON_CLIENTS': '/other'}
        with self.assertRaises(SetupError):
            workloads.compose_override(setup.config, setup.identity(), 'a' * 32, self.root, services)

    def test_mismatched_agents_and_container_ownership(self):
        setup = self.setup_for(self.compose, [{'name': 'one', 'service': 'app'}])
        target = setup.config.data['proxy']['target']
        row = target['workloads']['one']
        with self.assertRaises(SetupError):
            gateway_input(setup.config, setup.identity(), dict(row, keys=['wrong']))
        receipt = {'owner': 'a' * 32, 'services': ['app']}
        with patch.object(workloads, 'docker', side_effect=['f' * 64, '{"Config":{"Labels":{}}}']):
            with self.assertRaisesRegex(SetupError, 'refusing adoption'):
                workloads.containers(setup.config, target, receipt)

    def test_invalid_owners(self):
        for runtime, rows in (
            (self.kube, []), (self.kube, [dict(self.dep, uid=0)]),
            (dict(self.kube, namespace='../sample'), [self.dep]),
            (self.kube, [self.dep, dict(self.dep, name='other')]),
            (self.compose, [{'name': 'x', 'service': '-x'}]),
            (self.compose, [{'name': 'x', 'service': 'x'}, {'name': 'y', 'service': 'y'}]),
        ):
            with self.subTest(rows=rows), self.assertRaises(SetupError):
                self.setup_for(runtime, rows)
        self.source['agents'][0]['workload'] = 'missing'
        with self.assertRaises(SetupError):
            self.setup_for(self.kube, [self.dep])

    @unittest.skipUnless(os.environ.get('IOC_TEST_OPERATOR_RENDER') == '1', 'requires local ioc-operator binary')
    def test_cli_operator_round_trip_without_cluster(self):
        setup = self.setup_for(self.kube, [self.dep])
        spec = {'containers': [{'name': 'app', 'image': 'demo'}]}
        dep = {'metadata': {'name': 'radar', 'namespace': 'sample', 'uid': 'id', 'resourceVersion': '7',
                            'generation': 1}, 'spec': {'template': {'spec': spec}},
               'status': {'observedGeneration': 1, 'replicas': 1, 'updatedReplicas': 1, 'availableReplicas': 1}}
        execute = operations.execute
        patches = []

        def offline(cmd, **kwargs):
            if cmd == ['ioc-operator', '--platform=kubernetes-python']:
                return execute(cmd, **kwargs)
            self.assertEqual(cmd[:5], ['kubectl', '--context', 'offline', '--namespace', 'sample'])
            self.assertEqual(cmd[6], 'deployment/radar')
            if cmd[5] == 'get':
                return json.dumps(dep)
            self.assertEqual(cmd[5], 'patch')
            self.assertNotIn('never-in-workloads', kwargs['input'])
            data = json.loads(kwargs['input'])
            self.assertEqual(data['metadata'], {'uid': 'id', 'resourceVersion': '7'})
            changes = data['spec']['template']['spec']
            patches.append(changes)
            if len(patches) == 1:
                spec.update(changes)
            return ''

        with patch.object(operations, 'execute', side_effect=offline):
            self.assertEqual(setup.up()['phase'], 'Pending')
            self.assertEqual(setup.status()['phase'], 'Running')
            self.assertEqual(setup.up()['changed'], [])
            self.assertEqual(len(patches), 1)
            dep['metadata']['uid'] = 'replacement'
            with self.assertRaises(SetupError):
                setup.down()
            dep['metadata']['uid'] = 'id'
            setup.down()
            self.assertEqual([c['$patch'] for c in patches[1]['initContainers']], ['delete'] * 3)
            self.assertEqual(setup.status()['phase'], 'Stopped')
