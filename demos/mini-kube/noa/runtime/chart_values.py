# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Assemble public Helm values from Minikube-owned adapter and platform inputs."""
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


def values(images=None, mas_id='', registry=True, stack=True, env=None, activate=True, ce_active=False):
    env = settings.environment() if env is None else env
    adapter = env.get('DEMO_ADAPTER', 'envoy')
    if adapter not in ('envoy', 'shadi', 'openshell'):
        raise ValueError('adapter must be envoy, shadi or openshell')
    result = settings.expand(yaml.safe_load((DEMO / 'helm/values.yaml').read_text()), env)
    import names
    result.update(adapter=adapter, deploymentPrefix=names.prefix(env))
    result['mas']['id'] = mas_id
    result['registry']['enabled'] = registry
    result['stack']['enabled'] = stack
    result['images'] = settings.images(result['images'], env)
    from cf_platform import values as platform_values
    merge(result, platform_values(images=images, env=env))
    if adapter == 'shadi':
        from shadi import values_overlay
        result = values_overlay(result, result['images'])
    if adapter == 'openshell':
        from openshell_runtime import values_overlay
        result = values_overlay(result, result['images'])
    # Public provider destination stays in the native application settings.
    # The trusted controller reads it without resolving Kubernetes Secret data.
    for name, workload in result['workloads'].items():
        if name.startswith('noa') and name != 'noa-ui':
            for container in workload.get('podSpec', {}).get('containers', []):
                for entry in container.get('env', []):
                    if entry['name'] == 'AI_GATEWAY_BASE_URL':
                        entry.pop('valueFrom', None)
                        entry['value'] = env.get('NOA_K8S_APPLICATION_LLM_BASE_URL') or env.get('AI_GATEWAY_BASE_URL') or 'https://gateway.example.test/v1'
    import protected
    protected.configure(result, env)
    from mcp_guard import protect
    if adapter != 'openshell':
        protect(result, adapter)
    if env.get('DEMO_CONTENT_CONFIG'):
        raise ValueError('DEMO_CONTENT_CONFIG cannot override the native canonical identity policy')
    if mas_id and env.get('ADAPTER_IDENTITY_CONFIG'):
        import identity
        result['configs']['config.json'] = identity.policy((DEMO / 'helm/files/config.json').read_text(), identity.config(mas_id,env), adapter, env)
    else:
        result['configs']['config.json'] = json.dumps({'rules': [], 'content_rules': []})
    # Only documented public selectors enter Helm; credentials remain Secret refs.
    result['environment'] = {key: str(env[key]) for key in ('CFN_NAME',) if env.get(key)}
    ce_keys = ('CE_NAME', 'CE_CONTEXT_WAIT', 'CE_CONTEXT_ATTEMPTS',
               'CE_CONTEXT_RETRY_WAIT', 'CE_EVENT_SERVICE', 'DEMO_CE_LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR')
    result['ceEnvironment'] = {key: str(env[key]) for key in ce_keys if env.get(key)}
    # Package this native demo's application execution instrumentation.
    result['configs']['execution.py'] = (DEMO / 'helm/files/execution.py').read_text()
    result['configs']['ingress.py'] = (DEMO / 'application/noa_demo/ingress.py').read_text()
    runtime = settings.runtime(env, adapter)
    result['environment'].update({key: value for key, value in runtime.items() if key.startswith('CF_ENFORCEMENT_')})
    for name, workload in result['workloads'].items():
        for container in workload.get('podSpec', {}).get('containers', []):
            entries = {e['name']: e for e in container.get('env', [])}
            if adapter == 'shadi' and name.startswith('noa') and container['name'] == 'app':
                entries['NOA_DECISION_TIMEOUT'] = {'name': 'NOA_DECISION_TIMEOUT', 'value': runtime['CF_ENFORCEMENT_TIMEOUT']}
                container['env'] = list(entries.values())
        if adapter == 'openshell' and name in ('noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent','noa-mcp'):
            workload['replicas'] = 0
        elif (not mas_id or not activate) and name.startswith('noa'):
            workload['replicas'] = 0
    if not mas_id or (not activate and not ce_active) or not env.get('ADAPTER_IDENTITY_CONFIG'):
        result['workloads']['ioc-scale-cf-demo-ce']['replicas'] = 0
    for name in ('noa', 'noa-moderator', 'noa-mcp', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'):
        if name in result['workloads'] and adapter != 'openshell':
            keys = ('ingress.py',) if name == 'noa' and adapter == 'envoy' else ('execution.py',)
            bound = {'mas_id': mas_id, 'configs': {key: result['configs'].get(key) for key in keys}}
            digest = hashlib.sha256(json.dumps(bound, sort_keys=True).encode()).hexdigest()
            result['workloads'][name].setdefault('podAnnotations', {})['checksum/demo-config'] = digest
    return settings.expand(result, env)
