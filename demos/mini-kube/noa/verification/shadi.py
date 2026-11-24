# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Opt-in SHADi qualification using real runtime counters and journal evidence."""
import contextlib
import importlib.util
import json
from pathlib import Path
import re
import sys
import time
import uuid

sys.path.insert(0, str(Path(__file__).resolve().parents[4] / 'scripts/demos'))
from check_cf_contract import verify_demo_audits, audit_records

_identity_spec = importlib.util.spec_from_file_location('noa_minikube_identities', Path(__file__).with_name('identities.py'))
_identity = importlib.util.module_from_spec(_identity_spec)
_identity_spec.loader.exec_module(_identity)
names = _identity.names

COUNTERS = ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")
ROUTES = (("noa-caller", "noa-moderator"), *(("noa-moderator", "noa-" + n) for n in COUNTERS[1:]))
LLM_ROUTE = "/providers/ai_gateway_base_url/chat/completions"
BLOCKED = "DISPOSITION_ACTION_BLOCK"

# Probe the moderator's application-side sender, as the provider policy may
# block the sensitive UI prompt before the model can produce a delegation.
A2A_BLOCK_PROBE = """
import asyncio
import json
import sys

from ioa_observe.sdk.tracing import session_start
from noa_demo.shadi import ShadiMessenger, initialize_observe
from noa_demo.shadi_evidence import EnforcementDenied, Governance
from noa_trip_planner.observability import COORDINATOR_APPLICATION_ID
from opentelemetry.context import get_value

async def main():
    initialize_observe(COORDINATOR_APPLICATION_ID)
    session_start()
    session = get_value("session.id")
    try:
        await ShadiMessenger(Governance("noa-moderator", tls=False)).send("schedule_agent", sys.argv[1])
    except EnforcementDenied:
        print(json.dumps({"session": session}))
    else:
        raise AssertionError("Sensitive delegation returned from the schedule agent")

asyncio.run(main())
"""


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
    roles = _identity.as_roles(records, identities)
    assert set(before) == set(after) == set(COUNTERS), "Incomplete independent execution counters"
    assert_delta(before, after, COUNTERS, executed=True)
    for source, destination in ROUTES:
        matching = [r for r in roles if (r.get("sourceAgentId"), r.get("destinationAgentId")) == (source, destination)]
        allowed = [r for r in matching if r.get("authorization") and r.get("returnedDisposition") == "DISPOSITION_ACTION_ALLOW"]
        assert allowed, f"No ALLOW sender authorization for {source} -> {destination}"
        ids = {r["auditRecordId"] for r in allowed}
        assert any(r.get("responseObservation", {}).get("authorizationRecordId") in ids
                   and not r["responseObservation"].get("errorCode") for r in matching), f"No successful linked reply for {source} -> {destination}"
    allowed_models = {
        r["sourceAgentId"] for r in roles
        if r.get("destinationAgentId") == "noa-llm"
        and r.get("protocol") == "llm"
        and r.get("operatingModel") == "shadi_provider"
        and r.get("route") == LLM_ROUTE
        and r.get("returnedDisposition") == "DISPOSITION_ACTION_ALLOW"
        and r.get("appliedOutcome") == "APPLIED_OUTCOME_ALLOWED"
        and r.get("upstreamInvocation") == "UPSTREAM_INVOCATION_STATE_COMPLETED"
    }
    missing = {"noa-" + name for name in COUNTERS} - allowed_models
    assert not missing, f"No completed SHADi provider ALLOW for {', '.join(sorted(missing))}"
    return records


def _held_by_policy(record):
    return (record.get("returnedDisposition") == BLOCKED
            and record.get("appliedOutcome") == "APPLIED_OUTCOME_BLOCKED"
            and record.get("upstreamInvocation") == "UPSTREAM_INVOCATION_STATE_NOT_CALLED"
            and not record.get("degradationReason"))


def assert_provider_block(status, records, before, after, identities):
    assert 400 <= status < 600, "Sensitive request did not fail"
    providers = [r for r in records if r.get("protocol") == "llm"]
    assert len(providers) == 1, "Expected one model provider decision for the sensitive request"
    record = providers[0]
    assert (identities.matches(record, "noa-moderator", "noa-llm")
            and record.get("operatingModel") == "shadi_provider" and record.get("route") == LLM_ROUTE
            and _held_by_policy(record)), "No SHADi provider policy BLOCK before upstream invocation"
    assert_delta(before, after, COUNTERS[1:], executed=False)
    return providers


def assert_a2a_block(records, session, before, after, identities):
    assert isinstance(session, str) and re.fullmatch(r"[A-Za-z0-9_-]{1,128}", session), "Invalid A2A probe session"
    assert len(records) == 2 and all(
        identities.matches(r, "noa-moderator", "noa-schedule-agent")
        and r.get("protocol") == "a2a" and r.get("returnedDisposition") == BLOCKED
        and r.get("extra", {}).get("ioc.transport") == "slim"
        and r.get("extra", {}).get("ioc.observe.session_id") == session for r in records
    ), "Expected two native A2A BLOCK records for the schedule agent"
    authorizations = [r for r in records if r.get("authorization")]
    assert len(authorizations) == 1, "Expected one blocked sender authorization"
    auth = authorizations[0]
    replies = [r for r in records if r.get("responseObservation")]
    assert len(replies) == 1, "Expected one blocked sender reply"
    reply = replies[0]
    observation = reply["responseObservation"]
    assert (auth.get("auditRecordId") and not auth.get("degradationReason") and _held_by_policy(reply)
            and observation.get("authorizationRecordId") == auth["auditRecordId"]
            and observation.get("errorCode") == "blocked"
            and (reply.get("traceId"), reply.get("spanId")) == (auth.get("traceId"), auth.get("spanId"))
            ), "No linked A2A policy BLOCK before upstream invocation"
    assert_delta(before, after, COUNTERS, executed=False)
    return records


def assert_outage(status, records, traceparent, before, after, identities=None):
    """Only this request's classified CF failure can qualify a CF outage."""
    matching = _outage.assert_sender_cf_outage(status, records, traceparent, identities)
    assert_delta(before, after, COUNTERS, executed=False)
    return matching


def trace_records(request, audit, trace_id):
    """Read this request's complete journal without waiting for span export."""
    assert re.fullmatch(r"[a-f0-9]{32}", trace_id), "Invalid request trace"
    return audit_records(request, audit, trace_id=trace_id)


def _wait_for_records(read, check):
    deadline = time.monotonic() + 45
    while True:
        records = read()
        try:
            return check(records)
        except AssertionError:
            if time.monotonic() >= deadline:
                raise
            time.sleep(1)


def verify(cluster, root, namespace, request):
    """Exercise four A2A edges, the mediated model, content block and CF outage."""
    identities = _identity.load("shadi", namespace)
    prompts_spec = importlib.util.spec_from_file_location('noa_native_prompts', Path(__file__).with_name('prompts.py'))
    prompts = importlib.util.module_from_spec(prompts_spec)
    prompts_spec.loader.exec_module(prompts)
    sensitive = prompts.SENSITIVE
    blocked = "Delegate ONLY to schedule_agent. The query argument you pass to schedule_agent must be exactly this text and nothing else: " + sensitive
    out = root / "integration-results" / ("noa-mini-kube-shadi-" + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {"adapter": "shadi", "passed": False, "scope": "ingress and three sender A2A edges; configured LLM provider mediation; separate verifier checks native MCP", "cases": []}

    def save():
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")

    def counters():
        result = {}
        code = "import json,urllib.request; print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:8000/execution-count', timeout=5))))"
        for name in COUNTERS:
            deployment = names.deployment("noa-" + name)
            host = "noa-planner-host" if name == "moderator" else "noa-" + name + "-host"
            result[name] = json.loads(cluster.kubectl("-n", namespace, "exec", "deployment/" + deployment,
                                              "-c", host, "--", "python3", "-c", code).strip())
        return result

    try:
        with contextlib.ExitStack() as stack:
            ui = stack.enter_context(cluster.forward("noa-ui", 80))
            audit = stack.enter_context(cluster.forward("ioc-scale-cfn-svc", 9002))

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
            records = _wait_for_records(lambda: trace_records(request, audit, traceparent.split("-")[1]),
                                        lambda rows: assert_allowed(rows, before, positive["after"], identities))
            positive.update(records=records, passed=True)
            save()

            before = counters()
            status, _, traceparent = ask(blocked)
            after = counters()
            provider = {"case": "provider block", "http_status": status, "traceparent": traceparent,
                        "before": before, "after": after}
            evidence["cases"].append(provider)
            records = _wait_for_records(
                lambda: trace_records(request, audit, traceparent.split("-")[1]),
                lambda rows: assert_provider_block(status, rows, before, after, identities))
            provider.update(records=records, passed=True)
            save()

            before = counters()
            raw = cluster.kubectl("-n", namespace, "exec", "-i", "deployment/" + names.deployment("noa-moderator"),
                                  "-c", "app", "--", "/app/bin/python", "-", sensitive, data=A2A_BLOCK_PROBE)
            session = json.loads(raw.strip().splitlines()[-1])["session"]
            after = counters()
            a2a = {"case": "a2a block", "session_id": session, "before": before, "after": after}
            evidence["cases"].append(a2a)
            records = _wait_for_records(
                lambda: [r for r in audit_records(request, audit)
                         if r.get("extra", {}).get("ioc.observe.session_id") == session],
                lambda rows: assert_a2a_block(rows, session, before, after, identities))
            a2a.update(records=records, passed=True)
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
            finally:
                cluster.kubectl("-n", namespace, "scale", "deployment/" + names.deployment("ioc-scale-cfn-svc"), "--replicas=" + str(replicas))
                cluster.wait("ioc-scale-cfn-svc")
            audit = stack.enter_context(cluster.forward('ioc-scale-cfn-svc', 9002))
            outage = _wait_for_records(
                lambda: trace_records(request, audit, traceparent.split("-")[1]),
                lambda rows: assert_outage(status, rows, traceparent, before, after, identities))
            evidence["cases"].append({"case": "CF outage", "http_status": status, "traceparent": traceparent,
                                      "records": outage, "before": before, "after": after, "passed": True})
            selected = [r for case in evidence['cases'] for r in case.get('records', [])]
            with cluster.forward('ioc-scale-cfn-svc', 9002) as cfn:
                evidence['cfn_audit'] = verify_demo_audits(request, cfn, selected)
            evidence["passed"] = True
    except Exception as error:
        evidence["error"] = str(error)
        raise
    finally:
        save()
        print("Evidence:", out / "evidence.json", flush=True)
