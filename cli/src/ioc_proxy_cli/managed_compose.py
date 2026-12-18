# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Local CF/SCOPE and Template CE for native Compose onboarding."""
import hashlib
import platform
import secrets
import time

import yaml

from .errors import SetupError
from .resources import ASSETS
from .state import write_private

TEMPLATE = 'ioc-scale-cf-deploy-template-ce'
PASSWORDS = ('IOC_SCALE_DB_PASSWORD', 'ADMIN_USER_PASSWORD', 'NEXTAUTH_SECRET',
             'JWT_SECRET_KEY', 'RABBITMQ_PASSWORD', 'CLICKHOUSE_PASSWORD', 'NEO4J_PASSWORD')


def settings(path, source, overrides):
    from .onboarding import fields

    name = source['name']
    options = fields(source['platform'], {'mode', 'timeout'}, 'platform')
    if source['runtime']['type'] != 'docker-compose' or 'workloads' in source:
        raise SetupError('platform.mode managed requires native Docker Compose services')
    if source['mas']['mode'] != 'register':
        raise SetupError('managed Compose requires mas.mode register')
    if 'fabric' in source:
        raise SetupError('managed Compose supplies its own CF endpoints and CFN, omit fabric')
    selection = fields(source.get('ce'), {'mode', 'type', 'decision'}, 'ce')
    decision = selection.get('decision', 'allow')
    if selection.get('mode') != 'managed' or selection.get('type') != 'template':
        raise SetupError('select ce.mode managed and ce.type template for the local platform')
    if decision not in ('allow', 'deny'):
        raise SetupError('ce.decision must be allow or deny')
    if source.get('proxy', {}).get('environment', {}).get('CF_ENFORCEMENT_ALLOW_PLAINTEXT', 'true') != 'true':
        raise SetupError('the bundled local CF requires plaintext enforcement')
    overrides['CF_ENFORCEMENT_ALLOW_PLAINTEXT'] = 'true'

    # Compose also uses the project to name persistent volumes. Two checkouts
    # must never adopt each other's databases or CE.
    suffix = hashlib.sha256(str(path.parent.resolve()).encode()).hexdigest()[:12]
    project = f'{name}-cf-{suffix}'
    if source['runtime'].get('project') == project:
        raise SetupError('application and managed CF require distinct Compose projects')
    env_file = f'.ioc-proxy-cli/{name}/platform.env'
    local = {'mode': 'managed', 'project': project, 'env_file': env_file,
             'management_url': 'http://127.0.0.1:9000', 'oxp_url': 'http://127.0.0.1:8081',
             'cfn_url': 'http://127.0.0.1:9002', 'cf_address': 'host.docker.internal:9003',
             'cfn_name': name + '-cfn', 'bind_workspace': True, 'timeout': options.get('timeout', 900)}
    ce = {'mode': 'managed', 'project': project, 'service': TEMPLATE, 'env_file': env_file,
          'decision': decision, 'address': TEMPLATE + ':50051', 'readiness_url': 'http://127.0.0.1:8082/healthz'}
    return local, ce


def ensure_credentials(config, *, first):
    from .operations import execute, literal_env

    path = config.state / 'platform.env'
    if path.is_symlink() or (not first and not path.is_file()):
        raise SetupError('restore the original private platform.env before restarting managed CF')
    if first:
        label = 'label=com.docker.compose.project=' + config.data['platform']['project']
        for command in (['volume', 'ls'], ['ps', '-a'], ['network', 'ls']):
            if execute(['docker', *command, '--filter', label, '-q'], timeout=15, cwd=config.root).strip():
                raise SetupError('managed CF resources exist without an installation receipt, restore the original state')
    if path.exists():
        if path.stat().st_mode & 0o077:
            raise SetupError('platform.env must be private, set permissions to 0600')
        values = literal_env(path)
        if not all(values.get(k) for k in PASSWORDS) or values.get('CFN_NAME') != config.data['platform']['cfn_name']:
            raise SetupError('incomplete or mismatched platform.env, restore the original managed CF credentials')
        return
    defaults = {key: secrets.token_hex(32) for key in PASSWORDS}
    defaults.update(CFN_NAME=config.data['platform']['cfn_name'], CFN_DEV_MODE='True')
    # CF and SCOPE workers ship amd64 images. Use the host architecture for
    # multi-arch databases and the collector.
    defaults['SCOPE_INFRA_PLATFORM'] = 'linux/arm64' if platform.machine() in ('arm64', 'aarch64') else 'linux/amd64'
    lines = (ASSETS / 'platform/.env.example').read_text().splitlines()
    content = [line for line in lines if line.partition('=')[0] not in defaults]
    content.extend(f'{key}={value}' for key, value in defaults.items())
    write_private(path, '\n'.join(content) + '\n', replace=False)


def isolate_environment(config, env):
    # Compose normally lets the invoking shell override --env-file. Never
    # inherit unrelated credentials or remove the other half of this project.
    from .operations import literal_env
    for key in literal_env(config.state / 'platform.env'):
        env.pop(key, None)
    env['COMPOSE_REMOVE_ORPHANS'] = 'false'


def start_platform(config, argv, env, timeout):
    # A cold Compose start can leave only the databases running. Reconcile
    # that same project once within the original budget. Never repeat a
    # registration, an application operation or a known configuration error.
    from .operations import execute
    deadline = time.monotonic() + timeout
    try:
        execute(argv, environment=env, timeout=timeout, cwd=config.root)
    except SetupError as error:
        if error.code != 'native_command' or deadline - time.monotonic() < 5:
            raise
        time.sleep(3)
        execute(argv, environment=env, timeout=max(1, deadline - time.monotonic()), cwd=config.root)


def prepare_template(config):
    env = {'CFN_URL': 'http://ioc-scale-cfn-svc:9002', 'COGNITION_STORE_URL': 'http://ioc-analytics-api:8000',
           'COGNITION_ENGINE_HOST': TEMPLATE, 'GRPC_PORT': '50051', 'HTTP_PORT': '8080',
           'HEALTH_PORT': '8082', 'CE_NAME': 'template-ce', 'ENABLE_NOTIFICATIONS': 'true',
           'TEMPLATE_CE_DECISION': config.data['ce']['decision']}
    service = {'image': 'ghcr.io/ioc-project/ioc-scale-cf-demo-ce/template-ce:latest',
               'platform': 'linux/amd64', 'environment': env, 'restart': 'unless-stopped',
               'ports': ['127.0.0.1:8082:8082'],
               'healthcheck': {'test': ['CMD', '/home/app/.venv/bin/python', '-c',
                                        "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8082/healthz', timeout=3)"],
                               'interval': '4s', 'timeout': '5s', 'retries': 24}}
    write_private(config.state / 'ce-compose.yaml', yaml.safe_dump({'services': {TEMPLATE: service}}))
