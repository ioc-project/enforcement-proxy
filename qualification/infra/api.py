# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Owner-operated fixture stages for isolated integration environments."""
import hashlib
import json
import time
from urllib.request import urlopen

from ioc_proxy_cli.api import Setup as ProxySetup
from ioc_proxy_cli.config import Config as BaseConfig, document, text
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import Management, associate
from ioc_proxy_cli.state import save, write_private
from . import operations as native
from .config import Config
from .management import bind_workspace
from .resources import materialize_platform
from .staged import select


class Setup(ProxySetup):
    def __init__(self, config, *, progress=None):
        super().__init__(config if isinstance(config, BaseConfig) else Config.load(config), progress=progress)

    def _validate_inputs(self, action):
        super()._validate_inputs(action)
        if action == 'up':
            if self.config.data['platform']['mode'] == 'managed':
                self.plan('platform-up')
            if self.config.data['ce']['mode'] in ('managed', 'custom'):
                self.plan('ce-up')

    def plan(self, action='up'):
        if getattr(self.config, 'stages', None):
            return Setup(select(self.config, action), progress=self.progress).plan(action)
        config, data = self.config, self.config.data
        steps = []
        if action == 'ce-up' and data['ce']['mode'] == 'managed':
            for field in ('image', 'address', 'health_url'):
                text(data['ce'].get(field), 'ce.' + field)
            document(config.resolve(data['ce']['policy_file']))
        if action == 'platform-up' and data['platform']['mode'] == 'managed':
            platform = data['platform']
            if data['infra'] == 'docker-compose' and platform.get('compose_files') and 'env_files' in platform:
                paths = platform['env_files']
                if not isinstance(paths, list) or not paths:
                    raise SetupError('platform.env_files must be a nonempty array')
            else:
                paths = [text(platform.get('env_file'), 'platform.env_file')]
            if any(not config.resolve(path).is_file() for path in paths):
                raise SetupError('platform.env_file or platform.env_files input is missing')
        if action == 'apply-platform':
            steps += native.apply_platform_steps(config)
        elif action == 'platform-restart':
            steps += native.restart_platform_steps(config)
        elif action in ('platform-up', 'platform-stop', 'ce-up'):
            component = 'ce' if action == 'ce-up' else 'platform'
            steps += native.dependency_steps(config, component, stop=action == 'platform-stop')
        elif action == 'ce-stop':
            steps += native.dependency_steps(config, 'ce', stop=True)
        elif action == 'bind-workspace':
            steps.append({'operation': action, 'component': 'platform'})
        else:
            return super().plan(action)
        return {'action': action, 'name': data['name'], 'adapter': data['adapter'], 'infra': data['infra'], 'steps': steps}

    def run(self, action, *, dry_run=False, **options):
        if getattr(self.config, 'stages', None):
            target = options.get('plan_action', 'up') if action == 'plan' else action
            step = Setup(select(self.config, target), progress=self.progress)
            return step.run(action, dry_run=dry_run, **options)
        result = super().run(action, dry_run=dry_run, **options)
        if action == 'apply-platform' and not dry_run:
            result.update(phase='Applied', readiness_pending=True)
        return result

    def _service_scope(self, expected):
        config, data = self.config, self.config.data
        for component in ('platform', 'ce'):
            options = data[component]
            scope = {key: options.get(key) for key in ('mode', 'project', 'namespace', 'release', 'service', 'workloads')}
            for field in ('compose_files', 'manifests', 'values_files'):
                scope[field] = []
                for value in options.get(field, []):
                    source = config.resolve(value)
                    entry = {'path': str(source)}
                    if field != 'values_files' or not (component == 'platform' and options.get('mutable_values')):
                        entry['sha256'] = hashlib.sha256(source.read_bytes()).hexdigest() if source.is_file() else None
                    scope[field].append(entry)
            scope['chart'] = str(config.resolve(options['chart'])) if options.get('chart') else None
            scope['env_file'] = str(config.resolve(options['env_file'])) if options.get('env_file') else None
            for field in ('profiles', 'services', 'stages', 'restart_services', 'mutable_values', 'server_side'):
                if field in options:
                    scope[field] = options[field]
            if 'env_files' in options:
                scope['env_files'] = [str(config.resolve(path)) for path in options['env_files']]
            if 'project_directory' in options:
                scope['project_directory'] = str(config.resolve(options['project_directory']))
            if component == 'ce' and 'patches' in options:
                scope['patches'] = [{key: str(config.resolve(value)) if key in ('file', 'create_file') else value
                                    for key, value in entry.items()} for entry in options['patches']]
            expected[component] = scope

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

    def _step(self, step, *, recover_id=None, expected_source=None):
        config = self.config
        if step.get('operation') in ('bind-workspace', 'associate-ce', 'patch-ce-inputs', 'verify-ce-workloads',
                                     'prepare-platform', 'ensure-platform-credentials', 'wait-platform', 'prepare-ce',
                                     'snapshot-platform-values', 'record-platform-revision'):
            return self._fixture_operation(step['operation'])
        if step.get('component') not in ('platform', 'ce'):
            return super()._step(step, recover_id=recover_id, expected_source=expected_source)
        if 'argv' in step:
            env = native.environment()
            if step.get('component') == 'platform' and config.data['platform'].get('cfn_name'):
                env['CFN_NAME'] = config.data['platform']['cfn_name']
            timeout = config.data['platform'].get('timeout', 900) if step.get('component') == 'platform' else config.proxy_timeout
            try:
                argv = step['argv']
                native.execute(argv, environment=env, timeout=timeout + 90, cwd=config.root)
            except SetupError as error:
                if stage := step.get('platform_stage'):
                    raise SetupError('platform stage ' + stage['action'] + ' [' +
                                     ', '.join(stage['services']) + ']: ' + str(error), error.code) from None
                raise
            return {'component': step['component'], 'completed': True}
        raise SetupError('unknown infrastructure step')

    def _fixture_operation(self, operation):
        config = self.config
        if operation == 'patch-ce-inputs':
            from .ce_patches import apply
            return apply(config)
        if operation == 'verify-ce-workloads':
            ce = config.data['ce']
            namespace = ce.get('namespace', config.data['kubernetes']['namespace'])
            for workload in native.retirement_targets(ce, 'ce'):
                try:
                    resource = json.loads(native.execute(native.kubectl(config, 'get', workload, '-o', 'json', namespace=namespace)))
                    metadata = resource['metadata']
                    annotations = metadata.get('annotations', {})
                    if (metadata.get('namespace') != namespace or metadata.get('deletionTimestamp') or
                            annotations.get('meta.helm.sh/release-name') != ce['release'] or
                            annotations.get('meta.helm.sh/release-namespace') != namespace or
                            metadata.get('labels', {}).get('app.kubernetes.io/managed-by') != 'Helm'):
                        raise ValueError()
                except (ValueError, KeyError, TypeError, AttributeError):
                    raise SetupError('existing CE workload does not belong to the selected Helm release', 'ownership_conflict') from None
            return {'operation': operation, 'completed': True}
        if operation == 'snapshot-platform-values':
            for source, destination in zip(config.data['platform']['values_files'], native.platform_value_paths(config)):
                write_private(destination, config.resolve(source).read_text())
            return {'operation': operation, 'completed': True}
        if operation == 'record-platform-revision':
            revision = {path.name: hashlib.sha256(path.read_bytes()).hexdigest() for path in native.platform_value_paths(config)}
            save(config.state / 'platform-revision.json', revision)
            return {'operation': operation, 'revision': revision}
        if operation == 'bind-workspace':
            deadline = time.monotonic() + config.data['platform'].get('timeout', 900)
            while True:
                try:
                    result = bind_workspace(config)
                    break
                except SetupError as error:
                    if error.code != 'node_not_ready' or time.monotonic() >= deadline:
                        raise
                    time.sleep(1)
            if result['changed'] and config.data['platform']['mode'] == 'managed':
                if config.data['infra'] == 'docker-compose':
                    native.execute(native.compose(config, 'platform') + ['restart', 'ioc-scale-cfn-svc'])
                else:
                    namespace = config.data['platform'].get('namespace', config.data['kubernetes']['namespace'])
                    native.execute(native.kubectl(config, 'rollout', 'restart', 'deployment/ioc-scale-cfn-svc', namespace=namespace))
                self._wait_platform()
            return result
        if operation == 'associate-ce':
            # Wait for registration to become visible; never repeat MAS creation.
            deadline = time.monotonic() + config.proxy_timeout
            while True:
                try:
                    health_check = None
                    if config.data['infra'] == 'docker-compose' and config.data['ce'].get('readiness_via_compose'):
                        service = native.compose_names([config.data['ce'].get('service')], 'ce.service')[0]
                        def health_check(engine):
                            try:
                                native.execute(native.compose(config, 'ce') + [
                                    'exec', '-T', service, 'wget', '-q', '--spider', 'http://127.0.0.1:18000/readyz'], timeout=10)
                            except SetupError:
                                raise SetupError('CE health is not ready in the selected Compose service', 'ce_not_ready') from None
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
            elif config.data['platform'].get('stages'):
                services = set(native.execute(native.compose(config, 'platform') + ['--profile', '*', 'config', '--services']).splitlines())
                missing = set(config.data['platform']['services']) - services
                if missing:
                    raise SetupError('platform Compose inputs are missing required services: ' + ', '.join(sorted(missing)) +
                                     '; align the selected upstream platform revision before starting it', 'platform_contract')
        elif operation == 'ensure-platform-credentials':
            from .platform import ensure_credentials
            ensure_credentials(config)
        elif operation == 'wait-platform':
            self._wait_platform()
        elif operation == 'prepare-ce':
            native.prepare_ce(config, self.identity())
        return {'operation': operation, 'completed': True}
