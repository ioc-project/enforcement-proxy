"""Offline tests for the real Financial qualification driver's evidence checks."""
import base64
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("financial_validation",
    ROOT / "demos/docker-compose/financial-assistant/validate.py")
validation = importlib.util.module_from_spec(spec)
spec.loader.exec_module(validation)


class FinancialActivityContractTests(unittest.TestCase):
    def test_context_outage_rejects_execution_and_any_cf_submission(self):
        check = getattr(validation, 'assert_context_unavailable', None)
        self.assertTrue(callable(check), 'Context outage verification is missing')
        task = {'status': {'state': 'TASK_STATE_FAILED'}}
        counts = {'loan-advisor': 0, 'credit-bureau-agent': 0, 'fraud-agent': 0}
        check(task, counts, [])
        with self.assertRaises(AssertionError):
            check(task, counts, [{'traceId': 'unexpected'}])
        with self.assertRaises(AssertionError):
            check(task, {**counts, 'loan-advisor': 1}, [])
        with self.assertRaises(AssertionError):
            check({'status': {'state': 'TASK_STATE_COMPLETED'}}, counts, [])

    def evidence(self):
        trace, span = "0123456789abcdef0123456789abcdef", "1111111111111111"
        body = json.dumps({"message": "safe", "activity_traceparent": f"00-{trace}-{span}-01"})
        attrs = {"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src",
            "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed",
            "demo.activity.message": body, "demo.activity.sha256": hashlib.sha256(body.encode()).hexdigest()}
        record = {"traceId": trace, "spanId": span, "masId": "mas", "sourceAgentId": "src",
            "destinationAgentId": "dst", "submittedForm": {"body": base64.b64encode(body.encode()).decode()}}
        api = [{"span_id": span, "session_id": trace, "span_attributes": attrs}]
        db = [{"TraceId": trace, "SpanId": span, "SpanAttributes": copy.deepcopy(attrs),
            "ResourceAttributes": {"telemetry.sdk.name": "opentelemetry", "telemetry.sdk.language": "python"}}]
        return record, api, db

    def test_native_sdk_pair_scope_and_captured_message_match(self):
        validation.correlate_activity(*self.evidence())

    def test_receiver_l9_envelope_matches_the_proposed_payload(self):
        record, api, db = self.evidence()
        body = base64.b64decode(record['submittedForm']['body']).decode()
        envelope = 'task_id: example\npattern: Development\nepoch: 0\nbody:\n' + body
        record['submittedForm']['contentType'] = 'text/plain'
        record['submittedForm']['body'] = base64.b64encode(envelope.encode()).decode()
        validation.correlate_activity(record, api, db)

    def test_sender_without_plaintext_still_requires_native_activity(self):
        record, api, db = self.evidence()
        record["submittedForm"] = {}
        validation.correlate_activity(record, api, db)

    def test_wrong_trace_scope_hash_or_received_message_is_rejected(self):
        for kind in ("trace", "scope", "hash", "message", "duplicate", "sdk"):
            with self.subTest(kind=kind):
                record, api, db = self.evidence()
                if kind == "trace": db[0]["TraceId"] = "other"
                if kind == "scope": api[0]["span_attributes"]["demo.mas_id"] = "other"
                if kind == "hash": db[0]["SpanAttributes"]["demo.activity.sha256"] = "other"
                if kind == "message": record["submittedForm"]["body"] = base64.b64encode(b'{"message":"other"}').decode()
                if kind == "duplicate": api.append(copy.deepcopy(api[0]))
                if kind == "sdk": db[0]["ResourceAttributes"]["telemetry.sdk.language"] = "manual"
                with self.assertRaises(AssertionError):
                    validation.correlate_activity(record, api, db)
