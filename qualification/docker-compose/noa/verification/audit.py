# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Shared CFN audit readback and independent NOA execution evidence."""
import json
import os
import sys
from pathlib import Path
from urllib.request import urlopen

from execution import assert_delta

sys.path.insert(0, str(Path(__file__).resolve().parents[4] / "scripts/qualification"))
from check_cf_contract import audit_records as cfn_records

CFN = os.getenv("DEMO_CFN_BASE_URL", "http://127.0.0.1:9002")
COUNTERS = ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")


def validate_execution(before, after):
    assert set(before) == set(after) == set(COUNTERS), "Incomplete independent runtime execution counters"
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
