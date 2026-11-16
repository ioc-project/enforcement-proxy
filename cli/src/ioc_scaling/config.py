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

ADAPTERS = ('envoy', 'shadi', 'openshell')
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

    @classmethod
    def load(cls, path):
        config = cls(Path(path).absolute(), document(path))
        config.validate()
        return config

    @property
    def root(self):
        return self.path.parent

    def resolve(self, value):
        value = Path(text(value, 'file path')).expanduser()
        return (self.root / value).resolve() if not value.is_absolute() else value.resolve()

    @property
    def state(self):
        return self.resolve(self.data.get('state_directory', '.ioc-scaling/' + self.data['name']))

    @property
    def identity_path(self):
        return self.resolve(self.data['mas'].get('identity_file', str(self.state / 'identities.yaml')))

    def validate(self):
        value = self.data
        if set(value) - {'schema_version', 'name', 'adapter', 'infra', 'state_directory', 'platform', 'mas', 'ce', 'proxy', 'kubernetes', 'application'}:
            raise SetupError('unknown installation configuration field')
        if type(value.get('schema_version')) is not int or value['schema_version'] != 1:
            raise SetupError('schema_version must be 1')
        if value.get('adapter') not in ADAPTERS or value.get('infra') not in INFRASTRUCTURES:
            raise SetupError('select adapter envoy|shadi|openshell and infra docker-compose|kubernetes')
        if value['adapter'] == 'openshell' and value['infra'] != 'docker-compose':
            raise SetupError('OpenShell supports Docker Compose only')
        if not re.fullmatch(r'[a-z][a-z0-9-]{0,39}', value.get('name', '')):
            raise SetupError('name must contain 1–40 lowercase letters, digits or hyphens and start with a letter')
        for section, allowed in (
            ('platform', ('external', 'managed')), ('mas', ('existing', 'register')),
            ('ce', ('none', 'existing', 'demo', 'custom')),
        ):
            options = value.get(section)
            if not isinstance(options, dict) or options.get('mode') not in allowed:
                raise SetupError(section + '.mode must be one of ' + '|'.join(allowed))
        if not isinstance(value.get('proxy'), dict):
            raise SetupError('proxy configuration is required')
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
        if 'application' in value:
            app = value['application']
            if not isinstance(app, dict) or app.get('profile') != 'noa':
                raise SetupError('application.profile must select a supported integration')
            if value['adapter'] == 'openshell' and value['mas']['mode'] == 'existing':
                raise SetupError('NOA OpenShell requires native registration; external identity attachment is not supported')
            for field in ('source', 'env_file', 'platform_env'):
                text(app.get(field), 'application.' + field)
            if app.get('images') not in ('local', 'pull') or type(app.get('build')) is not bool:
                raise SetupError('application requires images local|pull and a boolean build setting')
            if value['ce']['mode'] not in ('none', 'demo'):
                raise SetupError('NOA supports its Demo CE or external CE management')
            if value['infra'] == 'kubernetes' and value.get('kubernetes', {}).get('provider') != 'minikube':
                raise SetupError('the NOA Kubernetes profile requires Minikube; generic supports existing clusters')
        timeout = value['proxy'].get('timeout', 180)
        if type(timeout) is not int or timeout <= 0:
            raise SetupError('proxy.timeout must be a positive integer')


def initialize(path, adapter, infra, name='scaling', *, platform='external', mas='existing', ce='none', cluster_provider='existing', context=''):
    path = Path(path).absolute()
    if path.exists() or path.is_symlink():
        raise SetupError('configuration already exists; it was not changed')
    inputs = path.stem + '.inputs'
    value = {
        'schema_version': 1, 'name': name, 'adapter': adapter, 'infra': infra,
        'platform': {'mode': platform, 'management_url': 'http://localhost:9000',
                     'cfn_url': 'http://localhost:9002', 'cf_address': 'ioc-scale-cfn-svc:9003' if platform == 'managed' else '',
                     'oxp_url': 'http://localhost:8081', 'cfn_id': '', 'cfn_name': name + '-cfn',
                     'bind_workspace': platform == 'managed', 'env_file': inputs + '/platform.env'},
        'mas': {'mode': mas, 'identity_file': inputs + '/identities.yaml',
                'registration_file': inputs + '/registration.yaml'},
        'ce': {'mode': ce, 'policy_file': inputs + '/ce-policy.json', 'ce_id': '',
               'image': '', 'address': '', 'health_url': '', 'type': 'CASA',
               'http_port': 18000, 'readiness_url': 'http://127.0.0.1:18000/readyz' if ce == 'demo' and infra == 'docker-compose' else ''},
        'proxy': {'env_file': inputs + '/runtime.env', 'images': 'pull', 'timeout': 180,
                  'compose_files': ['compose.yaml'], 'project': name, 'values_file': inputs + '/proxy-values.yaml'},
        'kubernetes': {'provider': cluster_provider, 'context': context, 'namespace': name,
                       'operator_namespace': name + '-system', 'release': name + '-proxy'},
    }
    Config(path, value).validate()
    folder = path.parent / inputs
    if folder.exists():
        raise SetupError('starter inputs directory already exists; it was not changed')
    from .resources import ASSETS, PROXY
    folder.mkdir(parents=True, mode=0o700)
    runtime = (PROXY / 'deployments/compose/enforcement-proxy-runtime/integration.env.sample').read_text()
    write_private(folder / 'runtime.env', runtime, replace=False)
    write_private(folder / 'platform.env', (ASSETS / 'platform/.env.example').read_text(), replace=False)
    ref = 'compose:' + name + '/service:planner' if infra == 'docker-compose' else 'kubernetes:' + name + '/Deployment:planner'
    if mas == 'existing':
        identity = {'workspace': 'default', 'mas_id': '', 'workloads': [{'workload_ref': ref, 'kind': 'agent', 'agent_id': ''}]}
        write_private(folder / 'identities.yaml', yaml.safe_dump(identity, sort_keys=False), replace=False)
    registration = {'name': name, 'description': '', 'agents': [{'key': 'planner', 'name': 'Planner', 'workload_ref': ref}], 'mcp_servers': [], 'providers': []}
    write_private(folder / 'registration.yaml', yaml.safe_dump(registration, sort_keys=False), replace=False)
    write_private(folder / 'ce-policy.json', '{"rules": [], "content_rules": []}\n', replace=False)
    write_private(folder / 'proxy-values.yaml', '# Fill qualified image, CF, journal and release inputs. See the README.\nruntime:\n  enabled: false\n', replace=False)
    write_private(path, yaml.safe_dump(value, sort_keys=False), replace=False)
    return {'config': str(path), 'adapter': adapter, 'infra': infra,
            'next': 'Fill configuration and run doctor, then plan before up.'}
