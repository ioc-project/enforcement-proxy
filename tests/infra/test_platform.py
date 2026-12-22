# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import base64
import copy
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import yaml

from qualification.infra.config import Config
from ioc_proxy_cli.config import Loader
from ioc_proxy_cli.errors import SetupError
from qualification.infra.operations import dependency_steps
from qualification.infra import resources


class PlatformTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.config = Config(self.root / 'setup.yaml', {
            'name': 'travel', 'infra': 'kubernetes',
            'platform': {'mode': 'managed', 'env_file': 'platform.env', 'namespace': 'fabric'},
            'kubernetes': {'context': 'selected-cluster', 'namespace': 'agents'},
        })
        (self.root / 'platform.env').write_text(
            "IOC_SCALE_DB_USER=owner\nIOC_SCALE_DB_PASSWORD='private-db-password'\n"
            "ADMIN_USER_PASSWORD=private-admin-password\nNEXTAUTH_SECRET=private-auth-secret\n"
            "NEO4J_PASSWORD=private-graph-password\nRABBITMQ_USER=broker\nRABBITMQ_PASSWORD=private-broker-password\n"
            "CLICKHOUSE_USERNAME=analytics\nCLICKHOUSE_PASSWORD=private-store-password\n"
            "OPENAI_API_KEY=private-llm-key\nCFN_SVC_TAG=qualified\n")

    def test_builtin_platform_up_installs_full_release_with_explicit_scope(self):
        steps = dependency_steps(self.config, 'platform')
        self.assertEqual(steps[0]['operation'], 'prepare-platform')
        commands = [step['argv'] for step in steps if 'argv' in step]
        install = next(argv for argv in commands if argv[0] == 'helm')
        self.assertEqual(install[:3], ['helm', 'upgrade', 'travel-platform'])
        self.assertIn(str(resources.PLATFORM_CHART), install)
        self.assertIn('--wait-for-jobs', install)
        self.assertEqual(install[install.index('--kube-context') + 1], 'selected-cluster')
        self.assertEqual(install[install.index('--namespace') + 1], 'fabric')
        self.assertIn(str(self.config.state / 'platform-values.yaml'), install)
        self.assertEqual(steps[-1]['operation'], 'wait-platform')
        self.assertFalse(any(step.get('component') != 'platform' for step in steps))
        self.assertNotIn('private-', json.dumps(steps))
        self.assertEqual(steps[2]['operation'], 'ensure-platform-credentials')
        self.assertFalse(any('platform-secret.yaml' in str(argv) for argv in commands))

    def test_scope_release_selectors_and_full_reference_precedence(self):
        from qualification.infra.platform import prepare
        with (self.root / 'platform.env').open('a') as env:
            env.write('SCOPE_REGISTRY=registry.example/scope\nSCOPE_API_IMG_TAG=api-release\n'
                      'SCOPE_EVENT_EXPORTER_IMG_TAG=events-release\nSCOPE_IMG_TAG=norm-release\n')
        values = prepare(self.config)
        self.assertEqual(values['images']['oxp'], 'registry.example/scope/scope-cognition-fabric-ioc-analytics-api:api-release')
        self.assertEqual(values['images']['scope-norm'], 'registry.example/scope/scope-norm-worker:norm-release')
        self.assertEqual(values['images']['event-exporter'], 'registry.example/scope/scope-cognition-fabric-event-exporter:events-release')
        digest = 'registry.example/qualified@sha256:' + 'a' * 64
        with (self.root / 'platform.env').open('a') as env:
            env.write('OXP_API_IMAGE=legacy:ignored\nSCOPE_ANALYTICS_API_IMAGE=alias:ignored\n'
                      'SCOPE_API_IMAGE=' + digest + '\nSCOPE_EVENT_EXPORTER_IMAGE=' + digest + '\n')
        values = prepare(self.config)
        self.assertEqual(values['images']['oxp'], digest)
        self.assertEqual(values['images']['event-exporter'], digest)
        self.assertEqual(set(values['platform']['workerEnvironment']), {'norm'})

    def _live_secret(self):
        from qualification.infra.platform import prepare
        prepare(self.config)
        desired = yaml.safe_load((self.config.state / 'platform-secret.yaml').read_text())
        live = copy.deepcopy(desired)
        live['metadata'].update(uid='existing-uid', resourceVersion='42')
        live['data'] = {key: base64.b64encode(value.encode()).decode() for key, value in live.pop('stringData').items()}
        return live

    def test_existing_platform_credentials_are_retained(self):
        from qualification.infra.platform import ensure_credentials
        live = self._live_secret()
        with patch('qualification.infra.operations.execute', return_value=json.dumps(live)) as execute:
            ensure_credentials(self.config)
        self.assertEqual(execute.call_count, 1)

    def test_foreign_or_changed_credentials_are_never_overwritten(self):
        from qualification.infra.platform import ensure_credentials
        original = self._live_secret()
        for change in ('password', 'owner'):
            live = copy.deepcopy(original)
            if change == 'password':
                live['data']['db-password'] = base64.b64encode(b'other-installation-password').decode()
            else:
                live['metadata']['labels']['app.kubernetes.io/instance'] = 'another-release'
            with self.subTest(change=change), patch('qualification.infra.operations.execute', return_value=json.dumps(live)) as execute:
                with self.assertRaisesRegex(SetupError, 'credentials.*match|scope'):
                    ensure_credentials(self.config)
                self.assertEqual(execute.call_count, 1)

    def test_mutable_platform_options_use_resource_version_when_replaced(self):
        from qualification.infra.platform import ensure_credentials
        live = self._live_secret()
        desired_path = self.config.state / 'platform-secret.yaml'
        desired = yaml.safe_load(desired_path.read_text())
        desired['stringData']['OPENAI_API_KEY'] = 'rotated-provider-key'
        desired_path.write_text(yaml.safe_dump(desired))
        with patch('qualification.infra.operations.execute', side_effect=[json.dumps(live), '']) as execute:
            ensure_credentials(self.config)
        argv = list(map(str, execute.call_args.args[0]))
        self.assertIn('replace', argv)
        update_path = Path(argv[argv.index('-f') + 1])
        update = yaml.safe_load(update_path.read_text())
        self.assertEqual(update['metadata']['resourceVersion'], '42')
        self.assertEqual(update['metadata']['uid'], 'existing-uid')
        self.assertEqual(update['stringData']['db-password'], 'private-db-password')
        self.assertEqual(update['stringData']['OPENAI_API_KEY'], 'rotated-provider-key')
        self.assertNotIn('data', update)
        self.assertEqual(update_path.stat().st_mode & 0o777, 0o600)

    def test_missing_credentials_are_created_atomically_and_races_rechecked(self):
        from qualification.infra.platform import ensure_credentials
        live = self._live_secret()
        with patch('qualification.infra.operations.execute', side_effect=['', 'created']) as execute:
            ensure_credentials(self.config)
        self.assertIn('create', execute.call_args.args[0])
        live['data']['db-password'] = base64.b64encode(b'racing-installation').decode()
        with patch('qualification.infra.operations.execute', side_effect=['', SetupError('AlreadyExists'), json.dumps(live)]) as execute:
            with self.assertRaisesRegex(SetupError, 'credentials.*match'):
                ensure_credentials(self.config)
        self.assertEqual(execute.call_count, 3)
        self.assertFalse(any('apply' in call.args[0] or 'replace' in call.args[0] for call in execute.call_args_list))

    def test_scope_database_override_only_reaches_scope(self):
        with (self.root / 'platform.env').open('a') as f:
            f.write('SCOPE_POSTGRES_DB=external_store\n')
        from qualification.infra.platform import prepare
        prepare(self.config)
        output = subprocess.check_output(
            ['helm', 'template', 'travel', str(resources.PLATFORM_CHART), '-f',
             str(self.config.state / 'platform-values.yaml')], text=True)
        databases = {}
        for manifest in yaml.safe_load_all(output):
            if manifest and manifest['kind'] == 'Deployment':
                container = manifest['spec']['template']['spec']['containers'][0]
                for variable in container.get('env', []):
                    if variable['name'] == 'POSTGRES_DB':
                        databases[manifest['metadata']['name']] = variable['value']
        self.assertEqual(databases, {'ioc-scale-db': 'ioc-scale-db',
                                     'ioc-scale-cf-mgmt-svc': 'cfn_mgmt',
                                     'ioc-analytics-api': 'external_store'})

    def test_builtin_helm_timeout_matches_platform_setting(self):
        for configured, expected in ((None, '900s'), (420, '420s')):
            with self.subTest(timeout=configured):
                if configured is not None:
                    self.config.data['platform']['timeout'] = configured
                commands = [step['argv'] for step in dependency_steps(self.config, 'platform') if 'argv' in step]
                install = next(argv for argv in commands if argv[0] == 'helm')
                self.assertEqual(install[install.index('--timeout') + 1], expected)

    @unittest.skipUnless(shutil.which('docker'), 'Docker CLI is not installed')
    def test_compose_internal_connections_ignore_published_host_port(self):
        from qualification.infra.resources import materialize_platform
        docker = shutil.which('docker')
        version = subprocess.run([docker, 'compose', 'version'], text=True, capture_output=True)
        if version.returncode:
            self.skipTest('Docker Compose plugin is not installed')
        with (self.root / 'platform.env').open('a') as env:
            env.write('IOC_SCALE_DB_PORT=5456\nIOC_SCALE_DB=custom_database_name\n'
                      'SCOPE_ANALYTICS_API_IMAGE=registry.example/scope/analytics:v1\n'
                      'SCOPE_ANALYTICS_API_PLATFORM=linux/arm64\n')
        destination = materialize_platform(self.config)
        result = subprocess.run([docker, 'compose', '--project-name', 'travel-platform',
                                 '--env-file', str(destination / '.env'), '-f', str(destination / 'docker-compose.yml'),
                                 'config', '--format', 'json'], text=True, capture_output=True,
                                env={'PATH': os.environ.get('PATH', os.defpath)})
        self.assertEqual(result.returncode, 0, result.stderr)
        services = json.loads(result.stdout)['services']
        self.assertEqual(services['ioc-scale-db']['ports'][0]['published'], '5456')
        self.assertEqual(services['ioc-analytics-api']['image'], 'registry.example/scope/analytics:v1')
        self.assertEqual(services['ioc-analytics-api']['platform'], 'linux/arm64')
        self.assertEqual(services['ioc-analytics-api']['environment']['OXP_API_RELOAD'], 'false')
        self.assertEqual(services['ioc-analytics-api']['environment']['SCOPE_API_RELOAD'], 'false')
        self.assertEqual(services['norm']['platform'], 'linux/amd64')
        for name, service in services.items():
            env = service.get('environment', {})
            if 'POSTGRES_PORT' in env:
                with self.subTest(service=name):
                    self.assertEqual(str(env['POSTGRES_PORT']), '5432')
                    self.assertEqual(env['POSTGRES_HOST'], 'ioc-scale-db')
        for name in ('norm',):
            with self.subTest(worker=name):
                self.assertEqual(services[name]['environment']['API_BASE_URL'], 'http://ioc-analytics-api:8000')

    @unittest.skipUnless(shutil.which('helm') or Path('/opt/homebrew/bin/helm').exists(), 'Helm is not installed')
    def test_disabling_workers_leaves_no_suspended_initialization_jobs(self):
        helm = shutil.which('helm') or '/opt/homebrew/bin/helm'
        result = subprocess.run([helm, 'template', 'travel-platform', str(resources.PLATFORM_CHART),
                                 '--namespace', 'fabric', '--set', 'platform.analysisWorkers=false'],
                                text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        docs = [d for d in yaml.load_all(result.stdout, Loader=Loader) if d]
        jobs = [d for d in docs if d['kind'] == 'Job']
        self.assertTrue(jobs)
        self.assertFalse(any(job['spec'].get('suspend') for job in jobs))
        workers = {'norm', 'embedding', 'mce', 'grouping', 'hierarchical-grouping', 'analysis', 'decision-block', 'stateful-eval'}
        self.assertFalse(workers & {d['metadata']['name'] for d in docs if d['kind'] == 'Deployment'})

    def test_compose_platform_start_needs_no_proxy_or_mas_configuration(self):
        self.config.data['infra'] = 'docker-compose'
        steps = dependency_steps(self.config, 'platform')
        self.assertEqual(steps[0]['operation'], 'prepare-platform')
        command = steps[1]['argv']
        self.assertEqual(command[:5], ['docker', 'compose', '--project-name', 'travel', '--env-file'])
        self.assertEqual(command[-3:], ['up', '-d', '--no-build'])
        self.assertEqual(steps[-1]['operation'], 'wait-platform')
        self.assertTrue(all(step['component'] == 'platform' for step in steps))

    def test_builtin_stop_scales_only_owned_deployments_and_retains_data(self):
        steps = dependency_steps(self.config, 'platform', stop=True)
        self.assertEqual(len(steps), 1)
        argv = steps[0]['argv']
        self.assertEqual(argv[:5], ['kubectl', '--context', 'selected-cluster', '--namespace', 'fabric'])
        self.assertIn('scale', argv)
        self.assertIn('--replicas=0', argv)
        self.assertIn('app.kubernetes.io/instance=travel-platform,app.kubernetes.io/part-of=ioc-platform', argv)
        self.assertNotIn('delete', argv)
        self.assertNotIn('uninstall', argv)

    def test_external_platform_cannot_be_started(self):
        self.config.data['platform']['mode'] = 'external'
        with self.assertRaisesRegex(SetupError, 'externally managed'):
            dependency_steps(self.config, 'platform')

    def test_preparation_preserves_credentials_outside_helm_values(self):
        from qualification.infra.platform import prepare
        with (self.root / 'platform.env').open('a') as env:
            env.write('SCOPE_ANALYTICS_API_IMAGE=registry.example/scope/analytics:v1\n')
        prepare(self.config)
        values_text = (self.config.state / 'platform-values.yaml').read_text()
        values = yaml.safe_load(values_text)
        secret_path = self.config.state / 'platform-secret.yaml'
        secret = yaml.safe_load(secret_path.read_text())
        self.assertNotIn('private-', values_text)
        self.assertEqual(secret['metadata']['namespace'], 'fabric')
        self.assertEqual(secret['metadata']['name'], values['credentialsSecret'])
        self.assertEqual(secret['stringData']['db-password'], 'private-db-password')
        self.assertEqual(secret['stringData']['OPENAI_API_KEY'], 'private-llm-key')
        self.assertEqual(values['images']['cfn'], 'ghcr.io/ioc-project/ioc-scale-cfn-svc:qualified')
        self.assertEqual(values['images']['oxp'], 'registry.example/scope/analytics:v1')
        self.assertEqual(secret_path.stat().st_mode & 0o777, 0o600)
        helm = shutil.which('helm') or '/opt/homebrew/bin/helm'
        if Path(helm).exists():
            rendered = subprocess.run([helm, 'template', 'travel-platform', str(resources.PLATFORM_CHART),
                                      '--namespace', 'fabric', '-f', str(self.config.state / 'platform-values.yaml')],
                                     text=True, capture_output=True)
            self.assertEqual(rendered.returncode, 0, rendered.stderr)
            self.assertNotIn('private-', rendered.stdout)
            for doc in yaml.load_all(rendered.stdout, Loader=Loader):
                if not doc or doc['kind'] not in ('Deployment', 'Job'):
                    continue
                pod = doc['spec']['template']['spec']
                for container in pod['containers'] + pod.get('initContainers', []):
                    for env in container.get('env', []):
                        reference = env.get('valueFrom', {}).get('secretKeyRef')
                        if reference:
                            self.assertEqual(reference['name'], secret['metadata']['name'])
                            self.assertIn(reference['key'], secret['stringData'])
                    for env_from in container.get('envFrom', []):
                        if 'secretRef' in env_from:
                            self.assertEqual(env_from['secretRef']['name'], secret['metadata']['name'])
        first = secret['stringData']
        prepare(self.config)
        self.assertEqual(yaml.safe_load(secret_path.read_text())['stringData'], first)

    @unittest.skipUnless(shutil.which('helm') or Path('/opt/homebrew/bin/helm').exists(), 'Helm is not installed')
    def test_bundled_chart_renders_only_complete_generic_platform(self):
        helm = shutil.which('helm') or '/opt/homebrew/bin/helm'
        chart = getattr(resources, 'PLATFORM_CHART', resources.ASSETS / 'platform/helm')
        result = subprocess.run([helm, 'template', 'travel-platform', str(chart), '--namespace', 'fabric'], text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        docs = [d for d in yaml.load_all(result.stdout, Loader=Loader) if d]
        deployments = {d['metadata']['name']: d for d in docs if d['kind'] == 'Deployment'}
        required = {'ioc-scale-db', 'ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-mgmt-plane-ui',
                    'ioc-analytics-api', 'neo4j', 'clickhouse-server', 'rabbitmq', 'otel-collector',
                    'norm', 'event-exporter'}
        self.assertEqual(set(deployments), required)
        self.assertNotRegex(result.stdout.lower(), r'noa|demo|mas_id|proxy|trip-planner')
        for doc in docs:
            self.assertEqual(doc['metadata']['namespace'], 'fabric')
            self.assertEqual(doc['metadata']['labels']['app.kubernetes.io/instance'], 'travel-platform')
            self.assertEqual(doc['metadata']['labels']['app.kubernetes.io/part-of'], 'ioc-platform')
            self.assertEqual(doc['metadata']['labels']['app.kubernetes.io/managed-by'], 'Helm')
        claims = [d for d in docs if d['kind'] == 'PersistentVolumeClaim']
        self.assertEqual({d['metadata']['name'] for d in claims}, {'ioc-scale-db-data', 'neo4j-data', 'clickhouse-data', 'rabbitmq-data'})
        self.assertTrue(all(d['metadata']['annotations']['helm.sh/resource-policy'] == 'keep' for d in claims))
        claim_names = {d['metadata']['name'] for d in claims}
        for deployment in deployments.values():
            pod = deployment['spec']['template']['spec']
            for volume in pod.get('volumes', []):
                if 'persistentVolumeClaim' in volume:
                    self.assertIn(volume['persistentVolumeClaim']['claimName'], claim_names)
            for container in pod['containers'] + pod.get('initContainers', []):
                for mount in container.get('volumeMounts', []):
                    self.assertIn(mount['name'], {v['name'] for v in pod.get('volumes', [])})
        for name in ('ioc-scale-db', 'neo4j', 'clickhouse-server', 'rabbitmq'):
            self.assertEqual(deployments[name]['spec']['strategy']['type'], 'Recreate')
        for name in ('ioc-analytics-api', 'norm'):
            self.assertEqual(deployments[name]['spec']['template']['spec']['nodeSelector']['kubernetes.io/arch'], 'amd64')
        scripts = next(d['data'] for d in docs if d['kind'] == 'ConfigMap' and d['metadata']['name'] == 'platform-scripts')
        self.assertEqual(yaml.safe_load(scripts['event-rules.yaml']), {'rules': []})
        self.assertIn('name=claris', scripts['init-scope-rabbitmq.sh'])
        configs = next(d['data'] for d in docs if d['kind'] == 'ConfigMap' and 'collector.json' in d['data'])
        self.assertEqual(set(json.loads(configs['collector.json'])['service']['pipelines']['logs']['exporters']),
                         {'clickhouse', 'otlp/events'})
        self.assertEqual(len([d for d in docs if d['kind'] == 'Job']), 3)
        for name in required - {'norm', 'embedding', 'mce', 'grouping', 'hierarchical-grouping', 'analysis', 'decision-block', 'stateful-eval'}:
            self.assertIn('readinessProbe', deployments[name]['spec']['template']['spec']['containers'][0])
        self.assertTrue(deployments['ioc-scale-cfn-svc']['spec']['template']['spec']['initContainers'])
        self.assertTrue(deployments['norm']['spec']['template']['spec']['initContainers'])


if __name__ == '__main__':
    unittest.main()
