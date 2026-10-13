#!/usr/bin/env python3
"""Qualify native event delivery and payload-reference handoff; report content gaps."""
import base64
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import urlencode
from urllib.request import Request, urlopen
import uuid

ROOT = Path(__file__).resolve().parents[4]
UI = os.getenv("NOA_DEMO_BASE_URL", "http://127.0.0.1:18190")
CE = os.getenv("NOA_POC_CE_URL", "http://127.0.0.1:18183")
AUDIT = os.getenv("DEMO_AUDIT_BASE_URL", "http://127.0.0.1:18182")
CH = os.getenv("OXP_CLICKHOUSE_CONTAINER", "noa-content-spike-clickhouse-server")

def http(base, path, body=None):
    req = Request(base + path, data=json.dumps(body).encode() if body is not None else None,
                  headers={"Content-Type": "application/json"})
    with urlopen(req, timeout=240) as response:
        return json.load(response)

def now():
    return datetime.now(timezone.utc).isoformat()

def main():
    run = "noa-poc-" + str(uuid.uuid4())
    out = ROOT / "integration-results/noa" / run
    out.mkdir(parents=True, exist_ok=True)
    evidence = {"run_id": run, "phase1_delivery_correlation": {"passed": False},
                "callback_failure_probe": {"passed": False, "required": True, "separate_probe": True},
                "phase2_reference": {"passed": False},
                "content_block": {"passed": False, "required": True}, "started_at": now()}
    version = subprocess.check_output(["docker", "exec", os.getenv("NOA_MAS_CONTAINER", "noa-content-spike-noa"), "/app/bin/python", "-c", "import importlib.metadata as m;print(m.version('ioa-observe-sdk'))"], text=True).strip()
    evidence["observe_sdk_version"] = version
    assert version == os.getenv("NOA_EXPECTED_OBSERVE_VERSION", "1.0.51"), "Unexpected deployed SDK version"
    try:
        result = http(UI, "/api/ask", {"question": "Plan a day trip from Celestia to Luminos. Delegate to schedule_agent to read morning train departures, itinerary_agent to query routes and travel times, and concierge_agent to read fares. Use MCP tools. Include synthetic label " + run,
            "thread_id": run, "debugging": False})
        evidence["operation_completed_at"] = now()
        evidence["session_id"] = result["session_id"]
        assert result.get("final_answer")
        assert {"schedule_agent", "itinerary_agent", "concierge_agent"} <= {c.get("to") for c in result.get("communication_chain", [])}
        deadline = time.monotonic() + 40
        while True:
            inbox = http(CE, "/demo/events")
            all_events = inbox.get("events") or []
            receipt_times = inbox.get("received_at") or []
            assert len(all_events) == len(receipt_times), "Missing callback receipt timestamps"
            selected = [(e, timestamp) for e, timestamp in zip(all_events, receipt_times)
                        if e["session"]["id"] == result["session_id"]]
            events = [e for e, _ in selected]
            sent = [e for e in events if e["type"] == "a2a.message.sent"]
            received = {e["correlation"].get("message_id") for e in events if e["type"] == "a2a.message.received"}
            if len(sent) == 3 and all(e["correlation"].get("message_id") in received for e in sent):
                break
            assert time.monotonic() < deadline, "Missing native A2A callbacks"
            time.sleep(.5)
        evidence["events"] = events
        evidence["received_at"] = [timestamp for _, timestamp in selected]
        evidence["inbox"] = {k: v for k, v in inbox.items() if k not in ("events", "received_at")}
        evidence["uncorrelated_events"] = [
            {"type": e["type"], "sequence": e["session"]["sequence"],
             "reason": "No native event trace/span pair"}
            for e in events if not all(e.get("correlation", {}).get(k) for k in ("trace_id", "span_id"))]
        assert any(e["type"] == "tool.started" and e["data"].get("input") for e in events)
        evidence["correlations"] = []
        evidence["audits"] = []
        for event in sent:
            event_pair = {k: event["correlation"][k] for k in ("trace_id", "span_id")}
            records = http(AUDIT, "/v1/audit-records?" + urlencode({"trace_id": event_pair["trace_id"], "page_size": 100}))["records"]
            candidates = []
            for record in records:
                if record.get("protocol") != "a2a":
                    continue
                body = json.loads(base64.b64decode(record["submittedForm"]["body"]))
                if body.get("message", {}).get("messageId") == event["correlation"]["message_id"]:
                    candidates.append((record, body["message"]))
            assert len(candidates) == 1, "Missing or ambiguous native message audit"
            record, message = candidates[0]
            observe = message["metadata"]["observe"]
            _, trace, span, _ = observe["traceparent"].split("-")
            pair = {"trace_id": trace, "span_id": span}
            assert (record["traceId"], record["spanId"]) == (trace, span)
            assert observe["session_id"] == result["session_id"]
            correlated = http(CE, "/demo/events/correlate", {**pair,
                "message_id": message["messageId"], "native_session_id": result["session_id"]})
            correlated["verified_at"] = now()
            for label, reference in (("payload", pair), ("event", event_pair)):
                assert re.fullmatch("[0-9a-f]{32}", reference["trace_id"])
                assert re.fullmatch("[0-9a-f]{16}", reference["span_id"])
                query = "SELECT TraceId, SpanId, SpanName FROM default.otel_traces WHERE TraceId='" + reference["trace_id"] + "' AND SpanId='" + reference["span_id"] + "' FORMAT JSONEachRow"
                rows = [json.loads(line) for line in subprocess.check_output(["docker", "exec", CH, "clickhouse-client", "--query", query], text=True).splitlines() if line]
                assert len(rows) == 1, "Missing or ambiguous stored reference"
                correlated["independent_db_" + label + "_pair"] = rows[0]
            assert correlated["event_span_id"] == event_pair["span_id"]
            assert record["returnedDisposition"] == "DISPOSITION_ACTION_ALLOW"
            assert record["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_COMPLETED"
            evidence["correlations"].append(correlated)
            evidence["audits"].append(record)
        evidence["mcp_audits"] = []
        traces = {row["trace_id"] for row in evidence["correlations"]}
        for trace in traces:
            for record in http(AUDIT, "/v1/audit-records?" + urlencode({"trace_id": trace, "page_size": 100}))["records"]:
                if record.get("protocol") != "mcp":
                    continue
                body = json.loads(base64.b64decode(record["submittedForm"]["body"]))
                parent = (body.get("params") or {}).get("_meta", {}).get("traceparent")
                if parent:
                    _, native_trace, native_span, _ = parent.split("-")
                    assert (record["traceId"], record["spanId"]) == (native_trace, native_span)
                evidence["mcp_audits"].append({"method": body.get("method"), "native_traceparent": parent,
                    "audit_id": record["auditRecordId"], "trace_id": record["traceId"], "span_id": record["spanId"]})
        assert any(row["method"] == "tools/call" and row["native_traceparent"] for row in evidence["mcp_audits"])
        evidence["phase1_delivery_correlation"]["passed"] = True
        evidence["phase2_reference"]["passed"] = True
        evidence["content_block"]["reason"] = "Native reference and message correlation verified; this run does not exercise content-based BLOCK. Prior LLM/tool content is not substituted without exact pre-decision binding."
        print(json.dumps({"run_id": run, "native_events": len(events), "exact_a2a_pairs": len(sent), "delivery_correlation": True, "payload_reference": True, "content_block": False}), flush=True)
    except Exception as error:
        evidence["error"] = str(error)
        raise
    finally:
        evidence["ended_at"] = now()
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2))
        print("Evidence:", out / "evidence.json", flush=True)

if __name__ == "__main__":
    main()
