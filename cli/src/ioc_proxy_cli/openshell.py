# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Project v2 inputs onto the existing native OpenShell controllers."""
from decimal import Decimal
from pathlib import Path
import re
from urllib.parse import urlsplit

from .config import text
from .errors import SetupError
from .onboarding import dns_label, endpoint, fields


COMMON = {'CF_ENFORCEMENT_TIMEOUT', 'CF_ENFORCEMENT_ALLOW_PLAINTEXT',
          'MAX_MEDIATED_BODY_BYTES', 'AUDIT_CAPTURE_MAX_BYTES', 'AUDIT_RPC_TIMEOUT',
          'AUDIT_QUEUE_CAPACITY', 'OPENSHELL_MIDDLEWARE_IMAGE'}
TRUST = {'OPENSHELL_CLI_CONFIG_DIRECTORY', 'OPENSHELL_GATEWAY_PUBLIC_KEY_FILE',
         'OPENSHELL_MIDDLEWARE_TLS_DIRECTORY'}
GATEWAY = TRUST | {'OPENSHELL_GATEWAY', 'OPENSHELL_GATEWAY_ENDPOINT', 'OPENSHELL_GATEWAY_ID'}
DOCKER = GATEWAY | {'OPENSHELL_MIDDLEWARE_NAME', 'OPENSHELL_MIDDLEWARE_AUDIENCE',
                    'OPENSHELL_MIDDLEWARE_PORT', 'OPENSHELL_MIDDLEWARE_TLS_SERVER_NAME',
                    'OPENSHELL_MIDDLEWARE_TIMEOUT', 'OPERATOR_DOCKER_IMAGE', 'LOG_FORMAT', 'LOG_LEVEL'}
CLUSTER = {'OPENSHELL_CLIENT_IMAGE', 'OPENSHELL_CF_TLS_SECRET'}


def milliseconds(value, key):
    match = re.fullmatch(r'([0-9]+(?:\.[0-9]+)?)(ms|s)', value)
    if not match or len(value) > 24:
        raise SetupError(key + ' requires a duration in ms or s')
    return Decimal(match[1]) * (1000 if match[2] == 's' else 1)


def native_inputs(runtime, proxy, project):
    docker = runtime['type'] == 'docker-compose'
    allowed = COMMON | (DOCKER if docker else CLUSTER)
    raw = fields(proxy.get('environment', {}), allowed, 'proxy.environment')
    # Image names are visible in CLI output. Never copy arbitrary secrets
    # into a public field through a YAML environment reference.
    for key, value in raw.items():
        if '$' in text(value, key) and value != '${' + key + '}':
            raise SetupError(key + ' must reference only its own environment variable')
    env = {key: endpoint(value, key) for key, value in raw.items()}
    if env.get('CF_ENFORCEMENT_ALLOW_PLAINTEXT', 'false') not in ('true', 'false'):
        raise SetupError('CF_ENFORCEMENT_ALLOW_PLAINTEXT requires true or false as a string')
    for key, value in env.items():
        if any(char in value for char in "'\"\\\x00") or value.startswith('-'):
            raise SetupError('invalid OpenShell environment value for ' + key)
    deadline = milliseconds(env.get('CF_ENFORCEMENT_TIMEOUT', '2s'), 'CF_ENFORCEMENT_TIMEOUT')
    timeout = milliseconds(env.get('OPENSHELL_MIDDLEWARE_TIMEOUT', '4s' if docker else '3s'),
                           'OPENSHELL_MIDDLEWARE_TIMEOUT')
    if not Decimal('0.000001') <= deadline < timeout <= 30000:
        raise SetupError('OpenShell requires a positive CF deadline below the middleware timeout (at most 30s)')
    if docker:
        return compose_inputs(runtime, proxy, project, env)
    return cluster_inputs(runtime, proxy, env)


def check_trust(env):
    for key in sorted(TRUST):
        path = Path(env[key])
        if not (path.is_file() if key.endswith('_FILE') else path.is_dir()):
            raise SetupError('OpenShell trust input is missing or has the wrong type: ' + key)


def compose_inputs(runtime, proxy, project, env):
    for key in sorted(GATEWAY):
        if key not in env:
            raise SetupError('proxy.environment requires ' + key)
    for key in TRUST:
        path = Path(env[key])
        scope = path.parent if key.endswith('_FILE') else path
        if (not path.is_absolute() or str(path) != env[key] or '..' in path.parts
                or env[key].startswith('//') or scope == Path('/')):
            raise SetupError(key + ' requires a clean absolute path with a scoped trust directory')
    for key in ('OPENSHELL_GATEWAY', 'OPENSHELL_MIDDLEWARE_NAME'):
        if key in env and (env[key] in ('.', '..') or not re.fullmatch('[A-Za-z0-9_.-]{1,128}', env[key])):
            raise SetupError('invalid ' + key)
    try:
        url = urlsplit(env['OPENSHELL_GATEWAY_ENDPOINT'])
        if (url.scheme != 'https' or not url.hostname or url.username is not None
                or url.path or url.query or url.fragment or url.port == 0 or url.netloc.endswith(':')
                or '?' in env['OPENSHELL_GATEWAY_ENDPOINT'] or '#' in env['OPENSHELL_GATEWAY_ENDPOINT']):
            raise ValueError()
    except ValueError:
        raise SetupError('OPENSHELL_GATEWAY_ENDPOINT requires an HTTPS origin') from None
    port = env.get('OPENSHELL_MIDDLEWARE_PORT', '15091')
    if not re.fullmatch('[0-9]{1,5}', port) or not 1 <= int(port) <= 65535:
        raise SetupError('invalid OPENSHELL_MIDDLEWARE_PORT')
    env.setdefault('CF_ENFORCEMENT_ALLOW_PLAINTEXT', 'false')
    env.setdefault('MAX_MEDIATED_BODY_BYTES', '1048576')
    env.setdefault('AUDIT_CAPTURE_MAX_BYTES', '65536')
    env['AUDIT_REDACT_PATTERNS'] = r'["(?i)token=[^&\\s]+","(?i)\"token\"\\s*:\\s*\"[^\"]+\""]'
    env['ENFORCEMENT_FAILURE_POSTURE'] = 'fail_closed'
    options = {'compose_files': [text(runtime.get('file'), 'runtime.file')], 'project': project,
               'images': proxy.get('images', 'pull'), 'check_compatibility': True}
    return options, env, None


def cluster_inputs(runtime, proxy, env):
    fields(runtime, {'type', 'context', 'namespace', 'operator_namespace', 'release', 'manifests'}, 'runtime')
    if 'images' in proxy:
        raise SetupError('OpenShell Kubernetes uses digest-pinned images instead of proxy.images')
    flags = fields(proxy.get('openshell', {}), {'cni_qualified', 'agent_sandbox_installed'}, 'proxy.openshell')
    for key in ('cni_qualified', 'agent_sandbox_installed'):
        if flags.get(key) is not True:
            raise SetupError('OpenShell requires explicit qualification of proxy.openshell.' + key)
    for key in ('OPENSHELL_CLIENT_IMAGE', 'OPENSHELL_MIDDLEWARE_IMAGE'):
        if not re.fullmatch(r'[^\s@]+@sha256:[a-f0-9]{64}', env.get(key, '')):
            raise SetupError(key + ' requires an immutable sha256 digest')
    if 'OPENSHELL_CF_TLS_SECRET' in env and not dns_label(env['OPENSHELL_CF_TLS_SECRET']):
        raise SetupError('invalid OPENSHELL_CF_TLS_SECRET')
    if env.get('CF_ENFORCEMENT_ALLOW_PLAINTEXT') == 'true' and 'OPENSHELL_CF_TLS_SECRET' in env:
        raise SetupError('cannot combine a CF TLS Secret with plaintext')
    kube = {'context': text(runtime.get('context'), 'runtime.context'),
            'namespace': text(runtime.get('namespace'), 'runtime.namespace')}
    for key in ('namespace', 'operator_namespace', 'release'):
        if key in runtime:
            if not dns_label(runtime[key]) or (key == 'release' and len(runtime[key]) > 53):
                raise SetupError('invalid runtime.' + key)
            kube[key] = runtime[key]
    options = {'check_compatibility': True, 'openshell': dict(flags)}
    if 'manifests' in runtime:
        options['application_files'] = runtime['manifests']
    return options, env, kube


def helm_values(config):
    flags = config.data['proxy']['openshell']
    runtime = dict(config.inline_environment)
    if 'OPENSHELL_CF_TLS_SECRET' in runtime:
        runtime.update(CF_ENFORCEMENT_TLS_CA_FILE='/run/cfn-tls/ca.crt',
                       CF_ENFORCEMENT_TLS_CERT_FILE='/run/cfn-tls/tls.crt',
                       CF_ENFORCEMENT_TLS_KEY_FILE='/run/cfn-tls/tls.key')
    return {'openshell': {'cniQualified': flags['cni_qualified'],
                          'agentSandboxInstalled': flags['agent_sandbox_installed']},
            'operator': {'runtime': runtime, 'development': {
                'allowInsecure': runtime.get('CF_ENFORCEMENT_ALLOW_PLAINTEXT') == 'true'}}}
