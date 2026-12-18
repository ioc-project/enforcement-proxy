# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Versioned installation configuration; every path is relative to this file."""
from dataclasses import dataclass
from pathlib import Path
import re
from urllib.parse import urlsplit

import yaml

from .errors import SetupError
from .state import write_private

ADAPTERS = ('envoy', 'openshell')
INFRASTRUCTURES = ('docker-compose', 'kubernetes')


class Loader(yaml.SafeLoader):
    pass


def _mapping(loader, node):
    result = {}
    for key, value in node.value:
        name = loader.construct_object(key)
        if not isinstance(name, str) or name in result:
            raise SetupError('mapping keys must be unique strings')
        result[name] = loader.construct_object(value)
    return result


Loader.add_constructor(yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, _mapping)


def document(path):
    try:
        value = yaml.load(Path(path).read_text(), Loader=Loader)
    except (OSError, yaml.YAMLError):
        raise SetupError('configuration file is missing or invalid YAML/JSON') from None
    if not isinstance(value, dict):
        raise SetupError('configuration must be a mapping')
    return value


def text(value, field):
    if not isinstance(value, str) or not value.strip() or value != value.strip() or '\x00' in value or '\n' in value:
        raise SetupError(field + ' must be a nonempty string without surrounding whitespace')
    return value


@dataclass(frozen=True)
class Config:
    path: Path
    data: dict
    inline_members: dict | None = None
    inline_environment: dict | None = None
    staged_registration: dict | None = None
    launcher: str | None = None

    @property
    def proxy_timeout(self):
        return self.data['proxy'].get('timeout', default_proxy_timeout(self.data['adapter'], self.data['infra']))

    @property
    def shared_agents(self):
        """Declared logical keys per shared service, including before registration."""
        if self.inline_members is None:
            return {}
        if self.data['mas']['mode'] == 'existing':
            return {w['workload_ref']: sorted(w['agent_ids']) for w in self.inline_members['workloads']
                    if 'agent_ids' in w}
        groups = {}
        for agent in self.inline_members['agents']:
            groups.setdefault(agent['workload_ref'], []).append(agent['key'])
        return {ref: sorted(keys) for ref, keys in groups.items() if len(keys) > 1}

    def identity_document(self):
        if self.inline_members is not None and self.data['mas']['mode'] == 'existing':
            return self.inline_members
        return document(self.identity_path)

    @classmethod
    def load(cls, path):
        value = document(path)
        if type(value.get('version')) is int and value['version'] == 2:
            from .onboarding import onboarding
            return onboarding(Path(path).absolute(), value)
        config = cls(Path(path).absolute(), value)
        config.validate()
        return config

    @property
    def root(self):
        return self.path.parent

    def resolve(self, value):
        value = Path(text(value, 'file path')).expanduser()
        return (self.root / value).resolve() if not value.is_absolute() else value.resolve()

    def _check_legacy_state(self):
        if 'state_directory' in self.data:
            return
        previous = self.root / '.ioc-scaling' / self.data['name']
        if previous.exists() or previous.is_symlink():
            raise SetupError('Previous CLI state exists for this installation. Set state_directory explicitly '
                             'after verifying ownership before retrying.', 'legacy_cli_state')

    @property
    def state(self):
        self._check_legacy_state()
        return self.resolve(self.data.get('state_directory', '.ioc-proxy-cli/' + self.data['name']))

    @property
    def identity_path(self):
        if self.inline_members is not None and self.data['mas']['mode'] == 'existing':
            return self.state / 'inline-identities.yaml'
        return self.resolve(self.data['mas'].get('identity_file', str(self.state / 'identities.yaml')))

    def _validate_services(self):
        platform, ce = self.data.get('platform'), self.data.get('ce')
        if not isinstance(platform, dict) or platform.get('mode') != 'external' or platform.get('bind_workspace'):
            raise SetupError('Use external CF with an already bound workspace. Retire managed installations with the original CLI.')
        if not isinstance(ce, dict) or ce.get('mode') not in ('none', 'existing'):
            raise SetupError('Use an existing CE or omit CE association. Retire managed installations with the original CLI.')
        if any(key in section for section in (platform, ce) for key in
               ('compose_files', 'chart', 'manifests', 'patches', 'workloads', 'stages', 'readiness_via_compose')):
            raise SetupError('Provision CF and CE separately before configuring enforcement')

    def validate(self):
        value = self.data
        if set(value) - {'schema_version', 'name', 'adapter', 'infra', 'state_directory', 'platform', 'mas', 'ce', 'proxy', 'kubernetes'}:
            raise SetupError('unknown installation configuration field')
        if type(value.get('schema_version')) is not int or value['schema_version'] != 1:
            raise SetupError('schema_version must be 1')
        local_python = self.inline_members is not None and value.get('infra') == 'python' and value.get('adapter') == 'envoy'
        if not local_python and (value.get('adapter') not in ADAPTERS or value.get('infra') not in INFRASTRUCTURES):
            raise SetupError('select adapter envoy|openshell and infra docker-compose|kubernetes')
        if not re.fullmatch(r'[a-z][a-z0-9-]{0,39}', value.get('name', '')):
            raise SetupError('name must contain 1–40 lowercase letters, digits or hyphens and start with a letter')
        if self.launcher is not None:
            from .application import validate
            return validate(self)
        self._check_legacy_state()
        self._validate_services()
        modes = ('existing', 'register', 'resolve') if local_python else ('existing', 'register')
        if not isinstance(value.get('mas'), dict) or value['mas'].get('mode') not in modes:
            raise SetupError('mas.mode must be one of ' + '|'.join(modes))
        if not isinstance(value.get('proxy'), dict):
            raise SetupError('proxy configuration is required')
        if 'application_files' in value['proxy']:
            files = value['proxy']['application_files']
            if not isinstance(files, list) or not files or any(not isinstance(p, str) or not p.strip() for p in files):
                raise SetupError('proxy.application_files must be a nonempty array of rendered native input paths')
        if 'check_compatibility' in value['proxy'] and type(value['proxy']['check_compatibility']) is not bool:
            raise SetupError('proxy.check_compatibility must be a boolean')
        if 'server_side' in value['proxy']:
            if type(value['proxy']['server_side']) is not bool or value['infra'] != 'kubernetes':
                raise SetupError('proxy.server_side requires a boolean in Kubernetes installations')
        for key in ('management_url', 'cfn_url', 'oxp_url'):
            raw = value['platform'].get(key)
            if raw:
                url = urlsplit(text(raw, 'platform.' + key))
                if url.scheme not in ('http', 'https') or not url.hostname or url.username or url.password or url.query or url.fragment:
                    raise SetupError('platform endpoints must be HTTP(S) URLs without credentials, query or fragment')
        if value['infra'] == 'kubernetes':
            kube = value.get('kubernetes', {})
            if not isinstance(kube, dict):
                raise SetupError('kubernetes must be a mapping')
            if kube.get('provider', 'existing') not in ('existing', 'minikube'):
                raise SetupError('kubernetes.provider must be existing|minikube')
            if 'identity_source' in kube:
                source = text(kube['identity_source'], 'kubernetes.identity_source')
                if len(source) > 253 or not re.fullmatch(r'[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?', source):
                    raise SetupError('kubernetes.identity_source must be a Kubernetes resource name')
        for component, default in (('proxy', 180), ('platform', 900)):
            timeout = value[component].get('timeout', default)
            if type(timeout) is not int or timeout <= 0:
                raise SetupError(component + '.timeout must be a positive integer')


def default_proxy_timeout(adapter, infra):
    if infra != 'kubernetes':
        return 180
    # Allow for projected volumes on Envoy and sequential sandbox startup on OpenShell.
    return 600 if adapter == 'openshell' else 300


def initialize(path, adapter, infra, name='scaling', *, platform='external', mas='existing', ce='none',
               cluster_provider='existing', context='', env_file=None,
               identity_file=None, registration_file=None, compose_files=None, project=None,
               values_file=None, images='pull', discover=False, confirm=None, cf_address=None,
               compose_dir=None, select_files=None, manifest_dir=None, manifest_files=None,
               namespace=None, agent_deployments=None, select_namespace=None):
    """Configure one installation from owner inputs and bundled runtime resources."""
    path = Path(path).absolute()
    if path.exists() or path.is_symlink():
        raise SetupError('configuration already exists; it was not changed')
    def supplied_file(value):
        if not value:
            return None
        selected = Path(value).expanduser().resolve()
        if not selected.is_file():
            raise SetupError('a supplied input file does not exist')
        return str(selected)
    env_file, identity_file, registration_file, values_file = (
        supplied_file(value) for value in (env_file, identity_file, registration_file, values_file))
    if manifest_dir is not None or manifest_files or namespace is not None or agent_deployments:
        if infra != 'kubernetes' or not discover:
            raise SetupError('manifest inputs require Kubernetes discovery', 'arguments')
    if discover and infra == 'docker-compose' and not compose_files:
        from .discovery import default_files
        compose_files = default_files(adapter, compose_dir, select_files)
    compose_files = [supplied_file(value) for value in compose_files] if compose_files else None
    if identity_file and mas == 'register':
        raise SetupError('existing identities cannot be combined with new registration')
    if images not in ('local', 'pull'):
        raise SetupError('select images pull|local')
    inputs = path.stem + '.inputs'
    value = {
        'schema_version': 1, 'name': name, 'adapter': adapter, 'infra': infra,
        'platform': {'mode': platform, 'management_url': 'http://localhost:9000',
                     'cf_address': '', 'cfn_id': '', 'cfn_name': name + '-cfn'},
        'mas': {'mode': mas, 'identity_file': identity_file or inputs + '/identities.yaml',
                'registration_file': registration_file or inputs + '/registration.yaml'},
        'ce': {'mode': ce, 'ce_id': '', 'address': '', 'type': 'CASA', 'readiness_url': ''},
        'proxy': {'check_compatibility': True,
                  'env_file': env_file or inputs + '/runtime.env', 'images': images,
                  'timeout': default_proxy_timeout(adapter, infra),
                  'compose_files': compose_files or ['compose.yaml'], 'project': project or name,
                  'values_file': values_file or inputs + '/proxy-values.yaml'},
        'kubernetes': {'provider': cluster_provider, 'context': context, 'namespace': name,
                       'operator_namespace': name + '-system', 'release': name + '-proxy'},
    }
    if cf_address is not None:
        address = re.fullmatch(r'(?:[a-zA-Z0-9_.-]+|\[[0-9a-fA-F:]+\]):([0-9]{1,5})', cf_address)
        if platform != 'external' or not address or not 0 < int(address[1]) <= 65535:
            raise SetupError('--cf-address requires an external platform and a host:port', 'arguments')
        value['platform']['cf_address'] = cf_address
    config = Config(path, value)
    config.validate()
    folder = path.parent / inputs
    if folder.exists() or folder.is_symlink():
        raise SetupError('starter inputs directory already exists; it was not changed')
    result = {'config': str(path), 'adapter': adapter, 'infra': infra,
              'next': 'Review inputs, run doctor, compatibility and plan, then up.'}
    registration = None
    if discover:
        if mas != 'register' or registration_file or identity_file:
            raise SetupError('discovery requires a new registration')
        proxy = value['proxy']
        if not cf_address and platform == 'external':
            result['missing_inputs'] = ['platform.cf_address']
        if infra == 'kubernetes':
            from .manifest_discovery import discover as discover_manifests, manifest_paths
            if compose_files or compose_dir is not None or project or env_file:
                raise SetupError('Use only rendered manifests for Kubernetes discovery', 'arguments')
            for field in ('project', 'compose_files', 'env_file'):
                proxy.pop(field)
            proxy['application_files'] = manifest_paths(manifest_files, manifest_dir)
            config.validate()
            registration, preview = discover_manifests(config, namespace, agent_deployments or (), select_namespace)
            if not context:
                result.setdefault('missing_inputs', []).append('kubernetes.context')
            if not values_file:
                result.setdefault('missing_inputs', []).append('proxy.values_file')
        else:
            from .discovery import discover as discover_compose
            if values_file:
                raise SetupError('Compose discovery does not use Kubernetes values')
            proxy.pop('values_file')
            value.pop('kubernetes')
            # Compose selects the project unless the owner explicitly pins it.
            proxy['project'] = project
            proxy['env_file'] = env_file
            registration, preview = discover_compose(config)
            proxy['env_file'] = env_file or inputs + '/runtime.env'
        if confirm:
            confirm(preview)
        result['discovery'] = preview
    from .resources import PROXY
    # Do not override discovered application interpolation with example values.
    runtime = ('# Optional proxy runtime overrides. Keep credentials private.\n' if discover else
               (PROXY / 'deployments/compose/enforcement-proxy-runtime/integration.env.sample').read_text())
    folder.mkdir(parents=True, mode=0o700)
    if not env_file and 'env_file' in value['proxy']:
        write_private(folder / 'runtime.env', runtime, replace=False)
    ref = 'compose:' + (project or name) + '/service:planner' if infra == 'docker-compose' else 'kubernetes:' + name + '/Deployment:planner'
    if mas == 'existing' and not identity_file:
        identity = {'workspace': 'default', 'mas_id': '', 'workloads': [{'workload_ref': ref, 'kind': 'agent', 'agent_id': ''}]}
        write_private(folder / 'identities.yaml', yaml.safe_dump(identity, sort_keys=False), replace=False)
    if not registration_file:
        registration = registration or {'name': name, 'description': '', 'agents': [{'key': 'planner', 'name': 'Planner', 'workload_ref': ref}], 'mcp_servers': [], 'providers': []}
        write_private(folder / 'registration.yaml', yaml.safe_dump(registration, sort_keys=False), replace=False)
    if not values_file and 'values_file' in value['proxy']:
        values = {'operator': {'runtime': {}}}
        instructions = '# Fill qualified image, CF and release inputs. See the README.\n'
        if adapter == 'openshell' and infra == 'kubernetes':
            instructions += '# Enable qualification flags only after verifying CNI enforcement and installing Agent Sandbox.\n'
            values['openshell'] = {'enabled': True, 'cniQualified': False, 'agentSandboxInstalled': False}
            values['operator']['runtime'].update(OPENSHELL_CLIENT_IMAGE='', OPENSHELL_MIDDLEWARE_IMAGE='')
        write_private(folder / 'proxy-values.yaml', instructions + yaml.safe_dump(values, sort_keys=False), replace=False)
    write_private(path, yaml.safe_dump(value, sort_keys=False), replace=False)
    return result
