# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import copy
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError


class OperationTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.data = {'schema_version': 1, 'name': 'travel', 'adapter': 'envoy', 'infra': 'docker-compose',
                     'platform': {'mode': 'external', 'cf_address': 'cfn:9003'},
                     'mas': {'mode': 'existing', 'identity_file': 'identity.yaml'},
                     'ce': {'mode': 'none'},
                     'proxy': {'env_file': 'runtime.env', 'compose_files': ['app.yaml'], 'project': 'travel', 'values_file': 'values.yaml', 'images': 'local'},
                     'kubernetes': {'context': 'test-cluster', 'namespace': 'agents', 'operator_namespace': 'agents-system', 'release': 'travel-proxy'}}
        (self.root / 'app.yaml').write_text('services: {planner: {image: "planner:test"}}\n')
        (self.root / 'runtime.env').write_text('JOURNAL_TLS_DIRECTORY=/existing/trust\n')
        (self.root / 'values.yaml').write_text('runtime: {enabled: false}\n')
        self.identity = {'workspace': 'default', 'mas_id': 'mas-existing', 'workloads': [{'workload_ref': 'compose:travel/service:planner', 'kind': 'agent', 'agent_id': 'agent-existing'}]}
        (self.root / 'identity.yaml').write_text(yaml.safe_dump(self.identity))

    def setup(self, value=None):
        return Setup(Config(self.root / 'setup.yaml', value or self.data))

    def test_each_combination_has_a_native_plan_without_writes(self):
        for adapter in ('envoy', 'openshell'):
            for infra in ('docker-compose', 'kubernetes'):
                value = copy.deepcopy(self.data)
                value.update(adapter=adapter, infra=infra)
                identity = copy.deepcopy(self.identity)
                if infra == 'kubernetes':
                    identity['workloads'][0]['workload_ref'] = 'kubernetes:agents/Deployment:planner'
                (self.root / 'identity.yaml').write_text(yaml.safe_dump(identity))
                before = sorted(str(p.relative_to(self.root)) for p in self.root.rglob('*'))
                with patch('subprocess.run', side_effect=AssertionError('dry-run ran a command')):
                    result = self.setup(value).run('up', dry_run=True)
                self.assertEqual((result['adapter'], result['infra']), (adapter, infra))
                commands = [s['argv'] for s in result['steps'] if 'argv' in s]
                self.assertTrue(any('bash' in str(c) if infra == 'docker-compose' else c[0] == 'helm' for c in commands))
                self.assertEqual(before, sorted(str(p.relative_to(self.root)) for p in self.root.rglob('*')))

    def test_proxy_actions_exclude_platform_and_ce_lifecycle(self):
        self.data['platform'].update(mode='managed', env_file='runtime.env')
        self.data['ce'].update(mode='custom', compose_files=['app.yaml'])
        for action in ('proxy-up', 'proxy-down'):
            with self.subTest(action=action):
                plan = self.setup().plan(action)
                self.assertTrue(plan['steps'])
                self.assertEqual({step['component'] for step in plan['steps']}, {'proxy'})

    def test_custom_platform_accepts_ordered_existing_environment_files(self):
        self.data['platform'].update(mode='managed', compose_files=['app.yaml'], env_files=['runtime.env'])
        plan = self.setup().plan('platform-up')
        command = next(step['argv'] for step in plan['steps'] if 'argv' in step)
        self.assertIn('--env-file', command)

    def test_all_previews_and_unsupported_actions_have_no_side_effects(self):
        actions = ('up', 'down', 'register', 'bind-workspace', 'associate-ce', 'ce-up', 'platform-up', 'platform-stop')
        unsupported = ('config', 'doctor', 'status', 'images', 'logs', 'request', 'port-forward')
        setup = self.setup()
        before = {p.relative_to(self.root): p.read_bytes() for p in self.root.rglob('*') if p.is_file()}
        with patch('subprocess.run', side_effect=AssertionError('native command in preview')), \
             patch('urllib.request.OpenerDirector.open', side_effect=AssertionError('network in preview')):
            for action in actions:
                with self.subTest(action=action):
                    value = copy.deepcopy(self.data)
                    if action.startswith('platform-'):
                        value['platform'].update(mode='managed', env_file='runtime.env')
                    if action == 'ce-up':
                        value['ce'] = {'mode': 'custom', 'compose_files': ['app.yaml']}
                    selected = self.setup(value)
                    self.assertEqual(selected.run(action, dry_run=True), selected.run('plan', dry_run=True, plan_action=action))
            for action in unsupported:
                with self.subTest(action=action):
                    with self.assertRaisesRegex(SetupError, 'unsupported plan action') as caught:
                        setup.run(action, dry_run=True)
                    self.assertEqual(caught.exception.code, 'arguments')
        self.assertEqual(before, {p.relative_to(self.root): p.read_bytes() for p in self.root.rglob('*') if p.is_file()})
        self.assertFalse(setup.config.state.exists())

    def test_external_platform_and_ce_are_never_started_or_stopped(self):
        self.data['ce'] = {'mode': 'existing', 'ce_id': 'external-ce'}
        for action in ('up', 'down'):
            steps = self.setup().plan(action)['steps']
            self.assertFalse(any(s.get('component') in ('platform', 'ce') and 'argv' in s for s in steps))

    def test_down_does_not_remove_platform_or_volumes(self):
        self.data['platform']['mode'] = 'managed'
        self.data['platform']['env_file'] = 'runtime.env'
        self.data['ce'] = {'mode': 'managed', 'image': 'registry/ce:v1', 'policy_file': 'policy.json'}
        result = self.setup().plan('down')
        argv = [s['argv'] for s in result['steps'] if 'argv' in s]
        self.assertFalse(any('--volumes' in c or 'prune' in c or c[:2] == ['docker', 'compose'] and 'down' in c for c in argv))
        self.assertFalse(any(s.get('component') == 'platform' for s in result['steps']))

    def test_kubernetes_retirement_does_not_create_a_missing_release(self):
        self.data['infra'] = 'kubernetes'
        steps = self.setup().plan('down')['steps']
        self.assertEqual(steps[0]['operation'], 'retire-source')
        self.assertFalse(any('argv' in step for step in steps))

    def test_bad_ce_inputs_are_rejected_before_platform_startup(self):
        self.data['platform'].update(mode='managed', env_file='runtime.env')
        self.data['ce'] = {'mode': 'managed', 'image': '', 'policy_file': 'missing.json'}
        with patch('subprocess.run', side_effect=AssertionError('started before validation')):
            with self.assertRaises(SetupError):
                self.setup().up()

    def test_kubernetes_requires_an_explicit_context(self):
        self.data['infra'] = 'kubernetes'
        self.data['kubernetes']['context'] = ''
        with self.assertRaisesRegex(SetupError, 'context'):
            self.setup().plan('up')

    def test_invalid_identity_is_rejected_before_any_deployment(self):
        self.identity['workloads'][0]['workload_ref'] = 'compose:other/service:planner'
        (self.root / 'identity.yaml').write_text(yaml.safe_dump(self.identity))
        with patch('subprocess.run', side_effect=AssertionError('deployment before validation')):
            with self.assertRaisesRegex(SetupError, 'scope'):
                self.setup().run('up')

    def test_child_failure_never_includes_secret_output(self):
        from ioc_proxy_cli.operations import execute
        executable = self.root / 'failing-tool'
        executable.write_text('#!/bin/sh\necho bearer-super-secret >&2\nexit 7\n')
        executable.chmod(0o700)
        with self.assertRaises(SetupError) as caught:
            execute([str(executable)])
        self.assertNotIn('bearer-super-secret', str(caught.exception))

    def test_failed_platform_job_identifies_stage_without_exposing_native_output(self):
        import subprocess
        from ioc_proxy_cli.operations import platform_stages
        setup = self.setup()
        setup.config.data['platform'].update(mode='managed', compose_files=['app.yaml'],
            services=['planner'], stages=[{'action': 'run', 'services': ['planner']}])
        step = platform_stages(setup.config)[0]
        result = subprocess.CompletedProcess(step['argv'], 18, '', 'bearer-super-secret')
        with patch('subprocess.run', return_value=result), self.assertRaises(SetupError) as caught:
            setup._step(step)
        self.assertIn('platform stage run [planner]', str(caught.exception))
        self.assertIn('exit 18', str(caught.exception))
        self.assertEqual(caught.exception.code, 'native_command')
        self.assertNotIn('bearer-super-secret', str(caught.exception))

    def test_native_enrollment_timeout_reports_safe_resume_guidance(self):
        from ioc_proxy_cli.operations import execute
        executable = self.root / 'controller-timeout'
        executable.write_text('#!/bin/sh\necho "native controller did not qualify the desired enrollment before timeout; bearer-super-secret" >&2\nexit 1\n')
        executable.chmod(0o700)
        with self.assertRaises(SetupError) as caught:
            execute([str(executable)])
        self.assertEqual(caught.exception.code, 'runtime_not_ready')
        self.assertIn('status', str(caught.exception))
        self.assertIn('receipt', str(caught.exception))
        self.assertNotIn('bearer-super-secret', str(caught.exception))

    def test_no_management_api_calls_in_registration_preview(self):
        self.data['mas'] = {'mode': 'register', 'registration_file': 'registration.yaml'}
        (self.root / 'registration.yaml').write_text('name: app\nagents: [{key: planner, name: Planner, workload_ref: "compose:travel/service:planner"}]\n')
        with patch('urllib.request.OpenerDirector.open', side_effect=AssertionError('network in preview')):
            result = self.setup().run('register', dry_run=True)
        self.assertEqual(result['steps'][0]['operation'], 'register')
        self.assertFalse(self.setup().config.state.exists())

    def test_kubernetes_down_without_an_owned_installation_does_not_install_a_release(self):
        self.data['infra'] = 'kubernetes'
        with patch('subprocess.run', side_effect=AssertionError('retirement installed a release')):
            with self.assertRaisesRegex(SetupError, 'owned'):
                self.setup().down()

    def test_runtime_environment_retains_explicit_inputs_and_exact_workload_paths(self):
        from ioc_proxy_cli.operations import runtime_environment, literal_env
        self.setup().config.state.mkdir(parents=True)
        runtime_environment(self.setup().config)
        result = literal_env(self.setup().config.state / 'runtime.env')
        self.assertEqual(result['RUNTIME_ADAPTER'], 'envoy')
        self.assertEqual(result['RUNTIME_IDENTITY_FILE'], str((self.root / 'identity.yaml').resolve()))
        self.assertEqual(result['COMPOSE_FILE'], str((self.root / 'app.yaml').resolve()))
        self.assertEqual(result['CF_ENFORCEMENT_ADDRESS'], 'cfn:9003')
        self.assertEqual(result['JOURNAL_TLS_DIRECTORY'], '/existing/trust')

    def test_builtin_kubernetes_platform_waits_through_the_selected_api_context(self):
        self.data['infra'] = 'kubernetes'
        self.data['platform'].update(mode='managed', namespace='fabric')
        calls = []
        def execute(argv, **kwargs):
            calls.append(argv)
            return '{}'
        with (patch('ioc_proxy_cli.api.Management.for_config', side_effect=AssertionError('host endpoint dependency')),
              patch('ioc_proxy_cli.operations.execute', side_effect=execute)):
            self.setup()._wait_platform()
        self.assertEqual(len(calls), 2)
        self.assertTrue(all(command[:3] == ['kubectl', '--context', 'test-cluster'] for command in calls))
        paths = [command[-1] for command in calls]
        self.assertIn('/api/v1/namespaces/fabric/services/http:ioc-scale-cf-mgmt-svc:9000/proxy/api/internal/diagnostics/health', paths)
        self.assertIn('/api/v1/namespaces/fabric/services/http:ioc-analytics-api:8000/proxy/api/v1/sessions/?limit=1', paths)


if __name__ == '__main__':
    unittest.main()
