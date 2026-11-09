#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native MCP/SLIM + real CF/CE/OXP; no LLM required for these tool cases."""
import json
import os
from pathlib import Path
import subprocess
import time
import uuid

from docker_context import container_for_service
from deployment_identity import load_deployment_identity
from sdk_events import MCP_CASES, in_container, wait_for_records

IN_CONTAINER = r'''
import asyncio, json, sys
from noa_demo.shadi import native_mcp_client
from ioa_observe.sdk.tracing import session_start
from opentelemetry.context import get_value
from noa_trip_planner.observability import COORDINATOR_APPLICATION_ID, initialize_observe
from noa_trip_planner.tooling.provider import McpToolProvider

async def main(arguments):
    initialize_observe(COORDINATOR_APPLICATION_ID)
    session_start()
    session = get_value("session.id")
    provider = McpToolProvider(native_mcp_client())
    await provider.start()
    tool = {t.name:t for t in provider.tools_for("schedule_agent")}["read_schedule_document"]
    outcomes=[]
    for argument in arguments:
        try:
            await tool.ainvoke({"document_name":argument})
            outcomes.append("returned")
        except Exception as error:
            outcomes.append("refused:"+type(error).__name__)
    await asyncio.sleep(6)
    print(json.dumps({"session":session,"outcomes":outcomes}))
asyncio.run(main(json.loads(sys.argv[1])))
'''


def main():
    identities = load_deployment_identity("shadi")
    result = in_container(IN_CONTAINER, [c[1] for c in MCP_CASES])
    session = result["session"]
    records = wait_for_records(lambda r: r.get("protocol") == "mcp"
        and r.get("extra", {}).get("ioc.observe.session_id") == session
        and identities.matches(r, "noa-schedule-agent", "noa-mcp"), 6)
    auth = sorted((r for r in records if r.get("authorization")), key=lambda r:r["recordedAt"])
    replies = [r for r in records if r.get("responseObservation")]
    assert len(auth) == len(MCP_CASES), f"Expected three native MCP decisions, got {len(auth)}: {records}"
    for case, outcome, record in zip(MCP_CASES, result["outcomes"], auth):
        name, _, expected = case
        assert record["returnedDisposition"] == "DISPOSITION_ACTION_" + expected, (case, record)
        assert (outcome == "returned") == (expected == "ALLOW"), (case,outcome)
        assert record["extra"]["ioc.transport"] == "slim" and record["itemKind"] == "mcp.tool_call", record
        assert record["traceId"] == record["authorization"]["sendTraceId"], record
        assert record["spanId"] != record["authorization"]["sendSpanId"], record
        linked = [r for r in replies if r["responseObservation"]["authorizationRecordId"] == record["auditRecordId"]]
        assert len(linked) == 1, (case,linked)
        assert linked[0]["appliedOutcome"] == ("APPLIED_OUTCOME_ALLOWED" if expected == "ALLOW" else "APPLIED_OUTCOME_BLOCKED"), linked
        assert linked[0]["upstreamInvocation"] == ("UPSTREAM_INVOCATION_STATE_COMPLETED" if expected == "ALLOW" else "UPSTREAM_INVOCATION_STATE_NOT_CALLED"), linked
        print(f"PASS native MCP: {name}: {expected}", flush=True)
    # This is destination evidence, not the authorization record's upstream field.
    logs = subprocess.check_output(["docker","logs",container_for_service("noa-mcp-host")], text=True, stderr=subprocess.STDOUT)
    received = []
    for line in logs.splitlines():
        try: row=json.loads(line)
        except json.JSONDecodeError: continue
        if row.get("event") == "mcp.tool.received" and row.get("session") == session:
            received.append(row)
    assert len(received) == 1, f"Expected only the allowed tool at the destination, got {received}"
    allowed = auth[0]
    assert received[0]["traceparent"].split('-')[1:3] == [allowed["traceId"],allowed["spanId"]], received
    out = Path(__file__).resolve().parents[4] / "integration-results/noa" / ("mcp-shadi-"+uuid.uuid4().hex)
    out.mkdir(parents=True)
    (out/"evidence.json").write_text(json.dumps({"passed":True,"session":session,"records":records,"destination":received},indent=2)+"\n")
    print("PASS native MCP: blocked calls never reached the destination; linked replies stored. Evidence:",out)


if __name__ == "__main__":
    main()
