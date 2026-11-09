# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Minikube-owned literal environment, image selectors and public settings."""
import json
import os
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / 'scripts/lib'))
from literal_dotenv import load as load_dotenv
DEMO = Path(__file__).resolve().parents[1]
DEFAULTS = json.loads((DEMO / 'config/defaults.json').read_text())
RUNTIME_KEYS = ('CF_ENFORCEMENT_TIMEOUT', 'AUDIT_JOURNAL_QUEUE_CAPACITY',
                'AUDIT_JOURNAL_RPC_TIMEOUT', 'MAX_MEDIATED_BODY_BYTES',
                'AUDIT_CAPTURE_MAX_BYTES', 'AUDIT_REDACT_PATTERNS',
                'LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR')
ENFORCEMENT_IMAGES = {'mediation-core': 'MEDIATION_CORE_IMAGE', 'explorer': 'FRONTEND_IMAGE',
                      'plugin': 'SIDECAR_IMAGE', 'wasm': 'TRACEPARENT_WASM_IMAGE',
                      'operator': 'OPERATOR_IMAGE', 'shadi-verifier': 'SHADI_VERIFIER_IMAGE',
                      'shadi-host': 'SHADI_HOST_IMAGE', 'slim-mcp-host': 'SLIM_MCP_HOST_IMAGE',
                      'mcp-guard': 'MCP_GUARD_IMAGE'}


def journal(env):
    selected = env.get('NOA_K8S_JOURNAL_TLS', 'false')
    if selected not in ('true', 'false'):
        raise ValueError('NOA_K8S_JOURNAL_TLS must be true or false')
    if selected == 'false':
        return {}
    if env.get('DEMO_ADAPTER', 'envoy') != 'envoy':
        raise ValueError('NOA_K8S_JOURNAL_TLS currently qualifies only Envoy')
    writers = ('noa', 'noa-moderator', 'noa-mcp', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent')
    return {'serverSecret': 'noa-journal-server', 'serverName': 'journal.noa.local',
            'writerIdentities': ','.join('spiffe://noa.local/journal/' + name for name in writers)}


def journal_client(directory='/journal'):
    return {'AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL': 'false',
            'AUDIT_JOURNAL_TLS_CA_FILE': directory + '/ca.crt',
            'AUDIT_JOURNAL_TLS_CERT_FILE': directory + '/tls.crt',
            'AUDIT_JOURNAL_TLS_KEY_FILE': directory + '/tls.key',
            'AUDIT_JOURNAL_TLS_SERVER_NAME': 'journal.noa.local'}


def enforcement_selection(env):
    """Use the shared deployment resolver; never acquire images during rendering."""
    script = '''source "$1"
file_count="$2"
shift 2
ENFORCEMENT_ENV_FILES=("${@:1:file_count}")
ENFORCEMENT_LOCAL_ENV_FILES=("${ENFORCEMENT_ENV_FILES[@]}")
shift "$file_count"
ENFORCEMENT_DISABLE_LEGACY_IMAGES=true
mode="$(enforcement_setting DEMO_IMAGES)"
enforcement_resolve_images "${mode:-local}" || exit $?
printf '%s\\n' "$ENFORCEMENT_IMAGE_MODE"
for key in "$@"; do printf '%s\\n' "${!key}"; done
'''
    shell = env.get('_enforcement_shell', env)
    files = env.get('_enforcement_files', [])
    # environment(environ=...) and direct callers supply the whole shell scope;
    # never reintroduce process image overrides that were deliberately omitted.
    process_env = {'PATH': os.environ.get('PATH', os.defpath)} | {k: str(v) for k, v in shell.items() if isinstance(v, (str, int))}
    result = subprocess.run(['bash', '-c', script, 'image-resolver',
                             str(ROOT / 'scripts/lib/enforcement-images.sh'), str(len(files)), *files,
                             *ENFORCEMENT_IMAGES.values()],
                            env=process_env, capture_output=True, text=True, check=True)
    lines = result.stdout.splitlines()
    return lines[0], dict(zip(ENFORCEMENT_IMAGES, lines[1:], strict=True))


def environment(path=None, environ=None):
    """Load only the native owner file, followed by explicit shell inputs."""
    shell = dict(os.environ if environ is None else environ)
    selected = path or shell.get('NOA_K8S_LLM_ENV') or DEMO / 'config/.env'
    files = [Path(selected)]
    result = load_dotenv(files)
    result.update(shell)
    if result.get('DEMO_IDENTITY_FILE'):
        result['ADAPTER_IDENTITY_CONFIG'] = result['DEMO_IDENTITY_FILE']
    result['_enforcement_files'] = [str(file) for file in files]
    result['_enforcement_shell'] = shell
    result.setdefault('NOA_LLM_MODEL', 'azure/gpt-4o')
    return result


def images(base, env):
    base = expand(base, env)
    refs = {key: value if isinstance(value, str) else value['repository'] + ':' + (value.get('tag') or 'latest') for key, value in base.items()}
    cf = env.get('CF_REGISTRY') or 'ghcr.io/cisco-eti'
    for key, repository, tag_key, default in (
        ('cf-db', 'ioc-scale-db', 'IOC_SCALE_DB_TAG', '0.2.0'),
        ('mgmt', 'ioc-scale-cf-mgmt-svc', 'CF_MGMT_SVC_TAG', 'latest'),
        ('cfn', 'ioc-scale-cfn-svc', 'CFN_SVC_TAG', 'latest')):
        refs[key] = cf + '/' + repository + ':' + (env.get(tag_key) or default)
    refs['oxp'] = env.get('OXP_API_IMAGE') or (env.get('OXP_REGISTRY') or 'ghcr.io/cisco-eti/oxp/container-images') + '/ioc-analytics-api:' + (env.get('OXP_API_IMG_TAG') or 'latest')
    refs['noa'] = env.get('DEMO_MAS_IMAGE') or refs.get('noa', DEFAULTS['mas_image'])
    event_repository, event_tag = DEFAULTS['event_exporter_image'].rsplit(':', 1)
    event_registry = env.get('OXP_REGISTRY') or event_repository.rsplit('/', 1)[0]
    refs['event-exporter'] = env.get('DEMO_EVENT_EXPORTER_IMAGE') or (
        event_registry + '/event-exporter:' + (env.get('NOA_EVENT_EXPORTER_TAG') or event_tag)
        if any(env.get(key) for key in ('OXP_REGISTRY', 'NOA_EVENT_EXPORTER_TAG'))
        else refs.get('event-exporter', DEFAULTS['event_exporter_image']))
    refs['demo-ce'] = cf + '/ioc-scale-cf-demo-ce/demo-ce:' + (env.get('CF_DEMO_CE_TAG') or DEFAULTS['demo_ce_tag'])
    mode, enforcement = enforcement_selection(env)
    if mode == 'local':
        # Native build targets can differ from the reusable Docker images (the
        # Kubernetes operator omits Docker CLI; its plugin targets native Istio).
        # Never overwrite their generic tags just by running this demo's build.
        configured = load_dotenv(env.get('_enforcement_files', []))
        shell = env.get('_enforcement_shell', env)
        configured.update({key: value for key, value in shell.items()
                           if isinstance(value, str) and value})
        for key, setting in ENFORCEMENT_IMAGES.items():
            if not configured.get(setting):
                tag = enforcement[key].rsplit(':', 1)[1]
                enforcement[key] = 'ioc-noa-mini-kube-' + key + ':' + tag
    refs.update(enforcement)
    for key in refs:
        refs[key] = env.get('NOA_K8S_IMAGE_' + key.upper().replace('-', '_')) or refs[key]
    return refs


def runtime(env, adapter='envoy'):
    defaults = {'CF_ENFORCEMENT_TIMEOUT': '2s', 'AUDIT_JOURNAL_QUEUE_CAPACITY': '256',
                'AUDIT_JOURNAL_RPC_TIMEOUT': '2s', 'MAX_MEDIATED_BODY_BYTES': '65536',
                'AUDIT_CAPTURE_MAX_BYTES': '4096' if adapter == 'shadi' else '65536',
                'AUDIT_REDACT_PATTERNS': '[]', 'LOG_FORMAT': 'console',
                'LOG_LEVEL': 'info', 'NO_COLOR': ''}
    return {**{key: str(env.get(key) or defaults[key]) for key in RUNTIME_KEYS},
            'CF_ENFORCEMENT_ADDRESS': 'ioc-scale-cfn-svc.ioc-noa-demo.svc.cluster.local:9003',
            'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true'}



def expand(value, env):
    """Resolve Compose-style public ${VAR:-default} expressions as data."""
    if isinstance(value, dict):
        return {key: expand(item, env) for key, item in value.items()}
    if isinstance(value, list):
        return [expand(item, env) for item in value]
    if not isinstance(value, str):
        return value
    pattern = re.compile(r'\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:-|-|:\?)([^{}]*))?\}')
    def replace(match):
        name, operator, fallback = match.groups()
        if re.search(r'(PASSWORD|TOKEN|SECRET|API_KEY|PRIVATE_KEY)', name) or name == 'RABBITMQ_URL':
            raise ValueError('Sensitive environment setting must use a Kubernetes Secret: ' + name)
        present = name in env and (operator == '-' or bool(env[name]))
        if present:
            return str(env[name])
        if operator == ':?':
            raise ValueError('Required public environment setting: ' + name)
        return fallback or ''
    for _ in range(12):
        rendered = pattern.sub(replace, value)
        if rendered == value:
            if re.search(r'\$\{(?!env:)', value):
                raise ValueError('Unresolved public environment expression')
            return value
        value = rendered
    raise ValueError('Public environment interpolation is recursive')
