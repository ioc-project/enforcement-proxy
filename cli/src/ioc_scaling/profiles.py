# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Application integrations supply native facts; the package owns setup execution.

The first supported integration is NOA. Its application recipes and verification
remain in the selected source checkout. Generic installations still use Setup.
"""
from pathlib import Path
import json
import os
import platform as host_platform
import secrets
import shlex
import shutil
import sys
import tempfile

import yaml

from .config import Config, document, text
from .errors import SetupError
from .operations import literal_env, environment, execute
from .resources import ASSETS, verify
from .state import locked, save, write_private

PROFILES = ('generic', 'noa')


def source_root(source=None):
    start = Path(source or Path.cwd()).expanduser().resolve()
    for root in (start, *start.parents) if source is None else (start,):
        if all((root / 'demos' / infra / 'noa/config/defaults.json').is_file()
               for infra in ('docker-compose', 'mini-kube')):
            return root
    raise SetupError('NOA application sources were not found; use --source /path/to/the/demos/repository')


def native_demo(source, infra):
    return Path(source) / 'demos' / ('docker-compose' if infra == 'docker-compose' else 'mini-kube') / 'noa'


def encode_env(values):
    return ''.join(key + "='" + str(value).replace("'", "\\'") + "'\n" for key, value in sorted(values.items()))


def select_context(demo, values, requested=None, name='noa'):
    selected = requested or values.get('NOA_K8S_PROFILE')
    if not selected:
        saved = set(path.stem for path in (demo / '.local/selections').glob('*.json'))
        saved.update(path.name for path in (demo / '.local/provisioning').glob('*') if path.is_dir())
        if len(saved) > 1:
            raise SetupError('multiple native Minikube profiles exist; select the intended --context explicitly')
        selected = next(iter(saved), None)
    if not selected:
        selected = 'ioc-noa-' + name
    import re
    if selected != 'ioc-istio-qualification' and not re.fullmatch(r'ioc-noa-[a-z0-9][a-z0-9-]{0,39}', selected):
        raise SetupError('select the existing ioc-istio-qualification or an isolated ioc-noa-* Minikube profile')
    return selected


def existing_platform(root, values, explicit_env=None):
    captured = values.get('COMPOSE_FILE', '').split(os.pathsep) if values.get('COMPOSE_FILE') else []
    original = root / 'demos/docker-compose/noa/compose'
    selected = Path(explicit_env).expanduser().resolve().parent if explicit_env else None
    if captured:
        if (len(captured) < 3 or Path(captured[1]).resolve() != (original / 'compose.yaml').resolve()
                or Path(captured[2]).resolve() not in {(original / ('compose.' + a + '.yaml')).resolve() for a in ('envoy', 'shadi', 'openshell')}):
            raise SetupError('captured Compose inputs do not belong to the selected application; restore the original native context')
        primary = Path(captured[0]).resolve()
        if primary.name != 'docker-compose.yml' or not primary.is_file():
            raise SetupError('original Compose project directory is unavailable; restore it before migrating enrollment')
        if selected and selected != primary.parent:
            raise SetupError('platform environment differs from the original Compose project directory')
        selected = primary.parent
    if selected and (selected / 'docker-compose.yml').is_file():
        if not (selected / '.env').is_file():
            raise SetupError('the original platform environment is missing')
        return selected
    return None


def initialize_profile(path, *, profile, source=None, adapter, infra, name='noa', env_file=None,
                       platform_env=None, identity_file=None, images='pull', build=True,
                       platform='managed', mas=None, ce='demo', context=None, cluster_provider='minikube',
                       input_values=None):
    if profile != 'noa':
        raise SetupError('unknown application profile')
    if adapter == 'openshell' and infra != 'docker-compose':
        raise SetupError('OpenShell supports Docker Compose only')
    if adapter == 'openshell' and (identity_file or mas == 'existing'):
        raise SetupError('NOA OpenShell requires native registration; external identity attachment is not supported')
    root = source_root(source)
    demo = native_demo(root, infra)
    path = Path(path).absolute()
    inputs = path.parent / (path.stem + '.inputs')
    if path.exists() or path.is_symlink() or inputs.exists():
        raise SetupError('configuration or inputs already exist; they were not changed')
    if images not in ('pull', 'local') or type(build) is not bool:
        raise SetupError('select images pull|local and an explicit boolean build policy')
    if ce not in ('none', 'demo'):
        raise SetupError('NOA profile supports its Demo CE or external CE management (ce=none); use the generic profile for custom CE recipes')
    if infra == 'kubernetes' and cluster_provider != 'minikube':
        raise SetupError('NOA Kubernetes integration requires an isolated Minikube profile; use generic for an existing cluster')
    selected = Path(env_file).expanduser().resolve() if env_file else demo / ('.env' if infra == 'docker-compose' else 'config/.env')
    if env_file and not selected.is_file():
        raise SetupError('--env-file does not name a readable native environment file')
    if platform_env and not Path(platform_env).expanduser().is_file():
        raise SetupError('--platform-env does not name a readable platform environment file')
    if identity_file and not Path(identity_file).expanduser().is_file():
        raise SetupError('--identity-file does not name a readable canonical identity file')
    mode = mas or ('existing' if identity_file else 'register')
    if mode == 'existing' and not identity_file:
        # Adopt an existing explicit owner selection without fabricating registry IDs.
        values = literal_env(selected) if selected.is_file() else {}
        identity_file = values.get('RUNTIME_IDENTITY_FILE') or values.get('ADAPTER_IDENTITY_CONFIG') or values.get('DEMO_IDENTITY_FILE')
        if not identity_file:
            raise SetupError('existing MAS requires --identity-file with the complete canonical identity artifact')
        candidate = Path(identity_file)
        identity_file = str((selected.parent / candidate).resolve()) if not candidate.is_absolute() else str(candidate)
        if not Path(identity_file).is_file():
            raise SetupError('the selected owner identity file is missing')
    elif mode == 'register' and identity_file:
        raise SetupError('an existing identity cannot be combined with new registration')
    defaults = literal_env(demo / ('.env.example' if infra == 'docker-compose' else 'config/.env.sample'))
    native = defaults | (literal_env(selected) if selected.is_file() else {}) | dict(input_values or {})
    context = select_context(demo, native, context, name) if infra == 'kubernetes' else (context or 'ioc-noa-' + name)
    # Use a private copy; initialization must never rewrite a working native setup.
    native.update(RUNTIME_ADAPTER=adapter, RUNTIME_IMAGES=images, DEMO_ADAPTER=adapter,
                  DEMO_IMAGES=images, DEMO_BUILD=str(build).lower(), NOA_K8S_PROFILE=context)
    captured_platform = native.get('COMPOSE_ENV_FILES', '')
    if not platform_env and captured_platform and Path(captured_platform).is_file():
        platform_env = captured_platform
    platform_source = existing_platform(root, native, platform_env) if infra == 'docker-compose' else None
    if platform_source:
        platform_env = platform_source / '.env'
    platform_values = literal_env(ASSETS / 'platform/.env.example')
    if platform_env:
        platform_values.update(literal_env(Path(platform_env).expanduser()))
    else:
        for key in ('IOC_SCALE_DB_PASSWORD', 'ADMIN_USER_PASSWORD', 'NEXTAUTH_SECRET',
                    'RABBITMQ_PASSWORD', 'CLICKHOUSE_PASSWORD', 'NEO4J_PASSWORD'):
            platform_values[key] = secrets.token_urlsafe(24)
        platform_values.update(CFN_NAME=name + '-cfn', IOC_SCALE_DB_PORT='5432', CACHE_ENABLED='false')
        platform_values['OXP_INFRA_PLATFORM'] = 'linux/arm64' if host_platform.machine() == 'arm64' else 'linux/amd64'
        for key in ('AI_GATEWAY_BASE_URL', 'AI_GATEWAY_API_KEY', 'NOA_LLM_MODEL'):
            if native.get(key):
                platform_values[key] = native[key]
        platform_values['OPENAI_API_KEY'] = native.get('AI_GATEWAY_API_KEY', '')
        platform_values['LLM_BASE_MODEL_URL_MCE'] = native.get('AI_GATEWAY_BASE_URL', '')
        platform_values['LLM_MODEL_NAME'] = native.get('NOA_LLM_MODEL', 'azure/gpt-4o')
    value = {'schema_version': 1, 'name': name, 'adapter': adapter, 'infra': infra,
             'application': {'profile': profile, 'source': str(root), 'env_file': str(inputs / 'application.env'),
                             'platform_env': str(inputs / 'platform.env'), 'images': images, 'build': build},
             'platform': {'mode': platform}, 'mas': {'mode': mode}, 'ce': {'mode': ce},
             'proxy': {'timeout': 900},
             'kubernetes': {'provider': cluster_provider, 'context': context, 'namespace': 'ioc-noa-demo',
                            'operator_namespace': 'ioc-noa-operator', 'release': 'noa'}}
    if platform_source:
        value['application']['platform_source'] = str(platform_source)
        value['application']['platform_env'] = str(platform_source / '.env')
    if selected.is_file():
        value['application']['owner_file'] = str(selected)
    if input_values:
        value['application']['input_keys'] = sorted(input_values)
    if identity_file:
        value['mas']['identity_file'] = str(Path(identity_file).expanduser().resolve())
    Config(path, value).validate()
    # The native local state remains owned by the application, so a migrated
    # installation reuses its receipts/identities and never silently registers twice.
    inputs.mkdir(mode=0o700, parents=True)
    base_file = demo / ('.env.example' if infra == 'docker-compose' else 'config/.env.sample')
    content = base_file.read_text() + '\n'
    if selected.is_file():
        content += selected.read_text() + '\n'
    selected_values = {key: native[key] for key in ('RUNTIME_ADAPTER', 'RUNTIME_IMAGES', 'DEMO_ADAPTER', 'DEMO_IMAGES', 'DEMO_BUILD', 'NOA_K8S_PROFILE')}
    selected_values.update(input_values or {})
    write_private(inputs / 'application.env', content + encode_env(selected_values), replace=False)
    write_private(inputs / 'platform.env', encode_env(platform_values), replace=False)
    write_private(path, yaml.safe_dump(value, sort_keys=False), replace=False)
    missing = [key for key in ('AI_GATEWAY_BASE_URL', 'AI_GATEWAY_API_KEY', 'NOA_LLM_MODEL') if not native.get(key)]
    return {'config': str(path), 'profile': profile, 'adapter': adapter, 'infra': infra,
            'missing_inputs': missing, 'next': 'Run ioc-scaling --config ' + shlex.quote(str(path)) + ' up.' if not missing else
            'Supply ' + ', '.join(missing) + ' in the application env file or rerun the interactive assistant for a new configuration.'}


class ProfileSetup:
    def __init__(self, config, *, progress=None):
        self.config = config if isinstance(config, Config) else Config.load(config)
        self.progress = progress
        self.app = self.config.data['application']
        if self.app.get('profile') != 'noa':
            raise SetupError('unsupported application profile')
        self.source = source_root(self.config.resolve(self.app['source']))
        self.demo = native_demo(self.source, self.config.data['infra'])

    def plan(self, action='up'):
        data = self.config.data
        phases = []
        if action == 'up':
            phases = ['inputs', 'images']
            if data['infra'] == 'kubernetes':
                phases += ['cluster', 'network-policy', 'istio' if data['adapter'] == 'envoy' else 'native-hosts']
            if data['platform']['mode'] == 'managed':
                phases.append('platform')
            if self.app.get('platform_only'):
                return {'action': action, 'name': data['name'], 'profile': 'noa', 'adapter': data['adapter'], 'infra': data['infra'], 'steps': [{'phase': phase, 'component': 'noa'} for phase in phases]}
            if data['mas']['mode'] == 'register':
                phases.append('register')
            if data['ce']['mode'] == 'demo':
                phases += ['ce', 'associate-ce']
            phases += ['prepare', 'activate', 'readiness']
        elif action in ('down', 'build', 'verify', 'config', 'images', 'status', 'logs', 'port-forward', 'platform-up', 'platform-stop', 'ce-up'):
            phases = [action]
        else:
            raise SetupError('action is not supported by the NOA profile: ' + action, 'arguments')
        return {'action': action, 'name': data['name'], 'profile': 'noa', 'adapter': data['adapter'], 'infra': data['infra'],
                'source': str(self.source), 'images': self.app['images'], 'build': self.app['build'],
                'steps': [{'phase': phase, 'component': 'noa'} for phase in phases]}

    def doctor(self):
        checks = []
        tools = ['docker', 'bash']
        if self.config.data['infra'] == 'kubernetes':
            tools += ['helm', 'kubectl', 'minikube', 'crane']
        for tool in tools:
            checks.append({'name': tool, 'ok': shutil.which(tool) is not None})
        for file in ('env_file', 'platform_env'):
            checks.append({'name': file, 'ok': self.config.resolve(self.app[file]).is_file()})
        env_path = self.config.resolve(self.app['env_file'])
        values = literal_env(env_path) if env_path.is_file() else {}
        if self.app.get('owner_file'):
            values.update(literal_env(self.config.resolve(self.app['owner_file'])))
        for key in ('AI_GATEWAY_BASE_URL', 'AI_GATEWAY_API_KEY', 'NOA_LLM_MODEL'):
            checks.append({'name': key, 'ok': bool(values.get(key))})
        if self.config.data['mas']['mode'] == 'existing':
            checks.append({'name': 'canonical_identity', 'ok': self.config.identity_path.is_file()})
        try:
            verify()
            checks.append({'name': 'bundled_resources', 'ok': True})
        except (SetupError, OSError):
            checks.append({'name': 'bundled_resources', 'ok': False})
        return {'ready': all(item['ok'] for item in checks), 'profile': 'noa', 'mode': 'offline', 'checks': checks}

    def run(self, action, *, dry_run=False, **options):
        if action == 'plan' or dry_run:
            return self.plan(options.get('plan_action', 'up') if action == 'plan' else action)
        if action == 'doctor':
            return self.doctor()
        self.plan(action)
        verify()
        if action in ('up', 'build'):
            missing = [item['name'] for item in self.doctor()['checks'] if not item['ok']]
            if missing:
                raise SetupError('setup prerequisites missing: ' + ', '.join(missing), 'prerequisites')
        if action == 'up' and self.config.data['mas']['mode'] == 'existing':
            self._validate_identity()
        from .profile_runtime import run_profile
        readonly = action in ('config', 'images', 'status', 'logs')
        if readonly:
            with tempfile.TemporaryDirectory(prefix='ioc-setup-read-') as directory:
                return run_profile(self, action, Path(directory), **options)
        # Lock the actual native scope across independently named configurations.
        with locked(self.demo / '.local/setup-lock'):
            self._ownership(action)
            return run_profile(self, action, self.config.state / 'profile', **options)

    def _validate_identity(self):
        from .identity import validate_identity
        data = dict(self.config.data)
        data['proxy'] = dict(data['proxy'], project='ioc-scale-cf-deployment')
        identity = validate_identity(Config(self.config.path, data), document(self.config.identity_path))
        prefix = 'compose:ioc-scale-cf-deployment/service:' if data['infra'] == 'docker-compose' else 'kubernetes:ioc-noa-demo/Deployment:'
        required = {prefix + name: 'mcp_server' if name == 'noa-mcp' else 'agent' for name in
                    ('noa', 'noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp')}
        if data['infra'] == 'kubernetes':
            import importlib.util
            spec = importlib.util.spec_from_file_location('ioc_noa_names', ASSETS / 'noa/demos/mini-kube/noa/runtime/names.py')
            names = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(names)
            env = literal_env(self.config.resolve(self.app['env_file']))
            required = {prefix + names.deployment(ref[len(prefix):], env): kind for ref, kind in required.items()}
        if {row['workload_ref']: row['kind'] for row in identity['workloads']} != required:
            raise SetupError('NOA requires complete canonical identities for all six native workloads')
        if [row['setting'] for row in identity.get('external_destinations', [])] != ['AI_GATEWAY_BASE_URL']:
            raise SetupError('NOA requires the registered model provider identity')

    def _ownership(self, action):
        data = self.config.data
        path = self.config.state / 'profile-installation.json'
        expected = {'profile': 'noa', 'source': str(self.source), 'infra': data['infra'],
                    'context': data['kubernetes']['context'] if data['infra'] == 'kubernetes' else None,
                    'platform': data['platform']['mode'], 'ce': data['ce']['mode'],
                    'owner_file': self.app.get('owner_file'), 'platform_source': self.app.get('platform_source')}
        if path.exists():
            if document(path) != expected:
                raise SetupError('profile scope differs from its saved installation; restore the original configuration')
        elif action in ('down', 'platform-stop'):
            raise SetupError('no owned installation receipt; run up before retirement')
        else:
            save(path, expected)
