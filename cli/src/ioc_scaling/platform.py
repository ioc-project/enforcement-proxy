# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Prepare the standalone Kubernetes CF/SCOPE recipe without a source checkout."""
import base64
import binascii
import copy
import hashlib
import json
import secrets

import yaml

from .config import text
from .errors import SetupError
from .resources import PLATFORM_CHART
from .state import write_private


def namespace(config):
    return config.data['platform'].get('namespace') or config.data['kubernetes']['namespace']


def prepare(config):
    # Import lazily: operations imports resource helpers and never runs preparation in previews.
    from .operations import literal_env
    options = config.data['platform']
    env_file = config.resolve(text(options.get('env_file'), 'platform.env_file'))
    if not env_file.is_file():
        raise SetupError('platform.env_file is missing')
    supplied = literal_env(env_file)
    previous_path = config.state / 'platform-secret.yaml'
    previous = yaml.safe_load(previous_path.read_text()).get('stringData', {}) if previous_path.exists() else {}

    def credential(variable, alias, default=None):
        value = supplied.get(variable) or previous.get(alias) or default or secrets.token_urlsafe(32)
        return text(value, 'platform credential ' + variable)

    credentials = {
        'db-user': credential('IOC_SCALE_DB_USER', 'db-user', 'postgresUser'),
        'db-password': credential('IOC_SCALE_DB_PASSWORD', 'db-password'),
        'admin-password': credential('ADMIN_USER_PASSWORD', 'admin-password'),
        'jwt-key': credential('JWT_SECRET_KEY', 'jwt-key'),
        'nextauth-secret': credential('NEXTAUTH_SECRET', 'nextauth-secret'),
        'rabbitmq-user': credential('RABBITMQ_USER', 'rabbitmq-user', 'oxp'),
        'rabbitmq-password': credential('RABBITMQ_PASSWORD', 'rabbitmq-password'),
        'ch-user': credential('CLICKHOUSE_USERNAME', 'ch-user', 'admin'),
        'ch-password': credential('CLICKHOUSE_PASSWORD', 'ch-password'),
        'neo4j-password': credential('NEO4J_PASSWORD', 'neo4j-password'),
    }
    neo4j_user = supplied.get('NEO4J_USERNAME', 'neo4j')
    credentials['neo4j-auth'] = neo4j_user + '/' + credentials['neo4j-password']
    # Provider credentials and worker options stay in the Secret, including unknown provider keys.
    # Explicit container env entries select credential aliases; envFrom supplies worker options.
    credentials.update(supplied)
    if supplied.get('MLFLOW_HOST') and not supplied.get('MLFLOW_TRACKING_URI'):
        credentials['MLFLOW_TRACKING_URI'] = 'http://' + supplied['MLFLOW_HOST'] + ':' + (supplied.get('MLFLOW_PORT') or '5000')
    if supplied.get('AI_GATEWAY_API_KEY') and not supplied.get('OPENAI_API_KEY'):
        credentials['OPENAI_API_KEY'] = supplied['AI_GATEWAY_API_KEY']
    values = yaml.safe_load((PLATFORM_CHART / 'values.yaml').read_text())
    images = values['images']
    cf_registry = supplied.get('CF_REGISTRY') or 'ghcr.io/ioc-project'
    scope_registry = supplied.get('SCOPE_REGISTRY') or 'ghcr.io/ioc-project/container-images'
    for key, image, tag in (
        ('cf-db', 'ioc-scale-db', 'IOC_SCALE_DB_TAG'),
        ('mgmt', 'ioc-scale-cf-mgmt-svc', 'CF_MGMT_SVC_TAG'),
        ('mgmt-ui', 'ioc-scale-cf-ui', 'CF_UI_TAG'),
        ('cfn', 'ioc-scale-cfn-svc', 'CFN_SVC_TAG'),
    ):
        images[key] = cf_registry.rstrip('/') + '/' + image + ':' + (supplied.get(tag) or ('0.2.0' if key == 'cf-db' else 'latest'))
    images['oxp'] = supplied.get('SCOPE_API_IMAGE') or supplied.get('SCOPE_ANALYTICS_API_IMAGE') or supplied.get('OXP_API_IMAGE') or (
        scope_registry.rstrip('/') + '/scope-cognition-fabric-ioc-analytics-api:' + (supplied.get('SCOPE_API_IMG_TAG') or 'latest'))
    images['scope-norm'] = scope_registry.rstrip('/') + '/scope-norm-worker:' + (supplied.get('SCOPE_IMG_TAG') or 'latest')
    images['event-exporter'] = supplied.get('SCOPE_EVENT_EXPORTER_IMAGE') or (
        scope_registry.rstrip('/') + '/scope-cognition-fabric-event-exporter:' + (supplied.get('SCOPE_EVENT_EXPORTER_IMG_TAG') or 'latest'))
    for key, variable in {'redis': 'REDIS_TAG', 'neo4j': 'NEO4J_TAG', 'clickhouse': 'CLICKHOUSE_TAG', 'collector': 'OTEL_COLLECTOR_TAG'}.items():
        if supplied.get(variable):
            images[key] = images[key].rsplit(':', 1)[0] + ':' + supplied[variable]
    # Only non-secret, fixed-recipe options may enter Helm's persisted values.
    public = ('CFN_DEV_MODE', 'CFN_NAME', 'CFN_IP', 'CFN_SVC_URL', 'MGMT_URL', 'LOG_LEVEL',
              'HEARTBEAT_INTERVAL_SECONDS', 'CE_PROBE_INTERVAL_SECONDS', 'CE_PROBE_TIMEOUT_SECONDS',
              'CE_OFFLINE_THRESHOLD_SECONDS', 'CACHE_ENABLED', 'NEO4J_USERNAME', 'NEO4J_DATABASE',
              'CLICKHOUSE_DATABASE', 'NEO4J_server_memory_heap_initial__size',
              'NEO4J_server_memory_heap_max__size', 'NEO4J_server_memory_pagecache_size')
    values['environment'] = {key: supplied[key] for key in public if key in supplied}
    values['platform']['ui']['apiBaseUrl'] = supplied.get('NEXT_PUBLIC_CFN_UI_API_BASE_URL') or 'http://127.0.0.1:9000'
    values['platform']['ui']['authUrl'] = supplied.get('NEXTAUTH_URL') or 'http://127.0.0.1:9001'
    for worker, settings in values['platform']['workerEnvironment'].items():
        for key in settings:
            source_key = worker.upper().replace('-', '_') + '_MAX_INFLIGHT_MESSAGES' if key == 'MAX_INFLIGHT_MESSAGES' else key
            if source_key in supplied:
                settings[key] = supplied[source_key]
    if supplied.get('SCOPE_POSTGRES_DB'):
        values['environment']['POSTGRES_DB'] = supplied['SCOPE_POSTGRES_DB']
    release = options.get('release', config.data['name'] + '-platform')
    values['credentialsSecret'] = release + '-credentials'
    values['credentialsDigest'] = hashlib.sha256(json.dumps(credentials, sort_keys=True).encode()).hexdigest()
    labels = {'app.kubernetes.io/instance': release, 'app.kubernetes.io/part-of': 'ioc-platform',
              'app.kubernetes.io/managed-by': 'ioc-scaling'}
    secret = {'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': values['credentialsSecret'],
              'namespace': namespace(config), 'labels': labels}, 'type': 'Opaque', 'stringData': credentials}
    write_private(config.state / 'platform-values.yaml', yaml.safe_dump(values, sort_keys=False))
    write_private(previous_path, yaml.safe_dump(secret, sort_keys=False))
    write_private(config.state / 'platform-namespace.yaml', yaml.safe_dump({'apiVersion': 'v1', 'kind': 'Namespace',
                  'metadata': {'name': namespace(config)}}))
    return values


def ensure_credentials(config):
    """Create credentials once; reject conflicting installations before Helm touches workloads."""
    from . import operations as native
    path = config.state / 'platform-secret.yaml'
    desired = yaml.safe_load(path.read_text())
    metadata = desired['metadata']

    def fetch():
        raw = native.execute(native.kubectl(config, 'get', 'secret', metadata['name'],
                             '--ignore-not-found', '-o', 'json', '--request-timeout=10s',
                             namespace=metadata['namespace']))
        return json.loads(raw) if raw.strip() else None

    live = fetch()
    if live is None:
        try:
            native.execute(native.kubectl(config, 'create', '-f', path, namespace=metadata['namespace']))
            return
        except SetupError:
            # Another setup may have won the atomic create. Never fall back to blind apply.
            live = fetch()
            if live is None:
                raise
    current = live.get('metadata', {})
    if (current.get('name') != metadata['name'] or current.get('namespace') != metadata['namespace']
            or any(current.get('labels', {}).get(key) != value for key, value in metadata['labels'].items())):
        raise SetupError('existing platform Secret belongs to a different scope', 'platform_credentials')
    try:
        data = {key: base64.b64decode(value, validate=True).decode() for key, value in live.get('data', {}).items()}
    except (ValueError, UnicodeError, binascii.Error):
        raise SetupError('existing platform credentials could not be read', 'platform_credentials') from None
    stable = ('db-user', 'db-password', 'admin-password', 'jwt-key', 'nextauth-secret',
              'rabbitmq-user', 'rabbitmq-password', 'ch-user', 'ch-password', 'neo4j-password', 'neo4j-auth')
    if any(data.get(key) != desired['stringData'][key] for key in stable):
        raise SetupError('existing platform credentials do not match this installation; reuse its original platform env and state',
                         'platform_credentials')
    if data == desired['stringData']:
        return
    if not current.get('uid') or not current.get('resourceVersion'):
        raise SetupError('existing platform Secret has no concurrency identity', 'platform_credentials')
    update = copy.deepcopy(live)
    update.pop('data', None)
    update['stringData'] = desired['stringData']
    update_path = config.state / 'platform-secret-update.yaml'
    write_private(update_path, yaml.safe_dump(update, sort_keys=False))
    # resourceVersion in the replacement rejects concurrent changes rather than overwriting them.
    native.execute(native.kubectl(config, 'replace', '-f', update_path, namespace=metadata['namespace']))
