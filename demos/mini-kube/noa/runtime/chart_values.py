"""Assemble public Helm values for either adapter from shared demo sources."""
import copy
import json
import hashlib
import yaml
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
    result = settings.expand(yaml.safe_load((DEMO / 'helm/values.yaml').read_text()), env)
    result.update(adapter=adapter)
    result['journal'] = settings.journal(env)
    result['mas']['id'] = mas_id
    result['registry']['enabled'] = registry
    result['stack']['enabled'] = stack
    result['images'] = settings.images(result['images'], env)
    from cf_platform import values as platform_values
    merge(result, platform_values(images=images, env=env))
    if adapter == 'envoy':
        from envoy import values_overlay
        merge(result, values_overlay(mas_id, env.get('AI_GATEWAY_BASE_URL') or 'https://gateway.example.test/v1', result['images']))
    else:
        from shadi import values_overlay
        result = values_overlay(result, result['images'])
    import protected
    protected.configure(result, env)
    from mcp_guard import protect
    protect(result, adapter)
    result['configs']['config.json'] = Path(env.get('DEMO_CONTENT_CONFIG') or settings.DEMO / 'config/config.json').read_text()
    # Only documented public selectors enter Helm; credentials remain Secret refs.
    result['environment'] = {key: str(env[key]) for key in ('CFN_NAME', 'AUDIT_PERSISTENCE_MODE') if env.get(key)}
    ce_keys = ('CE_NAME', 'CE_CONTEXT_WAIT', 'CE_CONTEXT_ATTEMPTS',
               'CE_CONTEXT_RETRY_WAIT', 'CE_EVENT_SERVICE', 'DEMO_CE_LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR')
    result['ceEnvironment'] = {key: str(env[key]) for key in ce_keys if env.get(key)}
    result['configs']['execution.py'] = (settings.DEMO / 'runtime/noa_demo/execution.py').read_text()
    runtime = settings.runtime(env, adapter)
    if result['journal']:
        gateway = result['workloads']['envoy']['podSpec']
        gateway.setdefault('securityContext', {})['fsGroup'] = 65532
        gateway['volumes'].append({'name': 'journal', 'secret': {'secretName': 'noa-journal-envoy', 'defaultMode': 0o440}})
        gateway['containers'][0]['volumeMounts'].append({'name': 'journal', 'mountPath': '/journal', 'readOnly': True})
        entries = {e['name']: e for e in gateway['containers'][0]['env']}
        entries.update({k: {'name': k, 'value': v} for k, v in settings.journal_client().items()})
        gateway['containers'][0]['env'] = list(entries.values())
    for name, workload in result['workloads'].items():
        for container in workload.get('podSpec', {}).get('containers', []):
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
    for name in ('envoy', 'noa', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'):
        if name in result['workloads']:
            keys = ('envoy.yaml', 'envoy-sidecar-spec.yaml') if name == 'envoy' else ('execution.py',)
            bound = {'mas_id': mas_id, 'configs': {key: result['configs'].get(key) for key in keys}}
            digest = hashlib.sha256(json.dumps(bound, sort_keys=True).encode()).hexdigest()
            result['workloads'][name]['podAnnotations'] = {'checksum/demo-config': digest}
    return settings.expand(result, env)
