#!/usr/bin/env python3
"""Shared HTTP, OXP/ClickHouse correlation and authorization evidence checks."""
import base64
import hashlib
import json
import os
import re
import subprocess
import urllib.error
import urllib.request

BASE = os.getenv("DEMO_CLIENT_URL", "http://127.0.0.1:18090")
OXP = os.getenv("OXP_API_BASE_URL", "http://127.0.0.1:8081")


def correlate_activity(record, oxp_spans, db_rows, sdk_language="go"):
    if record.get("authorization"):
        trace, span = record["traceId"], record["spanId"]
        carrier = f"00-{trace}-{span}-01"
        auth = record["authorization"]
        assert auth["sendTraceId"] == trace and auth["sendSpanId"] != span
        assert not record.get("submittedForm", {}).get("body"), "authorization must remain metadata-only"
        candidates = [s for s in oxp_spans if s["span_id"] == span]
        assert len(candidates) == 1, "missing or ambiguous proposed activity"
        body = candidates[0]["span_attributes"]["demo.activity.message"].encode()
        assert_authorization(record)
    else:
        # Historical relay evidence remains readable, with its stricter capture.
        capture = record["submittedForm"]
        assert not capture.get("truncated") and not capture.get("redacted"), "incomplete audit capture"
        body = base64.b64decode(capture["body"], validate=True)
        carrier = json.loads(body)["metadata"]["observe"]["traceparent"]
    message = json.loads(body)
    assert re.fullmatch(r"00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}", carrier)
    _, trace, span, _ = carrier.split("-")
    assert trace != "0" * 32 and span != "0" * 16
    assert record["traceId"] == trace
    api = [s for s in oxp_spans if s["span_id"] == span]
    db = [s for s in db_rows if s["TraceId"] == trace and s["SpanId"] == span]
    assert len(api) == len(db) == 1, "missing or ambiguous native activity pair"
    assert api[0]["session_id"] == trace
    text = message.get("message") or "\n".join(p["text"] for p in message["parts"] if "text" in p)
    expected = {"demo.trace_id": trace, "demo.mas_id": record["masId"],
                "demo.source_agent_id": record["sourceAgentId"],
                "demo.destination_agent_id": record["destinationAgentId"],
                "demo.activity.phase": "proposed", "demo.activity.text": text,
                "demo.activity.message": body.decode(),
                "demo.activity.sha256": hashlib.sha256(body).hexdigest()}
    for attrs in (api[0]["span_attributes"], db[0]["SpanAttributes"]):
        for key, value in expected.items():
            assert attrs.get(key) == value, f"activity mismatch: {key}"
    resource = db[0]["ResourceAttributes"]
    assert resource.get("telemetry.sdk.name") == "opentelemetry"
    assert resource.get("telemetry.sdk.language") == sdk_language
    return {"trace_id": trace, "span_id": span, "parent_span_id": db[0]["ParentSpanId"],
            "sha256": expected["demo.activity.sha256"], "traceparent": carrier}


def assert_authorization(record, allowed=None):
    assert record.get("authorization") and not record.get("responseObservation")
    assert record.get("appliedOutcome", "APPLIED_OUTCOME_UNSPECIFIED") == "APPLIED_OUTCOME_UNSPECIFIED"
    assert record.get("upstreamInvocation", "UPSTREAM_INVOCATION_STATE_UNSPECIFIED") == "UPSTREAM_INVOCATION_STATE_UNSPECIFIED"
    if allowed is not None:
        assert record["returnedDisposition"] == "DISPOSITION_ACTION_" + ("ALLOW" if allowed else "BLOCK"), record


def correlate_http_activity(record, oxp_spans, db_rows, sdk_language="python"):
    """MCP/LLM bodies stay provider-native; their activity reference is a header."""
    capture = record["submittedForm"]
    assert not capture.get("truncated") and not capture.get("redacted")
    body = base64.b64decode(capture["body"], validate=True)
    assert isinstance(json.loads(body), dict)
    trace, span = record["traceId"], record["spanId"]
    assert re.fullmatch(r"[0-9a-f]{32}", trace) and re.fullmatch(r"[0-9a-f]{16}", span)
    api = [s for s in oxp_spans if s["span_id"] == span]
    db = [s for s in db_rows if s["TraceId"] == trace and s["SpanId"] == span]
    assert len(api) == len(db) == 1
    assert api[0]["session_id"] == trace
    expected = {"demo.trace_id": trace, "demo.mas_id": record["masId"],
        "demo.source_agent_id": record["sourceAgentId"], "demo.destination_agent_id": record["destinationAgentId"],
        "demo.activity.phase": "proposed", "demo.activity.text": body.decode(),
        "demo.activity.message": body.decode(), "demo.activity.sha256": hashlib.sha256(body).hexdigest()}
    for attrs in (api[0]["span_attributes"], db[0]["SpanAttributes"]):
        for key, value in expected.items():
            assert attrs.get(key) == value, f"activity mismatch: {key}"
    resource = db[0]["ResourceAttributes"]
    assert resource.get("telemetry.sdk.name") == "opentelemetry"
    assert resource.get("telemetry.sdk.language") == sdk_language
    return {"trace_id": trace, "span_id": span, "sha256": expected["demo.activity.sha256"]}


def request(path, body=None, headers=None, base=BASE):
    req = urllib.request.Request(base + path, data=None if body is None else json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json", **(headers or {})})
    try:
        with urllib.request.urlopen(req, timeout=190) as response:
            return response.status, json.load(response)
    except urllib.error.HTTPError as error:
        return error.code, json.load(error)


def db_activity(trace, span):
    assert re.fullmatch(r"[0-9a-f]{32}", trace) and re.fullmatch(r"[0-9a-f]{16}", span)
    query = ("SELECT TraceId, SpanId, ParentSpanId, SpanAttributes, ResourceAttributes, ScopeName "
             f"FROM default.otel_traces WHERE TraceId='{trace}' AND SpanId='{span}' FORMAT JSONEachRow")
    output = subprocess.check_output(["docker", "exec", os.getenv("OXP_CLICKHOUSE_CONTAINER", "ioc-scale-oxp-clickhouse"),
                                      "clickhouse-client", "--query", query], text=True)
    return [json.loads(line) for line in output.splitlines() if line]
