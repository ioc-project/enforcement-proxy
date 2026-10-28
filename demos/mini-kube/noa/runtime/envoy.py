"""Compose MCP/LLM routes in Kubernetes; operator retains the A2A boundary.

Rendering parses YAML structurally and never creates credentials. The ten gateway routes
are selected from the Compose files rather than maintained as another topology.
This config steers cooperative callers; it does not install an egress policy.
"""
import copy
import importlib.util
import json
import os
from pathlib import Path
import yaml
from string import Template
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[4]
COMPOSE = ROOT / 'demos/docker-compose/noa'
SECRET = 'noa-envoy-credentials'
CALLERS = ('noa', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent')


def _gateway_values(url):
    gateway = urlsplit(url)
    if (gateway.scheme not in ('http', 'https') or not gateway.hostname or
            gateway.query or gateway.fragment or gateway.username is not None):
        raise ValueError('AI_GATEWAY_BASE_URL must be a plain HTTP(S) base URL')
    port = gateway.port or (443 if gateway.scheme == 'https' else 80)
    tls = ''
    if gateway.scheme == 'https':
        tls = 'transport_socket: ' + json.dumps({
            'name': 'envoy.transport_sockets.tls', 'typed_config': {
                '@type': 'type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext',
                'sni': gateway.hostname, 'common_tls_context': {'validation_context': {
                    'trusted_ca': {'filename': '/etc/ssl/certs/ca-certificates.crt'},
                    'match_typed_subject_alt_names': [{'san_type': 'DNS', 'matcher': {'exact': gateway.hostname}}]}}}})
    return {'GATEWAY_HOST': json.dumps(gateway.hostname), 'GATEWAY_PORT': str(port),
            'GATEWAY_AUTHORITY': json.dumps(gateway.netloc),
            'GATEWAY_PATH': json.dumps(gateway.path.rstrip('/') + '/chat/completions'), 'GATEWAY_TLS': tls}


def _identity(name):
    return 'noa-moderator' if name == 'noa' else name


def _tls_volume(identity, *, server=False):
    kind = 'server' if server else 'client'
    return {'name': 'envoy-credentials', 'secret': {'secretName': SECRET,
            'items': [{'key': 'ca.crt', 'path': 'ca.crt'},
                      {'key': identity + '.crt', 'path': kind + '.crt'},
                      {'key': identity + '.key', 'path': kind + '.key'}]}}


def _image(value):
    return value if isinstance(value, str) else value['repository'] + ':' + value.get('tag', 'latest')


def values_overlay(mas_id='', gateway_url='https://gateway.example.test/v1', images=None):
    """Return a pure Helm values overlay, merged over the demo base values.

    No credentials are returned or generated. `images` uses the chart's image
    selector shape (string or repository/tag). Apply credentials_secret() during
    explicit setup before starting the gateway and callers.
    """
    base = yaml.safe_load((Path(__file__).resolve().parents[1] / 'helm/values.yaml').read_text())
    image_values = {**base['images'], **(images or {})}
    image_values.setdefault('envoy', {'repository': 'envoyproxy/envoy', 'tag': 'contrib-v1.38.0'})
    source = COMPOSE / 'config/envoy'
    config = yaml.safe_load(Template((source / 'envoy.yaml').read_text()).substitute(_gateway_values(gateway_url)))
    profile = yaml.safe_load((source / 'sidecar-spec.yaml').read_text())
    paths, clusters = set(), set()
    for direction in profile['mediation'].values():
        direction['routes'] = [route for route in direction['routes'] if route['protocol'] != 'a2a']
        for route in direction['routes']:
            route['mas_id'] = mas_id
            paths.add(route['path'])
            clusters.add(route['upstream_cluster'])
    resources = config['static_resources']
    resources['clusters'] = [cluster for cluster in resources['clusters'] if cluster['name'] in clusters]
    for listener in resources['listeners']:
        for chain in listener['filter_chains']:
            for http_filter in chain['filters']:
                manager = http_filter.get('typed_config', {})
                for host in manager.get('route_config', {}).get('virtual_hosts', []):
                    host['routes'] = [route for route in host['routes'] if route['match'].get('path') in paths]
                for item in manager.get('http_filters', []):
                    plugin = item.get('typed_config', {}).get('plugin_config', {})
                    if plugin.get('value'):
                        value = json.loads(plugin['value'])
                        value['spec_path'] = '/etc/envoy/envoy-sidecar-spec.yaml'
                        plugin['value'] = json.dumps(value)
    rendered = yaml.safe_dump(config, sort_keys=False)
    spec = yaml.safe_dump(profile, sort_keys=False)
    workloads = {}
    for name in CALLERS:
        workload = copy.deepcopy(base['workloads'][name])
        pod = workload['podSpec']
        app = pod['containers'][0]
        role = next(e['value'] for e in app['env'] if e['name'] == 'AGENT_ROLE')
        updates = {'AI_GATEWAY_BASE_URL': 'https://envoy:8444/llm/' + role + '/v1',
                   'HTTP_CA_FILE': '/credentials/ca.crt', 'HTTP_CERT_FILE': '/credentials/client.crt',
                   'HTTP_KEY_FILE': '/credentials/client.key'}
        if name != 'noa':
            updates.update({'MCP_SERVER_URL': 'https://envoy:8444/mcp-call/' + role,
                            'MCP_CONTROL_URL': 'https://envoy:8444/mcp-control/' + role})
        app['env'] = [e for e in app['env'] if e['name'] not in updates]
        app['env'].extend({'name': k, 'value': v} for k, v in updates.items())
        app.setdefault('volumeMounts', []).append({'name': 'envoy-credentials', 'mountPath': '/credentials', 'readOnly': True})
        pod.setdefault('volumes', []).append(_tls_volume(_identity(name)))
        workloads[name] = workload
    env = {'CF_ENFORCEMENT_ADDRESS': 'ioc-scale-cfn-svc:9003', 'CF_ENFORCEMENT_TIMEOUT': '2s',
           'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true', 'AUDIT_JOURNAL_ADDRESS': 'enforcement-mediation-core:8081',
           'AUDIT_JOURNAL_QUEUE_CAPACITY': '256', 'AUDIT_JOURNAL_RPC_TIMEOUT': '2s',
           'AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL': 'true', 'MAX_MEDIATED_BODY_BYTES': '65536',
           'AUDIT_CAPTURE_MAX_BYTES': '65536', 'AUDIT_REDACT_PATTERNS': '[]', 'ENFORCEMENT_FAILURE_POSTURE': 'fail_closed'}
    mounts = [{'name': 'plugins', 'mountPath': '/etc/sidecar/plugins', 'readOnly': True},
              {'name': 'wasm', 'mountPath': '/etc/sidecar/wasm', 'readOnly': True},
              {'name': 'config', 'mountPath': '/etc/envoy/envoy.yaml', 'subPath': 'envoy.yaml', 'readOnly': True},
              {'name': 'config', 'mountPath': '/etc/envoy/envoy-sidecar-spec.yaml', 'subPath': 'envoy-sidecar-spec.yaml', 'readOnly': True},
              {'name': 'envoy-credentials', 'mountPath': '/etc/envoy/server.crt', 'subPath': 'server.crt', 'readOnly': True},
              {'name': 'envoy-credentials', 'mountPath': '/etc/envoy/server.key', 'subPath': 'server.key', 'readOnly': True},
              {'name': 'envoy-credentials', 'mountPath': '/etc/envoy/ca.crt', 'subPath': 'ca.crt', 'readOnly': True}]
    workloads['envoy'] = {'imageKey': 'envoy', 'adoptable': False, 'strategy': {'type': 'RollingUpdate'}, 'podSpec': {
        'enableServiceLinks': False,
        'initContainers': [{'name': key, 'image': _image(image_values[image_key]), 'imagePullPolicy': 'IfNotPresent',
                            'volumeMounts': [{'name': key, 'mountPath': path}]}
                           for key, image_key, path in (('plugins', 'plugin', '/etc/sidecar/plugins'), ('wasm', 'wasm', '/etc/sidecar/wasm'))],
        'containers': [{'name': 'app', 'imagePullPolicy': 'IfNotPresent',
                        'command': ['/usr/local/bin/envoy', '-c', '/etc/envoy/envoy.yaml', '--concurrency', '2', '--log-level', 'warn'],
                        'env': [{'name': k, 'value': v} for k, v in env.items()],
                        'ports': [{'name': 'https', 'containerPort': 8444}], 'volumeMounts': mounts,
                        'readinessProbe': {'tcpSocket': {'port': 8444}, 'periodSeconds': 3},
                        'resources': {'requests': {'cpu': '100m', 'memory': '128Mi'}, 'limits': {'cpu': '2', 'memory': '1Gi'}}}],
        'volumes': [{'name': 'plugins', 'emptyDir': {}}, {'name': 'wasm', 'emptyDir': {}},
                    {'name': 'config', 'configMap': {'name': 'demo-configs'}}, _tls_volume('envoy', server=True)]}}
    return {'images': {'envoy': image_values['envoy']}, 'workloads': workloads,
            'configs': {'envoy.yaml': rendered, 'envoy-sidecar-spec.yaml': spec}}


def credentials_secret(root, namespace='ioc-noa-demo'):
    """Generate/reuse development mTLS certs only during explicit setup.

    Reuses Compose's certificate generator and fixed SPIFFE identities. Each pod
    projects only its own private key; the CA signing key stays on the host.
    """
    root = Path(root)
    root.mkdir(parents=True, exist_ok=True)
    root.chmod(0o700)
    profile = yaml.safe_load((COMPOSE / 'config/envoy/sidecar-spec.yaml').read_text())
    identities = {}
    for direction in profile['mediation'].values():
        for route in direction['routes']:
            source, identity = route['source_agent_id'], route['source_uri_san']
            if source in identities and identities[source] != identity:
                raise ValueError('Conflicting Compose certificate identity for ' + source)
            identities[source] = identity
    expected = {_identity(name) for name in CALLERS}
    if identities.keys() != expected:
        raise ValueError('Compose certificate identities changed; review Kubernetes caller coverage')
    spec = importlib.util.spec_from_file_location('noa_envoy_credentials', COMPOSE / 'envoy-setup/config/envoy_helpers.py')
    helper = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helper)
    # Compose chowns the output to the container user; locally retain ownership
    # of the private directory. Kubernetes manages projected Secret ownership.
    previous = {k: os.environ.get(k) for k in ('DEMO_CREDENTIAL_UID', 'DEMO_CREDENTIAL_GID')}
    try:
        os.environ.update({'DEMO_CREDENTIAL_UID': str(os.getuid()), 'DEMO_CREDENTIAL_GID': str(os.getgid())})
        helper.provision_credentials(root, identities)
    finally:
        for key, value in previous.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value
    data = {'ca.crt': (root / 'ca.crt').read_text()}
    for name in [*sorted(identities), 'envoy']:
        kind = 'server' if name == 'envoy' else 'client'
        for suffix in ('crt', 'key'):
            data[name + '.' + suffix] = (root / name / (kind + '.' + suffix)).read_text()
    return {'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': SECRET, 'namespace': namespace,
            'labels': {'ioc.cisco.com/demo': 'noa-minikube'}}, 'type': 'Opaque', 'stringData': data}
