"""Assemble public Helm values for either adapter from shared demo sources."""
import copy
import json
import hashlib
from pathlib import Path

import settings

DEMO = Path(__file__).resolve().parents[1]


def merge(target, patch):
    for key, value in patch.items():
        if isinstance(value, dict) and isinstance(target.get(key), dict):
            merge(target[key], value)
        else:
            target[key] = copy.deepcopy(value)
    return target


def values(images=None, mas_id='', registry=True, stack=True, env=None, activate=True):
    env = settings.environment() if env is None else env
    adapter = env.get('DEMO_ADAPTER', 'envoy')
    if adapter not in ('envoy', 'shadi'):
        raise ValueError('adapter must be envoy or shadi')
    result = settings.expand(json.loads((DEMO / 'helm/values.yaml').read_text()), env)
    result.update(adapter=adapter)
    result['mas']['id'] = mas_id
    result['registry']['enabled'] = registry
    result['stack']['enabled'] = stack
    result['images'] = settings.images(result['images'], env)
    from cf_platform import values as platform_values
    merge(result, platform_values(images=images, env=env))
    if images:
        result['images'].update(images)
    if adapter == 'envoy':
        from envoy import values_overlay
        merge(result, values_overlay(mas_id, env.get('AI_GATEWAY_BASE_URL') or 'https://gateway.example.test/v1', result['images']))
    else:
        from shadi import values_overlay
        result = values_overlay(result, result['images'])
    from mcp_guard import protect
    protect(result, adapter)
    result['configs']['config.json'] = Path(env.get('DEMO_CONTENT_CONFIG') or settings.DEMO / 'config/config.json').read_text()
    cfn = result['workloads']['ioc-scale-cfn-svc']['podSpec']['containers'][0]
    cfn['env'] = [e for e in cfn['env'] if e['name'] != 'CFN_NAME'] + [{'name': 'CFN_NAME', 'value': env.get('CFN_NAME') or 'noa-minikube'}]
    ce = result['workloads']['ioc-scale-cf-demo-ce']['podSpec']['containers'][0]
    ce_env = {e['name']: e for e in ce['env']}
    for key, default in {'CE_NAME': 'noa-demo-ce', 'CE_CONTEXT_WAIT': '1s'}.items():
        ce_env[key] = {'name': key, 'value': env.get(key) or default}
    for key in ('CE_CONTEXT_ATTEMPTS', 'CE_CONTEXT_RETRY_WAIT'):
        if env.get(key):
            ce_env[key] = {'name': key, 'value': env[key]}
    for key, value in {'LOG_FORMAT': env.get('DEMO_CE_LOG_FORMAT') or 'console',
                       'LOG_LEVEL': env.get('LOG_LEVEL') or 'info',
                       'NO_COLOR': env.get('NO_COLOR') or ''}.items():
        ce_env[key] = {'name': key, 'value': str(value)}
    ce['env'] = list(ce_env.values())
    runtime = settings.runtime(env, adapter)
    for name, workload in result['workloads'].items():
        for container in workload['podSpec']['containers']:
            entries = {e['name']: e for e in container.get('env', [])}
            if adapter == 'shadi' and name.startswith('noa') and container['name'] == 'app':
                entries['NOA_DECISION_TIMEOUT'] = {'name': 'NOA_DECISION_TIMEOUT', 'value': runtime['CF_ENFORCEMENT_TIMEOUT']}
                container['env'] = list(entries.values())
            # Proxy/verifier owns enforcement settings; never put these on the MAS.
            if name in ('envoy', 'enforcement-shadi-verifier'):
                entries.update({k: {'name': k, 'value': v} for k, v in runtime.items()})
                container['env'] = list(entries.values())
        if (not mas_id or not activate) and (name.startswith('noa') or name in ('envoy', 'enforcement-shadi-verifier')):
            workload['replicas'] = 0
    if (not mas_id or not activate) and env.get('DEMO_BOOTSTRAP', 'yes') == 'no':
        result['workloads']['ioc-scale-cf-demo-ce']['replicas'] = 0
    for name in ('envoy', 'ioc-scale-cf-demo-ce'):
        if name in result['workloads']:
            keys = ('envoy.yaml', 'envoy-sidecar-spec.yaml') if name == 'envoy' else ('config.json',)
            bound = {'mas_id': mas_id, 'configs': {key: result['configs'].get(key) for key in keys}}
            digest = hashlib.sha256(json.dumps(bound, sort_keys=True).encode()).hexdigest()
            result['workloads'][name]['podAnnotations'] = {'checksum/demo-config': digest}
    return settings.expand(result, env)
