# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Propose a new MAS registration from an owner-selected Compose model."""
from pathlib import Path
import re

from .compatibility import CONNECTIONS, compose_hostname, connection_targets, connection_url, render_compose
from .errors import SetupError
from .management import validate_registration


def can_discover(options):
    return (options.get('infra') in (None, 'docker-compose') and options.get('mas') in (None, 'register')
            and not any(options.get(k) for k in ('profile', 'identity_file', 'registration_file', 'values_file',
                                                 'cluster_provider', 'context')))


def candidates(directory, adapter):
    """Group recognized filenames in merge order. Never glob in unrelated overlays."""
    return [[path for stem in ('compose', 'docker-compose') for ext in ('.yaml', '.yml')
             if (path := directory / (stem + suffix + ext)).is_file()]
            for suffix in ('', '.' + adapter, '.override', '.' + adapter + '.override')]


def default_files(adapter, directory=None, select_files=None):
    if directory is not None and not str(directory).strip():
        raise SetupError('--compose-dir requires a directory path', 'arguments')
    root = Path(directory or '.').expanduser().resolve()
    if not root.is_dir():
        raise SetupError('--compose-dir must point to an existing directory', 'compose_discovery')
    groups = candidates(root, adapter)
    reason = None
    if not any(groups[:2]):
        reason = 'No Compose base or matching adapter file found.'
    elif any(len(group) > 1 for group in groups):
        reason = 'Multiple Compose files match the same layer.'
    if reason and not select_files:
        raise SetupError(reason + ' Select files in order with --compose-file.', 'compose_discovery')
    files = [path for group in groups for path in group]
    if select_files:
        files = select_files(root, files, reason)
    return [str(path) for path in files]


def _error(message):
    return SetupError(message + ' Review the Compose inputs or use manual registration.', 'compose_discovery')


def _roles(model, services):
    hints = model.get('x-ioc', {})
    if not isinstance(hints, dict) or set(hints) - {'roles'}:
        raise _error('Only x-ioc.roles is supported.')
    roles = hints.get('roles', {})
    if not isinstance(roles, dict) or any(name not in services or role not in ('agent', 'mcp_server', 'ignore')
                                          for name, role in roles.items()):
        raise _error('Map active services to agent, mcp_server or ignore in x-ioc.roles.')
    return dict(roles)


def discover(config):
    proxy = config.data['proxy']
    try:
        model, = render_compose(config, infer_project=not proxy.get('project'))
    except SetupError as error:
        if error.code != 'native_command':
            raise
        raise _error('Could not render the application. Check Docker Compose, file order and required variables.') from None
    if not isinstance(model, dict) or not isinstance(model.get('services'), dict):
        raise _error('Invalid Compose model.')
    project = model.get('name')
    if not isinstance(project, str) or not re.fullmatch(r'[a-z0-9_-]+', project) or (
            proxy.get('project') and proxy['project'] != project):
        raise _error('Could not verify the Compose project. Specify --project.')
    services = model['services']
    if any(not re.fullmatch(r'[a-zA-Z0-9_.-]+', name) for name in services):
        raise _error('Unsupported Compose service name.')
    roles = _roles(model, services)
    servers, providers, links = {}, {}, set()

    def assign(name, role):
        if name not in services:
            raise _error('A2A and MCP destinations must use exact active Compose service names.')
        if roles.setdefault(name, role) != role:
            raise _error('Conflicting roles for service ' + name + '.')

    for name, service in sorted(services.items()):
        if roles.get(name) == 'ignore':
            continue
        env = service.get('environment', {}) if isinstance(service, dict) else None
        if not isinstance(env, dict):
            raise _error('Invalid Compose service environment.')
        for setting in CONNECTIONS:
            if env.get(setting, '') == '':
                continue
            try:
                for target in connection_targets(setting, env[setting]):
                    url = connection_url(target)
                    assign(name, 'agent')
                    destination = compose_hostname(url)
                    if setting == 'A2A_HTTP_URLS':
                        assign(destination, 'agent')
                        protocol = 'a2a'
                    elif setting == 'MCP_SERVER_URL':
                        assign(destination, 'mcp_server')
                        if servers.setdefault(destination, target) != target:
                            raise _error('Multiple URLs for the same MCP service.')
                        protocol = 'mcp'
                    else:
                        if providers.setdefault(setting, target) != target:
                            raise _error('Multiple providers for ' + setting + '.')
                        protocol, destination = 'llm', setting
                    links.add((name, protocol, destination))
            except (ValueError, TypeError):
                raise _error('Invalid or unresolved ' + setting + ' on ' + name + '.') from None
    if not links:
        raise _error('No supported A2A, MCP or model connections found.')
    if any(role == 'mcp_server' and name not in servers for name, role in roles.items()):
        raise _error('Every MCP service needs a matching MCP_SERVER_URL.')

    def member(name):
        return {'key': name, 'name': name, 'workload_ref': 'compose:' + project + '/service:' + name}

    agents = sorted(name for name, role in roles.items() if role == 'agent')
    manifest = {
        'name': config.data['name'], 'description': '',
        'agents': [member(name) for name in agents],
        'mcp_servers': [dict(member(name), transport='streamable-http', config={'url': servers[name]})
                        for name in sorted(servers)],
        'providers': [{'key': 'provider-' + setting.lower(), 'name': setting, 'setting': setting}
                      for setting in sorted(providers)],
    }
    proxy['project'] = project
    validate_registration(config, manifest)
    # Never return the rendered environment or endpoint values in CLI output.
    preview = {'project': project, 'compose_files': proxy['compose_files'],
               'agents': agents, 'mcp_servers': sorted(servers),
               'providers': sorted(providers), 'excluded': sorted(set(services) - set(agents) - servers.keys()),
               'connections': [{'source': src, 'protocol': proto, 'destination': dst}
                               for src, proto, dst in sorted(links)]}
    return manifest, preview
