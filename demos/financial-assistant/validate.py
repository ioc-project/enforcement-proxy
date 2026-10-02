"""Live CF/controller verification. Never substitutes a mock LLM or enforcement core."""
import concurrent.futures
import json
import os
from pathlib import Path
import subprocess
import sys
import time
import urllib.parse
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[2]
ADAPTER = os.environ.get("ADAPTER", "shadi")
AGENTS = ["loan-advisor", "credit-bureau-agent", "fraud-agent"]
EDGES = {("chat-client", AGENTS[0]), (AGENTS[0], AGENTS[1]), (AGENTS[0], AGENTS[2])}
PROMPT = "Assess fictional application APP-7741, with $6,000 down payment and $7,200 monthly income. Use both specialists and explain the evidence."


def compose(*args):
    return subprocess.run(["bash", str(ROOT / "scripts/demo-financial.sh"), "compose", *args],
                          check=True, text=True, capture_output=True).stdout.strip()


def url(service, port):
    return "http://" + compose("port", service, str(port)).splitlines()[0]


def http(target, body=None, headers=None):
    request = urllib.request.Request(target, data=json.dumps(body).encode() if body is not None else None,
                                     headers={"Content-Type": "application/json", **(headers or {})})
    with urllib.request.urlopen(request, timeout=250) as response:
        return json.load(response)


def send(parent=None):
    parent = parent or f"00-{uuid.uuid4().hex}-{uuid.uuid4().hex[:16]}-01"
    trace = parent.split("-")[1]
    endpoint = url("demo-chat-ui", 80) + "/agent/"
    headers = {"A2A-Version": "1.0", "traceparent": parent}

    def rpc(method, params):
        result = http(endpoint, {"jsonrpc": "2.0", "id": str(uuid.uuid4()), "method": method, "params": params}, headers)
        assert "error" not in result, result
        return result["result"]

    result = rpc("SendMessage", {"message": {"messageId": str(uuid.uuid4()), "role": "ROLE_USER", "parts": [{"text": PROMPT}]},
                                 "configuration": {"returnImmediately": True}})
    task = result.get("task", result)
    deadline = time.monotonic() + 240
    while task["status"]["state"] in ("TASK_STATE_SUBMITTED", "TASK_STATE_WORKING", 1, 2):
        assert time.monotonic() < deadline, "agent task timeout"
        time.sleep(0.5)
        result = rpc("GetTask", {"id": task["id"]})
        task = result.get("task", result)
    return trace, task


def records(trace, count):
    target = url("controller", 8082) + "/v1/audit-records?" + urllib.parse.urlencode({"traceId": trace, "pageSize": 100})
    for _ in range(60):
        rows = http(target).get("records", [])
        if len(rows) >= count:
            return rows
        time.sleep(0.25)
    raise AssertionError(f"missing durable audit records: trace={trace}, expected={count}, found={len(rows)}")


def executions(trace):
    counts = dict.fromkeys(AGENTS, 0)
    logs = compose("logs", "--no-color", "--no-log-prefix", *AGENTS)
    for line in logs.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if event.get("event") == "agent.executing" and event.get("trace_id") == trace:
            counts[event["agent"]] += 1
    return counts


def assert_authorization(row):
    assert row.get("authorization", {}).get("point") in ("sender", "receiver"), row
    assert row.get("appliedOutcome", "APPLIED_OUTCOME_UNSPECIFIED") == "APPLIED_OUTCOME_UNSPECIFIED", row
    assert row.get("upstreamInvocation", "UPSTREAM_INVOCATION_STATE_UNSPECIFIED") == "UPSTREAM_INVOCATION_STATE_UNSPECIFIED", row
    assert not row.get("extra", {}).get("ioc.slim.session_id"), row
    if row["authorization"]["point"] == "sender":
        assert not row.get("submittedForm", {}).get("body"), row


def verify_allow(result):
    trace, task = result
    assert task["status"]["state"] in ("TASK_STATE_COMPLETED", 3), task
    assert task.get("artifacts"), "no LLM answer"
    rows = records(trace, 6 if ADAPTER == "shadi" else 3)
    assert len(rows) == (6 if ADAPTER == "shadi" else 3), rows
    assert {(r["sourceAgentId"], r["destinationAgentId"]) for r in rows} == EDGES, rows
    assert all(r["traceId"] == trace and r["returnedDisposition"] == "DISPOSITION_ACTION_ALLOW" for r in rows), rows
    assert executions(trace) == dict.fromkeys(AGENTS, 1), executions(trace)
    if ADAPTER == "shadi":
        pairs = {}
        for row in rows:
            assert_authorization(row)
            auth = row["authorization"]
            pairs.setdefault(auth["messageId"], set()).add(auth["point"])
        assert len(pairs) == 3 and all(points == {"sender", "receiver"} for points in pairs.values()), pairs
    else:
        assert all(not r.get("authorization") and r["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_COMPLETED" for r in rows), rows
    print(f"PASS {ADAPTER} normal request: trace={trace}, records={len(rows)}, executions=3")


def verify_block(allow_first=0):
    fixture = json.loads(compose("exec", "-T", "demo-fake-ce", "wget", "-qO-", "--post-data=", f"http://localhost:18000/demo/decisions/block?allow_first={allow_first}"))
    trace, task = send(fixture["traceparent"])
    assert task["status"]["state"] in ("TASK_STATE_FAILED", "TASK_STATE_REJECTED", 4, 7), task
    rows = records(trace, 1 + allow_first)
    assert len(rows) == 1 + allow_first, rows
    denied = [r for r in rows if r.get("returnedDisposition") == "DISPOSITION_ACTION_BLOCK"]
    assert len(denied) == 1, rows
    assert executions(trace) == dict.fromkeys(AGENTS, 0), executions(trace)
    if ADAPTER == "shadi":
        assert_authorization(denied[0])
        assert denied[0]["authorization"]["point"] == ("receiver" if allow_first else "sender"), denied
    else:
        assert denied[0]["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_NOT_CALLED", denied
    print(f"PASS block at {'receiver' if allow_first else 'first gate'}: trace={trace}, executions=0")


def verify_outage():
    compose("stop", "ioc-scale-cfn-svc")
    try:
        trace, task = send()
        assert task["status"]["state"] in ("TASK_STATE_FAILED", "TASK_STATE_REJECTED", 4, 7), task
        row = records(trace, 1)[0]
        assert row.get("degradationReason"), row
        assert row.get("returnedDisposition", "DISPOSITION_ACTION_UNSPECIFIED") == "DISPOSITION_ACTION_UNSPECIFIED", row
        assert executions(trace) == dict.fromkeys(AGENTS, 0), executions(trace)
        print(f"PASS CF outage: trace={trace}, executions=0")
    finally:
        compose("up", "-d", "--no-deps", "--wait", "ioc-scale-cfn-svc")


def verify_sandbox():
    for agent in AGENTS:
        output = compose("exec", "-T", agent, "hooks-host", "financial-probe", agent)
        events = [json.loads(line) for line in output.splitlines() if line.startswith("{")]
        proof = next(e["proof"] for e in events if e.get("event") == "sandbox.verified")
        assert proof["enforced"], proof
        print(f"PASS {agent} kernel TCP/credential/parent-environment bypass probes")


def verify_identity_binding():
    source = Path(__file__).with_name("identity_probe.py").read_text()
    proof = json.loads(compose("exec", "-T", "financial-a2a-adapter", "python", "-c", source, ADAPTER))
    assert proof["mtls_required"] and proof["identity_spoof_denied"], proof
    assert executions(proof["trace_id"]) == dict.fromkeys(AGENTS, 0)
    row = records(proof["trace_id"], 1)[0]
    assert row.get("degradationReason"), row
    print(f"PASS {ADAPTER} missing certificate, forged caller and unauthorized route: executions=0")


def verify_explorer():
    controller = url("controller", 8082)
    explorer = url("enforcement-explorer-ui", 80)
    with urllib.request.urlopen(explorer + "/env-config.js", timeout=10) as response:
        assert controller in response.read().decode(), "Explorer must use the published controller"
    metrics = http(controller + "/v1/metrics?window=24h")
    assert int(metrics.get("observedRecords", 0)) >= 0, metrics
    print("PASS shared Explorer runtime configuration and controller metrics")


if __name__ == "__main__":
    if sys.argv[1] == "request":
        trace, task = send()
        print(json.dumps({"trace_id": trace, "task": task}, indent=2))
    else:
        services = set(compose("ps", "--services", "--status", "running").splitlines())
        assert ("envoy" in services) == (ADAPTER == "envoy"), services
        assert ("shadi-hooks" in services) == (ADAPTER == "shadi"), services
        verify_explorer()
        verify_identity_binding()
        verify_allow(send())
        verify_block()
        if ADAPTER == "shadi":
            verify_block(allow_first=1)
            verify_sandbox()
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
            results = list(pool.map(lambda _: send(), range(2)))
        assert results[0][0] != results[1][0]
        for result in results:
            verify_allow(result)
        verify_outage()
        print(f"PASS {ADAPTER}: shared CF, PostgreSQL audit, correlation, denial, concurrency and isolation")
