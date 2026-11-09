#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise the upstream MAS through the UI and prove Observe export."""
import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.request import Request, urlopen
import uuid

from enforcement import counters
from shadi_audit import qualify_shadi_audits, validate_execution
from docker_context import container_for_service
from native_execution import native_execution_ready, validate_native_execution

ROOT = Path(__file__).resolve().parents[4]
BASE = os.getenv("NOA_DEMO_BASE_URL", "http://127.0.0.1:18090")
NATIVE_EVENTS = frozenset({
    "llm.started", "llm.completed", "topology.node.started", "topology.node.completed",
    "a2a.message.sent", "a2a.message.received", "mcp.message.sent",
})


def request(path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = Request(BASE + path, data=data, headers={"Content-Type": "application/json"})
    with urlopen(req, timeout=240) as response:
        return json.load(response)


def traces(session):
    if not re.fullmatch(r"[a-zA-Z0-9_-]{1,128}", session):
        raise RuntimeError("Invalid session identifier")
    query = (
        "SELECT TraceId, SpanId, ParentSpanId, ServiceName, SpanName, StatusCode, SpanAttributes, ResourceAttributes, "
        "`Events.Name` AS event_names, "
        "SpanAttributes['gen_ai.operation.name'] AS operation, "
        "SpanAttributes['agent.name'] AS agent "
        "FROM default.otel_traces "
        "WHERE TraceId IN (SELECT DISTINCT TraceId FROM default.otel_traces "
        f"WHERE SpanAttributes['session.id']='{session}' OR TraceId='{session}') "
        "ORDER BY Timestamp FORMAT JSONEachRow"
    )
    output = subprocess.check_output(
        ["docker", "exec", container_for_service("clickhouse-server"), "clickhouse-client", "--query", query], text=True
    )
    return [json.loads(line) for line in output.splitlines() if line]


def native_events(session):
    """Observe runtime events are OTel logs, not the removed custom span events."""
    if not re.fullmatch(r"[a-zA-Z0-9_-]{1,128}", session):
        raise RuntimeError("Invalid session identifier")
    query = (
        "SELECT LogAttributes['event.name'] AS event, count() AS count "
        "FROM default.otel_logs "
        f"WHERE LogAttributes['session.id']='{session}' "
        "GROUP BY event ORDER BY event FORMAT JSONEachRow"
    )
    output = subprocess.check_output(
        ["docker", "exec", container_for_service("clickhouse-server"), "clickhouse-client", "--query", query], text=True
    )
    return {row["event"]: int(row["count"]) for line in output.splitlines() if line
            for row in [json.loads(line)]}


def main():
    run = "noa-clean-" + str(uuid.uuid4())
    out = ROOT / "integration-results/noa" / run
    out.mkdir(parents=True, exist_ok=True)
    adapter = os.getenv("NOA_ADAPTER", "shadi")
    # SHADi is a trusted-host transport rather than Python A2A SDK HTTP/SLIMRPC.
    # Prove its native task spans and authorization separately, never fabricate
    # SDK wire events for that transport.
    required_events = NATIVE_EVENTS - {"a2a.message.sent", "a2a.message.received"} if adapter == "shadi" else NATIVE_EVENTS
    evidence = {"run_id": run, "passed": False, "profile": "upstream MAS + AGNTCY Observe", "adapter": adapter}
    evidence["positive_execution"] = {"passed": False}
    evidence["enforcement"] = {"required": adapter == "shadi", "passed": False}
    evidence["telemetry"] = {"passed": False}
    try:
        assert request("/healthz")["status"] == "ready", "UI cannot reach the MAS"
        before = counters() if adapter == "shadi" else None
        if before is not None:
            evidence["positive_execution"]["before"] = before
        started = time.monotonic()
        ask_body = {
            "question": "Plan a day trip from Celestia to Luminos. You must delegate to all three: ask schedule_agent to read morning train departures, itinerary_agent to query routes and travel times, and concierge_agent to read train fares. Use MCP documents and graph tools for the findings.",
            "thread_id": run,
            "debugging": False,
        }
        result = request("/api/ask", ask_body)
        evidence["elapsed_seconds"] = round(time.monotonic() - started, 2)
        evidence["session_id"] = result.get("session_id")
        evidence["communication_chain"] = result.get("communication_chain", [])
        evidence["answer"] = result.get("final_answer")
        if before is not None:
            execution = evidence["positive_execution"]
            execution["after"] = counters()
            try:
                execution["delta"] = validate_execution(before, execution["after"])
                execution["passed"] = True
            except AssertionError as error:
                execution["error"] = str(error)
        print(json.dumps({"elapsed_seconds": evidence["elapsed_seconds"], "session_id": evidence["session_id"],
                          "specialists": sorted({c.get("to") for c in result.get("communication_chain", []) if c.get("from") == "moderator"})}), flush=True)
        assert result.get("final_answer"), "Missing moderator answer"
        names = {c.get("to") for c in result.get("communication_chain", [])}
        assert {"schedule_agent", "itinerary_agent", "concierge_agent"} <= names, "Not all specialists were delegated"
        assert result.get("session_id"), "Observe did not return a session"
        deadline = time.monotonic() + 30
        spans = []
        events = {}
        while time.monotonic() < deadline:
            spans = traces(result["session_id"])
            events = native_events(result["session_id"])
            services = {s["ServiceName"] for s in spans}
            graph_ended = any(s["SpanName"].endswith(".graph") for s in spans)
            executions_ready = adapter != "envoy" or native_execution_ready(spans)
            if {"noa-trip-planner-mas", "noa-trip-planner-mcp"} <= services and required_events <= events.keys() and graph_ended and executions_ready:
                break
            time.sleep(1)
        evidence["spans"] = spans
        evidence["native_event_counts"] = events
        if adapter == "envoy":
            validate_native_execution(spans)
            evidence["positive_execution"].update(passed=True, source="completed native Observe spans at real destinations")
            evidence["enforcement"].update(required=False,
                qualification="separate deterministic integration driver; no content-policy claim")
        if adapter == "shadi":
            try:
                qualify_shadi_audits(sorted({s["TraceId"] for s in spans}), evidence["enforcement"])
                evidence["enforcement"]["passed"] = evidence["positive_execution"]["passed"]
            except Exception as error:
                evidence["enforcement"]["passed"] = False
                evidence["enforcement"]["error"] = f"{type(error).__name__}: {error}"
            print("SHADi positive enforcement:", json.dumps({
                "passed": evidence["enforcement"]["passed"],
                "linked_pairs": len(evidence["enforcement"].get("pairs", [])),
                "error": evidence["enforcement"].get("error")}), flush=True)
        assert {"noa-trip-planner-mas", "noa-trip-planner-mcp"} <= {s["ServiceName"] for s in spans}, "MAS/MCP telemetry missing from ClickHouse"
        span_names = {s["SpanName"] for s in spans}
        send_span = {"envoy": "a2a_http_send", "shadi": "a2a_shadi_send", "none": "a2a_slimrpc_send"}[adapter]
        assert any(send_span in n for n in span_names), "A2A spans missing"
        assert any("ChatOpenAI" in n or "chat " in n for n in span_names), "LLM spans missing"
        assert any("tools/call" in n or n.endswith(".tool") and "document" in n for n in span_names), "MCP execution spans missing"
        assert required_events <= events.keys(), f"Native Observe events missing: {sorted(required_events - events.keys())}"
        assert not any(s["SpanName"].startswith("noa.") for s in spans), "Custom call extension is still active"
        assert not any(name.endswith(("CallStart", "CallEnd")) for s in spans for name in s.get("event_names", [])), "Custom call events are still emitted"
        evidence["telemetry"]["passed"] = True
        if adapter != "none":
            assert evidence["positive_execution"]["passed"], evidence["positive_execution"].get("error")
        if adapter == "shadi":
            assert evidence["enforcement"]["passed"], evidence["enforcement"].get("error", "SHADi positive enforcement failed")
        evidence["passed"] = True
        print(f"PASS: UI -> moderator -> three specialists -> MCP/LLM; {len(spans)} Observe spans in ClickHouse.", flush=True)
        print("Native Observe events:", json.dumps(events, sort_keys=True), flush=True)
    except Exception as error:
        evidence["error"] = f"{type(error).__name__}: {error}"
        if not evidence["telemetry"]["passed"]:
            evidence["telemetry"]["error"] = evidence["error"]
        raise
    finally:
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
        print("Evidence:", out / "evidence.json", flush=True)


if __name__ == "__main__":
    main()
