# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Canonical audit expectations from this native deployment's authoritative input."""
import importlib.util
import os
from pathlib import Path
import sys

DEMO = Path(__file__).resolve().parents[1]
ROOT = DEMO.parents[2]
_spec = importlib.util.spec_from_file_location('noa_canonical_evidence', Path(__file__).with_name('deployment_identity.py'))
_canonical = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(_canonical)
DeploymentIdentity = _canonical.DeploymentIdentity
names = _canonical.naming


def member(identities, alias):
    assert identities is not None, 'Canonical deployment identity is required'
    return identities.route(alias, alias)[0]


def as_roles(records, identities):
    """Use aliases only as assertion role names, after exact canonical checks."""
    assert identities is not None, 'Canonical deployment identity is required'
    roles = ['noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp', 'noa-llm']
    try:
        member(identities, 'noa-caller')
        roles.append('noa-caller')
    except KeyError:
        pass
    agents = {member(identities, alias): alias for alias in roles if alias != 'noa-mcp'}
    mcp = member(identities, 'noa-mcp')
    result = []
    for record in records:
        assert record.get('masId') == identities.mas_id, 'Audit MAS differs from the canonical deployment'
        source, destination = record.get('sourceAgentId'), record.get('destinationAgentId')
        assert source in agents, 'Audit source differs from the canonical deployment'
        if record.get('protocol') == 'mcp':
            assert destination == mcp, 'Audit MCP destination differs from the canonical deployment'
            destination_role = 'noa-mcp'
        elif destination == mcp and destination not in agents:
            destination_role = 'noa-mcp'
        else:
            assert destination in agents, 'Audit destination differs from the canonical deployment'
            destination_role = agents[destination]
        result.append({**record, 'sourceAgentId': agents[source], 'destinationAgentId': destination_role})
    return result


def load(adapter, namespace):
    sys.path.insert(0, str(DEMO / 'runtime'))
    import identity
    import settings
    env = settings.environment()
    identity.config(env=env)
    return _canonical.load_deployment_identity(adapter, env['ADAPTER_IDENTITY_CONFIG'],
                                            namespace=namespace)
