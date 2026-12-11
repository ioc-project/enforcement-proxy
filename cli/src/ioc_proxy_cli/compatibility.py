# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Read-only MAS integration checks. Never infer instrumentation or live trust."""
import json
from pathlib import Path
from urllib.parse import urlsplit

import yaml

from .config import Loader, document
from .errors import SetupError
from .identity import validate_identity
from .management import registration_manifest
from . import operations

CONNECTIONS = ('A2A_HTTP_URLS', 'MCP_SERVER_URL', 'AI_GATEWAY_BASE_URL', 'OPENAI_BASE_URL')


def _mapping(value):
    if not isinstance(value, dict):
        raise SetupError('rendered workload fields must be native mappings', 'compatibility_input')
    return value


def _openshell_settings(spec, member, local, check):
    """Mirror statically decidable native Docker sandbox constraints."""
    ref = member['workload_ref']
    allowed = {'image', 'entrypoint', 'command', 'environment', 'healthcheck', 'scale',
               'deploy', 'networks', 'depends_on', 'profiles', 'build', 'pull_policy', 'ports', 'platform'}
    deploy = _mapping(spec.get('deploy') or {})
    networks = _mapping(spec.get('networks') or {})
    unsupported = bool(set(spec) - allowed or set(deploy) - {'replicas'})
    for network in networks.values():
        network = _mapping(network or {})
        unsupported |= bool(set(network) - {'ipv4_address', 'ipv6_address', 'aliases'} or any(network.values()))
    if unsupported:
        check('openshell_runtime_settings', 'blocked', 'OpenShell Docker requires supported native sandbox settings without custom mounts, privileges, namespace sharing or network attachments.', ref)
    scale, replicas = spec.get('scale'), deploy.get('replicas')
    count = replicas if replicas is not None else scale if scale is not None else 1
    if (type(count) is not int or not 1 <= count <= 64 or
            scale is not None and replicas is not None and scale != replicas or
            member['kind'] == 'mcp_server' and count != 1):
        check('openshell_replicas', 'blocked', 'OpenShell requires consistent replica counts in 1..64 and exactly one replica for each MCP server.', ref)
    for name, dependency in _mapping(spec.get('depends_on') or {}).items():
        dependency = _mapping(dependency)
        if (name not in local or dependency.get('condition') != 'service_healthy' or
                dependency.get('restart') or dependency.get('required') is False):
            check('openshell_dependencies', 'blocked', 'OpenShell dependencies must select declared sandboxes with required service_healthy conditions and no restart propagation.', ref)


def _members(config):
    if config.data['mas']['mode'] == 'existing':
        ids = validate_identity(config, document(config.identity_path))
        owner = config.data['proxy'].get('native_environment_file')
        if owner:
            try:
                projection = json.loads(operations.literal_env(config.resolve(owner)).get('RUNTIME_IDENTITY_PROJECTION', '{}'))
                if not isinstance(projection, dict):
                    raise ValueError()
                if projection and (config.data['adapter'] != 'openshell' or
                        set(projection) != {m['workload_ref'] for m in ids['workloads']} or
                        any(not isinstance(v, str) for v in projection.values())):
                    raise ValueError()
                ids = dict(ids, workloads=[dict(m, workload_ref=projection.get(m['workload_ref'], m['workload_ref']))
                    for m in ids['workloads'] if projection.get(m['workload_ref'], m['workload_ref']) != ''])
                validate_identity(config, ids)
            except (ValueError, TypeError):
                raise SetupError('invalid native identity projection', 'compatibility_input') from None
        return ids['workloads'], {p['setting'] for p in ids.get('external_destinations', [])}, []
    manifest = registration_manifest(config)
    members = [dict(workload_ref=m['workload_ref'], kind=kind)
               for group, kind in (('agents', 'agent'), ('mcp_servers', 'mcp_server'))
               for m in manifest.get(group, [])]
    return members, {p['setting'] for p in manifest.get('providers', [])}, manifest.get('mcp_servers', [])


def _documents(config, files):
    result = []
    try:
        for filename in files:
            path = config.resolve(filename)
            if path.stat().st_size > 8 * 1024 * 1024:
                raise SetupError('application input exceeds 8 MiB', 'compatibility_input')
            for value in yaml.load_all(path.read_text(), Loader=Loader):
                if value is None:
                    # Helm can emit empty documents for disabled templates.
                    continue
                if not isinstance(value, dict):
                    raise SetupError('application inputs must contain native mappings', 'compatibility_input')
                items = value.get('items', []) if value.get('kind') == 'List' else [value]
                if not isinstance(items, list) or any(not isinstance(item, dict) for item in items):
                    raise SetupError('application List items must be native mappings', 'compatibility_input')
                result.extend(items)
    except (OSError, yaml.YAMLError):
        raise SetupError('application input is missing or invalid YAML/JSON', 'compatibility_input') from None
    return result


def _compose(config):
    """Compose resolves overlays/interpolation; config does not contact the daemon."""
    proxy = config.data['proxy']
    files = proxy.get('compose_files', [])
    if not files:
        return []
    env = operations.environment()
    owner = proxy.get('native_environment_file') or proxy.get('env_file')
    values = operations.literal_env(config.resolve(owner)) if owner else {}
    invocation = config.root
    if proxy.get('native_environment_file'):
        # Native reenrollment retains its original invocation directory.
        from .native_runtime import _inputs
        expected, _ = _inputs(config, 'proxy-up')
        invocation = Path(expected.get('invocation_directory') or Path.cwd())
        env = {k: v for k, v in env.items() if not k.startswith('COMPOSE_')}
    project_directory = config.resolve(files[0]).parent
    settings = operations.literal_env(invocation / '.env') if (invocation / '.env').is_file() else {}
    selected = values.get('COMPOSE_ENV_FILES', env.get('COMPOSE_ENV_FILES', settings.get('COMPOSE_ENV_FILES', '')))
    if selected:
        entries = selected.split(',')
        if any(not p for p in entries):
            raise SetupError('native Compose env-file paths must not be empty', 'compatibility_input')
        env_files = [Path(p) if Path(p).is_absolute() else invocation / p for p in entries]
    elif 'COMPOSE_ENV_FILES' in values:
        env_files = []
    else:
        env_files = [p for p in dict.fromkeys((project_directory / '.env', invocation / '.env')) if p.is_file()]
    # Native capture exports owner values only. Other env files remain Compose
    # inputs so a caller's shell values keep their native interpolation priority.
    if owner:
        selected_owner = config.resolve(owner)
        env_files = [p for p in env_files if p.resolve() != selected_owner] + [selected_owner]
    env.update({k: v for k, v in values.items() if not k.startswith('DOCKER_') and k not in ('PATH', 'HOME', 'GITHUB_TOKEN')})
    env.pop('GITHUB_TOKEN', None)
    argv = ['docker', 'compose', '--project-name', proxy.get('project', config.data['name']),
            '--project-directory', str(project_directory), '--profile', config.data['adapter']]
    for filename in env_files:
        argv += ['--env-file', str(filename)]
    for filename in files:
        argv += ['-f', str(config.resolve(filename))]
    raw = operations.execute([*argv, 'config', '--no-consistency', '--format', 'json'],
                             environment=env, timeout=30, cwd=invocation)
    try:
        model = json.loads(raw)
    except ValueError:
        raise SetupError('Compose returned an invalid application model', 'compatibility_input') from None
    return [model]


def assess(config, *, input_files=None, render=True):
    """Return blockers, candidate HTTP coverage and obligations still to verify.

    application_files/input_files are rendered Compose JSON or Kubernetes YAML,
    not templates. No images, registry, cluster, CF or CE are queried.
    """
    checks, coverage = [], []

    def check(code, status, message, ref=None):
        item = {'code': code, 'status': status, 'message': message}
        if ref:
            item['workload_ref'] = ref
        checks.append(item)

    members, providers, servers = _members(config)
    for server in servers:
        if server['transport'] != 'streamable-http':
            check('mcp_transport', 'blocked', 'Use an MCP streamable-http server; stdio and other transports are not mediated.', server['workload_ref'])
    files = input_files if input_files is not None else config.data['proxy'].get('application_files', [])
    docs = _documents(config, files) if files else (
        _compose(config) if render and config.data['infra'] == 'docker-compose' else [])
    inspected = bool(files) or bool(docs)
    if not inspected:
        check('application_inputs', 'unknown', 'Supply rendered application_files or --input-file to inspect workloads; Compose can also be rendered by compatibility.')
    workloads = {}
    if config.data['infra'] == 'docker-compose':
        if docs:
            if len(docs) != 1 or not isinstance(docs[0].get('services'), dict):
                raise SetupError('supply one fully rendered Compose model, including overrides', 'compatibility_input')
            project = config.data['proxy'].get('project', config.data['name'])
            if docs[0].get('name', project) != project:
                check('project_mismatch', 'blocked', 'Rendered Compose project differs from the selected installation.')
            for name, service in docs[0]['services'].items():
                workloads['compose:' + project + '/service:' + name] = service
    else:
        namespace = config.data.get('kubernetes', {}).get('namespace')
        for obj in docs:
            if obj.get('kind') not in ('Deployment', 'StatefulSet', 'DaemonSet'):
                continue
            meta = obj.get('metadata', {})
            if not isinstance(meta, dict) or not isinstance(obj.get('spec', {}), dict):
                raise SetupError('application workload metadata and spec must be mappings', 'compatibility_input')
            ref = 'kubernetes:' + str(meta.get('namespace', namespace)) + '/' + obj['kind'] + ':' + str(meta.get('name', ''))
            if ref in workloads:
                raise SetupError('application input contains duplicate workload references', 'compatibility_input')
            template = _mapping(obj.get('spec', {}).get('template', {}))
            workloads[ref] = _mapping(template.get('spec', {}))
    local = {m['workload_ref'].rsplit(':', 1)[-1]: m['kind'] for m in members}
    unresolved = False
    for member in members:
        ref = member['workload_ref']
        if ref not in workloads:
            if inspected:
                check('workload_missing', 'blocked', 'Declared workload is absent from the application inputs.', ref)
            continue
        spec = workloads[ref]
        if not isinstance(spec, dict):
            raise SetupError('application workload must be a mapping', 'compatibility_input')
        if config.data['infra'] == 'docker-compose':
            containers = [spec]
            if config.data['adapter'] == 'openshell':
                _openshell_settings(spec, member, local, check)
            health = spec.get('healthcheck', {})
            if not isinstance(health, dict) or not isinstance(health.get('test', []), list):
                raise SetupError('rendered healthcheck must be a mapping with a test list', 'compatibility_input')
            if health.get('disable') or health.get('test', [None])[:1] == ['NONE']:
                check('readiness_disabled', 'blocked', 'Enable an effective application healthcheck.', ref)
            elif not health.get('test'):
                check('readiness_inherited', 'unknown', 'Verify an effective healthcheck in the selected image.', ref)
        else:
            containers = spec.get('containers', [])
            if not isinstance(containers, list):
                raise SetupError('rendered containers must be a native list', 'compatibility_input')
            if not containers:
                check('containers_missing', 'blocked', 'Workload template requires application containers.', ref)
        if config.data['adapter'] == 'envoy' and member['kind'] != 'agent':
            # Envoy's native planners treat MCP members as destinations only.
            continue
        for container in containers:
            if not isinstance(container, dict):
                raise SetupError('application container must be a mapping', 'compatibility_input')
            env = container.get('environment', {})
            if config.data['infra'] == 'kubernetes':
                entries = container.get('env', [])
                if not isinstance(entries, list) or any(not isinstance(e, dict) or not isinstance(e.get('name'), str) for e in entries):
                    raise SetupError('Kubernetes env requires named native entries', 'compatibility_input')
                env = {e['name']: e.get('value') for e in entries}
                if container.get('envFrom'):
                    unresolved = True
                    check('connection_unresolved', 'unknown', 'Resolve envFrom connection settings in a protected rendered snapshot.', ref)
            elif isinstance(env, list):
                env = dict(item.partition('=')[::2] if '=' in item else (item, None) for item in env)
            if not isinstance(env, dict):
                raise SetupError('application environment must be a mapping or native list', 'compatibility_input')
            if config.data['adapter'] == 'openshell' and config.data['infra'] == 'docker-compose':
                control = env.get('MCP_CONTROL_URL')
                if control and control != env.get('MCP_SERVER_URL'):
                    check('mcp_control_url', 'blocked', 'OpenShell MCP control and tools/call must use the same inspected endpoint.', ref)
            for setting in CONNECTIONS:
                if setting not in env or env[setting] == '':
                    continue
                raw = env[setting]
                if raw is None:
                    unresolved = True
                    check('connection_unresolved', 'unknown', 'Resolve the connection setting before enrollment; secret values are never read from the cluster.', ref)
                    continue
                targets = {'connection': raw}
                if setting == 'A2A_HTTP_URLS':
                    try:
                        targets = json.loads(raw)
                        if not isinstance(targets, dict):
                            raise ValueError()
                    except (ValueError, TypeError):
                        check('connection_url', 'blocked', 'A2A_HTTP_URLS requires a JSON object of HTTP peer URLs.', ref)
                        continue
                for target in targets.values():
                    try:
                        url = urlsplit(target)
                        valid = (isinstance(target, str) and '$' not in target and not any(c.isspace() for c in target)
                                 and url.scheme in ('http', 'https') and url.hostname and url.port != 0
                                 and not (url.username or url.password or url.query or url.fragment))
                    except (ValueError, TypeError, AttributeError):
                        valid = False
                    if not valid:
                        check('connection_url', 'blocked', 'Connection URLs require HTTP(S), a host and no credentials, query, fragment or unresolved variables.', ref)
                        continue
                    protocol, operation = ('a2a', 'message:send|message:stream') if setting == 'A2A_HTTP_URLS' else (
                        ('mcp', 'tools/call') if setting == 'MCP_SERVER_URL' else ('llm', 'chat/completions'))
                    if config.data['adapter'] == 'openshell' and protocol != 'llm' and url.scheme == 'https':
                        check('local_tls', 'blocked', 'OpenShell local A2A/MCP routes require plain HTTP upstreams.', ref)
                        continue
                    if protocol == 'llm' and setting not in providers:
                        check('provider_unmapped', 'blocked', 'Declare the model provider identity for this connection setting.', ref)
                        continue
                    if config.data['infra'] == 'kubernetes':
                        check('destination_binding', 'unknown', 'Verify the connection resolves to its declared canonical destination and selected workload in the cluster.', ref)
                        if config.data['adapter'] == 'envoy' and url.scheme == 'https':
                            if protocol != 'llm':
                                check('opaque_tls', 'blocked', 'Envoy Kubernetes requires visible HTTP for local A2A/MCP connections.', ref)
                                continue
                            check('tls_origination', 'unknown', 'Verify explicit Envoy TLS origination for this external HTTPS model endpoint.', ref)
                    if protocol != 'llm' and config.data['infra'] == 'docker-compose':
                        kind = 'agent' if protocol == 'a2a' else 'mcp_server'
                        if local.get(url.hostname) != kind:
                            check('destination_unmapped', 'blocked', 'Local HTTP destination must select a declared workload of the matching resource kind.', ref)
                            continue
                    coverage.append({'workload_ref': ref, 'setting': setting, 'protocol': protocol, 'operation': operation})
    if inspected and not coverage and not unresolved:
        check('no_supported_connections', 'blocked', 'No supported outgoing A2A, MCP HTTP or model connection is declared. In-process calls, stdio, arbitrary web traffic and opaque TLS are outside automatic integration.')
    for code, message in (
        ('activity_metadata', 'Verify A2A/MCP body metadata and model traceparent against actual outgoing calls.'),
        ('decision_evidence', 'Verify application evidence is queryable through SCOPE before CF/CE evaluates the referenced activity.'),
        ('runtime_qualification', 'Run allow, block, controlled CF failure, independent destination execution and CFN audit checks. Image ABI, isolation and native adapter prerequisites remain runtime checks.'),
    ):
        check(code, 'unknown', message)
    if config.data['adapter'] == 'envoy' and config.data['infra'] == 'docker-compose':
        check('client_tls', 'unknown', 'Verify HTTP clients consume generated HTTP_CA_FILE, HTTP_CERT_FILE and HTTP_KEY_FILE settings.')
    blocked = any(c['status'] == 'blocked' for c in checks)
    return {'status': 'blocked' if blocked else 'needs-verification', 'mode': 'read-only',
            'adapter': config.data['adapter'], 'infra': config.data['infra'],
            'qualification': 'not-run', 'checks': checks, 'coverage': coverage,
            'note': 'Candidate routes describe configuration only; they do not establish application compatibility or live enforcement.'}
