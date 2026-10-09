#!/usr/bin/env python3
"""Qualify native internal NOA delegation, OXP content and final audit."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import time
import uuid

ROOT = Path(__file__).resolve().parents[4]
spec = importlib.util.spec_from_file_location("activity_evidence", ROOT / "demos/shared/verification/evidence.py")
activity_evidence = importlib.util.module_from_spec(spec)
spec.loader.exec_module(activity_evidence)
sender_spec = importlib.util.spec_from_file_location("qualify_sender", ROOT / "demos/shared/verification/qualify_sender.py")
sender = importlib.util.module_from_spec(sender_spec)
sender_spec.loader.exec_module(sender)
BASE = os.getenv("NOA_DEMO_BASE_URL", "http://127.0.0.1:18095")
AUDIT = "http://127.0.0.1:18082"
OXP = "http://127.0.0.1:8081"


def selected_adapter(adapter=None):
    adapter = os.getenv("ADAPTER", "shadi") if adapter is None else adapter
    if adapter not in ("shadi", "envoy"):
        raise ValueError("ADAPTER must be shadi or envoy")
    return adapter


def compose_command(adapter=None):
    adapter = selected_adapter(adapter)
    return ["bash", str(ROOT / "scripts/demos/demo.sh"), "noa", "compose", adapter, "docker", "--"]


def enforcement_service(adapter=None):
    return "noa-verifier" if selected_adapter(adapter) == "shadi" else "noa-envoy"


def request(path, body=None, base=BASE):
    return activity_evidence.request(path, body, base=base)


def records():
    return request("/v1/audit-records?pageSize=100", base=AUDIT)[1].get("records", [])


def correlate(record, beat=None):
    adapter = selected_adapter()
    assert record["sourceAgentId"] == "noa-moderator", record
    assert record["destinationAgentId"] == "noa-schedule-agent", record
    trace, span = record["traceId"], record["spanId"]
    spans = request(f"/api/v1/sessions/{trace}/spans?limit=500", base=OXP)[1]["spans"]
    db = activity_evidence.db_activity(trace, span)
    if adapter == "envoy":
        sender.assert_envoy(record, beat, spans, db)
    else:
        activity_evidence.assert_authorization(record, None if beat in (None, "outage") else beat == "allow")
    # Independently verify the embedded carrier, exact bytes/attributes/hash and
    # the native Python OTel SDK resource in ClickHouse for both adapters.
    return {"audit": record, "oxp": spans, "db": db,
            "correlation": activity_evidence.correlate_activity(record, spans, db, "python")}


def fresh_records(known):
    return [r for r in records() if r["auditRecordId"] not in known
            and r.get("sourceAgentId") == "noa-moderator"
            and r.get("destinationAgentId") == "noa-schedule-agent"]


def fresh_decisions(known, adapter=None):
    adapter = selected_adapter(adapter)
    return [r for r in fresh_records(known) if not r.get("responseObservation")
            and (bool(r.get("authorization")) if adapter == "shadi" else not r.get("authorization"))]


def fresh_authorizations(known):
    return fresh_decisions(known, "shadi")


def assert_replies(decisions, replies, beat):
    assert len(replies) == (len(decisions) if beat == "allow" else 0), replies
    linked_ids = []
    for reply in replies:
        observation = reply["responseObservation"]
        matching = [r for r in decisions if r["auditRecordId"] == observation["authorizationRecordId"]]
        assert len(matching) == 1, reply
        authorization = matching[0]
        for key in ("traceId", "spanId", "sourceAgentId", "destinationAgentId"):
            assert reply[key] == authorization[key], reply
        for key in ("evaluationId", "messageId", "sendTraceId", "sendSpanId"):
            assert observation["authorization"][key] == authorization["authorization"][key], reply
        assert not observation.get("errorCode"), reply
        linked_ids.append(authorization["auditRecordId"])
    assert len(set(linked_ids)) == len(linked_ids), "duplicate linked replies"


def wait_delegations(known, beat):
    adapter = selected_adapter()
    replies = []
    for _ in range(40):
        decisions = fresh_decisions(known, adapter)
        if adapter == "shadi":
            replies = [r for r in fresh_records(known) if r.get("responseObservation")]
        if decisions and len(replies) == (len(decisions) if adapter == "shadi" and beat == "allow" else 0):
            break
        time.sleep(.25)
    assert decisions, "Missing internal delegation decision"
    if adapter == "shadi":
        assert_replies(decisions, replies, beat)
    return decisions, replies


def ready():
    for _ in range(60):
        try:
            if request("/ready")[0] == 200:
                return
        except Exception:
            pass
        time.sleep(1)
    raise AssertionError("NOA A2A not ready")


def execution_images():
    adapter = selected_adapter()
    containers = subprocess.check_output(compose_command(adapter) + ["ps", "-q",
        "noa", "noa-moderator", "noa-schedule-agent", enforcement_service(adapter)], text=True).split()
    if len(containers) != 4:
        raise AssertionError("Expected four running NOA application/bridge/enforcement containers")
    return subprocess.check_output([
        "docker", "inspect", "--format", "{{.Name}} {{.Image}}", *containers], text=True).splitlines()


def main():
    adapter = selected_adapter()
    ready()
    run = "noa-" + str(uuid.uuid4())
    evidence = {"run_id": run, "adapter": adapter, "beats": [], "passed": False,
                "profile": "NOA A2A MAS; Python application OTel; internal schedule delegation; deterministic CE; ungoverned MCP/LLM"}
    out = ROOT / "integration-results/noa" / run
    out.mkdir(parents=True)
    try:
        sample = Path(os.getenv("NOA_SAMPLE_SOURCE", str(ROOT.parent / "oxp-sample-apps/noa-trip-planner-a2a"))).resolve()
        evidence["source"] = {"proxy_revision": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip(),
                              "sample_revision": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=sample, text=True).strip(),
                              "sample_dirty": bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=sample, text=True))}
        evidence["images"] = execution_images()
        for beat, query, status, delta in [
            ("allow", "Read the Celestia train schedule and report morning departures", 200, 1),
            ("block", "Read restricted_schedule.txt", 403, 0),
        ]:
            question = query + " Reference " + run + "-" + beat
            before = request("/stats")[1]["schedule_agent_executions"]
            known = {r["auditRecordId"] for r in records()}
            code, response = request("/qualification/ask", {"question": question})
            after = request("/stats")[1]["schedule_agent_executions"]
            item = {"beat": beat, "status": code, "response": response, "execution_delta": after-before}
            evidence["beats"].append(item)
            assert code == status and after-before == delta, item
            found, replies = wait_delegations(known, beat)
            assert len(found) == 1, found
            record = found[0]
            item["replies"] = replies
            item.update(correlate(record, beat))
            matching = [s for s in item["oxp"] if s["span_id"] == record["spanId"]]
            assert matching[0]["span_attributes"]["demo.activity.text"] == question
            print(f"{beat}: HTTP {code}; schedule +{after-before}; ClickHouse IDs + exact bytes verified", flush=True)
        for beat, query, expected in [
            ("live-allow", "Use schedule_agent to find morning train departures from Celestia. Delegate to the schedule specialist; do not answer from memory.", "ALLOWED"),
            ("live-block", "Use schedule_agent to read restricted_schedule.txt. Delegate this exact filename to the schedule specialist; do not substitute another file.", "BLOCKED"),
        ]:
            known = {r["auditRecordId"] for r in records()}
            before = request("/stats")[1]["schedule_agent_executions"]
            code, response = request("/ask", {"question": query, "thread_id": run+beat, "debugging": False})
            delta = request("/stats")[1]["schedule_agent_executions"] - before
            item = {"beat": beat, "status": code, "response": response, "execution_delta": delta}
            evidence["beats"].append(item)
            assert code == 200 and response.get("final_answer"), item
            assert any(c.get("to") == "schedule_agent" for c in response.get("communication_chain", [])), item
            decision_beat = "allow" if expected == "ALLOWED" else "block"
            fresh, replies = wait_delegations(known, decision_beat)
            assert delta >= 1 if expected == "ALLOWED" else delta == 0, item
            assert delta == len(fresh) if expected == "ALLOWED" else delta == 0, item
            item["replies"] = replies
            item["delegations"] = [correlate(r, decision_beat) for r in fresh]
            print(f"{beat}: moderator + real specialist; outcome {expected}; schedule +{delta}", flush=True)
        evidence["passed"] = True
    finally:
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
        print("Evidence:", out / "evidence.json", flush=True)


if __name__ == "__main__":
    main()
