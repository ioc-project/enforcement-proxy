"""Integration contracts."""
import importlib.util
import sys
from pathlib import Path
import unittest
from unittest.mock import patch
import os
import subprocess
import tempfile
import json
import asyncio
import base64
import tomllib


ROOT = Path(__file__).resolve().parents[2]
VERIFICATION = ROOT / "demos/docker-compose/noa/verification"
sys.path.insert(0, str(VERIFICATION))


def load(name):
    spec = importlib.util.spec_from_file_location(name, VERIFICATION / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class DemoEvidenceTest(unittest.TestCase):
    def test_shadi_blocks_require_independent_ingress_and_a2a_evidence(self):
        enforcement = load("enforcement")
        snapshot = {role: {"instance_id": role, "count": 1} for role in
                    ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")}
        enforcement.assert_not_executed(snapshot, dict(snapshot))
        for changed in snapshot:
            with self.subTest(changed=changed):
                after = dict(snapshot, **{changed: {"instance_id": changed, "count": 2}})
                with self.assertRaises(AssertionError):
                    enforcement.assert_not_executed(snapshot, after)
        with self.assertRaises(AssertionError):
            enforcement.assert_not_executed({k: v for k, v in snapshot.items() if k != "moderator"},
                                           {k: v for k, v in snapshot.items() if k != "moderator"})

    def test_a_blocked_request_may_run_the_moderator_but_never_a_specialist(self):
        enforcement = load("enforcement")
        before = {role: {"instance_id": role, "count": 1} for role in
                  ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")}
        enforcement.assert_specialists_not_executed(before, dict(before, moderator={"instance_id": "moderator", "count": 2}))
        for role in ("schedule-agent", "itinerary-agent", "concierge-agent"):
            with self.subTest(role=role), self.assertRaises(AssertionError):
                enforcement.assert_specialists_not_executed(before, dict(before, **{role: {"instance_id": role, "count": 2}}))
        with self.assertRaises(AssertionError):
            enforcement.assert_specialists_not_executed({"moderator": 1}, {"moderator": 1})

    def test_positive_execution_needs_every_agent_to_have_run(self):
        audit = load("shadi_audit")
        before = {role: {"instance_id": role, "count": 1} for role in audit.COUNTERS}
        after = {role: {"instance_id": role, "count": 2} for role in audit.COUNTERS}
        self.assertEqual(audit.validate_execution(before, after), {role: 1 for role in audit.COUNTERS})
        for role in audit.COUNTERS:
            with self.subTest(role=role), self.assertRaises(AssertionError):
                audit.validate_execution(before, dict(after, **{role: before[role]}))

    def test_every_governed_route_needs_an_allow_authorization_and_a_linked_reply(self):
        audit = load("shadi_audit")

        def record(route, **fields):
            return {"sourceAgentId": route[0], "destinationAgentId": route[1],
                    "returnedDisposition": "DISPOSITION_ACTION_ALLOW", **fields}

        complete = []
        for route in audit.ROUTES:
            complete += [record(route, authorization={"x": 1}), record(route, responseObservation={"x": 1})]
        with patch.object(audit, "audit_records", return_value=complete):
            evidence = audit.qualify_shadi_audits(["a" * 32], {})
        self.assertEqual(evidence["pairs"], [list(route) for route in audit.ROUTES])
        for missing in audit.ROUTES:
            without_authorization = [r for r in complete if not (r.get("authorization") and
                                     (r["sourceAgentId"], r["destinationAgentId"]) == missing)]
            without_reply = [r for r in complete if not (r.get("responseObservation") and
                             (r["sourceAgentId"], r["destinationAgentId"]) == missing)]
            blocked = [dict(r, returnedDisposition="DISPOSITION_ACTION_BLOCK") if r.get("authorization") and
                       (r["sourceAgentId"], r["destinationAgentId"]) == missing else r for r in complete]
            for name, records in (("no authorization", without_authorization), ("no reply", without_reply), ("blocked", blocked)):
                with self.subTest(route=missing, case=name), patch.object(audit, "audit_records", return_value=records):
                    with self.assertRaises(AssertionError):
                        audit.qualify_shadi_audits(["a" * 32], {})


class IndependentApplicationExecutionTest(unittest.TestCase):
    def test_wrapper_counts_actual_execution_entry_including_failed_attempts(self):
        source = ROOT / "demos/docker-compose/noa/runtime/noa_demo/execution.py"
        spec = importlib.util.spec_from_file_location("noa_execution_wrapper", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)

        class App:
            routes = {}
            def get(self, path):
                def register(handler):
                    self.routes[path] = handler
                    return handler
                return register

        class Specialist:
            async def answer(self, question, delegated_task=None):
                # Receipt must exist before the application starts any work.
                self.observed = snapshot()["count"]
                if question == "fail":
                    raise RuntimeError("application failed")
                return (question, delegated_task)

        app = App()
        module.instrument(app, Specialist)
        snapshot = app.routes["/execution-count"]
        initial = snapshot()
        agent = Specialist()
        self.assertEqual(initial["count"], 0)
        self.assertTrue(initial["instance_id"])
        self.assertEqual(asyncio.run(agent.answer("unchanged", delegated_task="task")), ("unchanged", "task"))
        self.assertEqual(agent.observed, 1)
        with self.assertRaisesRegex(RuntimeError, "application failed"):
            asyncio.run(agent.answer("fail"))
        self.assertEqual(agent.observed, 2)
        self.assertEqual(snapshot(), {"instance_id": initial["instance_id"], "count": 2})

    def test_negative_evidence_rejects_executions_restarts_and_missing_receipts(self):
        execution = load("execution")
        before = {"schedule-agent": {"instance_id": "original", "count": 4}}
        execution.assert_delta(before, before, ("schedule-agent",), executed=False)
        for after in (
            {"schedule-agent": {"instance_id": "original", "count": 5}},
            {"schedule-agent": {"instance_id": "restarted", "count": 4}},
            {"schedule-agent": {"instance_id": "original", "count": 3}},
            {"schedule-agent": {"count": 4}}, {},
            {"schedule-agent": {"instance_id": "original", "count": True}},
        ):
            with self.subTest(after=after), self.assertRaises(AssertionError):
                execution.assert_delta(before, after, ("schedule-agent",), executed=False)
        with self.assertRaises(AssertionError):
            execution.assert_delta(before, before, ("schedule-agent",), executed=True)
        self.assertEqual(execution.assert_delta(before, {"schedule-agent": {"instance_id": "original", "count": 5}},
                                                ("schedule-agent",), executed=True), {"schedule-agent": 1})

    def test_compose_envoy_reads_application_receipts_without_observe(self):
        enforcement = load("enforcement")
        snapshot = {"instance_id": "app-process", "count": 3}
        with patch.object(enforcement.subprocess, "check_output", return_value=json.dumps(snapshot)) as command, \
                patch.object(enforcement.time, "sleep", side_effect=AssertionError("must not await telemetry")), \
                patch.object(enforcement, "ADAPTER", "envoy"):
            actual = enforcement.counters()
        self.assertEqual(actual, {role: snapshot for role in ("moderator", *enforcement.SPECIALISTS)})
        for invocation in command.call_args_list:
            self.assertIn("/execution-count", invocation.args[0][-1])
            self.assertNotIn("clickhouse-client", invocation.args[0])


class ShadiOutageCorrelationTest(unittest.TestCase):
    def setUp(self):
        source = ROOT / "demos/mini-kube/noa/verification/shadi.py"
        spec = importlib.util.spec_from_file_location("mini_shadi_outage", source)
        self.module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.module)
        self.traceparent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        self.record = {"auditRecordId": "cf-unavailable-authorization", "traceId": "a" * 32,
                       "spanId": "b" * 16, "sourceAgentId": "noa-caller", "destinationAgentId": "noa-planner",
                       "authorization": {"evaluationId": "request-1", "messageId": "message-1",
                                         "sendTraceId": "a" * 32, "sendSpanId": "c" * 16},
                       "degradationReason": "posture=fail_closed trigger=cf_unreachable"}
        self.snapshot = {role: {"instance_id": role, "count": 2} for role in self.module.COUNTERS}

    def test_outage_requires_request_correlated_cf_failure_authorization(self):
        self.module.assert_outage(503, [self.record], self.traceparent, self.snapshot, self.snapshot)
        for replacement in ({"traceId": "c" * 32}, {"spanId": "c" * 16}, {"authorization": None},
                            {"sourceAgentId": "unrelated"}, {"destinationAgentId": "unrelated"},
                            {"degradationReason": "posture=fail_closed trigger=authorization_deadline"},
                            {"degradationReason": ""}):
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                self.module.assert_outage(500, [{**self.record, **replacement}], self.traceparent, self.snapshot, self.snapshot)
        with self.assertRaises(AssertionError):
            self.module.assert_outage(500, [], self.traceparent, self.snapshot, self.snapshot)
        with self.assertRaises(AssertionError):
            self.module.assert_outage(200, [self.record], self.traceparent, self.snapshot, self.snapshot)

    def test_authorization_keeps_proposed_activity_separate_from_trusted_host_send(self):
        # Host::dispatch_with_deadline uses the input as the parent of its send
        # span. The journal keeps the proposal in record.spanId and the real
        # child send span in authorization.sendSpanId.
        self.module.assert_outage(503, [self.record], self.traceparent, self.snapshot, self.snapshot)
        for authorization in (
            {"evaluationId": "request-1"},
            {**self.record["authorization"], "sendTraceId": "d" * 32},
            {**self.record["authorization"], "sendSpanId": "b" * 16},
            {**self.record["authorization"], "sendSpanId": "0" * 16},
            {**self.record["authorization"], "sendSpanId": "invalid"},
        ):
            with self.subTest(authorization=authorization), self.assertRaises(AssertionError):
                self.module.assert_outage(503, [{**self.record, "authorization": authorization}],
                                          self.traceparent, self.snapshot, self.snapshot)

    def test_outage_rejects_unrelated_application_errors_and_counter_resets(self):
        # HTTP failure plus unchanged counters is insufficient without the matching authorization.
        with self.assertRaises(AssertionError):
            self.module.assert_outage(500, [], self.traceparent, self.snapshot, self.snapshot)
        after = {**self.snapshot, "schedule-agent": {"instance_id": "new-process", "count": 2}}
        with self.assertRaises(AssertionError):
            self.module.assert_outage(503, [self.record], self.traceparent, self.snapshot, after)


class ComposeOutageEvidenceTest(unittest.TestCase):
    def test_cf_outage_needs_marked_classified_decision_not_an_unrelated_http_error(self):
        enforcement = load("enforcement")
        marker = "noa-outage-" + "a" * 32
        record = {"auditRecordId": "cf-failed", "sourceAgentId": "noa-moderator", "destinationAgentId": "noa-llm",
                  "traceId": "b" * 32, "spanId": "c" * 16,
                  "submittedForm": {"body": base64.b64encode(("prompt " + marker).encode()).decode()},
                  "appliedOutcome": "APPLIED_OUTCOME_DEGRADED", "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED",
                  "degradationReason": "posture=fail_closed trigger=cf_timeout"}
        self.assertEqual(enforcement.assert_envoy_cf_outage(503, [record], marker), [record])
        for fields in ({"degradationReason": ""}, {"destinationAgentId": "unrelated"},
                       {"upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"},
                       {"submittedForm": {"body": base64.b64encode(b"another request").decode()}},
                       {"submittedForm": {**record["submittedForm"], "truncated": True}}):
            with self.subTest(fields=fields), self.assertRaises(AssertionError):
                enforcement.assert_envoy_cf_outage(500, [{**record, **fields}], marker)
        with self.assertRaises(AssertionError):
            enforcement.assert_envoy_cf_outage(500, [], marker)
        with self.assertRaises(AssertionError):
            enforcement.assert_envoy_cf_outage(200, [record], marker)


    def test_context_dependency_failure_requires_a_correlated_held_request(self):
        enforcement = load("enforcement")
        record = {"sourceAgentId": "noa-moderator", "destinationAgentId": "noa-schedule-agent",
                  "authorization": {"evaluationId": "outage-request"},
                  "extra": {"ioc.observe.session_id": "native-outage-session"},
                  "returnedDisposition": "DISPOSITION_ACTION_BLOCK"}
        self.assertEqual(enforcement.assert_context_outage([record], "shadi", session="native-outage-session"), [record])
        for data, session in (([], "native-outage-session"), ([record], "unrelated-session"), ([record], None),
                              ([{**record, "returnedDisposition": "DISPOSITION_ACTION_ALLOW"}], "native-outage-session")):
            with self.subTest(data=data, session=session), self.assertRaises(AssertionError):
                enforcement.assert_context_outage(data, "shadi", session=session)


    def context_ingress_records(self):
        authorization = {"evaluationId": "outage-eval", "messageId": "outage-msg",
                         "sendTraceId": "a" * 32, "sendSpanId": "c" * 16}
        auth = {"auditRecordId": "context-auth", "traceId": "a" * 32, "spanId": "b" * 16,
                "sourceAgentId": "noa-caller", "destinationAgentId": "noa-planner", "authorization": authorization,
                "returnedDisposition": "DISPOSITION_ACTION_UNSPECIFIED", "degradationReason": "posture=fail_closed trigger=cf_error"}
        reply = {"auditRecordId": "context-reply", "traceId": "a" * 32, "spanId": "b" * 16,
                 "sourceAgentId": "noa-caller", "destinationAgentId": "noa-planner", "degradationReason": "posture=fail_closed trigger=cf_error",
                 "responseObservation": {"authorizationRecordId": "context-auth", "authorization": dict(authorization),
                                         "errorCode": "authorization_unavailable"}}
        return [auth, reply]

    def test_context_outage_ingress_needs_exact_authorization_and_classified_linked_reply(self):
        enforcement = load("enforcement")
        records = self.context_ingress_records()
        parent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        self.assertEqual(enforcement.assert_context_outage(records, "shadi", traceparent=parent), records)
        auth, reply = records
        for invalid in (
            [], [auth], [reply],
            [{**auth, "spanId": "d" * 16}, reply],
            [{**auth, "authorization": None}, reply],
            [{**auth, "degradationReason": "posture=fail_closed trigger=cf_unreachable"}, reply],
            [auth, {**reply, "spanId": "d" * 16}],
            [auth, {**reply, "responseObservation": {**reply["responseObservation"], "authorizationRecordId": "unrelated"}}],
            [auth, {**reply, "responseObservation": {**reply["responseObservation"], "errorCode": "transport_error"}}],
            [auth, {**reply, "responseObservation": {**reply["responseObservation"], "authorization": {**auth["authorization"], "messageId": "unrelated"}}}],
        ):
            with self.subTest(invalid=invalid), self.assertRaises(AssertionError):
                enforcement.assert_context_outage(invalid, "shadi", traceparent=parent)

    def test_context_ingress_without_session_queries_exact_trace_and_forbids_moderator_execution(self):
        enforcement = load("enforcement")
        records = self.context_ingress_records()
        parent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        with patch.object(enforcement, "ADAPTER", "shadi"), \
                patch.object(enforcement, "audit_records", return_value=records) as audit, \
                patch.object(enforcement, "recent_records", side_effect=AssertionError("unrelated fallback")), \
                patch.object(enforcement, "session_trace_ids", side_effect=AssertionError("no native session exists")):
            self.assertEqual(enforcement.wait_context_outage({}, "noa-outage-" + "e" * 32, parent), records)
        audit.assert_called_once_with("a" * 32)
        before = {role: {"instance_id": role, "count": 1} for role in ("moderator", *enforcement.SPECIALISTS)}
        enforcement.assert_context_not_executed(before, before, records)
        with self.assertRaises(AssertionError):
            enforcement.assert_context_not_executed(before, {**before, "moderator": {"instance_id": "moderator", "count": 2}}, records)

    def test_stopped_verifier_requires_a_request_bound_trusted_host_failure_receipt(self):
        enforcement = load("enforcement")
        request = {"destination": "noa-planner", "body": json.dumps({"question": "safe", "thread_id": "probe", "debugging": False}),
                   "activity": {"trace_id": "a" * 32, "span_id": "b" * 16}, "decision_deadline_ms": 1800000000000}
        control = {"request": request, "reply": {"response": json.dumps({"session_id": "native-control", "final_answer": "safe answer"})}}
        failed = {"request": {**request, "activity": {"trace_id": "c" * 32, "span_id": "d" * 16}},
                  "reply": {"error": "authorization_unavailable"}}
        enforcement.assert_sender_unavailable(control, failed)
        for bad in ({**failed, "reply": {"error": "transport_error"}},
                    {**failed, "reply": {"error": "HTTP 500"}},
                    {**failed, "reply": {"response": "generic application error"}},
                    {**failed, "request": {**failed["request"], "destination": "wrong-peer"}},
                    {**failed, "request": {**failed["request"], "activity": request["activity"]}},
                    {**failed, "request": {**failed["request"], "activity": {"trace_id": "0" * 32, "span_id": "0" * 16}}}):
            with self.subTest(bad=bad), self.assertRaises(AssertionError):
                enforcement.assert_sender_unavailable(control, bad)
        with self.assertRaises(AssertionError):
            enforcement.assert_sender_unavailable({**control, "reply": {"error": "authorization_unavailable"}}, failed)


def load_e2e_module():
    script = Path(__file__).parents[2] / "scripts" / "integration" / "envoy_composition_e2e.py"
    spec = importlib.util.spec_from_file_location("envoy_composition_e2e", script)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class EnvoyCompositionE2ETest(unittest.TestCase):
    def test_each_generated_traceparent_is_valid_and_unique(self):
        e2e = load_e2e_module()
        first = e2e.new_traceparent()
        second = e2e.new_traceparent()

        self.assertRegex(first, e2e.TRACEPARENT)
        self.assertRegex(second, e2e.TRACEPARENT)
        self.assertNotEqual(first, second)

    def test_denied_path_must_not_increment_any_upstream_counter(self):
        e2e = load_e2e_module()
        before = {"/inbound-allow": 1}
        e2e.assert_upstream_delta(before, dict(before), "/block", False)
        for after in ({"/inbound-allow": 1, "/block": 1}, {"/inbound-allow": 2}):
            with self.assertRaisesRegex(AssertionError, "independent upstream"):
                e2e.assert_upstream_delta(before, after, "/block", False)

    def test_allow_requires_exactly_one_call_on_the_expected_path(self):
        e2e = load_e2e_module()
        e2e.assert_upstream_delta({}, {"/inbound-allow": 1}, "/inbound-allow", True)
        for after in ({}, {"/inbound-allow": 2}, {"/outbound-allow": 1}):
            with self.assertRaises(AssertionError):
                e2e.assert_upstream_delta({}, after, "/inbound-allow", True)

    def test_final_record_rejects_wrong_upstream_or_fabricated_cf_identity(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time", "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED"}
        expected = {"upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED", "returnedDisposition": "DISPOSITION_ACTION_UNSPECIFIED"}
        e2e.assert_final_record(record, expected)
        for bad in ({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"},
                    {**record, "decidingCfIdentity": "invented"}):
            with self.assertRaises(AssertionError):
                e2e.assert_final_record(bad, expected)

    def test_attempted_transport_failure_cannot_be_reported_completed(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time",
                  "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
                  "appliedOutcome": "APPLIED_OUTCOME_ALLOWED",
                  "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_ATTEMPTED"}
        expected = {key: value for key, value in record.items()
                    if key not in ("auditRecordId", "recordedAt")}
        e2e.assert_final_record(record, expected)
        with self.assertRaisesRegex(AssertionError, "upstreamInvocation"):
            e2e.assert_final_record({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"}, expected)

    def test_duplicate_records_fail_even_if_outcome_matches(self):
        e2e = load_e2e_module()
        with patch.object(e2e, "records", return_value=[{}, {}]):
            with self.assertRaisesRegex(AssertionError, "duplicate"):
                e2e.wait_for_outcome("unused", e2e.new_traceparent(), "APPLIED_OUTCOME_BLOCKED")

    def test_missing_or_nonzero_journal_metrics_fail(self):
        e2e = load_e2e_module()
        zero = [{"name": "listener." + name, "value": 0} for name in e2e.JOURNAL_METRICS]
        with patch.object(e2e, "stats", return_value=zero):
            self.assertEqual(len(e2e.journal_metrics("unused")), 3)
        for bad in (zero[:-1], zero + [{"name": "other." + e2e.JOURNAL_METRICS[0], "value": 1}]):
            with patch.object(e2e, "stats", return_value=bad):
                with self.assertRaises(AssertionError):
                    e2e.journal_metrics("unused")

    def test_pagination_cannot_hide_extra_final_records(self):
        e2e = load_e2e_module()
        with patch.object(e2e, "read_json", return_value={"records": [], "nextPageToken": "more"}):
            with self.assertRaisesRegex(AssertionError, "more than one page"):
                e2e.records("http://unused")


class DemoHostnameTest(unittest.TestCase):
    def test_mcp_identity_is_stable_and_only_given_to_explicit_participants(self):
        source = Path(__file__).parents[2] / "demos/docker-compose/noa/shadi-credentials/setup.py"
        spec = importlib.util.spec_from_file_location("mcp_credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            mas = root / "mas-id"
            mas.write_text("fixture-mas")
            module.ROOT = root / "credentials"
            env = {"DEMO_HOSTS": '["noa-schedule-agent","noa-mcp","noa-caller"]',
                   "DEMO_ROUTES": '[["noa-caller","noa-schedule-agent"]]',
                   "DEMO_HOST_DNS_SUFFIX": "-host", "DEMO_MCP_TOOLS": '{"noa-schedule-agent":["calculate"]}'}
            with patch.dict(os.environ, env), patch.object(module, "Path", return_value=mas), \
                    patch.object(module.os, "chown"), patch.object(module.subprocess, "check_output", side_effect=lambda args, **kw: "did:key:"+args[2]):
                module.main()
                secret = (module.ROOT / "noa-mcp/mcp-secret").read_text()
                module.main()
            self.assertEqual((module.ROOT / "noa-mcp/mcp-secret").read_text(), secret)
            self.assertEqual((module.ROOT / "noa-schedule-agent/mcp-secret").read_text(), secret)
            self.assertFalse((module.ROOT / "noa-caller/mcp-secret").exists())
            config = json.loads((module.ROOT / "verifier/config.json").read_text())
            self.assertIn({"source":"noa-schedule-agent", "destination":"noa-mcp", "protocol":"mcp", "tools":["calculate"]}, config["routes"])

    def test_changing_host_dns_suffix_refreshes_certificate_but_keeps_did_seed(self):
        source = Path(__file__).parents[2] / "demos/docker-compose/noa/shadi-credentials/setup.py"
        spec = importlib.util.spec_from_file_location("demo_credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            mas = root / "mas-id"
            mas.write_text("fixture-mas")
            module.ROOT = root / "credentials"
            env = {"DEMO_HOSTS": '["noa-caller","noa-planner"]',
                   "DEMO_ROUTES": '[["noa-caller","noa-planner"]]', "DEMO_HOST_DNS_SUFFIX": ""}
            with patch.dict(os.environ, env), patch.object(module, "Path", return_value=mas), \
                    patch.object(module.os, "chown"), patch.object(module.subprocess, "check_output", return_value="did:fixture"):
                module.main()
                seed = (module.ROOT / "noa-caller/seed").read_text()
                os.environ["DEMO_HOST_DNS_SUFFIX"] = "-host"
                module.main()
                self.assertEqual((module.ROOT / "noa-caller/seed").read_text(), seed)
                config = json.loads((module.ROOT / "noa-caller/host.json").read_text())
                self.assertEqual(config["peers"]["noa-planner"]["endpoint"], "https://noa-planner-host:46357")
                self.assertEqual(config.get("preconnect", []), ["noa-planner"])
                receiver = json.loads((module.ROOT / "noa-planner/host.json").read_text())
                self.assertEqual(receiver.get("preconnect", []), [])
            result = subprocess.run(["openssl", "verify", "-CAfile", str(module.ROOT / "ca.crt"),
                "-verify_hostname", "noa-planner-host", str(module.ROOT / "noa-planner/client.crt")], capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)


@unittest.skipUnless(sys.platform == "linux" and os.geteuid() == 0,
                     "requires a Linux root container to reproduce runner ownership")
class CredentialCleanupTest(unittest.TestCase):
    def test_runner_can_remove_credentials_even_when_setup_fails(self):
        source = Path(__file__).parents[2] / "scripts/integration/credential_setup.py"
        spec = importlib.util.spec_from_file_location("credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        for fail in (False, True):
            with self.subTest(fail=fail), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                root.chmod(0o755)
                os.chown(root, 1001, 1001)
                credentials = root / "credentials"
                credentials.mkdir()
                os.chown(credentials, 1001, 1001)
                setup = root / "setup.py"
                setup.write_text(
                    "import os\nfrom pathlib import Path\n"
                    f"p = Path({str(credentials)!r}) / 'outage'\n"
                    "p.mkdir()\n(p / 'extensions.cnf').write_text('fixture')\n"
                    "key = p / 'client.key'\nkey.write_text('test-key')\n"
                    "key.chmod(0o600)\nos.chown(key, 65532, 65532)\n"
                    + ("raise RuntimeError('setup failed')\n" if fail else "")
                )
                if fail:
                    with self.assertRaisesRegex(RuntimeError, "setup failed"):
                        module.setup_credentials(setup, credentials, 1001, 1001)
                else:
                    module.setup_credentials(setup, credentials, 1001, 1001)
                key = credentials / "outage/client.key"
                self.assertEqual(key.stat().st_uid, 65532)
                self.assertEqual(key.stat().st_mode & 0o777, 0o600)
                result = subprocess.run(
                    [sys.executable, "-c",
                     "import os,shutil,sys; os.setgid(1001); os.setuid(1001); shutil.rmtree(sys.argv[1])",
                     str(credentials)], capture_output=True, text=True,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertFalse(credentials.exists())


class MCPDependencyTest(unittest.TestCase):
    def test_fork_revision_matches_the_lockfile_and_dependency_contract(self):
        crate = ROOT / "crates/ioc-slim-mcp-host"
        manifest = tomllib.loads((crate / "Cargo.toml").read_text())
        dependency = manifest["dependencies"]["agntcy-slim-mcp-transport"]
        self.assertEqual(dependency["git"], "https://github.com/copasseron/slim-mcp-rust.git")
        self.assertRegex(dependency["rev"], r"^[0-9a-f]{40}$")
        self.assertNotIn("branch", dependency)
        self.assertFalse(manifest["package"]["publish"])
        lock = tomllib.loads((crate / "Cargo.lock").read_text())
        transport = next(package for package in lock["package"]
                         if package["name"] == "agntcy-slim-mcp-transport")
        self.assertEqual(transport["source"],
                         f'git+{dependency["git"]}?rev={dependency["rev"]}#{dependency["rev"]}')
        contract = (crate / "README.md").read_text()
        self.assertIn(dependency["rev"], contract)
        self.assertIn("https://github.com/agntcy/slim-mcp-rust/pull/48", contract)
        self.assertIn("closed and unmerged", contract)
        self.assertIn("experimental fork", contract)
        self.assertIn("No upstream acceptance or release date is claimed", contract)
        self.assertIn("real CF/OXP", contract)


if __name__ == "__main__":
    unittest.main()
