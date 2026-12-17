# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Live evidence: real calls, independent execution counts and committed CFN records."""

import json
from contextlib import contextmanager, nullcontext
import importlib.util
from pathlib import Path
import sys
import time
from urllib.error import HTTPError
from urllib.request import Request, urlopen
import uuid

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / "scripts/qualification"))
from check_cf_contract import audit_records

PROJECT = "ioc-scale-demo-example-mas"


def request(url, body=None, headers=None):
    try:
        with urlopen(
            Request(url, data=body, headers=headers or {}), timeout=180 if body else 10
        ) as response:
            return response.status, json.load(response)
    except HTTPError as error:
        raw = error.read()
        try:
            result = json.loads(raw)
        except ValueError:
            result = {"body": raw.decode("utf-8", errors="replace")}
        return error.code, result


@contextmanager
def cf_failure(values, env, command):
    """Stop only the owned CFN on an explicitly selected engine; always restore it."""
    expected = values.get("EXAMPLE_VERIFY_ENGINE_ID")
    if (values.get("EXAMPLE_PLATFORM") != "managed" or values["RUNTIME_ADAPTER"] != "envoy"
            or values.get("ENFORCEMENT_FAILURE_POSTURE", "fail_closed") != "fail_closed" or not expected):
        raise ValueError("CF failure verification requires managed Envoy, fail_closed and EXAMPLE_VERIFY_ENGINE_ID")
    actual = command("docker", "info", "--format", "{{.ID}}", env=env).strip()
    if actual != expected:
        raise ValueError("CF failure verification engine differs from EXAMPLE_VERIFY_ENGINE_ID")
    candidates = command("docker", "ps", "--no-trunc", "--filter",
        "label=com.docker.compose.project=" + PROJECT, "--filter",
        "label=com.docker.compose.service=ioc-scale-cfn-svc", "--format", "{{.ID}}", env=env).split()
    if len(candidates) != 1:
        raise ValueError("Expected exactly one owned running CFN for failure verification")
    container, = candidates
    row, = json.loads(command("docker", "inspect", container, env=env))
    labels = row.get("Config", {}).get("Labels") or {}
    if (row.get("Id") != container or not row.get("State", {}).get("Running")
            or labels.get("com.docker.compose.project") != PROJECT
            or labels.get("com.docker.compose.service") != "ioc-scale-cfn-svc"):
        raise ValueError("CFN ownership or running state changed before failure verification")
    evidence = {"engine_id": actual, "container_id": container, "image_id": row["Image"],
                "restored": False}
    try:
        command("docker", "stop", "--time", "10", container, env=env)
        state = json.loads(command("docker", "inspect", "--format", "{{json .State}}", container, env=env))
        if state.get("Running"):
            raise AssertionError("CFN is still running; no failure was injected")
        evidence["stopped_at_unix_ns"] = time.time_ns()
        yield evidence
    finally:
        command("docker", "start", container, env=env)
        deadline = time.monotonic() + 120
        while True:
            state = json.loads(command("docker", "inspect", "--format", "{{json .State}}", container, env=env))
            if state.get("Running") and state.get("Health", {}).get("Status") == "healthy":
                evidence.update(restored=True, restored_at_unix_ns=time.time_ns())
                break
            if time.monotonic() >= deadline:
                raise AssertionError("Owned CFN did not become healthy after restoration")
            time.sleep(1)


def counter(role, values, ids, env, command):
    filters = ["--filter", "label=com.docker.compose.project=" + PROJECT,
               "--filter", "label=com.docker.compose.oneoff=False"]
    if values["RUNTIME_ADAPTER"] == "envoy":
        member = next(m for m in ids["workloads"] if m["workload_ref"] == f"compose:{PROJECT}/service:{role}")
        identity = "MCP_SERVER_ID=" + member["mcp_server_id"] if role == "mcp" else "AGENT_ID=" + member["agent_id"]
        matches = []
        candidates = command("docker", "ps", "--no-trunc", *filters, "--format", "{{.ID}}", env=env).splitlines()
        if candidates:
            rows = command("docker", "inspect", "--format", "{{.Id}} {{json .Config.Env}}", *candidates, env=env)
            for row in rows.splitlines():
                physical, _, config = row.partition(" ")
                if physical in candidates and {"MAS_ID=" + ids["mas_id"], "WORKSPACE=default", identity} <= set(json.loads(config)):
                    matches.append(physical)
    else:
        matches = command("docker", "ps", *filters, "--filter", "label=com.docker.compose.service=" + role, "--format", "{{.ID}}", env=env).splitlines()
    if len(matches) != 1:
        raise AssertionError(
            "Expected exactly one running " + role + " application in its owned project"
        )
    raw = command(
        "docker",
        "exec",
        matches[0],
        "python",
        "-c",
        "import json,urllib.request; print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:8000/execution-count',timeout=5))))",
        env=env,
    )
    return json.loads(raw)


def assert_case(action, status, records, before, after, ids, *, check_responses=False):
    assert action in ("allow", "recovery", "block", "response-block", "cf-failure")
    members = {
        m["workload_ref"].split("/service:")[1]: m.get(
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
            before[role]["instance_id"] == after[role]["instance_id"]
        ), "Application restarted during the check"
        delta = after[role]["count"] - before[role]["count"]
        if action == "response-block":
            assert delta == 1, "Output refusal must follow one destination execution"
        else:
            assert (delta == 1 if action in ("allow", "recovery") else delta == 0), "Protected destination effect differs from decision"

    def edge(source, destination):
        return [
            r
            for r in records
            if (r.get("sourceAgentId"), r.get("destinationAgentId"))
            == (members[source], members[destination])
        ]

    first = edge("coordinator", "worker")
    assert first, "Missing governed A2A edge"
    if action == "cf-failure":
        assert status in (403, 500, 502, 503, 504), "CF failure must not deliver a successful workflow"
        assert len(records) == len(first) == 1, "Unexpected downstream execution or duplicate failure audit"
        row = first[0]
        assert row.get("returnedDisposition", "DISPOSITION_ACTION_UNSPECIFIED") == "DISPOSITION_ACTION_UNSPECIFIED"
        assert row.get("appliedOutcome") == "APPLIED_OUTCOME_DEGRADED"
        assert row.get("upstreamInvocation") == "UPSTREAM_INVOCATION_STATE_NOT_CALLED"
        assert row.get("degradationReason") in (
            "posture=fail_closed trigger=cf_timeout", "posture=fail_closed trigger=cf_unreachable",
            "posture=fail_closed trigger=cf_error"), "Not a classified fail-closed CF failure"
        return
    if action == "response-block":
        assert status == 403, "Expected the completed worker response to be withheld"
        assert_linked_response(first, "BLOCK")
        return
    if action in ("allow", "recovery"):
        assert status == 200, "Allowed workflow failed"
        if check_responses:
            assert_linked_response(first, "ALLOW")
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


def assert_linked_response(records, verdict):
    requests = {row["auditRecordId"]: row for row in records
                if row.get("direction") == "DIRECTION_REQUEST"
                and row.get("returnedDisposition") == "DISPOSITION_ACTION_ALLOW"}
    responses = [row for row in records if row.get("direction") == "DIRECTION_RESPONSE"]
    assert len(requests) == len(responses) == 1, "Expected one request and its response"
    response, = responses
    boundary = response.get("boundaryEvidence", {})
    parent = requests.get(boundary.get("request_audit_record_id"))
    assert parent and (parent["traceId"], parent["spanId"]) == (response["traceId"], response["spanId"])
    assert boundary.get("request_upstream_invocation") == "completed"
    assert response.get("returnedDisposition") == "DISPOSITION_ACTION_" + verdict


def native_backend():
    """Use this infrastructure's physical sandbox inventory and counter reader."""
    spec = importlib.util.spec_from_file_location(
        "example_docker_native_evidence", Path(__file__).with_name("openshell_smoke.py")
    )
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def assert_native_case(action, records, bound, gateway_id):
    """Require persisted native authorizations and linked successful response observations."""
    runtime = {"binding": gateway_id, "sandboxes": bound["sandboxes"]}
    authorizations = [r for r in records if r.get("middlewareAuthorization")]
    assert authorizations, "Missing committed native authorization variant"
    seen = set()
    edges = [("coordinator", "worker", "a2a"), ("worker", "mcp", "mcp")][
        : 2 if action == "allow" else 1
    ]
    for source, destination, protocol in edges:
        sender, receiver = (
            runtime["sandboxes"][source],
            runtime["sandboxes"][destination],
        )
        selected = [
            r
            for r in authorizations
            if (r.get("sourceAgentId"), r.get("destinationAgentId"), r.get("protocol"))
            == (sender["canonical_id"], receiver["canonical_id"], protocol)
        ]
        assert selected, "Missing exact native canonical edge"
        good = []
        for record in selected:
            context = record["middlewareAuthorization"]["context"]
            assert (
                context.get("gatewayId") == runtime["binding"]
                and context.get("sandboxId") == sender["id"]
            )
            assert all(
                context.get(k)
                for k in ("evaluationId", "requestId", "method", "host", "path")
            )
            assert context["method"] == "POST", "Not a held business request"
            expected_path = "/message:send" if protocol == "a2a" else "/mcp"
            assert (
                context["path"].rstrip("/") == expected_path
            ), "Native audit belongs to another HTTP operation"
            assert (
                record.get("returnedDisposition")
                == "DISPOSITION_ACTION_" + action.upper()
            )
            assert not record.get(
                "degradationReason"
            ), "Failure posture is not a CF policy result"
            key = (context["sandboxId"], context["requestId"])
            assert key not in seen, "Duplicate native authorization request"
            seen.add(key)
            if action == "allow":
                responses = [
                    r
                    for r in records
                    if r.get("middlewareResponseObservation", {}).get(
                        "authorizationRecordId"
                    )
                    == record["auditRecordId"]
                ]
                if any(
                    r["middlewareResponseObservation"].get("context") == context
                    and (r.get("traceId"), r.get("spanId"))
                    == (record.get("traceId"), record.get("spanId"))
                    for r in responses
                ):
                    good.append(record)
            else:
                good.append(record)
        assert good, "Missing linked committed native response observation"


def verify(values, ids, env, command):
    blocked = values.get("EXAMPLE_BLOCKED_TEXT")
    if not blocked:
        raise ValueError(
            "Configure EXAMPLE_BLOCKED_TEXT for a real CFN/CE rule blocking coordinator -> worker; no application-local rule is installed"
        )
    allowed = (
        values.get("EXAMPLE_ALLOWED_TEXT")
        or "Please normalize this demonstration text."
    )
    base = values.get("CFN_AUDIT_HTTP_URL")
    if not base:
        raise ValueError("Set the real CFN_AUDIT_HTTP_URL for committed readback")
    native = native_backend() if values["RUNTIME_ADAPTER"] == "openshell" else None
    failure_enabled = values.get("EXAMPLE_VERIFY_CF_FAILURE", "false").lower() == "true"
    if failure_enabled and native:
        raise ValueError("CF failure campaign currently qualifies Envoy only")
    out = ROOT / "integration-results" / ("example-mas-" + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {"passed": False, "adapter": values["RUNTIME_ADAPTER"], "cases": []}
    outage = None
    try:
        bound = native.inventory(values, ids, env, command) if native else None
        if native:
            evidence.update(
                binding=bound,
                audit_qualified=False,
                qualification="native_committed_audit",
            )
        cases = [("allow", allowed), ("block", blocked)]
        check_responses = not native and values.get("A2A_RESPONSE_ENABLED", "").lower() in ("true", "1", "t")
        if check_responses:
            cases.extend([("response-block", "Please normalize RESPONSE_ONLY_SECRET"), ("allow", allowed)])
        if failure_enabled:
            cases.extend([("cf-failure", allowed), ("recovery", allowed)])
        for action, text in cases:
            if native:
                assert (
                    native.inventory(values, ids, env, command) == bound
                ), "Native binding changed before request"
            trace = uuid.uuid4().hex
            before = (
                native.counters(bound, values, env, command)
                if native
                else {r: counter(r, values, ids, env, command) for r in ("worker", "mcp")}
            )
            with (cf_failure(values, env, command) if action == "cf-failure" else nullcontext()) as outage:
                status, result = request(
                    "http://127.0.0.1:" + values["EXAMPLE_HTTP_PORT"] + "/ask",
                    json.dumps({"question": text}).encode(),
                    {
                        "Content-Type": "application/json",
                        "traceparent": "00-" + trace + "-" + uuid.uuid4().hex[:16] + "-01",
                    },
                )
            after = (
                native.counters(bound, values, env, command)
                if native
                else {r: counter(r, values, ids, env, command) for r in ("worker", "mcp")}
            )
            if native:
                assert (
                    native.inventory(values, ids, env, command) == bound
                ), "Native binding changed during request"
            entry = {
                "action": action,
                "trace_id": trace,
                "status": status,
                "result": result,
                "before": before,
                "after": after,
            }
            evidence["cases"].append(entry)
            if outage is not None:
                entry["cf_failure"] = outage
            deadline = time.monotonic() + 45
            while True:
                records = audit_records(request, base, trace_id=trace)
                entry["records"] = records
                try:
                    assert_case(action, status, records, before, after, ids, check_responses=check_responses)
                    if action == "response-block":
                        assert "RESPONSE_ONLY_SECRET" not in json.dumps(result), "Blocked output reached the caller"
                    if native:
                        assert_native_case(
                            action,
                            records,
                            bound,
                            values.get(
                                "OPENSHELL_GATEWAY_ID", "ioc-example-mas-openshell"
                            ),
                        )
                    break
                except AssertionError:
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(1)
            entry["passed"] = True
        if native:
            evidence["audit_qualified"] = True
        evidence["passed"] = True
        print(
            "PASS: " + "/".join(action for action, _ in cases)
            + ", independent destination effects and committed CFN audit records"
        )
    except Exception as error:
        evidence["error"] = f"{type(error).__name__}: {error}"
        if outage is not None:
            evidence["cf_failure"] = outage
        raise
    finally:
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
        print("Evidence:", out / "evidence.json")
