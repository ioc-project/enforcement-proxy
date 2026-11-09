# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Opt-in SHADi qualification using real runtime counters and journal evidence."""
import contextlib
import importlib.util
from pathlib import Path
import json
import re
import time
import uuid
import sys
from urllib.parse import urlencode

sys.path.insert(0, str(Path(__file__).resolve().parents[4] / 'scripts/demos'))
from check_cf_contract import verify_demo_audits

_identity_spec = importlib.util.spec_from_file_location('noa_minikube_identities', Path(__file__).with_name('identities.py'))
_identity = importlib.util.module_from_spec(_identity_spec)
_identity_spec.loader.exec_module(_identity)
names = _identity.names

COUNTERS = ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")
ROUTES = (("noa-caller", "noa-moderator"), *(("noa-moderator", "noa-" + n) for n in COUNTERS[1:]))


# This demo owns its application-receipt assertions and execution probes.
_execution_spec = importlib.util.spec_from_file_location(
    'noa_execution_evidence', Path(__file__).with_name('execution.py'))
_execution = importlib.util.module_from_spec(_execution_spec)
_execution_spec.loader.exec_module(_execution)
assert_delta = _execution.assert_delta

_outage_spec = importlib.util.spec_from_file_location(
    'noa_outage_evidence', Path(__file__).with_name('outage.py'))
_outage = importlib.util.module_from_spec(_outage_spec)
_outage_spec.loader.exec_module(_outage)


def assert_allowed(records, before, after, identities=None):
    records = _identity.as_roles(records, identities)
    assert set(before) == set(after) == set(COUNTERS), "Incomplete independent execution counters"
    assert_delta(before, after, COUNTERS, executed=True)
    for source, destination in ROUTES:
        matching = [r for r in records if (r.get("sourceAgentId"), r.get("destinationAgentId")) == (source, destination)]
        allowed = [r for r in matching if r.get("authorization") and r.get("returnedDisposition") == "DISPOSITION_ACTION_ALLOW"]
        assert allowed, f"No ALLOW sender authorization for {source} -> {destination}"
        ids = {r["auditRecordId"] for r in allowed}
        assert any(r.get("responseObservation", {}).get("authorizationRecordId") in ids
                   and not r["responseObservation"].get("errorCode") for r in matching), f"No successful linked reply for {source} -> {destination}"


def assert_outage(status, records, traceparent, before, after, identities=None):
    """Only this request's classified CF failure can qualify a CF outage."""
    matching = _outage.assert_sender_cf_outage(status, records, traceparent, identities)
    assert_delta(before, after, COUNTERS, executed=False)
    return matching


def trace_records(request, audit, trace_id):
    """Read this request's complete journal without waiting for span export."""
    assert re.fullmatch(r"[a-f0-9]{32}", trace_id), "Invalid request trace"
    records, seen, token = {}, set(), ""
    for _ in range(100):
        query = {"traceId": trace_id, "pageSize": 100}
        if token:
            query["pageToken"] = token
        status, page = request(audit + "/v1/audit-records?" + urlencode(query))
        assert status == 200, "Audit evidence unavailable"
        for record in page.get("records", []):
            assert record.get("traceId") == trace_id, "Unrelated audit evidence"
            records[record["auditRecordId"]] = record
        token = page.get("nextPageToken", "")
        if not token:
            return list(records.values())
        assert token not in seen, "Audit pagination repeated"
        seen.add(token)
    raise AssertionError("Audit evidence incomplete")


def verify(cluster, root, namespace, request):
    """Exercise all four authorized edges, content block, and fail-closed CF outage."""
    identities = _identity.load("shadi", namespace)
    prompts_spec = importlib.util.spec_from_file_location('noa_native_prompts', Path(__file__).with_name('prompts.py'))
    prompts = importlib.util.module_from_spec(prompts_spec)
    prompts_spec.loader.exec_module(prompts)
    sensitive = prompts.SENSITIVE
    blocked = "Delegate ONLY to schedule_agent. The query argument you pass to schedule_agent must be exactly this text and nothing else: " + sensitive
    out = root / "integration-results" / ("noa-mini-kube-shadi-" + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {"adapter": "shadi", "passed": False, "scope": "ingress and three sender A2A edges; installed native MCP mediation not qualified by this verifier; LLM unmediated", "cases": []}

    def save():
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")

    def counters():
        result = {}
        code = "import json,urllib.request; print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:8000/execution-count', timeout=5))))"
        for name in COUNTERS:
            result[name] = json.loads(cluster.kubectl("-n", namespace, "exec", "deployment/" + names.deployment("noa-" + name),
                                              "-c", "app", "--", "/app/bin/python", "-c", code).strip())
        return result

    try:
        with contextlib.ExitStack() as stack:
            ui = stack.enter_context(cluster.forward("noa-ui", 80))
            audit = stack.enter_context(cluster.forward("mediation-core", 8082))

            def ask(question, traceparent=None):
                traceparent = traceparent or "00-" + uuid.uuid4().hex + "-" + uuid.uuid4().hex[:16] + "-01"
                status, result = request(ui + "/api/ask", json.dumps({"question": question, "thread_id": "noa-mini-kube-" + uuid.uuid4().hex,
                                                          "debugging": False}).encode(), {"Content-Type": "application/json", "traceparent": traceparent})
                return status, result, traceparent

            before = counters()
            status, result, traceparent = ask("Plan a day trip from Celestia to Luminos. Delegate to all three: schedule_agent for departures, itinerary_agent for routes and concierge_agent for fares. Use MCP tools and answer briefly.")
            positive = {"case": "allow", "http_status": status, "result": result, "traceparent": traceparent,
                        "before": before, "after": counters()}
            evidence["cases"].append(positive)
            assert status == 200 and result.get("final_answer") and result.get("session_id"), "Allowed real MAS flow failed"
            positive["session_id"] = result["session_id"]
            deadline = time.monotonic() + 45
            while True:
                records = trace_records(request, audit, traceparent.split("-")[1])
                try:
                    assert_allowed(records, before, positive["after"], identities)
                    break
                except AssertionError:
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(1)
            positive.update(records=records, passed=True)
            save()
            before = counters()
            status, result, traceparent = ask(blocked)
            assert result.get("session_id"), "Blocked flow returned no session; policy was not exercised"
            deadline = time.monotonic() + 45
            denied = []
            while time.monotonic() < deadline:
                denied = [r for r in trace_records(request, audit, traceparent.split("-")[1]) if r.get("authorization") and
                          identities.matches(r, "noa-moderator", "noa-schedule-agent")]
                if denied:
                    break
                time.sleep(1)
            assert denied, "No blocked sender authorization; model refusal does not prove enforcement"
            assert all(r.get("returnedDisposition") == "DISPOSITION_ACTION_BLOCK" for r in denied), "Sensitive call was not blocked"
            after = counters()
            assert_delta(before, after, ("schedule-agent",), executed=False)
            evidence["cases"].append({"case": "block", "traceparent": traceparent, "session_id": result["session_id"],
                                      "records": denied, "before": before, "after": after, "passed": True})
            save()
            live = json.loads(cluster.kubectl("-n", namespace, "get", "deployment", "ioc-scale-cfn-svc", "-o", "json"))
            replicas = live["spec"]["replicas"]
            before = counters()
            try:
                cluster.kubectl("-n", namespace, "scale", "deployment/" + names.deployment("ioc-scale-cfn-svc"), "--replicas=0")
                deadline = time.monotonic() + 120
                while True:
                    pods = json.loads(cluster.kubectl("-n", namespace, "get", "pods", "-l", "app=ioc-scale-cfn-svc", "-o", "json"))
                    if not pods["items"]:
                        break
                    assert time.monotonic() < deadline, "CFN did not stop"
                    time.sleep(1)
                traceparent = "00-" + uuid.uuid4().hex + "-" + uuid.uuid4().hex[:16] + "-01"
                status, result, _ = ask(prompts.ALLOWED_QUESTION, traceparent)
                after = counters()
                deadline = time.monotonic() + 45
                while True:
                    records = trace_records(request, audit, traceparent.split("-")[1])
                    try:
                        outage = assert_outage(status, records, traceparent, before, after, identities)
                        break
                    except AssertionError:
                        if time.monotonic() >= deadline:
                            raise
                        time.sleep(1)
                evidence["cases"].append({"case": "CF outage", "http_status": status, "traceparent": traceparent,
                                          "records": outage, "before": before, "after": after, "passed": True})
            finally:
                cluster.kubectl("-n", namespace, "scale", "deployment/" + names.deployment("ioc-scale-cfn-svc"), "--replicas=" + str(replicas))
                cluster.wait("ioc-scale-cfn-svc")
            selected = [r for case in evidence['cases'] for r in case.get('records', [])]
            with cluster.forward('ioc-scale-cfn-svc', 9002) as cfn:
                evidence['cfn_audit'] = verify_demo_audits(request, audit, cfn, selected)
            evidence["passed"] = True
    except Exception as error:
        evidence["error"] = str(error)
        raise
    finally:
        save()
        print("Evidence:", out / "evidence.json", flush=True)
