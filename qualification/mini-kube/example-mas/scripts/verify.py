# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Live evidence: real calls, independent execution counts and committed CFN records."""

import contextlib
import json
import re
from pathlib import Path
import sys
import time
from urllib.error import HTTPError
from urllib.request import Request, urlopen
import uuid

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / "scripts/qualification"))
from check_cf_contract import audit_records

PROJECT = "ioc-example-mas-demo"


def request(url, body=None, headers=None):
    try:
        with urlopen(
            Request(url, data=body, headers=headers or {}), timeout=180 if body else 10
        ) as response:
            return response.status, json.load(response)
    except HTTPError as error:
        return error.code, json.load(error)


def public_request(cluster, body, headers):
    """Call the public Service from a disposable client Pod on the cluster network."""
    catalogue = json.loads(cluster.kubectl("-n", PROJECT, "get", "configmap/demo-images", "-o", "json"))
    image = catalogue["data"]["example-mas"]
    if not re.fullmatch(r"[^\s@]+@sha256:[a-f0-9]{64}", image):
        raise ValueError("Public Service verification requires the installed immutable application image")
    name = "example-verify-" + uuid.uuid4().hex[:16]
    code = """import json, sys
from urllib.error import HTTPError
from urllib.request import Request, urlopen
url = 'http://ioc-example-mas-coordinator.ioc-example-mas-demo.svc.cluster.local:8000/ask'
try:
    response = urlopen(Request(url, data=sys.argv[1].encode(), headers=json.loads(sys.argv[2])), timeout=45)
except HTTPError as error:
    response = error
with response:
    print(json.dumps([response.status, json.load(response)]))
"""
    overrides = {
        "metadata": {"annotations": {"sidecar.istio.io/inject": "false"}},
        "spec": {"automountServiceAccountToken": False, "securityContext": {"runAsNonRoot": True, "runAsUser": 10001}},
    }
    raw = cluster.kubectl("-n", PROJECT, "run", name, "--image=" + image,
                          "--image-pull-policy=IfNotPresent", "--restart=Never", "--attach=true", "--rm=true",
                          "--quiet", "--pod-running-timeout=60s", "--overrides=" + json.dumps(overrides),
                          "--command", "--", "python", "-c", code, body.decode(), json.dumps(headers))
    return json.loads(raw.strip().splitlines()[-1])


def counter(role, cluster, adapter):
    if adapter not in ('envoy', 'openshell'):
        raise ValueError('counter adapter must be envoy or openshell')
    rows = json.loads(
        cluster.kubectl(
            "-n",
            "ioc-example-mas-demo",
            "get",
            "pods",
            "-l",
            "app=" + role,
            "-o",
            "json",
        )
    )["items"]
    ready = [
        p
        for p in rows
        if not p["metadata"].get("deletionTimestamp")
        and any(
            c.get("type") == "Ready" and c.get("status") == "True"
            for c in p.get("status", {}).get("conditions", [])
        )
    ]
    if len(ready) != 1:
        raise AssertionError("Expected exactly one actual ready " + role + " Pod")
    pod = ready[0]
    port = 8001 if role == "mcp" else 8000
    endpoint = f"http://127.0.0.1:{port}/execution-count"
    if adapter == "envoy":
        container = "istio-proxy"
        command = ["/usr/bin/curl", "--fail", "--silent", "--show-error", "--max-time", "5", endpoint]
    else:
        container = "app"
        command = ["python", "-c", f"import urllib.request; print(urllib.request.urlopen({endpoint!r}, timeout=5).read().decode())"]
    raw = cluster.kubectl("-n", PROJECT, "exec", pod["metadata"]["name"], "-c", container, "--", *command)
    result = json.loads(raw)
    result["pod_uid"] = pod["metadata"]["uid"]
    return result


def assert_case(action, status, records, before, after, ids, *, check_responses=False):
    members = {
        m["workload_ref"]
        .split("/Deployment:")[1]
        .removeprefix("ioc-example-mas-"): m.get(
            "agent_id", m.get("mcp_server_id")
        )
        for m in ids["workloads"]
    }
    assert records and all(
        r.get("masId") == ids["mas_id"] for r in records
    ), "No exact MAS/trace-scoped CFN evidence"
    assert len({r["auditRecordId"] for r in records}) == len(
        records
    ), "Duplicate CFN evidence"
    for role in ("worker", "mcp"):
        assert (
            before[role]["pod_uid"] == after[role]["pod_uid"]
            and before[role]["instance_id"] == after[role]["instance_id"]
        ), "Application restarted during the check"
        delta = after[role]["count"] - before[role]["count"]
        if action == "response-block":
            assert delta == 1, "Response denial must follow exactly one destination execution"
        else:
            assert (delta > 0 if action == "allow" else delta == 0), "Protected destination effect differs from decision"

    def edge(source, destination):
        return [
            r
            for r in records
            if (r.get("sourceAgentId"), r.get("destinationAgentId"))
            == (members[source], members[destination])
        ]

    first = edge("coordinator", "worker")
    assert first, "Missing governed A2A edge"
    if check_responses and action in ("allow", "response-block"):
        requests = {r["auditRecordId"]: r for r in first if r.get("direction") == "DIRECTION_REQUEST"}
        responses = [r for r in first if r.get("direction") == "DIRECTION_RESPONSE"]
        linked = {r.get("boundaryEvidence", {}).get("request_audit_record_id") for r in responses}
        assert len(requests) == len(responses) == 2 and linked == set(requests), "Expected linked observations at both mesh proxies"
        blocked = action == "response-block"
        for response in responses:
            boundary = response["boundaryEvidence"]
            parent = requests[boundary["request_audit_record_id"]]
            assert parent.get("returnedDisposition") == "DISPOSITION_ACTION_ALLOW"
            assert (response["traceId"], response["spanId"]) == (parent["traceId"], parent["spanId"])
            assert boundary.get("request_upstream_invocation") == "completed"
            assert response.get("returnedDisposition") == ("DISPOSITION_ACTION_BLOCK" if blocked else "DISPOSITION_ACTION_ALLOW")
            assert response.get("appliedOutcome") == ("APPLIED_OUTCOME_BLOCKED" if blocked else "APPLIED_OUTCOME_ALLOWED")
            assert response.get("upstreamInvocation") == ("UPSTREAM_INVOCATION_STATE_NOT_CALLED" if blocked else "UPSTREAM_INVOCATION_STATE_ATTEMPTED")
    if action == "response-block":
        assert status == 403, "Expected withheld output after destination execution"
        return
    if action == "allow":
        assert status == 200, "Allowed workflow failed"
        for route in (first, edge("worker", "mcp")):
            assert any(
                r.get("returnedDisposition") == "DISPOSITION_ACTION_ALLOW"
                for r in route
            ), "Missing CFN ALLOW"
    else:
        assert status == 403, "Expected a policy refusal, not a transport failure"
        assert any(
            r.get("returnedDisposition") == "DISPOSITION_ACTION_BLOCK" for r in first
        ), "A refusal alone does not prove CFN BLOCK"


def run(cluster, values, ids):
    if values["DEMO_ADAPTER"] not in ("envoy", "openshell"):
        raise ValueError("This native verification requires envoy or openshell")
    out = ROOT / "integration-results" / ("example-mas-minikube-" + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {
        "passed": False,
        "adapter": values["DEMO_ADAPTER"],
        "profile": cluster.context,
        "cases": [],
    }
    allowed = (
        values.get("EXAMPLE_ALLOWED_TEXT")
        or "Please normalize this demonstration text."
    )
    blocked = values.get("EXAMPLE_BLOCKED_TEXT")
    if not blocked:
        raise ValueError("Configure a BLOCK input matching the actual CE policy")
    try:
        with contextlib.ExitStack() as stack:
            audit = stack.enter_context(cluster.forward("ioc-scale-cfn-svc", 9002))
            adapter = values["DEMO_ADAPTER"]
            if adapter == "openshell":
                application = stack.enter_context(cluster.forward("coordinator", 8000))
            check_responses = adapter == "envoy" and values.get("A2A_RESPONSE_ENABLED", "").lower() in ("true", "1", "t")
            cases = [("allow", allowed), ("block", blocked)]
            if check_responses:
                cases.extend([("response-block", "Please normalize RESPONSE_ONLY_SECRET"), ("allow", allowed)])
            for action, text in cases:
                trace = uuid.uuid4().hex
                native = None
                if values["DEMO_ADAPTER"] == "openshell":
                    import openshell_verify

                    native = openshell_verify.inventory(cluster, ids)
                    before = {
                        role: openshell_verify.counter(cluster, native, role)
                        for role in ("worker", "mcp")
                    }
                else:
                    before = {
                        role: counter(role, cluster, values["DEMO_ADAPTER"]) for role in ("worker", "mcp")
                    }
                body = json.dumps({"question": text}).encode()
                headers = {"Content-Type": "application/json",
                           "traceparent": "00-" + trace + "-" + uuid.uuid4().hex[:16] + "-01"}
                if adapter == "envoy":
                    status, result = public_request(cluster, body, headers)
                else:
                    status, result = request(application + "/ask", body, headers)
                if native:
                    after = {
                        role: openshell_verify.counter(cluster, native, role)
                        for role in ("worker", "mcp")
                    }
                    assert (
                        openshell_verify.inventory(cluster, ids) == native
                    ), "Native binding changed during the check"
                else:
                    after = {role: counter(role, cluster, values["DEMO_ADAPTER"]) for role in ("worker", "mcp")}
                entry = {
                    "action": action,
                    "trace_id": trace,
                    "status": status,
                    "result": result,
                    "before": before,
                    "after": after,
                }
                evidence["cases"].append(entry)
                deadline = time.monotonic() + 45
                while True:
                    records = audit_records(request, audit, trace_id=trace)
                    entry["records"] = records
                    try:
                        assert_case(action, status, records, before, after, ids, check_responses=check_responses)
                        if action == "response-block":
                            assert "RESPONSE_ONLY_SECRET" not in json.dumps(result), "Protected output reached the caller"
                        if native:
                            openshell_verify.assert_observations(
                                action, records, native
                            )
                            entry["native_binding"] = native
                        break
                    except AssertionError:
                        if time.monotonic() >= deadline:
                            raise
                        time.sleep(1)
                entry["passed"] = True
        evidence["passed"] = True
        print(
            "PASS: real allow/block, current Pod execution effects and committed exact-ID CFN evidence"
        )
    finally:
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
        print("Evidence:", out / "evidence.json")
