#!/usr/bin/env python3
"""Qualify native internal NOA delegation, OXP content and final audit."""
import base64
import importlib.util
import json
from pathlib import Path
import subprocess
import time
import uuid

ROOT = Path(__file__).resolve().parents[3]
spec = importlib.util.spec_from_file_location("ingress", ROOT / "demos/shadi/noa-trip-planner/verify.py")
ingress = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ingress)
BASE = "http://127.0.0.1:18095"
AUDIT = "http://127.0.0.1:18082"
OXP = "http://127.0.0.1:8081"


def request(path, body=None, base=BASE):
    return ingress.request(path, body, base=base)


def records():
    return request("/v1/audit-records?pageSize=100", base=AUDIT)[1].get("records", [])


def correlate(record):
    message = json.loads(base64.b64decode(record["submittedForm"]["body"]))
    _, trace, span, _ = message["metadata"]["observe"]["traceparent"].split("-")
    spans = request(f"/api/v1/sessions/{trace}/spans?limit=500", base=OXP)[1]["spans"]
    db = ingress.db_activity(trace, span)
    _, transport_trace, transport_span, _ = message["metadata"]["traceparent"].split("-")
    assert transport_trace == trace and transport_span != span
    assert len(db) == 1 and db[0]["ParentSpanId"] == transport_span
    return {"audit": record, "oxp": spans, "db": db,
            "correlation": ingress.correlate_activity(record, spans, db, "python")}


def ready():
    for _ in range(60):
        try:
            if request("/ready")[0] == 200:
                return
        except Exception:
            pass
        time.sleep(1)
    raise AssertionError("NOA A2A not ready")


def main():
    ready()
    run = "noa-a2a-" + str(uuid.uuid4())
    evidence = {"run_id": run, "beats": [], "passed": False,
                "profile": "Python application OTel; native A2A internal schedule delegation; deterministic CE; local specialist tools"}
    out = ROOT / "integration-results/noa-a2a" / run
    out.mkdir(parents=True)
    try:
        sample = ROOT.parent / "oxp-sample-apps"
        evidence["source"] = {"proxy_revision": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip(),
                              "sample_revision": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=sample, text=True).strip(),
                              "sample_dirty": bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=sample, text=True))}
        evidence["images"] = subprocess.check_output(["docker", "inspect", "--format", "{{.Name}} {{.Image}}",
            "noa-a2a-noa-1", "noa-a2a-bridge-1", "noa-a2a-slim-1", "ioc-scale-demo-fake-ce"], text=True).splitlines()
        for beat, query, status, delta in [
            ("allow", "Read the Celestia train schedule and report morning departures", 200, 1),
            ("block", "Read restricted_schedule.txt", 403, 0),
        ]:
            question = query + " Reference " + run + "-" + beat
            before = request("/stats")[1]["schedule_agent_executions"]
            code, response = request("/qualification/ask", {"question": question})
            after = request("/stats")[1]["schedule_agent_executions"]
            item = {"beat": beat, "status": code, "response": response, "execution_delta": after-before}
            evidence["beats"].append(item)
            assert code == status and after-before == delta, item
            record = None
            for _ in range(40):
                found = [r for r in records() if question in base64.b64decode(r.get("submittedForm", {}).get("body", "")).decode()]
                if len(found) == 1:
                    record = found[0]
                    break
                time.sleep(.25)
            assert record, "Missing internal final audit"
            assert record["sourceAgentId"] == "acme/noa-a2a/moderator"
            assert record["destinationAgentId"] == "noa-schedule-agent"
            assert record["appliedOutcome"] == "APPLIED_OUTCOME_" + ("ALLOWED" if delta else "BLOCKED")
            assert record["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_" + ("COMPLETED" if delta else "NOT_CALLED")
            item.update(correlate(record))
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
            for _ in range(40):
                fresh = [r for r in records() if r["auditRecordId"] not in known and r["sourceAgentId"] == "acme/noa-a2a/moderator"]
                if fresh:
                    break
                time.sleep(.25)
            assert fresh, "Moderator did not pass through enforcement"
            assert all(r["appliedOutcome"] == "APPLIED_OUTCOME_"+expected for r in fresh), fresh
            assert delta >= 1 if expected == "ALLOWED" else delta == 0, item
            item["delegations"] = [correlate(r) for r in fresh]
            print(f"{beat}: moderator + real specialist; outcome {expected}; schedule +{delta}", flush=True)
        evidence["passed"] = True
    finally:
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
        print("Evidence:", out / "evidence.json", flush=True)


if __name__ == "__main__":
    import sys
    sys.path.insert(0, str(ROOT / 'demos/shared'))
    from hosted_verify import run
    run('noa-schedule')
