# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Public library API shared with the command-line interface."""
import json
import hashlib
import os
from pathlib import Path
import shutil
import sys
import time
from urllib.request import urlopen

from .config import Config, document, text
from .errors import SetupError
from .identity import validate_identity
from .management import Management, associate, register, registration_manifest, bind_workspace
from . import operations as native
from .resources import materialize_platform, verify
from .state import locked, save


PLAN_ACTIONS = ('up', 'down', 'register', 'bind-workspace', 'associate-ce', 'ce-up', 'platform-up', 'platform-stop')


class Setup:
    def __init__(self, config, *, progress=None):
        self.config = config if isinstance(config, Config) else Config.load(config)
        self.config.validate()
        self.progress = progress

    def identity(self):
        return validate_identity(self.config, document(self.config.identity_path))

    def _validate_inputs(self, action):
        config, data = self.config, self.config.data
        if data['infra'] == 'kubernetes':
            text(data.get('kubernetes', {}).get('context'), 'kubernetes.context')
            text(data.get('kubernetes', {}).get('namespace'), 'kubernetes.namespace')
        if action in ('up', 'register'):
            if data['mas']['mode'] == 'register':
                registration_manifest(config)
            else:
                self.identity()
        if action == 'up':
            proxy = data['proxy']
            paths = [proxy['env_file'], *proxy.get('compose_files', [])] if data['infra'] == 'docker-compose' else [proxy['values_file']]
            for path in paths:
                if not config.resolve(path).is_file():
                    raise SetupError('required proxy input file is missing')
            if data['infra'] == 'docker-compose' and not proxy.get('compose_files'):
                raise SetupError('proxy.compose_files must select the native application')
            text(data['platform'].get('cf_address'), 'platform.cf_address')
        if action in ('up', 'ce-up') and data['ce']['mode'] == 'managed':
            for field in ('image', 'address', 'health_url'):
                text(data['ce'].get(field), 'ce.' + field)
            document(config.resolve(data['ce']['policy_file']))
        if action in ('up', 'platform-up') and data['platform']['mode'] == 'managed':
            if data['infra'] == 'docker-compose' and not config.resolve(data['platform']['env_file']).is_file():
                raise SetupError('platform.env_file is missing')

    def plan(self, action='up'):
        self._validate_inputs(action)
        config, data = self.config, self.config.data
        steps = []
        if action == 'up':
            if data['infra'] == 'kubernetes' and data['kubernetes'].get('provider') == 'minikube':
                kube = data['kubernetes']
                openshell = data['adapter'] == 'openshell'
                argv = ['minikube', 'start', '--profile', kube['context'], '--keep-context',
                        '--cpus', str(kube.get('cpus', 8 if openshell else 6)),
                        '--memory', str(kube.get('memory_mib', 10240 if openshell else 8192))]
                if openshell:
                    argv += ['--driver=docker', '--container-runtime=containerd',
                             '--kubernetes-version=v1.35.1', '--cni=calico']
                steps.append({'argv': argv, 'component': 'cluster'})
            if data['platform']['mode'] == 'managed':
                steps += native.dependency_steps(config, 'platform')
            if data['platform'].get('bind_workspace'):
                steps.append({'operation': 'bind-workspace', 'component': 'platform'})
            if data['mas']['mode'] == 'register':
                steps.append({'operation': 'register', 'component': 'mas'})
            if data['ce']['mode'] in ('managed', 'custom'):
                steps += native.dependency_steps(config, 'ce')
            if data['ce']['mode'] != 'none':
                steps.append({'operation': 'associate-ce', 'component': 'mas'})
            steps += native.proxy_steps(config)
        elif action == 'down':
            steps += native.proxy_steps(config, retire=True)
            if data['ce']['mode'] in ('managed', 'custom'):
                steps += native.dependency_steps(config, 'ce', stop=True)
        elif action in ('platform-up', 'platform-stop', 'ce-up'):
            component = 'ce' if action == 'ce-up' else 'platform'
            steps += native.dependency_steps(config, component, stop=action == 'platform-stop')
        elif action in ('register', 'associate-ce', 'bind-workspace'):
            steps.append({'operation': action, 'component': 'mas'})
        else:
            raise SetupError('unsupported plan action', 'arguments')
        return {'action': action, 'name': data['name'], 'adapter': data['adapter'], 'infra': data['infra'], 'steps': steps}

    def doctor(self):
        checks = []
        try:
            verify()
            checks.append({'name': 'bundled_resources', 'ok': True})
        except (SetupError, OSError):
            checks.append({'name': 'bundled_resources', 'ok': False})
        tools = ['docker', 'bash'] if self.config.data['infra'] == 'docker-compose' else ['kubectl', 'helm']
        if self.config.data.get('kubernetes', {}).get('provider') == 'minikube' and self.config.data['infra'] == 'kubernetes':
            tools.append('minikube')
        for tool in tools:
            checks.append({'name': tool, 'ok': shutil.which(tool) is not None})
        try:
            self.plan()
            checks.append({'name': 'installation_inputs', 'ok': True})
        except SetupError as error:
            checks.append({'name': 'installation_inputs', 'ok': False, 'message': str(error)})
        token_env = self.config.data['platform'].get('token_env', 'IOC_SCALING_TOKEN')
        return {'ready': all(c['ok'] for c in checks), 'checks': checks,
                'mode': 'offline', 'auth': {'source': 'env' if os.environ.get(token_env) else 'not-configured'},
                'note': 'Local checks only; live endpoint, image, ABI, trust and enforcement qualification are separate.'}

    def _wait_platform(self):
        platform = self.config.data['platform']
        bundled_kubernetes = (self.config.data['infra'] == 'kubernetes' and platform['mode'] == 'managed'
                              and not platform.get('chart') and not platform.get('manifests'))
        client = None if bundled_kubernetes else Management.for_config(self.config)
        deadline = time.monotonic() + platform.get('timeout', 900)
        while True:
            try:
                if bundled_kubernetes:
                    from .platform import namespace
                    scope = namespace(self.config)
                    for service, port, path in (
                        ('ioc-scale-cf-mgmt-svc', 9000, '/api/internal/diagnostics/health'),
                        ('ioc-analytics-api', 8000, '/api/v1/sessions/?limit=1'),
                    ):
                        native.execute(native.kubectl(self.config, 'get', '--request-timeout=5s', '--raw',
                            '/api/v1/namespaces/' + scope + '/services/http:' + service + ':' + str(port) + '/proxy' + path))
                else:
                    client.call('/api/workspaces')
                    url = text(platform.get('oxp_url'), 'platform.oxp_url').rstrip('/') + '/api/v1/sessions/?limit=1'
                    with urlopen(url, timeout=5) as response:
                        response.read(1024)
                return
            except (SetupError, OSError):
                if time.monotonic() >= deadline:
                    raise SetupError('timed out waiting for management and SCOPE readiness', 'platform_not_ready') from None
                time.sleep(1)

    def _step(self, step, *, recover_id=None):
        config = self.config
        if 'argv' in step:
            env = native.environment()
            if step.get('component') == 'platform' and config.data['platform'].get('cfn_name'):
                env['CFN_NAME'] = config.data['platform']['cfn_name']
            if step.get('runtime'):
                env['RUNTIME_ENV'] = str(config.state / 'runtime.env')
                env['RUNTIME_STATE_DIRECTORY'] = str(config.state / 'runtime')
                env['RUNTIME_WAIT_TIMEOUT'] = str(config.data['proxy'].get('timeout', 180))
                env['DEV_BUILD'] = 'false'
                env['DEV_INFRA'] = 'docker'
            timeout = config.data['platform'].get('timeout', 900) if step.get('component') == 'platform' else config.data['proxy'].get('timeout', 180)
            native.execute(step['argv'], environment=env, timeout=timeout + 90, cwd=config.root)
            return {'component': step['component'], 'completed': True}
        operation = step['operation']
        if operation == 'bind-workspace':
            result = bind_workspace(config)
            if result['changed'] and config.data['platform']['mode'] == 'managed':
                if config.data['infra'] == 'docker-compose':
                    native.execute(native.compose(config, 'platform') + ['restart', 'ioc-scale-cfn-svc'])
                else:
                    namespace = config.data['platform'].get('namespace', config.data['kubernetes']['namespace'])
                    native.execute(native.kubectl(config, 'rollout', 'restart', 'deployment/ioc-scale-cfn-svc', namespace=namespace))
                self._wait_platform()
            return result
        if operation == 'register':
            identity = register(config, recover_id=recover_id)
            return {'mas_id': identity['mas_id']}
        if operation == 'associate-ce':
            # Wait for registration to become visible; never repeat MAS creation.
            deadline = time.monotonic() + config.data['proxy'].get('timeout', 180)
            while True:
                try:
                    health_check = None
                    if config.data['infra'] == 'kubernetes' and config.data['ce']['mode'] == 'managed':
                        namespace = config.data['ce'].get('namespace', config.data['kubernetes']['namespace'])
                        service = config.data['name'] + '-ce'
                        def health_check(engine):
                            try:
                                native.execute(native.kubectl(config, 'get', '--raw', '/api/v1/namespaces/' + namespace + '/services/http:' + service + ':18000/proxy/readyz'))
                            except SetupError:
                                raise SetupError('CE health is not ready through the selected Kubernetes service', 'ce_not_ready') from None
                    return associate(config, health_check=health_check)
                except SetupError as error:
                    if error.code != 'ce_not_ready' or time.monotonic() >= deadline:
                        raise
                    time.sleep(1)
        if operation == 'prepare-platform':
            if config.data['infra'] == 'kubernetes':
                from .platform import prepare
                prepare(config)
            elif not config.data['platform'].get('compose_files'):
                materialize_platform(config)
        elif operation == 'ensure-platform-credentials':
            from .platform import ensure_credentials
            ensure_credentials(config)
        elif operation == 'wait-platform':
            self._wait_platform()
        elif operation == 'prepare-ce':
            native.prepare_ce(config, self.identity())
        elif operation == 'prepare-runtime':
            native.runtime_environment(config)
            save(config.state / 'selected-identity.json', self.identity())
        elif operation in ('prepare-kubernetes', 'prepare-retirement'):
            identity = document(config.state / 'selected-identity.json') if operation == 'prepare-retirement' else self.identity()
            native.proxy_values(config, identity, retire=operation == 'prepare-retirement')
            if operation == 'prepare-kubernetes':
                save(config.state / 'selected-identity.json', identity)
        elif operation in ('wait-active', 'wait-retired'):
            return native.wait_bindings(config, retire=operation == 'wait-retired')
        return {'operation': operation, 'completed': True}

    def run(self, action, *, dry_run=False, **options):
        if action == 'plan' or dry_run:
            return self.plan(options.get('plan_action', 'up') if action == 'plan' else action)
        if action == 'doctor':
            return self.doctor()
        if action == 'request':
            return redact(Management.for_config(self.config).call(options['path']))
        if action == 'status':
            return self.status()
        if action == 'logs':
            return self.logs(**options)
        if action == 'port-forward':
            if self.config.data['infra'] != 'kubernetes':
                raise SetupError('port-forward requires Kubernetes')
            service = text(options.get('service'), '--service')
            for field in ('local_port', 'remote_port'):
                if type(options.get(field)) is not int or not 1 <= options[field] <= 65535:
                    raise SetupError('ports must be between 1 and 65535')
            argv = native.kubectl(self.config, 'port-forward', 'service/' + service, str(options['local_port']) + ':' + str(options['remote_port']), '--address=127.0.0.1', namespace=self._component_namespace(options.get('component', 'proxy')))
            # Keep native stdout inside the single JSON envelope. Ctrl+C stops the child.
            output = native.execute(argv, timeout=None)
            return {'completed': True}
        if action == 'images':
            return self.images()
        plan = self.plan(action)
        verify()
        results = []
        # Register has its own lock so it can also be called independently.
        # The installation lock uses a separate directory from the receipt lock.
        with locked(self.config.state / 'lifecycle'):
            self._ownership(action)
            for step in plan['steps']:
                if self.progress:
                    self.progress(step)
                results.append(self._step(step, recover_id=options.get('recover_mas_id')))
        return {'name': self.config.data['name'], 'action': action, 'results': results}

    def _ownership(self, action):
        config, data = self.config, self.config.data
        kube = data.get('kubernetes', {})
        expected = {'name': data['name'], 'infra': data['infra'], 'root': str(config.root.resolve()),
                    'project': data['proxy'].get('project', data['name']) if data['infra'] == 'docker-compose' else None,
                    'context': kube.get('context') if data['infra'] == 'kubernetes' else None,
                    'namespace': kube.get('namespace') if data['infra'] == 'kubernetes' else None,
                    'operator_namespace': kube.get('operator_namespace', data['name'] + '-system') if data['infra'] == 'kubernetes' else None,
                    'release': kube.get('release', data['name'] + '-proxy') if data['infra'] == 'kubernetes' else None}
        for component in ('platform', 'ce'):
            options = data[component]
            scope = {key: options.get(key) for key in ('mode', 'project', 'namespace', 'release', 'service', 'workloads')}
            for field in ('compose_files', 'manifests', 'values_files'):
                scope[field] = []
                for value in options.get(field, []):
                    source = config.resolve(value)
                    scope[field].append({'path': str(source), 'sha256': hashlib.sha256(source.read_bytes()).hexdigest() if source.is_file() else None})
            scope['chart'] = str(config.resolve(options['chart'])) if options.get('chart') else None
            scope['env_file'] = str(config.resolve(options['env_file'])) if options.get('env_file') else None
            expected[component] = scope
        path = config.state / 'installation.json'
        owned = document(path) if path.exists() else None
        if owned is None and action in ('down', 'platform-stop'):
            raise SetupError('no owned installation receipt exists; refusing retirement')
        if data['infra'] == 'docker-compose':
            if owned is not None and not owned.get('docker_engine_id'):
                raise SetupError('legacy installation receipt lacks Docker engine identity; '
                                 'owner-verified recovery is required before mutation')
            expected['docker_engine_id'] = native.docker_engine_id(config)
        if owned is not None:
            if owned != expected:
                raise SetupError('installation scope differs from its owned receipt; recover the original scope')
        else:
            save(path, expected)

    def up(self, **options):
        return self.run('up', **options)

    def down(self, **options):
        return self.run('down', **options)

    def status(self):
        config = self.config
        if config.data['infra'] == 'kubernetes':
            rows = native.bindings(config)
            return {'name': config.data['name'], 'bindings': [{'name': r['metadata']['name'], 'phase': r.get('status', {}).get('phase', 'Pending'), 'coverage': r.get('status', {}).get('coverage', {})} for r in rows]}
        argv = [sys.executable, str(native.PROXY / 'scripts/runtime/adapter_controller.py'), 'status', '--repo', str(native.PROXY), '--environment', str(config.state / 'runtime.env'), '--state-directory', str(config.state / 'runtime')]
        return json.loads(native.execute(argv, environment=native.environment()))

    def _component_namespace(self, component):
        if component not in ('proxy', 'platform', 'ce'):
            raise SetupError('select component proxy|platform|ce')
        data = self.config.data
        if component == 'proxy':
            return data['kubernetes'].get('operator_namespace') or data['name'] + '-system'
        return data[component].get('namespace') or data['kubernetes']['namespace']

    def logs(self, *, component='proxy', service=None, tail=100, **options):
        if type(tail) is not int or not 1 <= tail <= 10000:
            raise SetupError('--tail must be between 1 and 10000')
        config = self.config
        if config.data['infra'] == 'kubernetes':
            service = text(service, '--service')
            namespace = self._component_namespace(component)
            output = native.execute(native.kubectl(config, 'logs', 'deployment/' + service, '--tail=' + str(tail), namespace=namespace))
        elif component == 'proxy':
            locator = document(config.state / 'runtime/native-controller.json')
            output = native.execute(['docker', 'logs', '--tail', str(tail), locator['container']])
        else:
            output = native.execute(native.compose(config, component) + ['logs', '--no-color', '--tail', str(tail), text(service, '--service')])
        return {'component': component, 'logs': output}

    def images(self):
        config = self.config
        if config.data['infra'] == 'kubernetes':
            values = document(config.resolve(config.data['proxy']['values_file']))
            return {'adapter': config.data['adapter'], 'images': values.get('images', {}), 'operator': values.get('operator', {}).get('image', {})}
        values = native.literal_env(config.resolve(config.data['proxy']['env_file']))
        return {'adapter': config.data['adapter'], 'mode': config.data['proxy'].get('images', 'pull'),
                'overrides': {k: v for k, v in values.items() if k.endswith('_IMAGE') or k.endswith('_TAG') or k in ('CF_REGISTRY', 'ENFORCEMENT_REGISTRY')}}


def redact(value):
    if isinstance(value, dict):
        return {key: '[redacted]' if any(word in key.lower() for word in ('password', 'secret', 'token', 'authorization', 'api_key', 'private_key')) else redact(item) for key, item in value.items()}
    if isinstance(value, list):
        return [redact(v) for v in value]
    return value
