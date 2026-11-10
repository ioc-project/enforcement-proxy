# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""SHADi positive-flow evidence: audit records and execution counters.

The SHADi runtime sends activity references: Demo-CE resolves evidence for its configured rules, so there is
no published activity to correlate. Evidence is the sender authorizations and their linked
replies in the audit journal, plus the independent execution counters of the real agents.
"""
import json
from execution import assert_delta
from deployment_identity import load_deployment_identity
import os
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parents[4] / "scripts/demos"))
from check_cf_contract import audit_records as cfn_records
from urllib.parse import urlencode
from urllib.request import urlopen

CFN = os.getenv("DEMO_CFN_BASE_URL", "http://127.0.0.1:9002")
COUNTERS = ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")
ROUTES = (
    ("noa-caller", "noa-planner"),
    ("noa-moderator", "noa-schedule-agent"),
    ("noa-moderator", "noa-itinerary-agent"),
    ("noa-moderator", "noa-concierge-agent"),
    ("noa-schedule-agent", "noa-mcp"),
    ("noa-itinerary-agent", "noa-mcp"),
    ("noa-concierge-agent", "noa-mcp"),
)


def validate_execution(before, after):
    assert set(before) == set(after) == set(COUNTERS), "Incomplete independent SHADi runtime execution counters"
    return assert_delta(before, after, COUNTERS, executed=True)


def request(url):
    with urlopen(url, timeout=10) as response:
        return response.status, json.load(response)


def audit_records(trace):
    return cfn_records(request, CFN, trace_id=trace)


def recent_records(page_size=100):
    return cfn_records(request, CFN)


def route_records(records, route, identities):
    return [r for r in records if identities.matches(r, *route)]


def qualify_shadi_audits(trace_ids, evidence, identities=None):
    """Every governed route has an ALLOW sender authorization and a linked reply."""
    identities = identities or load_deployment_identity("shadi")
    records = [record for trace in trace_ids for record in audit_records(trace)]
    authorizations = [r for r in records if r.get("authorization")]
    replies = [r for r in records if r.get("responseObservation")]
    for route in ROUTES:
        allowed = [r for r in route_records(authorizations, route, identities) if r["returnedDisposition"] == "DISPOSITION_ACTION_ALLOW"]
        assert allowed, f"No ALLOW sender authorization for {route[0]} -> {route[1]}"
        assert route_records(replies, route, identities), f"No linked reply observation for {route[0]} -> {route[1]}"
    evidence.update(pairs=[list(route) for route in ROUTES], authorizations=len(authorizations), replies=len(replies))
    return evidence
