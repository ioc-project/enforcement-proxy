# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Project shared canonical Docker identities onto native OpenShell workloads."""
import hashlib
import json
from pathlib import Path

from deployment_identity import load_envoy_identity


SERVICES = {'noa': 'noa-moderator', 'noa-schedule-agent': 'noa-schedule-agent',
            'noa-itinerary-agent': 'noa-itinerary-agent', 'noa-concierge-agent': 'noa-concierge-agent',
            'noa-mcp': 'noa-mcp'}
COUNTER_ROLES = {'noa-moderator': 'moderator', 'noa-schedule-agent': 'schedule-agent',
                 'noa-itinerary-agent': 'itinerary-agent', 'noa-concierge-agent': 'concierge-agent',
                 'noa-mcp': 'mcp'}


class OpenShellIdentity:
    def __init__(self, path, project, *, receipt=None):
        path = Path(path)
        # Both main Docker adapters provision the same canonical layout. Only
        # the workload references change here; no CFN records are inferred.
        self.reference = load_envoy_identity(path, project=project)
        self.project, self.mas_id = project, self.reference.mas_id
        self.aliases = {alias: self.reference.route(alias, alias)[0]
                        for alias in ('noa-caller', *SERVICES.values(), 'noa-llm')}
        if receipt is not None:
            receipt_path = Path(receipt)
            directory = receipt_path.parent
            receipt = json.loads(receipt_path.read_text())
            if path.resolve() != (directory / 'identities.json').resolve() or receipt.get('version') != 2 or receipt.get('state') != 'complete' or \
                    receipt.get('platform') != 'docker' or receipt.get('scope') != project or \
                    receipt.get('mas_id') != self.mas_id or any(
                        receipt.get('identity_map', {}).get(alias) != value for alias, value in self.aliases.items()):
                raise ValueError('OpenShell requires the complete owned canonical provisioning receipt')
            for name in ('identities.json', 'mas-id'):
                digest = hashlib.sha256((directory / name).read_bytes()).hexdigest()
                if receipt.get('artifact_hashes', {}).get(name) != digest:
                    raise ValueError('Canonical provisioning artifact differs from its receipt')
            if (directory / 'mas-id').read_text() != self.mas_id + '\n' or not (directory / 'ce-config.json').is_file():
                raise ValueError('Canonical provisioning lacks its MAS')
        self.roles = {f'compose:{project}/service:{alias}': (self.aliases[alias], role)
                      for alias, role in COUNTER_ROLES.items()}

    def projection(self):
        return {'workspace': 'default', 'mas_id': self.mas_id, 'workloads': [
            {'workload_ref': f'compose:{self.project}/service:{service}',
             **({'kind': 'mcp_server', 'mcp_server_id': self.aliases[alias]} if service == 'noa-mcp'
                else {'kind': 'agent', 'agent_id': self.aliases[alias]})}
            for service, alias in SERVICES.items()],
            'external_destinations': [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': self.aliases['noa-llm']}]}

    def route(self, source, destination):
        return self.reference.route(source, destination)

    def matches(self, record, source, destination):
        return self.reference.matches(record, source, destination)

    def role(self, canonical_id, workload_ref):
        expected = self.roles.get(workload_ref)
        if expected is None or expected[0] != canonical_id:
            raise ValueError('Unknown canonical OpenShell workload identity')
        return expected[1]
