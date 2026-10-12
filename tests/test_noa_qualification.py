"""Reject uncorrelated or incomplete demo evidence, not just matching audits."""
import base64
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import unittest

SPEC = importlib.util.spec_from_file_location("noa_verify", Path(__file__).resolve().parents[1] / "demos/shared/verification/lib/evidence.py")
verify = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(verify)


class DemoEvidenceTest(unittest.TestCase):
    def test_blocks_require_independent_mcp_and_llm_evidence(self):
        spec = importlib.util.spec_from_file_location("noa_enforcement", Path(__file__).resolve().parents[1] / "demos/docker-compose/noa/verification/enforcement.py")
        enforcement = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(enforcement)
        snapshot = {"moderator": 1, "schedule-agent": 2, "itinerary-agent": 3,
                    "concierge-agent": 4, "mcp": 12, "llm": 8}
        enforcement.assert_not_executed(snapshot, dict(snapshot))
        for changed in ("mcp", "llm", "schedule-agent"):
            with self.subTest(changed=changed):
                after = dict(snapshot, **{changed: snapshot[changed] + 1})
                with self.assertRaises(AssertionError):
                    enforcement.assert_not_executed(snapshot, after)
        with self.assertRaises(AssertionError):
            enforcement.assert_not_executed({k: v for k, v in snapshot.items() if k != "llm"},
                                           {k: v for k, v in snapshot.items() if k != "llm"})

    def test_http_sdk_payload_is_correlated_without_injected_metadata(self):
        record, api, db = self.fixture()
        record["spanId"] = "1111111111111111"
        body = b'{"messages":[{"role":"user","content":"hello"}]}'
        record["submittedForm"]["body"] = base64.b64encode(body).decode()
        for attrs in (api[0]["span_attributes"], db[0]["SpanAttributes"]):
            attrs.update({"demo.activity.text": body.decode(), "demo.activity.message": body.decode(),
                          "demo.activity.sha256": hashlib.sha256(body).hexdigest()})
        result = verify.correlate_http_activity(record, api, db, "go")
        self.assertEqual(result["sha256"], hashlib.sha256(body).hexdigest())
        db[0]["SpanAttributes"]["demo.activity.message"] = '{}'
        with self.assertRaises(AssertionError):
            verify.correlate_http_activity(record, api, db, "go")


    def fixture(self):
        trace, span = "0123456789abcdef0123456789abcdef", "1111111111111111"
        message = json.dumps({"parts": [{"text": "Plan Porto"}], "metadata": {"observe": {"traceparent": f"00-{trace}-{span}-01"}}}, separators=(",", ":"))
        attrs = {"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "noa-planner", "demo.activity.phase": "proposed", "demo.activity.text": "Plan Porto", "demo.activity.message": message, "demo.activity.sha256": hashlib.sha256(message.encode()).hexdigest()}
        record = {"traceId": trace, "masId": "mas", "sourceAgentId": "src", "destinationAgentId": "noa-planner", "submittedForm": {"body": base64.b64encode(message.encode()).decode(), "truncated": False, "redacted": False}}
        api = [{"span_id": span, "session_id": trace, "span_attributes": attrs}]
        db = [{"TraceId": trace, "SpanId": span, "ParentSpanId": "", "SpanAttributes": attrs, "ResourceAttributes": {"telemetry.sdk.name": "opentelemetry", "telemetry.sdk.language": "go"}}]
        return record, api, db

    def test_native_pair_and_exact_message_are_required(self):
        record, api, db = self.fixture()
        result = verify.correlate_activity(record, api, db)
        self.assertEqual(result["span_id"], "1111111111111111")
        for mutation in ("wrong DB trace", "changed message", "missing span", "truncated capture"):
            with self.subTest(mutation=mutation):
                changed_record, changed_api, changed_db = copy.deepcopy((record, api, db))
                if mutation == "wrong DB trace": changed_db[0]["TraceId"] = "2" * 32
                if mutation == "changed message": changed_db[0]["SpanAttributes"]["demo.activity.message"] = '{}'
                if mutation == "missing span": changed_api = []
                if mutation == "truncated capture": changed_record["submittedForm"]["truncated"] = True
                with self.assertRaises((AssertionError, ValueError)):
                    verify.correlate_activity(changed_record, changed_api, changed_db)

    def test_sender_authorization_uses_activity_not_send_span_or_audit_payload(self):
        record, api, db = self.fixture()
        record["spanId"] = api[0]["span_id"]
        record["submittedForm"] = {}
        record["authorization"] = {"sendTraceId":record["traceId"], "sendSpanId":"2222222222222222"}
        self.assertEqual(verify.correlate_activity(record, api, db)["span_id"], record["spanId"])
        record["authorization"]["sendSpanId"] = record["spanId"]
        with self.assertRaises(AssertionError):
            verify.correlate_activity(record, api, db)



if __name__ == "__main__":
    unittest.main()
