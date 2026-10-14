#!/usr/bin/env python3
"""Shared HTTP and OXP/ClickHouse evidence helpers for the NOA demo verification drivers."""
import json
import os
import re
import subprocess
import urllib.error
import urllib.request

BASE = os.getenv("DEMO_CLIENT_URL", "http://127.0.0.1:18090")
OXP = os.getenv("OXP_API_BASE_URL", "http://127.0.0.1:8081")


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


def session_trace_ids(session):
    """Trace IDs that carry the Observe session, from ClickHouse."""
    assert re.fullmatch(r"[A-Za-z0-9_-]{1,128}", session)
    query = ("SELECT DISTINCT TraceId FROM default.otel_traces "
             f"WHERE SpanAttributes['session.id']='{session}' OR TraceId='{session}' FORMAT JSONEachRow")
    output = subprocess.check_output(["docker", "exec", os.getenv("OXP_CLICKHOUSE_CONTAINER", "ioc-scale-oxp-clickhouse"),
                                      "clickhouse-client", "--query", query], text=True)
    return sorted(json.loads(line)["TraceId"] for line in output.splitlines() if line)
