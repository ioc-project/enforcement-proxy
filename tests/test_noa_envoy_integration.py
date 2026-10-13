"""Integration evidence must distinguish actual execution from audit claims."""
import base64
import copy
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch

PATH = Path(__file__).resolve().parents[1] / "demos/docker-compose/noa/verification/envoy_integration.py"


class EnvoyIntegrationTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location("noa_envoy_integration", PATH)
        cls.verify = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.verify)

    def fixture(self, beat):
        case = {"identity": "noa-moderator", "destination": "noa-schedule-agent",
                "path": "/a2a/schedule_agent/message:send", "protocol": "a2a",
                "body": '{"message":{"parts":[{"text":"synthetic task"}]}}',
                "traceparent": "00-11111111111111111111111111111111-2222222222222222-01"}
        record = {"sourceAgentId": case["identity"], "destinationAgentId": case["destination"],
                  "traceId": "1" * 32, "spanId": "2" * 16, "protocol": "a2a", "route": case["path"],
                  "masId": "configured-mas", "submittedForm": {
                      "body": base64.b64encode(case["body"].encode()).decode(), "truncated": False},
                  "returnedDisposition": "DISPOSITION_ACTION_" + ("ALLOW" if beat == "allow" else "BLOCK"),
                  "appliedOutcome": "APPLIED_OUTCOME_" + ("ALLOWED" if beat == "allow" else "BLOCKED"),
                  "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_" + ("COMPLETED" if beat == "allow" else "NOT_CALLED")}
        observed = [{"traceparent": case["traceparent"], "body": case["body"]}] if beat == "allow" else []
        if beat == "outage":
            record.update(returnedDisposition="DISPOSITION_ACTION_UNSPECIFIED",
                          appliedOutcome="APPLIED_OUTCOME_DEGRADED", degradationReason="CF unavailable")
        return case, record, observed

    def test_each_beat_requires_matching_audit_and_independent_destination(self):
        for beat in ("allow", "block", "outage"):
            self.verify.validate_beat(*self.fixture(beat), beat=beat)

    def test_native_context_only_requires_no_generated_http_header(self):
        case, record, observed = self.fixture("allow")
        observed[0].update(activity_traceparent=case["traceparent"], traceparent="")
        self.verify.validate_beat(case, record, observed, beat="native_context_only")
        observed[0]["traceparent"] = case["traceparent"]
        with self.assertRaises(AssertionError):
            self.verify.validate_beat(case, record, observed, beat="native_context_only")

    def test_integration_covers_only_mas_calls(self):
        cases = self.verify.cases("allow")
        self.assertEqual(len(cases), 16)
        self.assertEqual({case["port"] for case in cases}, {8444})
        self.assertEqual({case["protocol"] for case in cases}, {"a2a", "mcp", "llm"})
        self.assertEqual({case["identity"] for case in cases},
                         {"noa-moderator", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"})

    def test_audit_alone_cannot_prove_allow_or_non_invocation(self):
        for beat in ("allow", "block", "outage"):
            case, record, observed = self.fixture(beat)
            wrong = [] if beat == "allow" else [{"traceparent": case["traceparent"], "body": case["body"]}]
            with self.subTest(beat=beat), self.assertRaises(AssertionError):
                self.verify.validate_beat(case, record, wrong, beat=beat)

    def test_changed_body_identity_reference_or_outcome_is_rejected(self):
        for field in ("spanId", "sourceAgentId", "destinationAgentId", "route", "returnedDisposition", "upstreamInvocation"):
            case, record, observed = self.fixture("allow")
            record[field] = "wrong"
            with self.subTest(field=field), self.assertRaises(AssertionError):
                self.verify.validate_beat(case, record, observed, beat="allow")
        case, record, observed = self.fixture("allow")
        observed[0]["body"] = "{}"
        with self.assertRaises(AssertionError):
            self.verify.validate_beat(case, record, observed, beat="allow")

    def test_native_execution_requires_all_specialists_llm_and_mcp(self):
        spans = [{"SpanName": "ChatOpenAI.chat", "StatusCode": "Unset", "ServiceName": "noa-trip-planner-mas"},
                 {"SpanName": "read_schedule_document.tool", "StatusCode": "Unset", "ServiceName": "noa-trip-planner-mcp"},
                 *[{"SpanName": name + ".agent", "StatusCode": "Unset", "ServiceName": "noa-trip-planner-mas"} for name in
                   ("schedule_agent", "itinerary_agent", "concierge_agent")]]
        self.verify.validate_native_execution(spans)
        for index in range(len(spans)):
            with self.subTest(index=index), self.assertRaises(AssertionError):
                self.verify.validate_native_execution(spans[:index] + spans[index + 1:])

    def test_mcp_attempts_cannot_substitute_for_destination_tool_execution(self):
        spans = [{"SpanName": name + ".agent", "StatusCode": "Unset", "ServiceName": "noa-trip-planner-mas"}
                 for name in ("schedule_agent", "itinerary_agent", "concierge_agent")]
        spans += [{"SpanName": name, "StatusCode": "Unset", "ServiceName": "noa-trip-planner-mas"}
                  for name in ("ChatOpenAI.chat", "MCP send tools/call read_document", "tools/call.mcp")]
        spans.append({"SpanName": "tools/list", "StatusCode": "Unset", "ServiceName": "noa-trip-planner-mcp"})
        with self.assertRaises(AssertionError):
            self.verify.validate_native_execution(spans)
        self.assertFalse(self.verify.native_execution_ready(spans))
        spans += [{"SpanName": "read_schedule_document.tool", "StatusCode": "Unset", "ServiceName": "noa-trip-planner-mcp"}]
        self.assertTrue(self.verify.native_execution_ready(spans))

    def test_failed_cf_restoration_does_not_skip_other_cleanup(self):
        remaining = {"proxy", "recorder", "network"}
        def command(*args):
            if args[0] == "start":
                raise RuntimeError("restore failed")
            remaining.remove(args[-1])
        with patch.object(self.verify, "docker", command):
            errors = self.verify.cleanup_resources([("network", "network"), ("container", "recorder"),
                                                   ("container", "proxy")], stopped_cfn=True)
        self.assertEqual(remaining, set())
        self.assertEqual(len(errors), 1)
        self.assertIn("restore failed", errors[0])

    def test_controlled_config_changes_destinations_not_mediation(self):
        config = {"static_resources": {"listeners": [{"name": "protected"}], "clusters": [
            {"name": "noa-llm", "transport_socket": {"name": "tls"}, "load_assignment": {
                "endpoints": [{"lb_endpoints": [{"endpoint": {"address": {
                    "socket_address": {"address": "real-gateway", "port_value": 443}}}}]}]}}]}}
        original = copy.deepcopy(config)
        rendered = self.verify.recording_config(config)
        self.assertEqual(config, original)
        self.assertEqual(rendered["static_resources"]["listeners"], original["static_resources"]["listeners"])
        cluster = rendered["static_resources"]["clusters"][0]
        self.assertNotIn("transport_socket", cluster)
        endpoint = cluster["load_assignment"]["endpoints"][0]["lb_endpoints"][0]["endpoint"]["address"]["socket_address"]
        self.assertEqual(endpoint, {"address": "recorder", "port_value": 8080})

    def test_journal_metrics_ignore_histograms_but_reject_loss_or_missing_metrics(self):
        metrics = [{"name": "http.ioc.audit_journal_" + suffix, "value": 0} for suffix in
                   ("dropped_total", "delivery_failures_total", "queue_depth")]
        self.assertEqual(self.verify.validate_journal_metrics([{"histograms": []}, *metrics]), metrics)
        for changed in range(3):
            wrong = copy.deepcopy(metrics)
            wrong[changed]["value"] = 1
            with self.subTest(metric=changed), self.assertRaises(AssertionError):
                self.verify.validate_journal_metrics(wrong)
            with self.assertRaises(AssertionError):
                self.verify.validate_journal_metrics(metrics[:changed] + metrics[changed + 1:])
