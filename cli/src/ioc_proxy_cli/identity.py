# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Canonical owner identities; no registry name or URL joins."""
import re
import hashlib
import json

from .config import text
from .errors import SetupError


def validate_identity(config, value):
    if not isinstance(value, dict) or set(value) - {'workspace', 'mas_id', 'workloads', 'external_destinations'}:
        raise SetupError('invalid canonical identity document')
    if value.get('workspace', 'default') != 'default':
        raise SetupError('identity workspace must be default')
    text(value.get('mas_id'), 'mas_id')
    if not isinstance(value.get('workloads'), list) or not value['workloads']:
        raise SetupError('identity requires complete nonempty workload mappings')
    seen_refs, seen_ids = set(), set()
    for entry in value['workloads']:
        if not isinstance(entry, dict):
            raise SetupError('identity workloads must be mappings')
        kind = entry.get('kind')
        key = {'agent': 'agent_id', 'mcp_server': 'mcp_server_id'}.get(kind)
        if key is None or set(entry) != {'workload_ref', 'kind', key}:
            raise SetupError('each workload requires its own agent or MCP identity')
        ref, identifier = text(entry['workload_ref'], 'workload_ref'), text(entry[key], key)
        if config.data['infra'] == 'docker-compose':
            project = config.data['proxy'].get('project', config.data['name'])
            valid = ref.startswith('compose:' + project + '/service:') and re.fullmatch(r'compose:[a-z0-9_-]+/service:[a-zA-Z0-9_.-]+', ref)
        else:
            namespace = config.data.get('kubernetes', {}).get('namespace')
            valid = namespace and ref.startswith('kubernetes:' + namespace + '/') and re.fullmatch(r'kubernetes:[a-z0-9-]+/(Deployment|StatefulSet|DaemonSet):[a-z0-9.-]+', ref)
        if not valid or ref in seen_refs or (kind, identifier) in seen_ids:
            raise SetupError('workload reference is duplicate, unsupported or outside installation scope')
        seen_refs.add(ref)
        seen_ids.add((kind, identifier))
    destinations = value.get('external_destinations', [])
    if not isinstance(destinations, list):
        raise SetupError('external_destinations must be an array')
    settings = set()
    for entry in destinations:
        if not isinstance(entry, dict) or set(entry) != {'setting', 'agent_id'}:
            raise SetupError('provider destinations require setting and agent_id')
        setting, identifier = text(entry['setting'], 'setting'), text(entry['agent_id'], 'agent_id')
        if setting not in ('AI_GATEWAY_BASE_URL', 'OPENAI_BASE_URL') or setting in settings or ('agent', identifier) in seen_ids:
            raise SetupError('provider identity conflicts with a caller or another setting')
        settings.add(setting)
    return value


def revision(value):
    """Match the upstream IdentityConfig.Revision JSON contract."""
    canonical = {'workspace': 'default', 'mas_id': value['mas_id'], 'workloads': []}
    for member in sorted(value['workloads'], key=lambda m: m['workload_ref']):
        entry = {'workload_ref': member['workload_ref'], 'kind': member['kind']}
        key = 'agent_id' if member['kind'] == 'agent' else 'mcp_server_id'
        entry[key] = member[key]
        canonical['workloads'].append(entry)
    if value.get('external_destinations'):
        canonical['external_destinations'] = [{'setting': m['setting'], 'agent_id': m['agent_id']} for m in sorted(value['external_destinations'], key=lambda m: m['setting'])]
    raw = json.dumps(canonical, separators=(',', ':'), ensure_ascii=False)
    for char, replacement in (('&', '\\u0026'), ('<', '\\u003c'), ('>', '\\u003e'), ('\u2028', '\\u2028'), ('\u2029', '\\u2029')):
        raw = raw.replace(char, replacement)
    return hashlib.sha256(raw.encode()).hexdigest()
