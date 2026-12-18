# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Single-file onboarding for application workloads and managed or external CF."""
import json
import os
import re

from .config import Config, text
from .errors import SetupError
from .identity import validate_identity
from .management import _identity, validate_registration


def fields(value, allowed, section):
    if not isinstance(value, dict) or set(value) - allowed:
        raise SetupError(f'{section} must be a mapping with only {", ".join(sorted(allowed))}')
    return value


def endpoint(raw, field):
    value = text(raw, field)
    ref = re.fullmatch(r'\$\{([A-Za-z_][A-Za-z0-9_]*)\}', value)
    if ref:
        if not os.environ.get(ref[1]):
            raise SetupError(f'Set {ref[1]} for {field} before running the CLI')
        value = text(os.environ[ref[1]], ref[1])
    if '$' in value or any(c.isspace() for c in value):
        raise SetupError(field + ' requires a literal endpoint or one complete environment reference')
    return value


def external(fabric, register):
    fields(fabric, {'management_url', 'enforcement_address', 'token_env', 'cfn_name', 'cfn_id'}, 'fabric')
    address = endpoint(fabric.get('enforcement_address', '${IOC_CF_ENFORCEMENT_ADDRESS}'), 'enforcement_address')
    match = re.fullmatch(r'(?:[a-zA-Z0-9._-]+|\[[0-9a-fA-F:]+\]):([0-9]{1,5})', address)
    if not match or not 0 < int(match[1]) <= 65535:
        raise SetupError('enforcement_address requires host:port')
    platform = {'mode': 'external', 'cf_address': address}
    if 'management_url' in fabric or register:
        platform['management_url'] = endpoint(fabric.get('management_url', '${IOC_CF_MANAGEMENT_URL}'), 'management_url')
    for key in ('cfn_name', 'cfn_id', 'token_env'):
        if key in fabric:
            platform[key] = text(fabric[key], key)
    if 'token_env' in platform and not re.fullmatch('[A-Za-z_][A-Za-z0-9_]*', platform['token_env']):
        raise SetupError('token_env requires an environment variable name')
    if register and ('cfn_name' in platform) == ('cfn_id' in platform):
        raise SetupError('registration requires exactly one of fabric.cfn_name or fabric.cfn_id')
    return platform


def membership(source, project, register, *, openshell=False):
    namespace = source['runtime'].get('namespace')
    selector = 'deployment' if namespace else 'service'
    manifest = {'name': source['name']}
    ids, services = {}, {}
    for group in ('agents', 'mcp_servers', 'providers'):
        items = source.get(group, [])
        if not isinstance(items, list) or (group == 'agents' and not items):
            raise SetupError(group + ' must be an array; at least one agent is required')
        allowed = {'setting'} if group == 'providers' else {selector}
        allowed.update({'name', 'key'} if register else {'id'})
        if group == 'agents':
            allowed.add('key')
        if register and group == 'mcp_servers':
            allowed.update({'transport', 'config'})
        for index, item in enumerate(items):
            member = dict(fields(item, allowed, group))
            if group != 'providers':
                owner = text(member.pop(selector, None), selector)
                if namespace and not openshell:
                    if owner in services or len(owner) > 253 or not all(dns_label(part) for part in owner.split('.')):
                        raise SetupError('each native identity requires a distinct valid Deployment name')
                if openshell:
                    if owner in services:
                        raise SetupError('OpenShell requires a distinct owner for each agent or MCP server')
                    if namespace and (len(owner) > 253 or not all(dns_label(part) for part in owner.split('.'))):
                        raise SetupError('invalid OpenShell Deployment name')
                    if not namespace and not re.fullmatch('[a-zA-Z0-9][a-zA-Z0-9_.-]*', owner):
                        raise SetupError('invalid OpenShell service name')
                    if register and group == 'mcp_servers' and member.get('transport') != 'streamable-http':
                        raise SetupError('OpenShell requires streamable-http MCP servers')
                if owner in services and (group != 'agents' or services[owner] != 'agents'):
                    raise SetupError('only agents can share a Compose service')
                services[owner] = group
                member['workload_ref'] = (f'kubernetes:{namespace}/Deployment:{owner}' if namespace
                                          else f'compose:{project}/service:{owner}')
            if register:
                member.setdefault('key', member.get('name'))
            else:
                key = text(member.get('key', f'/{group}/{index}'), 'key')
                if key in ids:
                    raise SetupError('member keys must be unique')
                member['key'] = key
                ids[member['key']] = text(member.pop('id', None), 'id')
            manifest.setdefault(group, []).append(member)
    agents = manifest['agents']
    if len({a['workload_ref'] for a in agents}) < len(agents):
        # Keep the registration fingerprint stable when the owner reorders agents.
        agents.sort(key=lambda a: text(a.get('key'), 'agent key'))
    if register:
        return manifest
    return _identity(manifest, ids, text(source['mas'].get('id'), 'mas.id'))


def placement(source, runtime):
    kind = runtime['type']
    images = {'image', 'wasm_image', 'sidecar_image'}
    if kind == 'python':
        fields(runtime, {'type', 'port', 'command', *images, 'internal_port'}, 'runtime')
        if 'workloads' not in source:
            return {}
        allowed = set()
        target = {'type': kind}
    elif kind == 'docker-compose':
        fields(runtime, {'type', 'file', 'project', 'port', *images, 'internal_port'}, 'runtime')
        target = {'type': kind, 'file': text(runtime.get('file'), 'runtime.file'),
                  'project': runtime.get('project', source['name'])}
        allowed = {'service'}
    else:
        fields(runtime, {'type', 'context', 'namespace', 'port', *images, 'internal_port'}, 'runtime')
        target = {'type': kind, 'context': text(runtime.get('context'), 'runtime.context'),
                  'namespace': text(runtime.get('namespace'), 'runtime.namespace')}
        if not dns_label(target['namespace']):
            raise SetupError('invalid Kubernetes namespace')
        allowed = {'deployment', 'container', 'uid'}
    rows = source.get('workloads')
    if not isinstance(rows, list) or not rows or (kind == 'python' and len(rows) != 1):
        raise SetupError('provide one workload per application owner')
    owners = set()
    target['workloads'] = {}
    for row in rows:
        fields(row, allowed | {'name'}, 'workload')
        name = text(row.get('name'), 'workload.name')
        if not dns_label(name) or name in target['workloads']:
            raise SetupError('workloads require unique DNS label names')
        if kind == 'docker-compose':
            service = text(row.get('service'), 'service')
            if not re.fullmatch('[a-zA-Z0-9][a-zA-Z0-9_.-]*', service) or service.startswith('ioc-gw-'):
                raise SetupError('invalid Compose service')
            ref = f"compose:{target['project']}/service:{service}"
        elif kind == 'kubernetes':
            if not all(dns_label(row.get(key)) for key in ('deployment', 'container')):
                raise SetupError('expected Deployment and container DNS labels')
            if type(row.get('uid')) is not int or not 0 < row['uid'] <= 2147483647:
                raise SetupError('provide the non-root application uid')
            ref = f"kubernetes:{target['namespace']}/Deployment:{row['deployment']}"
        else:
            ref = f"python:{source['name']}/process:app"
        if ref in owners:
            raise SetupError('duplicate application owner')
        owners.add(ref)
        target['workloads'][name] = {**row, 'ref': ref, 'keys': []}
    return target


def dns_label(value):
    return isinstance(value, str) and len(value) <= 63 and re.fullmatch('[a-z0-9]([-a-z0-9]*[a-z0-9])?', value)


def python_inputs(source, runtime, proxy, register):
    """Map logical CF agents to explicit owners and remote endpoints."""
    from urllib.parse import urlsplit
    target = placement(source, runtime)
    workloads = target.get('workloads', {})
    port = runtime.get('port', 18444)
    if type(port) is not int or not 1024 <= port <= 65535:
        raise SetupError('runtime.port must be between 1024 and 65535')
    command = runtime.get('command')
    if command is not None:
        if not isinstance(command, list) or not command:
            raise SetupError('runtime.command requires an argv array')
        for arg in command:
            text(arg, 'command argument')
    images = {}
    for field, default in (('image', 'envoyproxy/envoy:contrib-v1.38.0'),
                           ('sidecar_image', 'ioc-enforcement-sidecar:dev'),
                           ('wasm_image', 'ioc-enforcement-traceparent:dev')):
        image = text(runtime.get(field, default), 'runtime.' + field)
        if image.startswith('-') or any(c.isspace() for c in image):
            raise SetupError('invalid runtime.' + field)
        images[field] = image
    name = source['name']
    manifest = {'name': name}
    ids, settings, keys = {}, {}, []
    slots = set()
    for group in ('agents', 'providers', 'mcp_servers'):
        items = source.get(group, [])
        if not isinstance(items, list) or (group == 'agents' and not items):
            raise SetupError('Python requires agents and array-valued member lists')
        if group == 'mcp_servers' and len(items) > 1:
            raise SetupError('Python supports one streamable HTTP MCP server')
        for item in items:
            extra = {'agents': set(), 'providers': {'url', 'setting'}, 'mcp_servers': {'url'}}[group]
            if workloads and group == 'agents':
                extra.add('workload')
            fields(item, {'key', 'name' if register else 'id'} | extra, group)
            key = text(item.get('key'), 'member key')
            if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,63}', key) or key in ids:
                raise SetupError('unique, path-safe Python member keys are required')
            member = {'key': key}
            if register:
                member['name'] = text(item.get('name', key), 'member name')
                ids[key] = None
            else:
                ids[key] = text(item.get('id'), 'member ID')
            if group == 'agents':
                keys.append(key)
                if workloads:
                    owner = item.get('workload', next(iter(workloads)) if len(workloads) == 1 else None)
                    if not isinstance(owner, str) or owner not in workloads:
                        raise SetupError('each agent must select a declared workload')
                    workloads[owner]['keys'].append(key)
                    member['workload_ref'] = workloads[owner]['ref']
                else:
                    member['workload_ref'] = f'python:{name}/process:app'
                # A host volume can map two spellings to the same client key file.
                slot = (member['workload_ref'], key.lower())
                if slot in slots:
                    raise SetupError('agent keys in one workload cannot differ only by case')
                slots.add(slot)
            else:
                raw = endpoint(item.get('url'), 'destination URL')
                try:
                    url = urlsplit(raw)
                    if (url.scheme not in ('http', 'https') or not url.hostname or url.username is not None
                            or url.query or url.fragment or url.port == 0 or '\\' in raw):
                        raise ValueError()
                except ValueError:
                    raise SetupError('expected HTTP(S) URL without credentials, query or fragment') from None
                if url.hostname in ('localhost', '127.0.0.1', '::1', '0.0.0.0'):
                    raise SetupError('use host.docker.internal for a host destination reachable from Docker')
                # Keep the MCP service key and the URL host identical across Python and Go.
                if group == 'mcp_servers':
                    # The planner indexes the MCP by host alongside its generated service names.
                    if (not re.fullmatch(r'[a-z0-9_.-]+', url.hostname) or url.hostname == 'gateway'
                            or any(url.hostname == 'client-' + k.lower() for k in keys)):
                        raise SetupError('unsupported or reserved MCP host')
                    raw = url._replace(netloc=url.netloc.lower()).geturl()
                if group == 'providers':
                    setting = member['setting'] = text(item.get('setting'), 'provider setting')
                else:
                    setting = 'MCP_SERVER_URL'
                    member.update(workload_ref=f'python:{name}/mcp:{key}', transport='streamable-http',
                                  config={'url': raw})
                settings[setting] = raw
            manifest.setdefault(group, []).append(member)
    if not settings:
        raise SetupError('Python requires a provider or MCP destination')
    for group in ('agents', 'mcp_servers', 'providers'):
        if group in manifest:
            manifest[group].sort(key=lambda m: m['key'])
    options = {'port': port, 'command': command, **images, 'agents': sorted(keys),
               'settings': settings, 'images': proxy.get('images', 'local')}
    if 'internal_port' in runtime:
        internal = runtime['internal_port']
        if type(internal) is not int or not 1024 <= internal <= 65535 or internal == port:
            raise SetupError('runtime.internal_port must be a distinct port between 1024 and 65535')
        options['internal_port'] = internal
    for row in workloads.values():
        if not row['keys']:
            raise SetupError('each workload requires at least one agent')
        row['keys'].sort()
    if target and runtime['type'] != 'python':
        options['target'] = target
    return options, manifest if register else _identity(manifest, ids, source['mas']['id'])


def compact_python(source):
    """Expand a names-only process without doing management I/O during planning."""
    result = dict(source)
    result.setdefault('mas', {'mode': 'resolve'})
    result['agents'] = [{'key': key} for key in source['agents']]
    fabric = dict(fields(source.get('fabric', {}), {
        'management_url', 'enforcement_address', 'token_env', 'cfn_name', 'cfn_id'}, 'fabric'))
    if not {'cfn_name', 'cfn_id'} & fabric.keys():
        fabric['cfn_name'] = text(os.environ.get('IOC_CFN_NAME'), 'IOC_CFN_NAME')
    result['fabric'] = fabric
    if 'providers' not in source and 'mcp_servers' not in source:
        providers = [key for key in ('OPENAI_BASE_URL', 'AI_GATEWAY_BASE_URL') if os.environ.get(key)]
        if len(providers) > 1:
            raise SetupError('multiple model URLs set; declare providers explicitly')
        if providers:
            setting, = providers
            result['providers'] = [{'key': 'model', 'setting': setting, 'url': '${' + setting + '}'}]
        if os.environ.get('MCP_SERVER_URL'):
            result['mcp_servers'] = [{'key': 'tools', 'url': '${MCP_SERVER_URL}'}]
        if not providers and 'mcp_servers' not in result:
            raise SetupError('set OPENAI_BASE_URL, AI_GATEWAY_BASE_URL or MCP_SERVER_URL')
    return result


def cluster_target(runtime):
    fields(runtime, {'type', 'context', 'namespace', 'operator_namespace', 'release', 'manifests'}, 'runtime')
    kube = {'context': endpoint(runtime.get('context'), 'runtime.context'),
            'namespace': text(runtime.get('namespace'), 'runtime.namespace')}
    for key in ('namespace', 'operator_namespace', 'release'):
        if key in runtime:
            if not dns_label(runtime[key]) or (key == 'release' and len(runtime[key]) > 53):
                raise SetupError('invalid runtime.' + key)
            kube[key] = runtime[key]
    if kube['context'].startswith('-'):
        raise SetupError('invalid runtime.context')
    return kube


def compose_defaults(env):
    env.setdefault('CF_ENFORCEMENT_ALLOW_PLAINTEXT', 'false')
    env.setdefault('MAX_MEDIATED_BODY_BYTES', '1048576')
    env.setdefault('AUDIT_CAPTURE_MAX_BYTES', '65536')
    env['AUDIT_REDACT_PATTERNS'] = r'["(?i)token=[^&\\s]+","(?i)\"token\"\\s*:\\s*\"[^\"]+\""]'
    env['ENFORCEMENT_FAILURE_POSTURE'] = 'fail_closed'


def onboarding(path, source):
    if isinstance(source.get('runtime'), dict) and source['runtime'].get('lifecycle') == 'application':
        from .application import application
        return application(path, source)
    if isinstance(source.get('runtime'), dict) and source['runtime'].get('lifecycle') == 'staged':
        from .staged import staged
        return staged(path, source)
    fields(source, {'version', 'name', 'fabric', 'runtime', 'mas', 'agents', 'mcp_servers',
                    'providers', 'proxy', 'workloads', 'ce', 'platform'}, 'onboarding')
    name = text(source.get('name'), 'name')
    runtime = source.get('runtime')
    if not isinstance(runtime, dict) or runtime.get('type') not in ('docker-compose', 'python', 'kubernetes'):
        raise SetupError('version 2 requires docker-compose, kubernetes or python')
    proxy = fields(source.get('proxy', {}), {'adapter', 'images', 'environment', 'openshell', 'values_file', 'timeout'}, 'proxy')
    adapter = proxy.get('adapter', 'envoy')
    if adapter not in ('envoy', 'openshell') or proxy.get('images', 'pull') not in ('local', 'pull'):
        raise SetupError('version 2 requires adapter envoy or openshell and images pull or local')
    openshell = adapter == 'openshell'
    if openshell and (runtime['type'] == 'python' or 'workloads' in source):
        raise SetupError('OpenShell requires native services or Deployments, one identity per sandbox')
    kube = runtime['type'] == 'kubernetes' and 'workloads' not in source
    if 'timeout' in proxy and not kube:
        raise SetupError('proxy.timeout requires native Kubernetes')
    if 'values_file' in proxy and (not kube or openshell):
        raise SetupError('proxy.values_file requires native Envoy Kubernetes')
    if 'openshell' in proxy and not (kube and openshell):
        raise SetupError('proxy.openshell qualification flags require native OpenShell Kubernetes')
    cooperative = runtime['type'] == 'python' or 'workloads' in source
    if not cooperative and not kube:
        fields(runtime, {'type', 'file', 'project', 'build', 'ingress'}, 'runtime')
        if type(runtime.get('build', False)) is not bool:
            raise SetupError('runtime.build requires a boolean')
    project = text(runtime.get('project', name), 'runtime.project')
    if not re.fullmatch('[a-z0-9][a-z0-9_-]*', project):
        raise SetupError('invalid Compose project')
    environment = proxy.get('environment', {})
    if openshell:
        from .openshell import native_inputs
        options, overrides, kubernetes = native_inputs(runtime, proxy, project)
    else:
        overrides = fields(environment, {
            'CF_ENFORCEMENT_TIMEOUT', 'CF_ENFORCEMENT_ALLOW_PLAINTEXT', 'LOG_LEVEL', 'LOG_FORMAT',
            'MAX_MEDIATED_BODY_BYTES', 'AUDIT_CAPTURE_MAX_BYTES', 'RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS',
            'AUDIT_RPC_TIMEOUT', 'AUDIT_QUEUE_CAPACITY'}, 'proxy.environment')
    for key, value in overrides.items():
        if '\r' in text(value, key) or '$' in value:
            raise SetupError('proxy.environment requires literal single-line strings')
    agents = source.get('agents')
    compact = (runtime['type'] == 'python' and isinstance(agents, list) and bool(agents)
               and all(isinstance(key, str) for key in agents))
    if compact:
        source = compact_python(source)
    mas = fields(source.get('mas'), {'mode', 'id'}, 'mas')
    mode = mas.get('mode')
    modes = ('resolve', 'register') if compact else ('existing', 'register')
    if compact and mode not in modes:
        raise SetupError('agent names require resolve or register; use mappings for existing IDs')
    if mode not in modes or ('id' in mas) != (mode == 'existing'):
        raise SetupError('choose mas.mode existing with mas.id or register without an id')
    register = mode in ('register', 'resolve')
    if cooperative:
        options, members = python_inputs(source, runtime, proxy, register)
        if 'RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS' in overrides:
            raise SetupError('Python supports outbound calls only')
        if 'CF_ENFORCEMENT_ALLOW_PLAINTEXT' in overrides and overrides['CF_ENFORCEMENT_ALLOW_PLAINTEXT'] not in ('true', 'false'):
            raise SetupError('CF_ENFORCEMENT_ALLOW_PLAINTEXT requires true or false as a string')
    else:
        if kube and not openshell:
            kubernetes = cluster_target(runtime)
            if 'images' in proxy or 'environment' in proxy:
                raise SetupError('configure Envoy Kubernetes images and runtime in proxy.values_file')
            options = {'values_file': endpoint(proxy.get('values_file'), 'proxy.values_file'),
                       'check_compatibility': True}
            if 'manifests' in runtime:
                options['application_files'] = runtime['manifests']
        elif not openshell:
            overrides = dict(overrides)
            compose_defaults(overrides)
            options = {'compose_files': [text(runtime.get('file'), 'runtime.file')], 'project': project,
                       'images': proxy.get('images', 'pull'), 'check_compatibility': True}
        if 'timeout' in proxy:
            options['timeout'] = proxy['timeout']
        members = membership(source, project, register, openshell=openshell)
        if 'ingress' in runtime:
            peers = runtime['ingress']
            key = 'RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS'
            if openshell or key in overrides or not isinstance(peers, dict) or not peers:
                raise SetupError('runtime.ingress requires an Envoy Compose mapping without a separate peer override')
            owners = {a.get('service') for a in source.get('agents', []) if isinstance(a, dict)}
            protected = owners | {member['service'] for member in source.get('mcp_servers', [])}
            if any(owner not in owners or not isinstance(peer, str) or
                   not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]*', peer) or peer in protected
                   for owner, peer in peers.items()):
                raise SetupError('runtime.ingress maps an agent service to a separate trusted ingress service')
            options['ingress'] = sorted(set(peers.values()))
            overrides[key] = json.dumps({owner: [peer] for owner, peer in peers.items()}, sort_keys=True)
        if runtime.get('build'):
            options['build'] = True
    ce = {'mode': 'none'}
    platform = source.get('platform', {'mode': 'external'})
    if not isinstance(platform, dict) or platform.get('mode') not in ('external', 'managed'):
        raise SetupError('platform.mode must be managed or external')
    if platform['mode'] == 'managed':
        from .managed_compose import settings
        platform, ce = settings(path, source, overrides)
    else:
        fields(platform, {'mode'}, 'platform')
        platform = external(source.get('fabric', {}), register)
    if platform['mode'] == 'external' and 'ce' in source:
        selection = fields(source['ce'], {'address', 'readiness_url'}, 'ce')
        if mode != 'register' or cooperative:
            raise SetupError('ce association requires native onboarding with mas.mode register')
        ce = {'mode': 'existing', 'address': endpoint(selection.get('address'), 'ce.address')}
        if 'readiness_url' in selection:
            from urllib.parse import urlsplit
            url = endpoint(selection['readiness_url'], 'ce.readiness_url')
            try:
                target = urlsplit(url)
                valid = (target.scheme in ('http', 'https') and target.hostname and target.username is None
                         and not target.query and not target.fragment and target.port != 0)
            except ValueError:
                valid = False
            if not valid:
                raise SetupError('ce.readiness_url requires an HTTP(S) URL without credentials, query or fragment')
            ce['readiness_url'] = url
    data = {'schema_version': 1, 'name': name, 'infra': 'python' if cooperative else runtime['type'], 'adapter': adapter,
            'platform': platform, 'mas': {'mode': mode},
            'ce': ce, 'proxy': options}
    if kube:
        data['kubernetes'] = kubernetes
    config = Config(path, data, members, overrides, managed_compose=platform['mode'] == 'managed')
    try:
        config.validate()
    except ValueError:
        raise SetupError('invalid fabric endpoint') from None
    if register:
        validate_registration(config, members)
    else:
        validate_identity(config, members)
    return config
