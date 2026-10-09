"""Reject uncorrelated or incomplete demo evidence, not just matching audits."""
import base64
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("noa_verify", Path(__file__).resolve().parents[1] / "demos/shared/verification/evidence.py")
verify = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(verify)

INTERNAL_PATH = Path(__file__).resolve().parents[1] / "demos/docker-compose/noa/verification/verify.py"
internal_spec = importlib.util.spec_from_file_location("internal_noa_verify", INTERNAL_PATH)
internal = importlib.util.module_from_spec(internal_spec)
internal_spec.loader.exec_module(internal)
failure_spec = importlib.util.spec_from_file_location("noa_fail_closed", INTERNAL_PATH.with_name("verify_fail_closed.py"))
fail_closed = importlib.util.module_from_spec(failure_spec)
with patch.dict(sys.modules, {"verify": internal}):
    failure_spec.loader.exec_module(fail_closed)

class NOAEvidenceTest(unittest.TestCase):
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

    def test_internal_images_resolve_current_compose_containers(self):
        ids = "id1\nid2\nid3\nid4\n"
        for adapter, service in (("shadi", "noa-verifier"), ("envoy", "noa-envoy")):
            with self.subTest(adapter=adapter), patch.dict(internal.os.environ, {"ADAPTER": adapter}), patch.object(
                internal.subprocess, "check_output", side_effect=[ids, "current images\n"]
            ) as command:
                self.assertEqual(internal.execution_images(), ["current images"])
                self.assertEqual(command.call_args_list[0].args[0], [
                    "bash", str(internal.ROOT / "scripts/demos/demo.sh"), "noa", "compose", adapter, "docker", "--", "ps", "-q",
                    "noa", "noa-moderator", "noa-schedule-agent", service])
                self.assertEqual(command.call_args_list[1].args[0][-4:], ids.split())
        with patch.dict(internal.os.environ, {}, clear=True), patch.object(internal.subprocess, "check_output", return_value="id1\n") as command:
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


class InternalNOAQualificationTest(unittest.TestCase):
    def fixture(self, beat="allow"):
        record, spans, rows = NOAEvidenceTest().fixture()
        record.update({"auditRecordId": "decision", "spanId": "1111111111111111",
                       "sourceAgentId": "noa-moderator", "destinationAgentId": "noa-schedule-agent",
                       "returnedDisposition": "DISPOSITION_ACTION_" + beat.upper(),
                       "appliedOutcome": "APPLIED_OUTCOME_" + {"allow": "ALLOWED", "block": "BLOCKED", "outage": "DEGRADED"}[beat],
                       "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_" + ("COMPLETED" if beat == "allow" else "NOT_CALLED")})
        for attrs in (spans[0]["span_attributes"], rows[0]["SpanAttributes"]):
            attrs.update({"demo.source_agent_id": "noa-moderator", "demo.destination_agent_id": "noa-schedule-agent"})
        rows[0]["ResourceAttributes"]["telemetry.sdk.language"] = "python"
        if beat == "outage":
            record["returnedDisposition"] = "DISPOSITION_ACTION_UNSPECIFIED"
            record["degradationReason"] = "posture=fail_closed trigger=cf_unreachable"
        return record, spans, rows

    def test_compose_defaults_to_shadi_and_rejects_unknown_adapter(self):
        with patch.dict(internal.os.environ, {}, clear=True):
            self.assertEqual(internal.compose_command(), ["bash", str(internal.ROOT / "scripts/demos/demo.sh"),
                "noa", "compose", "shadi", "docker", "--"])
        with patch.dict(internal.os.environ, {"ADAPTER": "envoy"}):
            self.assertEqual(internal.compose_command()[4], "envoy")
            self.assertEqual(internal.compose_command("shadi")[4], "shadi")
        for adapter in ("", "other", "ENVOY", "../envoy"):
            with self.subTest(adapter=adapter), patch.dict(internal.os.environ, {"ADAPTER": adapter}), patch.object(internal.subprocess, "check_output") as command:
                with self.assertRaisesRegex(ValueError, "ADAPTER"):
                    internal.execution_images()
                command.assert_not_called()

    def test_fresh_decisions_exclude_replies_other_routes_and_other_adapter(self):
        final, _, _ = self.fixture()
        auth = final | {"auditRecordId": "auth", "authorization": {"evaluationId": "evaluation"}}
        reply = final | {"auditRecordId": "reply", "responseObservation": {"authorizationRecordId": "auth"}}
        records = [final, auth, reply, final | {"auditRecordId": "known"},
                   final | {"auditRecordId": "other-dest", "destinationAgentId": "other"},
                   auth | {"auditRecordId": "other-auth-dest", "destinationAgentId": "other"},
                   final | {"auditRecordId": "other-source", "sourceAgentId": "other"}]
        with patch.object(internal, "records", return_value=records):
            self.assertEqual(internal.fresh_decisions({"known"}, "envoy"), [final])
            self.assertEqual(internal.fresh_decisions({"known"}, "shadi"), [auth])
            self.assertEqual(internal.fresh_authorizations({"known"}), [auth])

    def test_envoy_correlates_final_records_and_python_sdk_independently(self):
        for beat in ("allow", "block", "outage"):
            record, spans, rows = self.fixture(beat)
            with self.subTest(beat=beat), patch.dict(internal.os.environ, {"ADAPTER": "envoy"}), patch.object(
                internal, "request", return_value=(200, {"spans": spans})
            ), patch.object(internal.activity_evidence, "db_activity", return_value=rows):
                result = internal.correlate(record, beat)
                self.assertEqual(result["correlation"]["traceparent"], "00-0123456789abcdef0123456789abcdef-1111111111111111-01")
                self.assertEqual(result["audit"], record)

    def test_envoy_rejects_wrong_carrier_capture_oxp_sdk_and_record_semantics(self):
        for mutation in ("carrier", "bytes", "hash", "sdk", "source", "destination", "authorization", "reply", "attempted", "wrong audit span"):
            record, spans, rows = self.fixture()
            if mutation in ("carrier", "bytes"):
                message = base64.b64decode(record["submittedForm"]["body"]).decode()
                message = message.replace("1111111111111111", "2222222222222222") if mutation == "carrier" else " " + message
                record["submittedForm"]["body"] = base64.b64encode(message.encode()).decode()
                if mutation == "carrier":
                    for attrs in (spans[0]["span_attributes"], rows[0]["SpanAttributes"]):
                        attrs["demo.activity.message"] = message
                        attrs["demo.activity.sha256"] = hashlib.sha256(message.encode()).hexdigest()
            elif mutation == "hash": rows[0]["SpanAttributes"]["demo.activity.sha256"] = "wrong"
            elif mutation == "sdk": rows[0]["ResourceAttributes"]["telemetry.sdk.language"] = "go"
            elif mutation == "source": record["sourceAgentId"] = "other"
            elif mutation == "destination": record["destinationAgentId"] = "other"
            elif mutation == "authorization": record["authorization"] = {"evaluationId": "wrong"}
            elif mutation == "reply": record["responseObservation"] = {"authorizationRecordId": "wrong"}
            elif mutation == "attempted": record["upstreamInvocation"] = "UPSTREAM_INVOCATION_STATE_ATTEMPTED"
            else: record["spanId"] = "2222222222222222"
            with self.subTest(mutation=mutation), patch.dict(internal.os.environ, {"ADAPTER": "envoy"}), patch.object(
                internal, "request", return_value=(200, {"spans": spans})
            ), patch.object(internal.activity_evidence, "db_activity", return_value=rows), self.assertRaises(AssertionError):
                internal.correlate(record, "allow")

    def test_shadi_authorization_stays_metadata_only_and_uses_python_activity(self):
        record, spans, rows = self.fixture()
        record.update({"authorization": {"sendTraceId": record["traceId"], "sendSpanId": "2222222222222222"},
                       "appliedOutcome": "APPLIED_OUTCOME_UNSPECIFIED", "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_UNSPECIFIED", "submittedForm": {}})
        with patch.dict(internal.os.environ, {}, clear=True), patch.object(internal, "request", return_value=(200, {"spans": spans})), patch.object(internal.activity_evidence, "db_activity", return_value=rows):
            self.assertEqual(internal.correlate(record, "allow")["correlation"]["span_id"], record["spanId"])

    def test_shadi_replies_are_linked_observations_not_decisions(self):
        auth, _, _ = self.fixture()
        auth["authorization"] = {"evaluationId": "evaluation", "messageId": "message",
                                 "sendTraceId": auth["traceId"], "sendSpanId": "2222222222222222"}
        reply = {"auditRecordId": "reply", "traceId": auth["traceId"], "spanId": auth["spanId"],
                 "sourceAgentId": "noa-moderator", "destinationAgentId": "noa-schedule-agent",
                 "responseObservation": {"authorizationRecordId": "decision", "authorization": dict(auth["authorization"])}}
        self.assertIsNone(internal.assert_replies([auth], [reply], "allow"))
        for mutation in ("missing", "wrong link", "wrong identity", "error", "blocked reply"):
            changed = copy.deepcopy(reply)
            beat = "allow"
            replies = [changed]
            if mutation == "missing": replies = []
            elif mutation == "wrong link": changed["responseObservation"]["authorizationRecordId"] = "wrong"
            elif mutation == "wrong identity": changed["responseObservation"]["authorization"]["sendSpanId"] = "3333333333333333"
            elif mutation == "error": changed["responseObservation"]["errorCode"] = "remote_error"
            else: beat = "block"
            with self.subTest(mutation=mutation), self.assertRaises(AssertionError):
                internal.assert_replies([auth], replies, beat)

    def test_outage_compose_recreates_only_selected_adapter_and_restores(self):
        for adapter, service, cfn in (("shadi", "noa-verifier", "cfn-unavailable.yaml"),
                                      ("envoy", "noa-envoy", "cfn-unavailable.envoy.yaml")):
            for outage, filename in (("oxp", "oxp-unavailable.yaml"), ("cfn", cfn), (None, None)):
                with self.subTest(adapter=adapter, outage=outage), patch.dict(internal.os.environ, {"ADAPTER": adapter}), patch.object(
                    internal.subprocess, "run"
                ) as command, patch.object(internal, "ready"):
                    fail_closed.compose(outage)
                    expected = ["bash", str(internal.ROOT / "scripts/demos/demo.sh"), "noa", "compose", adapter, "docker", "--"]
                    self.assertEqual(command.call_args.args[0], expected + ["up", "-d", "--no-deps", "--force-recreate", "noa", service])
                    self.assertEqual(command.call_args.kwargs["cwd"], internal.ROOT)
                    self.assertTrue(command.call_args.kwargs["check"])
                    if filename:
                        self.assertEqual(command.call_args.kwargs["env"]["DEMO_COMPOSE_OVERRIDE"], str(INTERNAL_PATH.parents[1] / "compose" / filename))
                    else:
                        self.assertNotIn("DEMO_COMPOSE_OVERRIDE", command.call_args.kwargs["env"])

    def test_outage_restores_profile_and_saves_failed_evidence(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(internal, "ROOT", Path(directory)), patch.object(
            fail_closed, "compose"
        ) as compose, patch.object(internal, "request", side_effect=RuntimeError("request failed")):
            with self.assertRaisesRegex(RuntimeError, "request failed"):
                fail_closed.main()
            self.assertEqual([c.args for c in compose.call_args_list], [("oxp",), ()])
            reports = list(Path(directory).glob("integration-results/noa/*/evidence.json"))
            self.assertEqual(len(reports), 1)
            self.assertFalse(json.loads(reports[0].read_text())["passed"])

if __name__ == "__main__":
    unittest.main()
