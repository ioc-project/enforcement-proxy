"""Reject uncorrelated or incomplete demo evidence, not just matching audits."""
import base64
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("noa_verify", Path(__file__).resolve().parents[1] / "demos/docker-compose/noa-trip-planner/verify.py")
verify = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(verify)

class NOAEvidenceTest(unittest.TestCase):
    def test_internal_images_resolve_current_compose_containers(self):
        path = Path(__file__).resolve().parents[1] / "demos/docker-compose/noa-a2a/verify.py"
        spec = importlib.util.spec_from_file_location("internal_noa_verify", path)
        internal = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(internal)
        ids = "id1\nid2\nid3\nid4\n"
        with patch.object(internal.subprocess, "check_output", side_effect=[ids, "current images\n"]) as command:
            internal.execution_images()
        self.assertEqual(command.call_args_list[0].args[0], [
            "docker", "compose", "-f", str(path.with_name("compose.yaml")), "ps", "-q",
            "noa", "noa-moderator", "noa-schedule-agent", "noa-verifier"])
        self.assertEqual(command.call_args_list[1].args[0][-4:], ids.split())
        with patch.object(internal.subprocess, "check_output", return_value="id1\n") as command:
            with self.assertRaisesRegex(AssertionError, "four running"):
                internal.execution_images()
        self.assertEqual(command.call_count, 1)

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
