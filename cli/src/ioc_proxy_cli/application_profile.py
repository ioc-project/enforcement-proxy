# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Declarative application profiles use the generic setup engine, without hooks."""
from copy import deepcopy
from pathlib import Path
import shlex
import yaml
from .config import Config, document
from .errors import SetupError
from .state import write_private


def merge(target, patch):
    for key, value in patch.items():
        if isinstance(value, dict) and isinstance(target.get(key), dict):
            merge(target[key], value)
        else:
            target[key] = deepcopy(value)
    return target


def initialize_application(path, *, profile, adapter, infra, name=None, platform=None, mas=None,
                           ce=None, context=None, cluster_provider=None, **options):
    source = Path(profile).expanduser().resolve()
    spec = document(source)
    if spec.get('schema_version') != 1 or set(spec) - {'schema_version', 'name', 'defaults', 'deployments', 'adapters'}:
        raise SetupError('application profile requires schema_version 1 and native deployment selections')
    if infra not in spec.get('deployments', {}):
        raise SetupError('the application profile does not provide the selected infrastructure')
    if any(options.get(key) for key in ('env_file', 'platform_env', 'identity_file', 'registration_file', 'compose_files', 'values_file', 'project')):
        raise SetupError('native application profiles define their own input paths')
    value = {'schema_version': 1, 'name': name or spec.get('name'), 'adapter': adapter, 'infra': infra,
             'platform': {'mode': 'external'}, 'mas': {'mode': 'existing'}, 'ce': {'mode': 'none'},
             'proxy': {'timeout': 180, 'images': 'pull', 'check_compatibility': True}, 'kubernetes': {}}
    for patch in (spec.get('defaults', {}), spec['deployments'][infra], spec.get('adapters', {}).get(adapter, {})):
        if not isinstance(patch, dict) or set(patch) - {'platform', 'mas', 'ce', 'proxy', 'kubernetes'}:
            raise SetupError('application selections may only configure platform, mas, ce, proxy and kubernetes')
        merge(value, patch)
    if options.get('images'):
        value['proxy']['images'] = options['images']
    for section, mode in (('platform', platform), ('mas', mas), ('ce', ce)):
        if mode:
            value[section]['mode'] = mode
    if context:
        value['kubernetes']['context'] = context
    if cluster_provider:
        value['kubernetes']['provider'] = cluster_provider
    for section in ('platform', 'mas', 'ce', 'proxy'):
        for key in ('env_file', 'values_file', 'identity_file', 'registration_file', 'policy_file', 'chart',
                    'project_directory'):
            if value[section].get(key):
                value[section][key] = str((source.parent / value[section][key]).resolve())
        for key in ('compose_files', 'values_files', 'manifests', 'application_files', 'env_files'):
            if key in value[section]:
                value[section][key] = [str((source.parent / item).resolve()) for item in value[section][key]]
    path = Path(path).absolute()
    config = Config(path, value)
    config.validate()
    # This is a ready native profile, not another scaffold requiring edits.
    from .api import Setup
    Setup(config).plan()
    write_private(path, yaml.safe_dump(value, sort_keys=False), replace=False)
    return {'config': str(path), 'profile': spec.get('name'), 'adapter': adapter, 'infra': infra,
            'next': 'Run ioc-proxy-cli --config ' + shlex.quote(str(path)) + ' up.'}
