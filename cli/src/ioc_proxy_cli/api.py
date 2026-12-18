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
from .state import locked, save, write_private


SHARED_BLOCK = 'Shared services require per-interaction identity before activation. Use plan to inspect or register to provision IDs.'
PLAN_ACTIONS = ('up', 'down', 'proxy-up', 'proxy-down', 'enroll', 'retire', 'apply-platform', 'register', 'bind-workspace', 'associate-ce', 'ce-up', 'platform-up', 'platform-stop', 'platform-restart')


class Setup:
    def __init__(self, config, *, progress=None):
        self.config = config if isinstance(config, Config) else Config.load(config)
        self.config.validate()
        self.progress = progress

    def identity(self):
        if self.config.launcher:
            raise SetupError('use the prepared installation for identity checks')
        return validate_identity(self.config, self.config.identity_document())

    def _validate_inputs(self, action):
        config, data = self.config, self.config.data
        if action == 'register' and config.shared_agents and data['mas']['mode'] != 'register':
            raise SetupError('register requires mas.mode=register')
        if action == 'retire' and data['infra'] != 'kubernetes':
            raise SetupError('retire requires Kubernetes')
        if action == 'enroll':
            if data['infra'] != 'kubernetes' or data['mas']['mode'] != 'existing':
                raise SetupError('enroll requires Kubernetes and existing canonical identities')
        if action == 'proxy-up' and data['mas']['mode'] != 'existing':
            raise SetupError('proxy-up requires existing canonical identities; register the MAS first')
        if data['infra'] == 'kubernetes':
            text(data.get('kubernetes', {}).get('context'), 'kubernetes.context')
            text(data.get('kubernetes', {}).get('namespace'), 'kubernetes.namespace')
        if action in ('up', 'register', 'enroll', 'proxy-up'):
            if data['mas']['mode'] == 'register':
                registration_manifest(config)
            else:
                self.identity()
        if action in ('up', 'enroll', 'proxy-up'):
            proxy = data['proxy']
            if proxy.get('native_environment_file'):
                from .native_runtime import plan
                plan(config, 'proxy-up')
            else:
                if data['infra'] == 'docker-compose':
                    paths = list(proxy.get('compose_files', []))
                    if config.inline_environment is None:
                        paths.append(proxy['env_file'])
                else:
                    paths = list(proxy.get('application_files', []))
                    if config.inline_members is None or data['adapter'] != 'openshell':
                        paths.append(proxy['values_file'])
                for path in paths:
                    if not config.resolve(path).is_file():
                        raise SetupError('required proxy input file is missing')
                if data['infra'] == 'docker-compose' and not proxy.get('compose_files'):
                    raise SetupError('proxy.compose_files must select the native application')
                text(data['platform'].get('cf_address'), 'platform.cf_address')
        if action in ('up', 'ce-up') and data['ce']['mode'] == 'managed' and not config.managed_compose:
            for field in ('image', 'address', 'health_url'):
                text(data['ce'].get(field), 'ce.' + field)
            document(config.resolve(data['ce']['policy_file']))
        if config.managed_compose and action in ('up', 'platform-up', 'ce-up'):
            if (config.state / 'installation.json').exists():
                from .managed_compose import ensure_credentials
                ensure_credentials(config, first=False)
        elif action in ('up', 'platform-up') and data['platform']['mode'] == 'managed':
            platform = data['platform']
            if data['infra'] == 'docker-compose' and platform.get('compose_files') and 'env_files' in platform:
                paths = platform['env_files']
                if not isinstance(paths, list) or not paths:
                    raise SetupError('platform.env_files must be a nonempty array')
            else:
                paths = [text(platform.get('env_file'), 'platform.env_file')]
            if any(not config.resolve(path).is_file() for path in paths):
                raise SetupError('platform.env_file or platform.env_files input is missing')

    def plan(self, action='up'):
        if self.config.launcher:
            return self.run('plan', plan_action=action)
        if self.config.stages:
            from .staged import select
            return Setup(select(self.config, action), progress=self.progress).plan(action)
        if self.config.data['infra'] == 'python':
            from .local import preview
            return preview(self.config, action)
        if self.config.data['proxy'].get('native_environment_file') and action in ('proxy-up', 'proxy-down'):
            from .native_runtime import plan
            return plan(self.config, action)
        self._validate_inputs(action)
        config, data = self.config, self.config.data
        steps = []
        ingress = config.inline_members is not None and data['proxy'].get('ingress')
        if ingress and action in ('up', 'proxy-up'):
            steps.append({'component': 'application', 'operation': 'check-ingress'})
        if action == 'up':
            if (config.inline_members is not None and data['infra'] == 'docker-compose'
                    and data['proxy'].get('build')):
                steps.append({'component': 'application', 'argv': native.compose(config, 'proxy') + ['build']})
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
            steps += self._proxy_steps()
        elif action == 'enroll':
            steps += native.proxy_steps(config, staged=True)
        elif action == 'retire':
            steps += native.proxy_steps(config, retire=True, staged=True)
        elif action == 'apply-platform':
            steps += native.apply_platform_steps(config)
        elif action == 'platform-restart':
            steps += native.restart_platform_steps(config)
        elif action in ('proxy-up', 'proxy-down'):
            steps += self._proxy_steps(retire=action == 'proxy-down')
        elif action == 'down':
            steps += self._proxy_steps(retire=True)
            if data['ce']['mode'] in ('managed', 'custom'):
                steps += native.dependency_steps(config, 'ce', stop=True)
        elif action in ('platform-up', 'platform-stop', 'ce-up'):
            component = 'ce' if action == 'ce-up' else 'platform'
            steps += native.dependency_steps(config, component, stop=action == 'platform-stop')
        elif action in ('register', 'associate-ce', 'bind-workspace'):
            steps.append({'operation': action, 'component': 'mas'})
        else:
            raise SetupError('unsupported plan action', 'arguments')
        if ingress and action in ('up', 'proxy-up', 'down', 'proxy-down'):
            operation = 'record-ingress' if action in ('up', 'proxy-up') else 'stop-ingress'
            steps.append({'component': 'application', 'operation': operation})
        result = {'action': action, 'name': data['name'], 'adapter': data['adapter'], 'infra': data['infra'], 'steps': steps}
        if config.shared_agents and action in ('up', 'proxy-up', 'register'):
            result['shared_agents'] = config.shared_agents
            if data['mas']['mode'] == 'existing':
                result['identity'] = self.identity()
            if action != 'register':
                result.update(steps=[], blocked=SHARED_BLOCK)
        return result

    def _proxy_steps(self, *, retire=False):
        if self.config.data['proxy'].get('native_environment_file'):
            from .native_runtime import plan
            return plan(self.config, 'proxy-down' if retire else 'proxy-up')['steps']
        return native.proxy_steps(self.config, retire=retire)

    def compatibility(self, *, input_files=None):
        if self.config.launcher:
            raise SetupError('use the prepared installation for compatibility checks')
        if self.config.data['infra'] == 'python':
            return self.run('compatibility', input_files=input_files)
        from .compatibility import assess
        report = assess(self.config, input_files=input_files)
        from .qualification import status
        report['live_qualification'] = (status(self.config) if input_files is None else
            {'status': 'not-compared', 'runtime_checked': False,
             'note': 'Override application inputs were inspected; installation evidence was not compared.'})
        return report

    def _native_openshell_compose(self):
        data = self.config.data
        return (self.config.inline_members is not None and data['infra'] == 'docker-compose'
                and data['adapter'] == 'openshell')

    def doctor(self, *, live=False):
        if self.config.launcher:
            return self.run('doctor', live=live)
        checks = []
        try:
            verify()
            checks.append({'name': 'bundled_resources', 'ok': True})
        except (SetupError, OSError):
            checks.append({'name': 'bundled_resources', 'ok': False})
        tools = ['docker', 'bash'] if self.config.data['infra'] == 'docker-compose' else ['kubectl', 'helm']
        if self.config.data.get('kubernetes', {}).get('provider') == 'minikube' and self.config.data['infra'] == 'kubernetes':
            tools.append('minikube')
        if self.config.data['infra'] == 'python':
            target = self.config.data['proxy'].get('target', {})
            tools = ['kubectl', 'ioc-operator'] if target.get('type') == 'kubernetes' else ['docker']
        for tool in tools:
            checks.append({'name': tool, 'ok': shutil.which(tool) is not None})
        try:
            preview = self.plan()
            checks.append({'name': 'installation_inputs', 'ok': True})
            if preview.get('blocked'):
                checks.append({'name': 'shared_agent_identity', 'ok': False, 'message': preview['blocked']})
        except SetupError as error:
            checks.append({'name': 'installation_inputs', 'ok': False, 'message': str(error)})
        if self._native_openshell_compose():
            try:
                from .openshell import check_trust
                check_trust(self.config.inline_environment)
                checks.append({'name': 'openshell_trust', 'ok': True})
            except SetupError as error:
                checks.append({'name': 'openshell_trust', 'ok': False, 'message': str(error)})
        token_env = self.config.data['platform'].get('token_env', 'IOC_PROXY_CLI_TOKEN')
        report = {'ready': all(c['ok'] for c in checks), 'checks': checks,
                'next': 'Verify the gateway image and run up.' if self.config.data['infra'] == 'python' else
                        SHARED_BLOCK if self.config.shared_agents else
                        'Run compatibility to inspect native application connections, then plan and up.',
                'mode': 'offline', 'auth': {'source': 'env' if os.environ.get(token_env) else 'not-configured'},
                'note': 'Local checks only; live endpoint, image, ABI, trust and enforcement qualification are separate.'}

        if self.config.data['infra'] == 'python':
            from .diagnostics import inspect
            return inspect(self, report, live)
        if live:
            raise SetupError('doctor --live requires a Python gateway installation', 'arguments')
        return report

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
        if 'argv' in step:
            env = native.environment()
            if config.managed_compose and step['component'] in ('platform', 'ce'):
                from .managed_compose import isolate_environment
                isolate_environment(config, env)
            if step.get('component') == 'platform' and config.data['platform'].get('cfn_name'):
                env['CFN_NAME'] = config.data['platform']['cfn_name']
            if step.get('runtime'):
                env['RUNTIME_ENV'] = str(config.state / 'runtime.env')
                env['RUNTIME_STATE_DIRECTORY'] = str(config.state / 'runtime')
                env['RUNTIME_WAIT_TIMEOUT'] = str(config.proxy_timeout)
                env['DEV_BUILD'] = 'false'
                env['DEV_INFRA'] = 'docker'
            timeout = config.data['platform'].get('timeout', 900) if step.get('component') == 'platform' else config.proxy_timeout
            try:
                argv = step['argv']
                if step['component'] == 'proxy' and argv[:2] == ['helm', 'upgrade']:
                    argv = native.proxy_upgrade_args(argv, env, config.root)
                if config.managed_compose and step['component'] == 'platform' and 'up' in argv:
                    from .managed_compose import start_platform
                    start_platform(config, argv, env, timeout)
                else:
                    native.execute(argv, environment=env, timeout=timeout + 90, cwd=config.root)
            except SetupError as error:
                if stage := step.get('platform_stage'):
                    raise SetupError('platform stage ' + stage['action'] + ' [' +
                                     ', '.join(stage['services']) + ']: ' + str(error), error.code) from None
                raise
            return {'component': step['component'], 'completed': True}
        operation = step['operation']
        if operation in ('check-ingress', 'record-ingress', 'stop-ingress'):
            native.compose_ingress(config, operation)
            return {'operation': operation, 'completed': True}
        if operation == 'patch-ce-inputs':
            from .ce_patches import apply
            return apply(config)
        if operation == 'retire-source':
            return native.retire_source(config, expected_source)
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
        if operation in ('proxy-up', 'proxy-down'):
            from .native_runtime import run
            return run(config, operation)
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
                    command = native.compose(config, 'platform') + ['restart', 'ioc-scale-cfn-svc']
                    if config.managed_compose:
                        self._step({'component': 'platform', 'argv': command})
                    else:
                        native.execute(command)
                else:
                    namespace = config.data['platform'].get('namespace', config.data['kubernetes']['namespace'])
                    native.execute(native.kubectl(config, 'rollout', 'restart', 'deployment/ioc-scale-cfn-svc', namespace=namespace))
                self._wait_platform()
            return result
        if operation == 'register':
            identity = register(config, recover_id=recover_id)
            result = {'mas_id': identity['mas_id']}
            if config.shared_agents:
                result['identity'] = identity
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
        elif operation == 'prepare-runtime':
            native.runtime_environment(config)
            save(config.state / 'selected-identity.json', self.identity())
        elif operation in ('prepare-kubernetes', 'prepare-retirement'):
            identity = document(config.state / 'selected-identity.json') if operation == 'prepare-retirement' else self.identity()
            pending = config.state / 'pending-identity.json'
            if operation == 'prepare-kubernetes' and pending.exists() and document(pending) != identity:
                raise SetupError('an earlier Helm enrollment is pending; retry or retire that exact identity first')
            native.proxy_values(config, identity, retire=operation == 'prepare-retirement')
            if operation == 'prepare-kubernetes':
                save(pending, identity)
        elif operation == 'record-applied-identity':
            values = document(config.state / 'proxy-values.yaml')
            entry = values['operator']['identities'][native.identity_source(config)]
            save(config.state / 'selected-identity.json', json.loads(entry['identity']))
            (config.state / 'pending-identity.json').unlink(missing_ok=True)
            (config.state / 'pending-retirement.json').unlink(missing_ok=True)
        elif operation in ('wait-active', 'wait-retired'):
            return native.wait_bindings(config, retire=operation == 'wait-retired')
        return {'operation': operation, 'completed': True}

    def run(self, action, *, dry_run=False, **options):
        if self.config.launcher:
            from .application import run
            return run(self.config, action, dry_run=dry_run, **options)
        if self.config.stages:
            from .staged import select
            target = options.get('plan_action', 'up') if action == 'plan' else action
            step = Setup(select(self.config, target), progress=self.progress)
            return step.run(action, dry_run=dry_run, **options)
        if action == 'doctor' and options.get('live'):
            return self.doctor(live=True)
        if self.config.data['infra'] == 'python':
            from .local import lifecycle
            return lifecycle(self, action, dry_run=dry_run, **options)
        if action == 'plan' or dry_run:
            return self.plan(options.get('plan_action', 'up') if action == 'plan' else action)
        if action in ('up', 'proxy-up', 'enroll') and self.config.shared_agents:
            raise SetupError(SHARED_BLOCK, 'shared_agent_identity')
        if action in ('up', 'proxy-up') and self._native_openshell_compose():
            from .openshell import check_trust
            check_trust(self.config.inline_environment)
        if action == 'qualification':
            from .qualification import run
            return run(self.config, options.get('qualification_action', 'status'),
                       scope_file=options.get('scope_file'), evidence_file=options.get('evidence_file'))
        if action == 'compatibility':
            return self.compatibility(input_files=options.get('input_files'))
        proxy = self.config.data['proxy']
        compatibility = None
        if action in ('up', 'proxy-up', 'enroll') and (proxy.get('check_compatibility') or proxy.get('application_files')):
            # Validate the operation and existing owner before inspecting a model.
            # A fresh installation is recorded only after compatibility succeeds.
            self.plan(action)
            if (self.config.state / 'installation.json').is_file():
                self._ownership(action, record=False)
            compatibility = self.compatibility()
            blockers = sorted({c['code'] for c in compatibility['checks'] if c['status'] == 'blocked'})
            if blockers:
                raise SetupError('MAS compatibility checks blocked enrollment: ' + ', '.join(blockers)
                                 + '. Run compatibility for required changes.', 'incompatible_application')
        if (self.config.data['proxy'].get('native_environment_file') and
                (action in ('proxy-up', 'proxy-down', 'status') or
                 action == 'logs' and options.get('component', 'proxy') == 'proxy')):
            from .native_runtime import run
            result = run(self.config, action, tail=options.get('tail', 100))
            if compatibility is not None:
                result['compatibility'] = compatibility
            return result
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
            expected_source = None
            if options.get('expected_source_file'):
                if self.config.data['infra'] != 'kubernetes' or action not in ('retire', 'down', 'proxy-down'):
                    raise SetupError('expected source is only supported for Kubernetes retirement')
                expected_source = document(self.config.resolve(options['expected_source_file']))
            for step in plan['steps']:
                if self.progress:
                    self.progress(step)
                results.append(self._step(step, recover_id=options.get('recover_mas_id'), expected_source=expected_source))
        result = {'name': self.config.data['name'], 'action': action, 'results': results}
        if compatibility is not None:
            result['compatibility'] = compatibility
        if action == 'enroll':
            result.update(phase='Enrolled', activation_pending=True)
        elif action == 'retire':
            result.update(phase='RetirementRequested', retirement_pending=True)
        elif action == 'apply-platform':
            result.update(phase='Applied', readiness_pending=True)
        return result

    def _ownership(self, action, *, record=True):
        config, data = self.config, self.config.data
        kube = data.get('kubernetes', {})
        expected = {'name': data['name'], 'infra': data['infra'], 'root': str(config.root.resolve()),
                    'project': data['proxy'].get('project', data['name']) if data['infra'] == 'docker-compose' else None,
                    'context': kube.get('context') if data['infra'] == 'kubernetes' else None,
                    'namespace': kube.get('namespace') if data['infra'] == 'kubernetes' else None,
                    'operator_namespace': kube.get('operator_namespace', data['name'] + '-system') if data['infra'] == 'kubernetes' else None,
                    'release': kube.get('release', data['name'] + '-proxy') if data['infra'] == 'kubernetes' else None}
        if config.inline_members is not None:
            expected['onboarding'] = {'mode': data['mas']['mode'],
                                      'files': [str(config.resolve(p)) for p in data['proxy'].get('compose_files', [])]}
            if data['proxy'].get('ingress'):
                expected['onboarding']['ingress'] = data['proxy']['ingress']
        if data['infra'] == 'python' and 'target' in data['proxy']:
            expected['target'] = data['proxy']['target']
        if config.inline_members is not None and data['adapter'] == 'openshell':
            expected['onboarding']['adapter'] = 'openshell'
            if data['infra'] == 'docker-compose':
                expected['onboarding']['gateway_id'] = config.inline_environment['OPENSHELL_GATEWAY_ID']
        if 'identity_source' in kube:
            expected['identity_source'] = kube['identity_source']
        if 'server_side' in data['proxy']:
            expected['proxy_server_side'] = data['proxy']['server_side']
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
        path = config.state / 'installation.json'
        owned = document(path) if path.exists() else None
        if owned is None and action in ('down', 'proxy-down', 'retire', 'platform-stop', 'platform-restart'):
            raise SetupError('no owned installation receipt exists; refusing retirement')
        if data['infra'] == 'docker-compose':
            if owned is not None and not owned.get('docker_engine_id'):
                raise SetupError('legacy installation receipt lacks Docker engine identity; '
                                 'owner-verified recovery is required before mutation')
            expected['docker_engine_id'] = native.docker_engine_id(config)
        if owned is not None:
            if owned != expected:
                raise SetupError('installation scope differs from its owned receipt; recover the original scope')
        elif record:
            if config.managed_compose:
                from .managed_compose import ensure_credentials
                ensure_credentials(config, first=True)
            save(path, expected)

    def up(self, **options):
        return self.run('up', **options)

    def down(self, **options):
        return self.run('down', **options)

    def status(self):
        if self.config.launcher:
            return self.run('status')
        if self.config.data['infra'] == 'python':
            return self.run('status')
        config = self.config
        if config.data['proxy'].get('native_environment_file'):
            from .native_runtime import run
            return run(config, 'status')
        if config.data['infra'] == 'kubernetes':
            source, rows = native.binding_snapshot(config, allow_missing=True)
            if source is None:
                return {'name': config.data['name'], 'phase': 'NotEnrolled', 'bindings': []}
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
        if self.config.launcher:
            raise SetupError('use the prepared installation for logs')
        if self.config.data['infra'] == 'python':
            return self.run('logs', component=component, service=service, tail=tail)
        if type(tail) is not int or not 1 <= tail <= 10000:
            raise SetupError('--tail must be between 1 and 10000')
        config = self.config
        if component == 'proxy' and config.data['proxy'].get('native_environment_file'):
            from .native_runtime import run
            return run(config, 'logs', tail=tail)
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
        if self.config.launcher:
            raise SetupError('use the prepared installation for images')
        if self.config.data['infra'] == 'python':
            return self.run('images')
        config = self.config
        if config.data['infra'] == 'kubernetes':
            if config.inline_members is not None and config.data['adapter'] == 'openshell':
                return {'adapter': config.data['adapter'], 'images': {
                    k: v for k, v in config.inline_environment.items() if k.endswith('_IMAGE')}}
            values = document(config.resolve(config.data['proxy']['values_file']))
            return {'adapter': config.data['adapter'], 'images': values.get('images', {}), 'operator': values.get('operator', {}).get('image', {})}
        values = native.proxy_environment(config)
        return {'adapter': config.data['adapter'], 'mode': config.data['proxy'].get('images', 'pull'),
                'overrides': {k: v for k, v in values.items() if k.endswith('_IMAGE') or k.endswith('_TAG') or k in ('CF_REGISTRY', 'ENFORCEMENT_REGISTRY')}}


def redact(value):
    if isinstance(value, dict):
        return {key: '[redacted]' if any(word in key.lower() for word in ('password', 'secret', 'token', 'authorization', 'api_key', 'private_key')) else redact(item) for key, item in value.items()}
    if isinstance(value, list):
        return [redact(v) for v in value]
    return value
