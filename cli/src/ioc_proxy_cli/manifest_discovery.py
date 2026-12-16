# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Local discovery from rendered Kubernetes resources. No cluster or Helm access."""
from pathlib import Path
import re

from .compatibility import CONNECTIONS, _documents, _kubernetes_environment, connection_url
from .discovery import ProviderReference, propose
from .errors import SetupError


def _error(message):
    return SetupError(message + ' Review the rendered manifests or use manual registration.', 'manifest_discovery')


def candidates(directory):
    return sorted(p for p in directory.iterdir() if p.suffix.lower() in ('.yaml', '.yml', '.json')
                  and not p.name.startswith('.') and not p.is_symlink() and p.is_file())


def manifest_paths(files, directory):
    if files and directory is not None:
        raise SetupError('Choose --manifest-file or --manifest-dir.', 'arguments')
    if files:
        paths = [Path(f).expanduser().resolve() for f in files]
    else:
        root = Path(directory or '.').expanduser().resolve()
        if (directory is not None and not str(directory).strip()) or not root.is_dir():
            raise _error('--manifest-dir requires an existing directory.')
        paths = candidates(root)
    if not paths or len(set(paths)) != len(paths) or not all(p.is_file() for p in paths):
        raise _error('Select distinct existing YAML or JSON files with --manifest-file.')
    return [str(p) for p in paths]


def _mapping(obj, key):
    value = obj.get(key, {})
    if not isinstance(value, dict):
        raise _error('Expected a mapping for ' + key + '.')
    return value


def _label(value):
    return isinstance(value, str) and re.fullmatch(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', value)


def _workloads(config, namespace, select_namespace):
    resources = []
    for obj in _documents(config, config.data['proxy']['application_files']):
        kind = obj.get('kind')
        if kind not in ('Deployment', 'Service'):
            continue
        if obj.get('apiVersion') != ('apps/v1' if kind == 'Deployment' else 'v1'):
            raise _error('Expected apps/v1 Deployments and v1 Services.')
        meta = _mapping(obj, 'metadata')
        ns = meta.get('namespace', namespace)
        if not _label(ns):
            raise _error('Supply --namespace for resources without a valid namespace.')
        if namespace is not None and ns != namespace:
            continue
        name = meta.get('name')
        if not isinstance(name, str) or len(name) > 253 or not all(_label(x) for x in name.split('.')):
            raise _error('Invalid Deployment or Service name.')
        if kind == 'Service' and not _label(name):
            raise _error('Invalid Service name.')
        resources.append((ns, kind, name, _mapping(obj, 'spec')))
    namespaces = {ns for ns, *_ in resources}
    if not namespaces:
        raise _error('No Deployments or Services found in the selected manifests and namespace.')
    if len(namespaces) == 1:
        namespace = next(iter(namespaces))
    else:
        if not select_namespace:
            raise _error('Multiple namespaces found. Select one with --namespace.')
        namespace = select_namespace(sorted(namespaces))
        if namespace not in namespaces:
            raise _error('Select a namespace from the supplied manifests.')
    deployments, services = {}, {}
    for ns, kind, name, spec in resources:
        if ns != namespace:
            continue
        index = deployments if kind == 'Deployment' else services
        if name in index:
            raise _error('Duplicate ' + kind + ' named ' + name + '.')
        index[name] = _mapping(spec, 'template') if kind == 'Deployment' else spec
    return namespace, deployments, services


def _environment(container, unresolved):
    if not isinstance(container, dict):
        raise _error('Invalid Deployment container.')
    entries = container.get('env', [])
    if not isinstance(entries, list) or any(not isinstance(e, dict) or not isinstance(e.get('name'), str)
                                            for e in entries):
        raise _error('Expected named container environment entries.')
    if len({e['name'] for e in entries}) != len(entries):
        raise _error('Duplicate environment setting.')
    env = _kubernetes_environment(entries)
    for entry in entries:
        key = entry['name']
        if key not in CONNECTIONS or 'valueFrom' not in entry:
            continue
        source = _mapping(entry, 'valueFrom')
        if key in ('A2A_HTTP_URLS', 'MCP_SERVER_URL') or 'value' in entry or len(source) != 1:
            raise _error('Provide an explicit value for ' + key + '.')
        kind = next(iter(source))
        ref = _mapping(source, kind)
        if kind not in ('secretKeyRef', 'configMapKeyRef') or not all(
                isinstance(ref.get(k), str) and ref[k] for k in ('name', 'key')):
            raise _error('Unsupported provider reference for ' + key + '.')
        # Compare references only. Never read, display or persist their contents.
        env[key] = ProviderReference(kind, ref['name'], ref['key'])
        unresolved.add(key)
    return env


def _ingress_agents(environments, resolve):
    """Routing-only callers have no standard A2A/MCP/model connection of their own."""
    callers = {}
    for name, env in environments:
        for key, value in env.items():
            if key != 'MODERATOR_URL' and not key.endswith('_MODERATOR_URL'):
                continue
            try:
                target = resolve(connection_url(value))
            except (TypeError, ValueError):
                raise _error('Invalid or unresolved moderator URL on ' + name + '.') from None
            if callers.setdefault(name, target) != target:
                raise _error('Conflicting moderator targets on ' + name + '.')
    return callers


def discover(config, namespace=None, agents=(), select_namespace=None):
    namespace, deployments, services = _workloads(config, namespace, select_namespace)
    config.data['kubernetes']['namespace'] = namespace
    if any(name not in deployments for name in agents):
        raise _error('--agent-deployment must name a selected Deployment.')
    roles = {name: 'agent' for name in agents}
    labels, routes, environments, unresolved = {}, {}, [], set()
    for name, template in sorted(deployments.items()):
        labels[name] = _mapping(_mapping(template, 'metadata'), 'labels')
        containers = _mapping(template, 'spec').get('containers')
        if not isinstance(containers, list) or not containers:
            raise _error('Expected application containers on Deployment ' + name + '.')
        for container in containers:
            environments.append((name, _environment(container, unresolved)))

    def resolve(url):
        host = url.hostname.removesuffix('.')
        service, _, suffix = host.partition('.')
        if service not in services or suffix not in ('', namespace, namespace + '.svc',
                                                      namespace + '.svc.cluster.local'):
            raise _error('Local connections require a Service in the selected namespace.')
        spec = services[service]
        port = url.port or (443 if url.scheme == 'https' else 80)
        ports = spec.get('ports')
        if ports is not None and (not isinstance(ports, list) or not any(
                isinstance(p, dict) and p.get('port') == port and p.get('protocol', 'TCP') == 'TCP' for p in ports)):
            raise _error('No matching TCP port on Service ' + service + '.')
        selector = _mapping(spec, 'selector')
        if not selector or spec.get('type') == 'ExternalName' or not all(isinstance(v, str) for v in selector.values()):
            raise _error('Expected a local selector on Service ' + service + '.')
        matches = [name for name, pod in labels.items() if all(pod.get(k) == v for k, v in selector.items())]
        if len(matches) != 1:
            raise _error('Service ' + service + ' must select exactly one Deployment.')
        routes[service] = matches[0]
        return matches[0]

    ingress = _ingress_agents(environments, resolve) if config.data['adapter'] == 'envoy' else {}
    registration, preview = propose(config, deployments, environments, roles,
                                    'kubernetes:' + namespace + '/Deployment:', resolve, _error, ingress=ingress)
    preview.update(namespace=namespace, services=routes, ingress_agents=ingress, manifest_files=config.data['proxy']['application_files'],
                   unresolved_providers=sorted(unresolved))
    return registration, preview
