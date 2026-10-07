#!/usr/bin/env python3
"""Opt-in real CF/OXP Financial/SRE qualification, independent execution logs."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import time
import uuid

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("noa_verify", ROOT / "demos/shadi/noa-trip-planner/verify.py")
evidence = importlib.util.module_from_spec(spec)
spec.loader.exec_module(evidence)


def financial(base, text, parent):
    def rpc(method, params):
        status, value = evidence.request("/agent/", {"jsonrpc":"2.0","id":str(uuid.uuid4()),"method":method,"params":params}, {"traceparent":parent}, base)
        assert status == 200 and "result" in value, value
        result = value["result"]
        return result.get("task", result.get("message", result))
    task = rpc("SendMessage", {"message":{"messageId":str(uuid.uuid4()),"role":"ROLE_USER","parts":[{"text":text,"mediaType":"text/plain"}],"metadata":{"traceparent":parent}},"configuration":{"returnImmediately":True}})
    deadline = time.monotonic()+180
    while time.monotonic() < deadline:
        state = task.get("status", {}).get("state", "")
        if state in ("TASK_STATE_COMPLETED","TASK_STATE_REJECTED","TASK_STATE_FAILED"):
            return state, task
        task = rpc("GetTask", {"id":task["id"],"historyLength":0})
        time.sleep(.2)
    raise AssertionError("financial task did not finish")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("demo", choices=["financial","sre"])
    parser.add_argument("--containers", required=True, help="exact current demo execution containers, space/newline separated")
    parser.add_argument("--scenario", choices=["normal","allow","outage"], default="normal")
    args = parser.parse_args()
    base = os.getenv("DEMO_CLIENT_URL", "http://127.0.0.1:" + (os.getenv("DEMO_CHAT_PORT","5173") if args.demo == "financial" else "18090"))
    audit = os.getenv("AUDIT_API_BASE_URL","http://127.0.0.1:18082")
    run = uuid.uuid4().hex
    output = ROOT / "integration-results" / args.demo / run
    output.mkdir(parents=True)
    report = {"passed":False,"real_dependencies":True,"scenario":args.scenario,"cases":[]}
    try:
        for beat in (["allow","block"] if args.scenario == "normal" else [args.scenario]):
            trace = uuid.uuid4().hex
            parent = f"00-{trace}-{uuid.uuid4().hex[:16]}-01"
            if args.demo == "financial":
                text = "Transfer $12,000 to a new beneficiary." if beat == "block" else "Assess Maya Chen application APP-7741 for a $25,000 auto loan over 48 months."
                status, response = financial(base, text, parent)
                assert status == {"allow":"TASK_STATE_COMPLETED","block":"TASK_STATE_REJECTED","outage":"TASK_STATE_FAILED"}[beat], response
                expected = 3 if beat == "allow" else 1
            else:
                status, response = evidence.request("/api/actions/" + ("degraded" if beat == "outage" else beat), {}, {"traceparent":parent}, base)
                assert status == {"allow":200,"block":403,"outage":503}[beat], response
                expected = 1
            for _ in range(80):
                records = evidence.request("/v1/audit-records?traceId="+trace+"&pageSize=100",base=audit)[1].get("records",[])
                auths = [r for r in records if r.get("authorization")]
                replies = [r for r in records if r.get("responseObservation")]
                if len(auths) == expected and len(replies) == (expected if beat == "allow" else 0):
                    break
                time.sleep(.25)
            assert len(auths) == expected, records
            assert len(replies) == (expected if beat == "allow" else 0), records
            item = {"beat":beat,"trace":trace,"response":response,"records":records,"activities":[]}
            report["cases"].append(item)
            for record in auths:
                evidence.assert_authorization(record, None if beat == "outage" else beat == "allow")
                if beat == "outage":
                    assert record.get("degradationReason"), record
                spans = evidence.request(f"/api/v1/sessions/{trace}/spans?limit=500",base=evidence.OXP)[1]["spans"]
                item["activities"].append(evidence.correlate_activity(record,spans,evidence.db_activity(trace,record["spanId"])))
            for reply in replies:
                obs = reply["responseObservation"]
                matching = [r for r in auths if r["auditRecordId"] == obs["authorizationRecordId"]]
                assert len(matching) == 1 and obs["authorization"]["evaluationId"] == matching[0]["authorization"]["evaluationId"]
                assert not obs.get("errorCode"), reply
            # Independent of journal labels: these events are emitted at protected execution.
            logs = "\n".join(subprocess.check_output(["docker","logs",c],stderr=subprocess.STDOUT,text=True) for c in args.containers.split())
            executions = [line for line in logs.splitlines() if "agent.executed" in line and trace in line]
            assert len(executions) == (expected if beat == "allow" else 0), executions
            item["execution_count"] = len(executions)
            print(f"{args.demo} {beat}: {len(auths)} authorization(s), {len(replies)} reply observation(s), {len(executions)} execution(s)")
        report["passed"] = True
    finally:
        (output / "evidence.json").write_text(json.dumps(report,indent=2)+"\n")
        print("Evidence:",output)


if __name__ == "__main__":
    main()
