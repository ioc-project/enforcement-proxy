# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Live evidence: real calls, independent execution counts and committed CFN records."""

import json
from pathlib import Path
import sys
import time
from urllib.error import HTTPError
from urllib.request import Request, urlopen
import uuid

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / "scripts/demos"))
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


def counter(role, cluster):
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
    raw = cluster.kubectl(
        "-n",
        "ioc-example-mas-demo",
        "exec",
        pod["metadata"]["name"],
        "-c",
        "app",
        "--",
        "python",
        "-c",
        "import json,urllib.request; print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:"
        + str(port)
        + "/execution-count',timeout=5))))",
    )
    result = json.loads(raw)
    result["pod_uid"] = pod["metadata"]["uid"]
    return result


def assert_case(action, status, records, before, after, ids):
    members = {
        m["workload_ref"]
        .split("/Deployment:")[1]
        .removeprefix("ioc-scale-demo-example-mas-"): m.get(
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
        assert (
            delta > 0 if action == "allow" else delta == 0
        ), "Protected destination effect differs from decision"

    def edge(source, destination):
        return [
            r
            for r in records
            if (r.get("sourceAgentId"), r.get("destinationAgentId"))
            == (members[source], members[destination])
        ]

    first = edge("coordinator", "worker")
    assert first, "Missing governed A2A edge"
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
    if values["DEMO_ADAPTER"] not in ("envoy", "shadi", "openshell"):
        raise ValueError("This native verification requires envoy, shadi or openshell")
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
        with cluster.forward("coordinator", 8000) as application, cluster.forward(
            "ioc-scale-cfn-svc", 9002
        ) as audit:
            for action, text in (("allow", allowed), ("block", blocked)):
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
                        role: counter(role, cluster) for role in ("worker", "mcp")
                    }
                status, result = request(
                    application + "/ask",
                    json.dumps({"question": text}).encode(),
                    {
                        "Content-Type": "application/json",
                        "traceparent": "00-"
                        + trace
                        + "-"
                        + uuid.uuid4().hex[:16]
                        + "-01",
                    },
                )
                if native:
                    after = {
                        role: openshell_verify.counter(cluster, native, role)
                        for role in ("worker", "mcp")
                    }
                    assert (
                        openshell_verify.inventory(cluster, ids) == native
                    ), "Native binding changed during the check"
                else:
                    after = {role: counter(role, cluster) for role in ("worker", "mcp")}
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
                        assert_case(action, status, records, before, after, ids)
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
