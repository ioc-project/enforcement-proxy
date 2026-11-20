#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Shared HTTP and OXP/ClickHouse evidence helpers for the NOA demo verification drivers."""
import json
import os
import re
import subprocess
import urllib.error
import urllib.request

from docker_context import container_for_service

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


def session_trace_ids(session):
    """Trace IDs that carry the Observe session, from ClickHouse."""
    assert re.fullmatch(r"[A-Za-z0-9_-]{1,128}", session)
    query = ("SELECT DISTINCT TraceId FROM default.otel_traces "
             f"WHERE SpanAttributes['session.id']='{session}' OR TraceId='{session}' FORMAT JSONEachRow")
    output = subprocess.check_output(["docker", "exec", (os.getenv("OXP_CLICKHOUSE_CONTAINER") or container_for_service("clickhouse-server")),
                                      "clickhouse-client", "--query", query], text=True)
    return sorted(json.loads(line)["TraceId"] for line in output.splitlines() if line)
