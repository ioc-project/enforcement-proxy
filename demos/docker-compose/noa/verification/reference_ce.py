#!/usr/bin/env python3
"""Opt-in qualification of the reference-policy CE against an existing NOA stack.

Loads an existing successful native response, verifies independent executions,
then temporarily suspends schedule_agent in a LOCAL policy copy and proves the
proxy blocks an A2A call without any native receiver span. Restores the policy
and restarts the CE in finally. No SDK/content publisher changes.
"""
import argparse
import base64
import json
from pathlib import Path
import subprocess
import time
from urllib.parse import urlencode
from urllib.request import urlopen
import uuid

from native_execution import validate_native_execution


def docker(*args, stdin=None):
    return subprocess.check_output(["docker", *args], input=stdin, text=True)


def get(base, path):
    with urlopen(base + path, timeout=5) as response:
        return json.load(response)


def ready(base):
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        try:
            with urlopen(base + "/readyz", timeout=2) as response:
                if response.status == 200:
                    return
        except OSError:
            pass
        time.sleep(.2)
    raise RuntimeError("CE registration/heartbeat unavailable")


def spans(container, where):
    query = "SELECT TraceId,SpanId,SpanName,ServiceName,StatusCode FROM default.otel_traces WHERE " + where + " FORMAT JSONEachRow"
    return [json.loads(row) for row in docker("exec", container, "clickhouse-client", "--query", query).splitlines()]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--allow-response", type=Path, required=True)
    parser.add_argument("--policy-file", type=Path, required=True, help="mounted local policy copy; never the checked-in default")
    parser.add_argument("--ce-container", default="noa-content-spike-demo-fake-ce")
    parser.add_argument("--mas-container", default="noa-content-spike-noa")
    parser.add_argument("--clickhouse-container", default="noa-content-spike-clickhouse-server")
    parser.add_argument("--ce-url", default="http://127.0.0.1:18183")
    parser.add_argument("--oxp-url", default="http://127.0.0.1:18181")
    parser.add_argument("--audit-url", default="http://127.0.0.1:18182")
    args = parser.parse_args()
    policy_file = args.policy_file.resolve()
    assert ".local" in policy_file.parts, "Use a local mounted policy copy"
    original = policy_file.read_bytes()
    result = json.loads(args.allow_response.read_text())
    session = result["session_id"]
    uuid.UUID(session.removeprefix("noa-trip-planner-mas_"))
    evidence = {"profile": "reference-policy", "content_evaluated": False, "passed": False}
    changed = False
    try:
        deadline = time.monotonic() + 30
        while True:
            native = spans(args.clickhouse_container, "SpanAttributes['session.id']='" + session + "'")
            traces = sorted({s["TraceId"] for s in native})
            assert all(len(t) == 32 and all(c in "0123456789abcdef" for c in t) for t in traces)
            # Receiver sessions differ; execution links through propagated trace.
            native = spans(args.clickhouse_container, "TraceId IN (" + ",".join("'" + t + "'" for t in traces) + ")") if traces else []
            try:
                validate_native_execution(native)
                break
            except AssertionError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(1)
        audits = []
        for trace in traces:
            audits.extend(get(args.audit_url, "/v1/audit-records?" + urlencode({"trace_id": trace, "page_size": 100}))["records"])
        assert audits, "No mediated native calls"
        # Request shape is taken from a real SDK-generated A2A call. Only synthetic
        # text and a fresh activity/session reference are inserted for the denial.
        a2a = next(r for r in audits if r["protocol"] == "a2a" and r["destinationAgentId"] == "noa-schedule-agent")
        payload = json.loads(base64.b64decode(a2a["submittedForm"]["body"]))
        message = payload["message"]
        trace = uuid.uuid4().hex
        span = uuid.uuid4().hex[:16]
        message["messageId"] = str(uuid.uuid4())
        message["parts"] = [{"kind": "text", "text": "Read morning train departures for the demo."}]
        message["metadata"]["observe"]["traceparent"] = f"00-{trace}-{span}-01"
        message["metadata"]["observe"]["session_id"] = "noa-trip-planner-mas_" + str(uuid.uuid4())
        stored = get(args.oxp_url, "/api/v1/cognition-store/findings?" + urlencode({"mas_id": a2a["masId"], "trace_id": a2a["traceId"]}))["findings"]
        assert any(f["outcome"] == "ALLOW" and f["reason"].startswith("NOA_APPROVED_DELEGATION:") for f in stored)
        correlated = get(args.ce_url, "/events?" + urlencode({"trace_id": a2a["traceId"], "span_id": a2a["spanId"]}))
        matches = []
        for record in audits:
            events = get(args.ce_url, "/events?" + urlencode({"trace_id": record["traceId"], "span_id": record["spanId"]}))["events"]
            if events:
                matches.append({"trace_id": record["traceId"], "span_id": record["spanId"], "types": [e["type"] for e in events]})
        assert matches, "No exact native callback pair received by this CE process"
        evidence["allow"] = {"session_id": session, "native_spans": len(native), "audited_calls": len(audits), "findings": len(stored), "exact_a2a_events": len(correlated["events"]), "received_event_pairs": matches}
        # Native A2A event pair can differ from the protected pair; report the
        # exact lookup result, never treat trace membership as message binding.
        p = json.loads(original)
        p["rules"].append({"id": "NOA_AGENT_SUSPENDED", "effect": "DENY", "reason": "Schedule agent is temporarily suspended by the operator", "destinations": ["noa-schedule-agent"]})
        changed = True
        policy_file.write_text(json.dumps(p))
        docker("restart", args.ce_container)
        ready(args.ce_url)
        code = """
import json,os,ssl,sys
from urllib.request import Request,urlopen
from urllib.error import HTTPError
ctx=ssl.create_default_context(cafile=os.environ['HTTP_CA_FILE'])
ctx.load_cert_chain(os.environ['HTTP_CERT_FILE'],os.environ['HTTP_KEY_FILE'])
body=sys.stdin.buffer.read()
try:
 r=urlopen(Request('https://envoy:8444/a2a/schedule_agent/message:send',data=body,headers={'Content-Type':'application/json'}),context=ctx,timeout=10)
 print(json.dumps({'status':r.status}))
except HTTPError as e: print(json.dumps({'status':e.code}))
"""
        response = json.loads(docker("exec", "-i", args.mas_container, "/app/bin/python", "-c", code, stdin=json.dumps(payload)))
        assert response["status"] == 403, response
        records = get(args.audit_url, "/v1/audit-records?" + urlencode({"trace_id": trace}))["records"]
        assert len(records) == 1 and records[0]["spanId"] == span, "Protected payload reference was not preserved"
        findings = get(args.oxp_url, "/api/v1/cognition-store/findings?" + urlencode({"mas_id": a2a["masId"], "trace_id": trace}))["findings"]
        assert len(findings) == 1 and findings[0]["outcome"] == "DENY" and findings[0]["reason"].startswith("NOA_AGENT_SUSPENDED:"), findings
        time.sleep(5)
        receiver = spans(args.clickhouse_container, "TraceId='" + trace + "'")
        assert not receiver, "Denied request produced native destination spans"
        evidence["block"] = {"trace_id": trace, "span_id": span, "http_status": response["status"], "rule": "NOA_AGENT_SUSPENDED", "findings": len(findings), "destination_spans": len(receiver)}
        evidence["passed"] = True
    finally:
        if changed:
            policy_file.write_bytes(original)
            docker("restart", args.ce_container)
            ready(args.ce_url)
        evidence["policy_restored"] = True
        args.allow_response.with_name("qualification.json").write_text(json.dumps(evidence, indent=2))
    print(json.dumps(evidence, indent=2))


if __name__ == "__main__":
    main()
