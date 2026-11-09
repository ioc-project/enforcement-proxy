#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Controlled real-Envoy acceptance driver; provision with composed_envoy_e2e.py.

The fixture counter is independent of audit records. The CF endpoint may be a
published-contract test fixture; passing this driver does not qualify production CF.
"""

import json
import os
import re
import secrets
import time
import urllib.error
import urllib.parse
import urllib.request

TRACEPARENT = re.compile(r"^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$")
JOURNAL_METRICS = ("ioc.audit_journal_dropped_total", "ioc.audit_journal_delivery_failures_total", "ioc.audit_journal_queue_depth")


def required(name):
    value = os.environ.get(name)
    if not value:
        raise RuntimeError(f"{name} is required")
    return value


def new_traceparent():
    return f"00-{secrets.token_hex(16)}-{secrets.token_hex(8)}-01"


def request(url, traceparent=None):
    headers = {} if traceparent is None else {"traceparent": traceparent}
    req = urllib.request.Request(url, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=10) as response:
            return response.status, response.read().decode().strip()
    except urllib.error.HTTPError as error:
        return error.code, error.read().decode().strip()


def require_status(url, expected, traceparent=None):
    status, body = request(url, traceparent)
    if status != expected:
        raise AssertionError(f"{url}: status={status}, want {expected}; body={body!r}")
    return body


def read_json(url):
    with urllib.request.urlopen(url, timeout=10) as response:
        return json.load(response)


def records(journal_url, trace_id=None):
    query = {"page_size": 100}
    if trace_id:
        query["trace_id"] = trace_id
    separator = "&" if "?" in journal_url else "?"
    page = read_json(f"{journal_url}{separator}{urllib.parse.urlencode(query)}")
    if page.get("nextPageToken"):
        raise AssertionError("controlled test journal unexpectedly has more than one page")
    return page.get("records", [])


def stats(admin_url):
    return read_json(f"{admin_url.rstrip('/')}/stats?format=json").get("stats", [])


def wasm_injections(admin_url):
    return sum(int(s.get("value", 0)) for s in stats(admin_url)
               if s.get("name", "").endswith("ioc_traceparent.injected"))


def journal_metrics(admin_url):
    values = {}
    snapshot = stats(admin_url)
    for name in JOURNAL_METRICS:
        matches = [int(s["value"]) for s in snapshot if s.get("name", "").endswith(name)]
        if not matches:
            raise AssertionError(f"missing Envoy journal metric: {name}")
        # Check every listener instance, not an aggregate which could hide negatives.
        if any(value != 0 for value in matches):
            raise AssertionError(f"nonzero Envoy journal metric {name}: {matches}")
        values[name] = matches
    return values


def wait_for_wasm_injection(admin_url, before):
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if wasm_injections(admin_url) > before:
            return
        time.sleep(0.1)
    raise AssertionError("the Proxy-Wasm injection counter did not increase")


def assert_final_record(record, expected):
    for field, value in expected.items():
        # proto3 JSON may omit default values (unspecified disposition/empty reason).
        actual = record.get(field, "DISPOSITION_ACTION_UNSPECIFIED" if field == "returnedDisposition" else "")
        if actual != value:
            raise AssertionError(f"final record {field}={actual!r}, want {value!r}")
    if not record.get("auditRecordId") or not record.get("recordedAt"):
        raise AssertionError("final record is missing its ID or timestamp")
    for field in ("dispositionReason", "decidingCfIdentity", "modifiedForm", "injectedForms"):
        if record.get(field):
            raise AssertionError(f"fixture must not invent {field}")


def wait_for_outcome(journal_url, traceparent, outcome, expected=None):
    trace_id = traceparent.split("-")[1]
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        found = records(journal_url, trace_id)
        if len(found) > 1:
            raise AssertionError(f"duplicate final records for trace={trace_id}")
        if found:
            assert_final_record(found[0], {"traceId": trace_id, "appliedOutcome": outcome, **(expected or {})})
            return found[0]
        time.sleep(0.1)
    raise AssertionError(f"no final journal record for trace={trace_id} outcome={outcome}")


def assert_upstream_delta(before, after, path, allowed):
    expected = dict(before)
    if allowed:
        expected[path] = expected.get(path, 0) + 1
    if after != expected:
        raise AssertionError(f"independent upstream counts={after}, want {expected}")


def main():
    if os.environ.get("ENVOY_COMPOSITION_E2E") != "1":
        raise RuntimeError("set ENVOY_COMPOSITION_E2E=1 for a controlled, isolated fixture")
    journal_url = required("ENVOY_E2E_JOURNAL_URL")
    admin_url = required("ENVOY_E2E_ADMIN_URL")
    counts_url = required("ENVOY_E2E_COUNTS_URL")
    if records(journal_url) or read_json(counts_url) != {"upstream": {}, "cf": {}}:
        raise AssertionError("acceptance requires a fresh isolated journal and fixture")
    journal_metrics(admin_url)
    cases = [
        ("inbound-allow", "INBOUND_ALLOW", 200, "ALLOWED", "ALLOW", "COMPLETED"),
        ("outbound-allow", "OUTBOUND_ALLOW", 200, "ALLOWED", "ALLOW", "COMPLETED"),
        ("upstream-reset", "UPSTREAM_RESET", 503, "ALLOWED", "ALLOW", "ATTEMPTED"),
        ("upstream-timeout", "UPSTREAM_TIMEOUT", 504, "ALLOWED", "ALLOW", "ATTEMPTED"),
        ("upstream-503", "UPSTREAM_503", 503, "ALLOWED", "ALLOW", "COMPLETED"),
        ("block", "BLOCK", 403, "BLOCKED", "BLOCK", "NOT_CALLED"),
        ("outage", "CF_FAILURE", 403, "DEGRADED", "UNSPECIFIED", "NOT_CALLED"),
    ]
    evidence, ids = [], []
    for destination, env, status, outcome, disposition, upstream in cases:
        url = required(f"ENVOY_E2E_{env}_URL")
        path = urllib.parse.urlparse(url).path
        before = read_json(counts_url)["upstream"]
        before_wasm = wasm_injections(admin_url)
        traceparent = None if status == 200 else new_traceparent()
        started = time.perf_counter()
        body = require_status(url, status, traceparent)
        elapsed_ms = (time.perf_counter() - started) * 1000
        if status == 200:
            traceparent = body
            if not TRACEPARENT.fullmatch(traceparent):
                raise AssertionError(f"upstream did not receive injected traceparent: {body!r}")
            wait_for_wasm_injection(admin_url, before_wasm)
        expected = {
            "returnedDisposition": "DISPOSITION_ACTION_" + disposition,
            "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_" + upstream,
            "degradationReason": "posture=fail_closed trigger=cf_unreachable" if destination == "outage" else "",
            "masId": "fixture-mas", "sourceAgentId": "fixture-source",
            "destinationAgentId": destination, "route": path, "protocol": "http",
            "itemKind": "tool_call", "operatingModel": "black-box",
            "extra": {"ioc.item.kind": "tool_call", "ioc.transport": "http"},
            "mediationItemId": "", "episodeUrn": "",
        }
        record = wait_for_outcome(journal_url, traceparent, "APPLIED_OUTCOME_" + outcome, expected)
        assert_upstream_delta(before, read_json(counts_url)["upstream"], path, disposition == "ALLOW")
        ids.append(record["auditRecordId"])
        evidence.append({"case": destination, "status": status, "request_latency_ms": round(elapsed_ms, 3),
                         "trace_id": traceparent.split("-")[1], "audit_record_id": record["auditRecordId"]})
    # Quiescence observation catches duplicate/late writes and late upstream calls.
    time.sleep(0.5)
    final = records(journal_url)
    if len(final) != len(cases) or len(set(ids)) != len(cases) or {r["auditRecordId"] for r in final} != set(ids):
        raise AssertionError(f"expected exactly {len(cases)} distinct final records, got {final}")
    counts = read_json(counts_url)
    expected_counts = {"upstream": {"/inbound-allow": 1, "/outbound-allow": 1,
                                    "/upstream-reset": 1, "/upstream-timeout": 1, "/upstream-503": 1},
                       "cf": {case[0]: 1 for case in cases}}
    if counts != expected_counts:
        raise AssertionError(f"final independent counts={counts}, want {expected_counts}")
    report = {"scope": "real Envoy Go+Wasm/journal/Postgres; published CF contract TEST FIXTURE, not production CF",
              "cases": evidence, "counts": counts, "final_records": len(final),
              "journal_metrics": journal_metrics(admin_url),
              "latency_note": "One observed HTTP round trip per case; no production SLO or percentile claim."}
    print(json.dumps(report, indent=2))
    return report


if __name__ == "__main__":
    main()
