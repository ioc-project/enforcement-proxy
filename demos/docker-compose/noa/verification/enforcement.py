#!/usr/bin/env python3
"""SHADi negative-route qualification; Envoy uses its isolated integration driver."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import time
from urllib.parse import urlencode
from urllib.request import urlopen
import uuid

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / "demos/shared/verification/lib"))
from evidence import db_activity

SPECIALISTS = ("schedule_agent", "itinerary_agent", "concierge_agent")
AUDIT = os.getenv("DEMO_AUDIT_BASE_URL", "http://127.0.0.1:18082")
OXP = os.getenv("OXP_API_BASE_URL", "http://127.0.0.1:8081")


def cases(adapter):
    items = [{"role": "api", "identity": "noa-caller", "destination": "noa-planner", "kind": "ingress",
              "path": "/ingress/ask", "body": {"question": "Plan a synthetic trip"}}]
    for name in SPECIALISTS:
        for operation in ("message:send",):
            items.append({"role": "moderator", "identity": "noa-moderator", "destination": "noa-" + name.replace("_", "-"),
                "kind": "a2a", "path": f"/a2a/{name}/{operation}", "body": {"message": {
                    "messageId": str(uuid.uuid4()), "role": "ROLE_USER", "parts": [{"text": "Read public train departures"}]}}})
    return items


def fixture_block():
    output = subprocess.check_output([
        "docker", "exec", "ioc-scale-demo-noa-fake-ce", "wget", "-qO-", "--post-data=",
        "http://127.0.0.1:18000/demo/decisions/block",
    ], text=True)
    return json.loads(output)["traceparent"]


def arm_block_cases(items, arm):
    """Give each real SHADi proposal a Fake CE trace armed for BLOCK."""
    return [{**item, "parent": arm()} for item in items]


# Run in the real caller's container: its identity, mTLS certificate or private
# SHADi socket and installed transport are used; no credentials leave the host.
PROBE = r'''
import asyncio, json, sys
from noa_demo.shadi_evidence import Governance, EnforcementDenied
from noa_demo.shadi import dispatch
from noa_trip_planner.observability import initialize_observe, COORDINATOR_APPLICATION_ID
async def run():
    initialize_observe(COORDINATOR_APPLICATION_ID)
    adapter, items = json.loads(sys.argv[1])
    results = []
    for item in items:
        governance = Governance(item["identity"], tls=False)
        original = governance.publish
        reference = []
        async def publish(*args, **kwargs):
            value = await original(*args, **kwargs)
            reference.append(value)
            return value
        governance.publish = publish
        body = json.dumps(item["body"]).encode()
        result = {"case": item, "body": body.decode()}
        try:
            await asyncio.wait_for(dispatch(governance, "/run/host/send.sock", item["destination"], body,
                                           parent=item.get("parent", "")), 30)
            result["status"] = 200
        except EnforcementDenied:
            result["status"] = 403
        except Exception as error:
            result.update(status=503, error=type(error).__name__)
        result["traceparent"] = reference[-1] if reference else ""
        results.append(result)
    print(json.dumps(results), flush=True)
asyncio.run(run())
'''


def probe(adapter, items):
    results = []
    for role in dict.fromkeys(item["role"] for item in items):
        selected = [item for item in items if item["role"] == role]
        output = subprocess.check_output(["docker", "exec", "ioc-scale-demo-noa-" + role,
            "/app/bin/python", "-c", PROBE, json.dumps([adapter, selected])], text=True, timeout=180)
        results.extend(json.loads(output.splitlines()[-1]))
    return results


def counters():
    ports = {"moderator": 8000, "schedule-agent": 8000, "itinerary-agent": 8000,
             "concierge-agent": 8000}
    result = {}
    for role, port in ports.items():
        code = f"import json, urllib.request; print(json.load(urllib.request.urlopen('http://127.0.0.1:{port}/execution-count'))['count'])"
        result[role] = int(subprocess.check_output(["docker", "exec", "ioc-scale-demo-noa-" + role,
            "/app/bin/python", "-c", code], text=True))
    return result


def assert_not_executed(before, after):
    required = {"moderator", "schedule-agent", "itinerary-agent", "concierge-agent"}
    assert required == before.keys() == after.keys(), "Incomplete independent upstream evidence"
    assert before == after, "A blocked/outage request reached a real protected upstream"


def get(url):
    with urlopen(url, timeout=10) as response:
        return json.load(response)


def correlated_record(result, adapter, expected_disposition):
    _, trace, span, _ = result["traceparent"].split("-")
    deadline = time.monotonic() + 20
    while True:
        records = get(AUDIT + "/v1/audit-records?" + urlencode({"trace_id": trace, "span_id": span}))["records"]
        records = [record for record in records if not record.get("responseObservation")]
        rows = db_activity(trace, span)
        if len(records) == len(rows) == 1:
            break
        assert time.monotonic() < deadline, "Missing/ambiguous audit or ClickHouse activity"
        time.sleep(.2)
    record, row = records[0], rows[0]
    activities = get(OXP + "/api/v1/sessions/" + trace + "/spans?limit=500")["spans"]
    matching = [activity for activity in activities if activity["span_id"] == span]
    assert len(matching) == 1, "Missing/ambiguous OXP proposed activity"
    activity = matching[0]
    item, body = result["case"], result["body"].encode()
    assert record["sourceAgentId"] == item["identity"]
    assert record["destinationAgentId"] == item["destination"]
    expected = {"demo.mas_id": record["masId"], "demo.trace_id": trace,
        "demo.source_agent_id": item["identity"], "demo.destination_agent_id": item["destination"],
        "demo.activity.phase": "proposed", "demo.activity.message": body.decode(),
        "demo.activity.sha256": hashlib.sha256(body).hexdigest()}
    for attrs in (activity["span_attributes"], row["SpanAttributes"]):
        for key, value in expected.items():
            assert attrs.get(key) == value, f"OXP/DB mismatch: {key}"
    assert activity["session_id"] == trace and activity["span_id"] == span
    assert row["ScopeName"] == "ioa.observe.tracer", "Proposal bypassed Observe"
    assert row["ResourceAttributes"].get("service.name") == "noa-trip-planner-mas"
    if expected_disposition:
        disposition = "BLOCK" if expected_disposition is True else expected_disposition
        assert record["returnedDisposition"] == "DISPOSITION_ACTION_" + disposition, record
    assert record.get("authorization"), "Not a SHADi sender authorization"
    assert not record.get("submittedForm", {}).get("body"), "SHADi audit must stay metadata-only"
    return record


def wait_healthy(container):
    deadline = time.monotonic() + 90
    while True:
        state = json.loads(subprocess.check_output(["docker", "inspect", "--format", "{{json .State}}", container], text=True))
        if state["Running"] and state.get("Health", {}).get("Status", "healthy") == "healthy":
            return
        assert time.monotonic() < deadline, f"Dependency did not recover: {container}"
        time.sleep(1)


def main():
    adapter = os.getenv("NOA_ADAPTER", "shadi")
    assert adapter == "shadi", "Envoy qualification uses envoy_integration.py"
    out = ROOT / "integration-results/noa" / ("noa-enforcement-" + str(uuid.uuid4()))
    out.mkdir(parents=True)
    evidence = {"adapter": adapter, "passed": False, "cases": [], "audits": []}
    try:
        before = counters()
        evidence["counters_before"] = before
        for result in probe(adapter, arm_block_cases(cases(adapter), fixture_block)):
            evidence["cases"].append(result)
            assert result["status"] == 403, result
            evidence["audits"].append(correlated_record(result, adapter, True))
        assert_not_executed(before, counters())
        print(f"PASS: {len(evidence['cases'])} ingress/A2A routes blocked, audit/OXP/ClickHouse correlated; protected agent counters unchanged.", flush=True)
        safe = cases(adapter)
        transport = "ioc-scale-demo-noa-enforcement-shadi-verifier"
        for container in ("ioc-scale-cfn-svc", "ioc-scale-oxp-api", transport):
            try:
                subprocess.run(["docker", "stop", container], check=True, stdout=subprocess.DEVNULL)
                for result in probe(adapter, safe):
                    evidence["cases"].append({"outage": container, **result})
                    assert result["status"] in (403, 503), result
                    # These outages can fail before sender authorization exists.
                    # Prove fail-closed through the real destination counters;
                    # audit delivery remains best effort.
                assert_not_executed(before, counters())
            finally:
                subprocess.run(["docker", "start", container], check=True, stdout=subprocess.DEVNULL)
                wait_healthy(container)
                if container == "ioc-scale-cfn-svc":
                    subprocess.run(["docker", "restart", transport], check=True, stdout=subprocess.DEVNULL)
            print("PASS: fail-closed with", container, "unavailable; dependency restored.", flush=True)
        evidence["counters_after"] = counters()
        assert_not_executed(before, evidence["counters_after"])
        evidence["passed"] = True
    finally:
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
        print("Evidence:", out / "evidence.json", flush=True)


if __name__ == "__main__":
    main()
