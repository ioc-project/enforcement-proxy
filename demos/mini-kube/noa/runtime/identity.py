# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Strict owner-declared canonical IDs; no registry reads or name resolution."""
from pathlib import Path
import json
import unicodedata
import yaml
import names

NAMESPACE = 'ioc-noa-demo'


class _IdentityLoader(yaml.SafeLoader):
    pass


def _mapping(loader, node, deep=False):
    result = {}
    for key_node, value_node in node.value:
        key = loader.construct_object(key_node, deep=deep)
        if key in result:
            raise ValueError()
        result[key] = loader.construct_object(value_node, deep=deep)
    return result


_IdentityLoader.add_constructor(yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, _mapping)


def _identifier(value):
    return (isinstance(value, str) and bool(value) and value == value.strip() and '${' not in value
            and not any(unicodedata.category(c) == 'Cc' for c in value))


def config(mas_id=None, env=None):
    env = {} if env is None else env
    configured = env.get('ADAPTER_IDENTITY_CONFIG', '')
    if not configured or not Path(configured).is_absolute():
        raise ValueError('ADAPTER_IDENTITY_CONFIG must select an existing absolute owner identity file')
    try:
        with Path(configured).open('rb') as source:
            raw = source.read(1024 * 1024 + 1)
        if len(raw) > 1024 * 1024:
            raise ValueError()
        result = yaml.load(raw, Loader=_IdentityLoader)
        if not isinstance(result, dict) or set(result) - {'workspace', 'mas_id', 'workloads', 'external_destinations'}:
            raise ValueError()
        if result.get('workspace', 'default') != 'default' or not _identifier(result.get('mas_id')):
            raise ValueError()
        if mas_id is not None and result['mas_id'] != mas_id:
            raise ValueError()
        if not isinstance(result.get('workloads'), list):
            raise ValueError()
        references, identities = set(), set()
        for item in result['workloads']:
            if not isinstance(item, dict) or set(item) - {'workload_ref', 'kind', 'agent_id', 'mcp_server_id'}:
                raise ValueError()
            reference, kind = item.get('workload_ref', ''), item.get('kind')
            key = 'agent_id' if kind == 'agent' else 'mcp_server_id' if kind == 'mcp_server' else ''
            other = 'mcp_server_id' if kind == 'agent' else 'agent_id'
            value = item.get(key)
            prefix = 'kubernetes:' + NAMESPACE + '/Deployment:'
            if (not key or not _identifier(value) or other in item or not isinstance(reference, str)
                    or not reference.startswith(prefix) or not reference[len(prefix):]
                    or any(c in reference[len(prefix):] for c in '/\\ \t\r\n')
                    or reference in references or (kind, value) in identities):
                raise ValueError()
            references.add(reference)
            identities.add((kind, value))
        if not isinstance(result.get('external_destinations',[]),list):
            raise ValueError()
        settings = set()
        for item in result.get('external_destinations', []):
            if (not isinstance(item, dict) or set(item) != {'setting', 'agent_id'}
                    or item['setting'] not in ('AI_GATEWAY_BASE_URL', 'OPENAI_BASE_URL')
                    or not _identifier(item['agent_id']) or item['setting'] in settings
                    or ('agent', item['agent_id']) in identities):
                raise ValueError()
            settings.add(item['setting'])
            identities.add(('agent', item['agent_id']))
        return result
    except (OSError, ValueError, TypeError, yaml.YAMLError):
        raise ValueError('owner identity configuration is invalid, incomplete or outside the demo namespace') from None


def demo_config(mas_id=None, env=None):
    """The demo requires every local role; the controller's generic schema stays separate."""
    env = {} if env is None else env
    result = config(mas_id, env)
    if not result['workloads']:
        return result  # Explicit safe retirement is a complete desired revision.
    expected = {'noa': 'agent', 'noa-moderator': 'agent', 'noa-schedule-agent': 'agent', 'noa-itinerary-agent': 'agent',
                'noa-concierge-agent': 'agent', 'noa-mcp': 'mcp_server'}
    prefix = 'kubernetes:' + NAMESPACE + '/Deployment:'
    actual = {item['workload_ref']: item['kind'] for item in result['workloads']}
    if actual != {prefix + names.deployment(name, env): kind for name, kind in expected.items()}:
        raise ValueError('complete canonical demo identity requires every exact workload and resource kind')
    providers = result.get('external_destinations', [])
    if len(providers) != 1 or providers[0]['setting'] != 'AI_GATEWAY_BASE_URL':
        raise ValueError('complete canonical demo identity requires the provider destination')
    return result


def projection(supplied, adapter, env=None):
    if adapter not in ('envoy', 'openshell'):
        raise ValueError('adapter must be envoy or openshell')
    from copy import deepcopy
    result = deepcopy(supplied)
    if adapter == 'openshell':
        ingress = 'kubernetes:' + NAMESPACE + '/Deployment:' + names.deployment('noa', env)
        result['workloads'] = [item for item in result['workloads'] if item['workload_ref'] != ingress]
    return result


def entry(mas_id, env=None, adapter='envoy'):
    return {'namespace': NAMESPACE, 'adapter': adapter,
            'identity': json.dumps(projection(config(mas_id, env), adapter, env), sort_keys=True)}


def policy(raw, supplied, adapter, env=None):
    """Bind the demo's explicit local roles to owner IDs, without registry reads."""
    prefix = 'kubernetes:' + NAMESPACE + '/Deployment:'
    members = {item['workload_ref']: item.get('agent_id') or item.get('mcp_server_id')
               for item in supplied['workloads']}
    roles = {name: members.get(prefix + names.deployment(deployment, env)) for name, deployment in {
        'moderator': 'noa-moderator',
        'caller': 'noa',
        'schedule_agent': 'noa-schedule-agent', 'itinerary_agent': 'noa-itinerary-agent',
        'concierge_agent': 'noa-concierge-agent', 'mcp': 'noa-mcp'}.items()}
    roles['llm'] = next((item['agent_id'] for item in supplied.get('external_destinations', [])
                         if item['setting'] == 'AI_GATEWAY_BASE_URL'), None)
    result = json.loads(raw)
    for table in ('rules', 'content_rules'):
        bound = []
        for rule in result.get(table, []):
            usable = True
            for field in ('sources', 'destinations'):
                if field not in rule:
                    continue
                values = []
                for token in rule[field]:
                    if not isinstance(token, str) or not token.startswith('${noa.') or not token.endswith('}'):
                        raise ValueError('default demo policy must select explicit local role tokens')
                    role = token[len('${noa.'):-1]
                    if role not in roles:
                        raise ValueError('default demo policy contains an unsupported local role')
                    if roles[role] is None:
                        usable = False
                    else:
                        values.append(roles[role])
                rule[field] = values
            if usable:
                bound.append(rule)
        result[table] = bound
    return json.dumps(result, sort_keys=True)
