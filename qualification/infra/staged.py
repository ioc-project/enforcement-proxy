# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native v2 onboarding for applications with owner-managed activation barriers."""
from dataclasses import replace

from ioc_proxy_cli.config import text
from .config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.onboarding import fields, membership
from ioc_proxy_cli.management import validate_registration


def staged(path, source):
    fields(source, {'version', 'name', 'runtime', 'fabric', 'mas', 'proxy', 'platform', 'ce',
                    'agents', 'mcp_servers', 'providers'}, 'staged onboarding')
    runtime = source['runtime']
    infra = runtime.get('type')
    kube = infra == 'kubernetes'
    if infra not in ('kubernetes', 'docker-compose'):
        raise SetupError('staged activation requires Docker Compose or Kubernetes')
    keys = {'context', 'namespace', 'operator_namespace', 'release', 'identity_source'} if kube else {'project', 'files'}
    fields(runtime, keys | {'type', 'lifecycle'}, 'runtime')
    for key in keys - {'files'}:
        text(runtime.get(key), 'runtime.' + key)
    proxy = source.get('proxy', {})
    proxy_fields = ({'values_file', 'application_files', 'server_side', 'identity_file'} if kube else
                    {'native_environment_file', 'native_state_directory', 'images'})
    fields(proxy, proxy_fields | {'adapter', 'timeout'}, 'proxy')
    native_input = 'values_file' if kube else 'native_environment_file'
    if set(proxy) - {'adapter'}:
        text(proxy.get(native_input), 'proxy.' + native_input)
    if 'files' in runtime:
        files = runtime['files']
        if not isinstance(files, list) or not files:
            raise SetupError('native Compose requires runtime.files')
        for item in files:
            text(item, 'runtime.files entry')
    fabric = fields(source.get('fabric', {}), {'management_url', 'management_origin', 'cfn_name',
                                               'enforcement_address'}, 'fabric')
    platform_keys = ({'chart', 'namespace', 'release', 'values_files', 'mutable_values', 'server_side'}
                     if kube else {'compose_files', 'project_directory', 'env_files', 'services',
                                   'stages', 'restart_services', 'oxp_url'})
    platform = fields(source.get('platform', {}), platform_keys | {'timeout'}, 'platform')
    ce_keys = ({'namespace', 'release', 'workloads', 'patches', 'readiness_url'} if kube else
               {'service', 'readiness_via_compose', 'compose_files', 'project_directory', 'env_files', 'profiles'})
    ce = fields(source.get('ce', {}), ce_keys | {'address', 'type'}, 'ce')
    mas = fields(source.get('mas', {}), {'identity_file', 'mode', 'name', 'description'}, 'mas')
    if mas.get('mode', 'existing') not in ('existing', 'register'):
        raise SetupError('staged onboarding requires existing or register')
    name = text(source.get('name'), 'name')
    base = dict(schema_version=1, name=name, infra=infra, adapter=proxy.get('adapter', 'envoy'),
                mas={'mode': 'existing'}, platform={'mode': 'external'}, ce={'mode': 'none'}, proxy={})
    if kube:
        base['kubernetes'] = dict(provider='existing', **{key: runtime[key] for key in keys})
    else:
        base['proxy']['project'] = runtime['project']
    if 'identity_file' in mas:
        base['mas']['identity_file'] = text(mas['identity_file'], 'mas.identity_file')

    # Preserve the original receipt and locking boundaries. Forwarded ports, mutable
    # Helm values and the operator's projected identity have different lifetimes.
    def scope(folder, **changes):
        data = dict(base, state_directory=str(path.parent / folder), **changes)
        config = Config(path, data)
        config.validate()
        return config

    scopes = {}
    if platform and (kube or 'management_url' not in fabric):
        scopes['platform'] = scope('platform-state' if kube else 'management',
                                   platform=dict(platform, mode='managed') if kube else
                                   dict(platform, mode='managed', **{k: v for k, v in fabric.items()
                                                                     if k != 'enforcement_address'}))
    if kube and {'namespace', 'release', 'workloads', 'patches'} & ce.keys():
        for key in ('namespace', 'release'):
            text(ce.get(key), 'ce.' + key)
        if not ce.get('workloads') or not ce.get('patches'):
            raise SetupError('staged Kubernetes CE requires workloads and patches')
        scopes['ce'] = scope('ce-state', ce=dict(mode='custom', **{k: ce[k] for k in
                              ('workloads', 'namespace', 'release', 'patches')}))
    if 'management_url' in fabric:
        connection = {k: v for k, v in fabric.items() if k != 'enforcement_address'}
        service = (dict(mode='existing', **{k: v for k, v in ce.items()
                                          if k in ('address', 'type', 'readiness_url')}) if kube
                   else dict(ce, mode='custom') if ce else {'mode': 'none'})
        managed = dict(platform, mode='managed') if not kube and platform else {'mode': 'external'}
        scopes['management'] = scope('management-state' if kube else 'management',
                                     platform=dict(managed, **connection), ce=service,
                                     proxy=dict(base['proxy'], timeout=120 if kube else platform.get('timeout', 180)))
        if not kube:
            # Docker owns one joint platform/CE/registration receipt.
            if platform:
                scopes['platform'] = scopes['management']
            if ce:
                scopes['ce'] = scopes['management']
    if mas.get('mode') == 'register':
        if 'management' not in scopes or 'identity_file' not in mas:
            raise SetupError('registration needs fabric.management_url and mas.identity_file')
        manifest = membership(source, runtime.get('project'), True, openshell=base['adapter'] == 'openshell')
        manifest['name'] = text(mas.get('name', name), 'mas.name')
        if 'description' in mas:
            manifest['description'] = text(mas['description'], 'mas.description')
        for group in ('providers', 'mcp_servers'):
            if group in source:
                manifest.setdefault(group, [])
        config = scopes['management']
        validate_registration(config, manifest)
        scopes['register'] = replace(config, data=dict(config.data, mas=dict(base['mas'], mode='register')),
                                     staged_registration=manifest)
    elif any(k in source for k in ('agents', 'mcp_servers', 'providers')):
        raise SetupError('staged registration members require mas.mode=register')
    if native_input in proxy:
        options = dict(proxy)
        options.pop('adapter', None)
        identity = dict(base['mas'])
        if kube:
            if 'identity_file' in options:
                identity['identity_file'] = text(options.pop('identity_file'), 'proxy.identity_file')
        else:
            files = runtime.get('files')
            if not files:
                raise SetupError('native Compose requires runtime.files')
            options.update(project=runtime['project'], compose_files=files, check_compatibility=True,
                           env_file=options['native_environment_file'])
        if 'identity_file' not in identity:
            raise SetupError('native enrollment requires an identity file')
        scopes['proxy'] = scope('state', proxy=options, mas=identity,
                                platform=dict(mode='external', cf_address=fabric.get('enforcement_address', '')))
    if not scopes:
        raise SetupError('no native lifecycle inputs configured')
    primary = scopes.get('proxy') or scopes.get('register') or scopes.get('management') or next(iter(scopes.values()))
    return replace(primary, stages=scopes)


def select(config, action):
    if action == 'up':
        raise SetupError('this installation requires staged activation by its application launcher')
    if action in ('apply-platform', 'platform-up', 'platform-stop', 'platform-restart'):
        key = 'platform'
    elif action == 'ce-up':
        key = 'ce'
    elif action == 'register':
        key = 'register'
    elif action in ('bind-workspace', 'associate-ce', 'request'):
        key = 'management'
    elif action in ('proxy-up', 'proxy-down', 'enroll', 'retire', 'down', 'compatibility'):
        key = 'proxy'
    else:
        return replace(config, stages=None)
    if key not in config.stages:
        raise SetupError('missing staged onboarding inputs for ' + action)
    return config.stages[key]
