# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit management operations and resumable canonical registration."""
import hashlib
import http.client
import json
import os
import re
import time
from urllib.error import HTTPError, URLError
from urllib.parse import quote, unquote, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener
import uuid

import yaml

from .config import document, text
from .errors import SetupError
from .identity import validate_identity
from .state import locked, save, write_private


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class Management:
    def __init__(self, base, *, token=None, timeout=10):
        parsed = urlsplit(text(base, 'management_url'))
        if parsed.scheme not in ('http', 'https') or not parsed.hostname or parsed.username or parsed.password or parsed.query or parsed.fragment:
            raise SetupError('invalid management endpoint')
        self.base, self.token, self.timeout = base.rstrip('/'), token, timeout
        self.origin = self.base
        self.opener = build_opener(NoRedirect)

    @classmethod
    def for_config(cls, config):
        platform = config.data['platform']
        token = None if config.managed_compose else os.environ.get(platform.get('token_env', 'IOC_PROXY_CLI_TOKEN'))
        client = cls(platform.get('management_url'), token=token)
        if platform.get('management_origin'):
            origin = text(platform['management_origin'], 'platform.management_origin')
            kube = config.data.get('kubernetes', {})
            namespace = text(platform.get('namespace', kube.get('namespace')), 'platform.namespace')
            prefix = 'kubernetes:' + text(kube.get('context'), 'kubernetes.context') + '/namespace:' + namespace + '/service:'
            pattern = re.escape(prefix) + r'([a-z0-9][a-z0-9-]*):([0-9]+)'
            match = re.fullmatch(pattern, origin)
            if (config.data['infra'] != 'kubernetes' or urlsplit(client.base).hostname not in ('127.0.0.1', 'localhost', '::1') or
                    match is None or not 1 <= int(match[2]) <= 65535):
                raise SetupError('management_origin requires an explicit service in the selected Kubernetes context through a local forward')
            client.origin = origin
        return client

    def call(self, path, method='GET', body=None, *, accept=()):
        parsed = urlsplit(path)
        decoded = unquote(parsed.path)
        if parsed.scheme or parsed.netloc or parsed.query or parsed.fragment or not path.startswith('/api/') or '..' in decoded.split('/') or '\\' in decoded:
            raise SetupError('management request requires a local /api/ path without traversal')
        headers = {'Content-Type': 'application/json', 'Accept': 'application/json'}
        if self.token:
            headers['Authorization'] = 'Bearer ' + self.token
        request = Request(self.base + path, method=method, headers=headers,
                          data=None if body is None else json.dumps(body).encode())
        try:
            with self.opener.open(request, timeout=self.timeout) as response:
                raw = response.read(4 * 1024 * 1024 + 1)
                if len(raw) > 4 * 1024 * 1024:
                    raise SetupError('management response exceeds the size limit', 'management_api')
                return json.loads(raw) if raw else {}
        except HTTPError as error:
            error.close()
            if error.code in accept:
                return None
            if error.code == 409:
                raise SetupError('management API returned HTTP 409: an existing resource conflicts with this request. '
                                 'Inspect the selected workspace and owned registration receipt before retrying or attaching existing identities.',
                                 'management_conflict') from None
            raise SetupError('management API returned HTTP ' + str(error.code), 'management_api') from None
        except (URLError, OSError, http.client.HTTPException, ValueError):
            raise SetupError('management request failed or returned invalid JSON', 'management_api') from None


def selected_node(config, client):
    platform = config.data['platform']
    if platform.get('cfn_id'):
        return text(platform['cfn_id'], 'platform.cfn_id')
    name = text(platform.get('cfn_name'), 'platform.cfn_id or platform.cfn_name')
    nodes = client.call('/api/cognition-fabric-nodes').get('nodes', [])
    nodes = [node for node in nodes if node.get('name') == name and node.get('status') == 'online']
    if len(nodes) != 1:
        raise SetupError('exactly one online CFN must match platform.cfn_name', 'node_not_ready')
    return text(nodes[0].get('id'), 'selected CFN ID')


def default_workspace(client):
    rows = client.call('/api/workspaces').get('workspaces', [])
    rows = [row for row in rows if row.get('name') == 'Default Workspace']
    if len(rows) != 1 or not rows[0].get('id'):
        raise SetupError('exactly one built-in default workspace is required', 'management_api')
    return rows[0]


def workspace(config, client):
    row = default_workspace(client)
    node = selected_node(config, client)
    if row.get('cfn_id') != node:
        raise SetupError('default workspace is not bound to the explicitly selected CFN', 'management_api')
    return row['id']


def bind_workspace(config, client=None):
    client = client or Management.for_config(config)
    row, node = default_workspace(client), selected_node(config, client)
    if row.get('cfn_id') and row['cfn_id'] != node:
        raise SetupError('default workspace is already bound to a different CFN; explicit owner reconfiguration is required')
    changed = row.get('cfn_id') != node
    if changed:
        client.call('/api/workspaces/' + quote(row['id'], safe=''), 'PUT', {'cfn_id': node})
    return {'workspace_id': row['id'], 'cfn_id': node, 'changed': changed}


def registration_manifest(config):
    if config.staged_registration is not None:
        return validate_registration(config, config.staged_registration)
    if config.inline_members is not None:
        return validate_registration(config, config.inline_members)
    return validate_registration(config, document(config.resolve(config.data['mas']['registration_file'])))


def validate_registration(config, value):
    text(value.get('name'), 'registration name')
    keys = set()
    for group in ('agents', 'mcp_servers', 'providers'):
        if not isinstance(value.get(group, []), list):
            raise SetupError('registration members must be arrays')
        for member in value.get(group, []):
            if not isinstance(member, dict):
                raise SetupError('registration members must be mappings')
            key = text(member.get('key'), 'member key')
            if key in keys:
                raise SetupError('registration member keys must be unique')
            keys.add(key)
            text(member.get('name'), 'member name')
            if group == 'mcp_servers':
                text(member.get('transport'), 'MCP transport')
                if not isinstance(member.get('config'), dict):
                    raise SetupError('MCP registration requires its native config')
    if not value.get('agents'):
        raise SetupError('registration requires at least one agent')
    validate_identity(config, _identity(value, {m['key']: 'pending-' + m['key'] for g in ('agents', 'mcp_servers', 'providers') for m in value.get(g, [])}, 'pending'))
    return value


def _identity(manifest, ids, mas_id):
    groups = {}
    for agent in manifest.get('agents', []):
        ref = text(agent.get('workload_ref'), 'workload_ref')
        groups.setdefault(ref, {})[agent['key']] = ids[agent['key']]
    workloads = []
    for ref, members in groups.items():
        binding = {'agent_ids': members} if len(members) > 1 else {'agent_id': next(iter(members.values()))}
        workloads.append(dict(workload_ref=ref, kind='agent', **binding))
    workloads.extend(dict(workload_ref=m.get('workload_ref'), kind='mcp_server', mcp_server_id=ids[m['key']])
                     for m in manifest.get('mcp_servers', []))
    identity = {'workspace': 'default', 'mas_id': mas_id, 'workloads': workloads,
                'external_destinations': [dict(setting=m.get('setting'), agent_id=ids[m['key']])
                                          for m in manifest.get('providers', [])]}
    if not identity['external_destinations']:
        identity.pop('external_destinations')
    return identity


def resolve(config, client=None):
    """Read one complete MAS from the selected workspace. Pin the first identity locally."""
    if config.data['mas']['mode'] != 'resolve':
        raise SetupError('lookup requires mas.mode=resolve')
    manifest = registration_manifest(config)
    client = client or Management.for_config(config)
    workspace_id = workspace(config, client)
    collection = '/api/workspaces/' + quote(workspace_id, safe='') + '/multi-agentic-systems'
    response = client.call(collection)
    rows = response.get('systems') if isinstance(response, dict) else None
    if not isinstance(rows, list) or not all(isinstance(row, dict) for row in rows):
        raise SetupError('invalid MAS list from management API')
    # The CLI appends the same operation UUID to the MAS and MCP names.
    name = manifest['name']
    pattern = re.compile(re.escape(name) + r'(-[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12})?')
    matches = [row for row in rows if pattern.fullmatch(text(row.get('name'), 'MAS name'))]
    if len(matches) != 1:
        raise SetupError('expected one matching MAS; specify existing IDs or explicitly choose mas.mode=register')
    row, = matches
    mas_id = text(row.get('id'), 'MAS ID')
    detail = client.call(collection + '/' + quote(mas_id, safe=''))
    if not isinstance(detail, dict) or (detail.get('id'), detail.get('name'), detail.get('workspace_id')) != (
            mas_id, row['name'], workspace_id):
        raise SetupError('MAS changed during lookup')
    suffix = row['name'][len(name):]
    ids = {}
    for group, members, field in (
        ('agents', manifest['agents'] + manifest.get('providers', []), 'agent_id'),
        ('mcp_servers', manifest.get('mcp_servers', []), 'id'),
    ):
        actual = detail.get(group, [])
        if (not isinstance(actual, list) or len(actual) != len(members)
                or not all(isinstance(item, dict) for item in actual)):
            raise SetupError('MAS membership differs from the declared configuration')
        for member in members:
            expected = member['name'] + (suffix if group == 'mcp_servers' else '')
            found = [item for item in actual if item.get('name') == expected]
            if len(found) != 1:
                raise SetupError('unknown or ambiguous MAS member; specify existing IDs')
            item, = found
            if group == 'mcp_servers' and any(item.get(k) != member[k] for k in ('transport', 'config')):
                raise SetupError('MCP destination differs from the registered server')
            ids[member['key']] = text(item.get(field), 'member ID')
    if len(set(ids.values())) != len(ids):
        raise SetupError('MAS member IDs must be distinct')
    identity = validate_identity(config, _identity(manifest, ids, mas_id))
    path = config.identity_path
    if path.exists():
        if document(path) != identity:
            raise SetupError('resolved identities changed; inspect CF and use a new installation')
    else:
        write_private(path, yaml.safe_dump(identity, sort_keys=False), replace=False)
    return identity


def register(config, client=None, recover_id=None):
    if config.data['mas']['mode'] != 'register':
        raise SetupError('register requires mas.mode=register')
    state = config.state
    manifest = registration_manifest(config)
    # Validate the local mappings before the first remote write.
    validate_identity(config, _identity(manifest, {m['key']: str(uuid.uuid4()) for g in ('agents', 'mcp_servers', 'providers') for m in manifest.get(g, [])}, 'pending'))
    client = client or Management.for_config(config)
    workspace_id = workspace(config, client)
    collection = '/api/workspaces/' + quote(workspace_id, safe='') + '/multi-agentic-systems'
    fingerprint = hashlib.sha256(json.dumps({'manifest': manifest, 'origin': client.origin,
        'workspace': workspace_id, 'infra': config.data['infra']}, sort_keys=True).encode()).hexdigest()
    with locked(state):
        path = state / 'registration.json'
        receipt = document(path) if path.exists() else None
        fresh = receipt is None
        if receipt and receipt.get('fingerprint') != fingerprint:
            raise SetupError('registration receipt belongs to different inputs; select a new installation')
        if receipt is None:
            if recover_id:
                raise SetupError('recover requires an existing owned registration receipt')
            if config.identity_path.exists():
                raise SetupError('identity output exists without an owned receipt; refusing duplicate registration')
            ids = {m['key']: str(uuid.uuid4()) for g in ('agents', 'providers') for m in manifest.get(g, [])}
            operation_id = str(uuid.uuid4())
            request = {'name': manifest['name'] + '-' + operation_id, 'description': manifest.get('description', ''),
                       'agents': [{'agent_id': ids[m['key']], 'name': m['name']} for g in ('agents', 'providers') for m in manifest.get(g, [])],
                       'mcp_servers': [{'name': m['name'] + '-' + operation_id, 'transport': m['transport'], 'config': m['config']} for m in manifest.get('mcp_servers', [])]}
            receipt = {'version': 1, 'fingerprint': fingerprint, 'state': 'creation_pending', 'request': request, 'ids': ids}
            save(path, receipt)
        if fresh or receipt['state'] == 'creation_rejected':
            if recover_id:
                raise SetupError('a rejected creation has no MAS ID to recover; resolve the conflict and retry registration')
            receipt['state'] = 'creation_pending'
            save(path, receipt)
            try:
                created = client.call(collection, 'POST', receipt['request'])
                mas_id = text(created.get('id'), 'created MAS ID')
            except SetupError as error:
                if error.code == 'management_conflict':
                    receipt['state'] = 'creation_rejected'
                    save(path, receipt)
                    raise
                raise SetupError('MAS creation outcome is unknown; recover its exact owned ID with --recover-mas-id', 'creation_unknown') from None
            receipt.update(mas_id=mas_id, state='created')
            save(path, receipt)
        elif receipt['state'] == 'creation_pending':
            if not recover_id:
                raise SetupError('creation outcome is unknown; recover with --recover-mas-id and the exact owned ID', 'creation_unknown')
            receipt['mas_id'] = text(recover_id, 'recovery MAS ID')
        elif recover_id and recover_id != receipt['mas_id']:
            raise SetupError('recovery ID differs from the recorded MAS')
        detail = client.call(collection + '/' + quote(receipt['mas_id'], safe=''))
        request = receipt['request']
        if (detail.get('id') != receipt['mas_id'] or detail.get('name') != request['name'] or
            sorted((a.get('agent_id'), a.get('name')) for a in detail.get('agents', [])) !=
            sorted((a['agent_id'], a['name']) for a in request['agents'])):
            raise SetupError('MAS detail does not match the exact owned registration')
        servers = detail.get('mcp_servers', [])
        if len(servers) != len(request['mcp_servers']):
            raise SetupError('registered MCP servers differ from the owned request')
        for original, wanted in zip(manifest.get('mcp_servers', []), request['mcp_servers']):
            matches = [s for s in servers if all(s.get(k) == v for k, v in wanted.items())]
            if len(matches) != 1:
                raise SetupError('registered MCP server does not match the owned request')
            identifier = text(matches[0].get('id'), 'registered MCP ID')
            if original['key'] in receipt['ids'] and receipt['ids'][original['key']] != identifier:
                raise SetupError('registered MCP ID changed')
            receipt['ids'][original['key']] = identifier
        identity = validate_identity(config, _identity(manifest, receipt['ids'], receipt['mas_id']))
        if config.identity_path.exists():
            existing = document(config.identity_path)
            if existing.get('external_destinations') == [] and 'external_destinations' not in identity:
                identity['external_destinations'] = []
            if existing != identity:
                raise SetupError('canonical identity output differs; refusing replacement')
        else:
            encoded = (json.dumps(identity, indent=2) + '\n' if config.identity_path.suffix.lower() == '.json'
                       else yaml.safe_dump(identity, sort_keys=False))
            write_private(config.identity_path, encoded, replace=False)
        write_private(state / 'mas-id', identity['mas_id'] + '\n')
        receipt.update(state='complete', identity=identity)
        save(path, receipt)
        return identity


def associate(config, client=None, identity=None, *, health_check=None):
    if config.data['ce']['mode'] == 'none':
        raise SetupError('no CE management was selected')
    client = client or Management.for_config(config)
    identity = identity or validate_identity(config, document(config.identity_path))
    workspace_id = workspace(config, client)
    # Verify the supplied MAS belongs to this workspace before association.
    base = '/api/workspaces/' + quote(workspace_id, safe='') + '/multi-agentic-systems/' + quote(identity['mas_id'], safe='')
    detail = client.call(base)
    if detail.get('id') != identity['mas_id']:
        raise SetupError('MAS is not present in the selected default workspace')
    agent_ids = {member['agent_id'] for member in identity['workloads'] if 'agent_id' in member}
    for member in identity['workloads']:
        agent_ids.update(member.get('agent_ids', {}).values())
    agent_ids.update(member['agent_id'] for member in identity.get('external_destinations', []))
    mcp_ids = {member['mcp_server_id'] for member in identity['workloads'] if member['kind'] == 'mcp_server'}
    if (agent_ids != {member.get('agent_id') for member in detail.get('agents', [])} or
            mcp_ids != {member.get('id') for member in detail.get('mcp_servers', [])}):
        raise SetupError('MAS members differ from the supplied canonical identities')
    ce = config.data['ce']
    rows = client.call('/api/cognition-engines').get('cognition_engines', [])
    node = selected_node(config, client)
    rows = [e for e in rows if e.get('cfn_id') == node and e.get('status') == 'online']
    if ce.get('ce_id'):
        rows = [e for e in rows if e.get('id') == ce['ce_id']]
    else:
        address = text(ce.get('address'), 'ce.address')
        rows = [e for e in rows if e.get('enforcing_url') == address and e.get('ce_type') == ce.get('type', 'CASA')]
    if len(rows) != 1:
        raise SetupError('exactly one selected online CE must be registered with this CFN', 'ce_not_ready')
    if health_check:
        health_check(rows[0])
        client.call(base + '/cognition-engines', 'POST', {'ce_id': rows[0]['id']}, accept=(409,))
        return {'mas_id': identity['mas_id'], 'ce_id': rows[0]['id']}
    health_url = ce.get('readiness_url') or rows[0].get('health_url') or ce.get('health_url')
    parsed = urlsplit(text(health_url, 'CE readiness URL'))
    if parsed.scheme not in ('http', 'https') or not parsed.hostname or parsed.username or parsed.password:
        raise SetupError('CE readiness URL must be HTTP(S) without embedded credentials')
    try:
        with build_opener(NoRedirect).open(health_url, timeout=5) as response:
            if response.status != 200:
                raise SetupError('CE health is not ready', 'ce_not_ready')
            response.read(1024)
    except (HTTPError, URLError, OSError, http.client.HTTPException):
        raise SetupError('CE health is not ready or reachable; configure ce.readiness_url for the helper', 'ce_not_ready') from None
    client.call(base + '/cognition-engines', 'POST', {'ce_id': rows[0]['id']}, accept=(409,))
    return {'mas_id': identity['mas_id'], 'ce_id': rows[0]['id']}
