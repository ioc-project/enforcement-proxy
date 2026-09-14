#!/usr/bin/env python3
"""Exercise the running Envoy Go-filter plus Rust Proxy-Wasm composition.

The caller owns the CF fixture: this script only drives HTTP through the
already-running proxy and reads the proxy-owned, read-only audit gateway.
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


def required(name):
    value = os.environ.get(name)
    if not value:
        raise RuntimeError(f"{name} is required")
    return value


def new_traceparent():
    return f"00-{secrets.token_hex(16)}-{secrets.token_hex(8)}-01"


def request(url, traceparent=None):
    headers = {} if traceparent is None else {"traceparent": traceparent}
    request = urllib.request.Request(url, headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            return response.status, response.read().decode().strip()
    except urllib.error.HTTPError as error:
        return error.code, error.read().decode().strip()


def require_status(url, expected, traceparent=None):
    status, body = request(url, traceparent)
    if status != expected:
        raise AssertionError(f"{url}: status={status}, want {expected}; body={body!r}")
    return body


def records(journal_url, trace_id):
    separator = "&" if "?" in journal_url else "?"
    url = f"{journal_url}{separator}trace_id={urllib.parse.quote(trace_id)}"
    with urllib.request.urlopen(url, timeout=10) as response:
        return json.load(response).get("records", [])


def wasm_injections(admin_url):
    with urllib.request.urlopen(f"{admin_url.rstrip('/')}/stats?format=json", timeout=10) as response:
        stats = json.load(response).get("stats", [])
    return sum(
        int(stat.get("value", 0))
        for stat in stats
        if stat.get("name", "").endswith("ioc_traceparent.injected")
    )


def wait_for_wasm_injection(admin_url, before):
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if wasm_injections(admin_url) > before:
            return
        time.sleep(0.2)
    raise AssertionError("the Proxy-Wasm injection counter did not increase")


def wait_for_outcome(journal_url, traceparent, outcome):
    trace_id = traceparent.split("-")[1]
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        for record in records(journal_url, trace_id):
            if record.get("traceId") == trace_id and record.get("appliedOutcome") == outcome:
                return
        time.sleep(0.2)
    raise AssertionError(f"no final journal record for trace={trace_id} outcome={outcome}")


def main():
    if os.environ.get("ENVOY_COMPOSITION_E2E") != "1":
        raise RuntimeError("set ENVOY_COMPOSITION_E2E=1 to run against a provisioned CF fixture")
    journal_url = required("ENVOY_E2E_JOURNAL_URL")
    admin_url = required("ENVOY_E2E_ADMIN_URL")

    # No header: Rust must inject it, then Go must mediate and allow the request.
    before_inbound = wasm_injections(admin_url)
    inbound_traceparent = require_status(required("ENVOY_E2E_INBOUND_ALLOW_URL"), 200)
    if not TRACEPARENT.fullmatch(inbound_traceparent):
        raise AssertionError(f"inbound response did not receive an injected traceparent: {inbound_traceparent!r}")
    wait_for_outcome(journal_url, inbound_traceparent, "APPLIED_OUTCOME_ALLOWED")
    wait_for_wasm_injection(admin_url, before_inbound)

    # A separate listener verifies that the outbound Go filter selects its own route table.
    before_outbound = wasm_injections(admin_url)
    outbound_traceparent = require_status(required("ENVOY_E2E_OUTBOUND_ALLOW_URL"), 200)
    if not TRACEPARENT.fullmatch(outbound_traceparent):
        raise AssertionError(f"outbound response did not receive an injected traceparent: {outbound_traceparent!r}")
    wait_for_outcome(journal_url, outbound_traceparent, "APPLIED_OUTCOME_ALLOWED")
    wait_for_wasm_injection(admin_url, before_outbound)

    # These fixture routes make CF return block and become unavailable, respectively.
    block_traceparent = new_traceparent()
    require_status(required("ENVOY_E2E_BLOCK_URL"), 403, block_traceparent)
    wait_for_outcome(journal_url, block_traceparent, "APPLIED_OUTCOME_BLOCKED")

    failure_traceparent = new_traceparent()
    require_status(required("ENVOY_E2E_CF_FAILURE_URL"), 403, failure_traceparent)
    wait_for_outcome(journal_url, failure_traceparent, "APPLIED_OUTCOME_DEGRADED")


if __name__ == "__main__":
    main()
