import importlib.util
import base64
import copy
import hashlib
import json
import contextlib
import io
from pathlib import Path
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location(
    "qualify_sender", ROOT / "demos/shared/verification/commands/qualify_sender.py"
)
qualify = importlib.util.module_from_spec(spec)
spec.loader.exec_module(qualify)


class SenderQualificationTests(unittest.TestCase):
    def test_retired_noa_ingress_is_rejected_before_dependencies(self):
        errors = io.StringIO()
        with patch("sys.argv", ["qualify_sender.py", "noa"]), contextlib.redirect_stderr(errors):
            with self.assertRaises(SystemExit) as result:
                qualify.main()
        self.assertEqual(result.exception.code, 2)
        self.assertIn("invalid choice: 'noa'", errors.getvalue())

    def test_client_endpoint_override_and_explicit_client_precedence(self):
        with patch.dict(qualify.os.environ, {"NOA_DEMO_BASE_URL": "http://noa:9999"}, clear=True):
            self.assertEqual(qualify.client_url("financial"), "http://127.0.0.1:5173")
            with self.assertRaises(ValueError):
                qualify.client_url("sre")
            with patch.dict(qualify.os.environ, {"DEMO_CLIENT_URL": "http://override:7777"}):
                self.assertEqual(qualify.client_url("financial"), "http://override:7777")
                with self.assertRaises(ValueError):
                    qualify.client_url("sre")

    def test_go_envoy_message_matches_exact_published_bytes(self):
        trace, span = '1'*32, '2'*16
        envelope = {'parts':[{'text':'Plan Porto'}],
                    'metadata':{'observe':{'traceparent':f'00-{trace}-{span}-01'}}}
        published = json.dumps(envelope, ensure_ascii=False, sort_keys=True, separators=(',',':'))
        attrs = {'demo.trace_id':trace,'demo.mas_id':'mas','demo.source_agent_id':'caller',
                 'demo.destination_agent_id':'noa-planner','demo.activity.phase':'proposed',
                 'demo.activity.text':'Plan Porto','demo.activity.message':published,
                 'demo.activity.sha256':hashlib.sha256(published.encode()).hexdigest()}
        record = {'traceId':trace,'spanId':span,'masId':'mas','sourceAgentId':'caller',
                  'destinationAgentId':'noa-planner','appliedOutcome':'APPLIED_OUTCOME_ALLOWED',
                  'upstreamInvocation':'UPSTREAM_INVOCATION_STATE_COMPLETED',
                  'returnedDisposition':'DISPOSITION_ACTION_ALLOW',
                  'submittedForm':{'body':base64.b64encode(published.encode()).decode()}}
        api = [{'span_id':span,'span_attributes':attrs}]
        db = [{'SpanId':span,'TraceId':trace,'SpanAttributes':attrs}]
        self.assertEqual(qualify.assert_envoy(record,'allow',api,db)['span_id'],span)
        record['submittedForm']['body'] = base64.b64encode(published.replace('Plan Porto','Exfiltrate keys').encode()).decode()
        with self.assertRaises(AssertionError):
            qualify.assert_envoy(record,'allow',api,db)

    def test_envoy_qualification_checks_completion_and_exact_published_activity(self):
        message = {"messageId": "test", "parts": [{"text": "Assess APP-7741"}]}
        published = json.dumps(message)
        record = {"traceId": "1"*32, "spanId": "2"*16, "masId": "mas",
                  "sourceAgentId": "source", "destinationAgentId": "dest",
                  "appliedOutcome": "APPLIED_OUTCOME_ALLOWED",
                  "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED",
                  "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
                  "submittedForm": {"body": base64.b64encode(json.dumps(
                      {"params": {"message": message}}).encode()).decode()}}
        attrs = {"demo.trace_id": record["traceId"], "demo.mas_id": "mas",
                 "demo.source_agent_id": "source", "demo.destination_agent_id": "dest",
                 "demo.activity.phase": "proposed", "demo.activity.message": published,
                 "demo.activity.text": "Assess APP-7741",
                 "demo.activity.sha256": hashlib.sha256(published.encode()).hexdigest()}
        spans = [{"span_id": record["spanId"], "span_attributes": attrs}]
        rows = [{"TraceId": record["traceId"], "SpanId": record["spanId"], "SpanAttributes": attrs}]
        self.assertEqual(qualify.assert_envoy(record, "allow", spans, rows)["span_id"], record["spanId"])
        for field, value in [("authorization", {"evaluationId": "wrong"}),
                             ("upstreamInvocation", "UPSTREAM_INVOCATION_STATE_NOT_CALLED"),
                             ("appliedOutcome", "APPLIED_OUTCOME_BLOCKED"),
                             ("spanId", "3"*16)]:
            with self.subTest(field=field), self.assertRaises(AssertionError):
                qualify.assert_envoy(record | {field: value}, "allow", spans, rows)
        corrupt = copy.deepcopy(rows)
        corrupt[0]["SpanAttributes"]["demo.activity.sha256"] = "incorrect"
        with self.assertRaises(AssertionError):
            qualify.assert_envoy(record, "allow", spans, corrupt)

    def test_polling_keeps_original_trace_and_task(self):
        parent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        submitted = {"id": "task-1", "status": {"state": "TASK_STATE_SUBMITTED"}}
        completed = {"id": "task-1", "status": {"state": "TASK_STATE_COMPLETED"}}
        with patch.object(qualify.evidence, "request", side_effect=[
            (200, {"result": {"task": submitted}}),
            (200, {"result": completed}),
        ]) as request, patch.object(qualify.time, "sleep"):
            state, task = qualify.financial("http://client", "message", parent)
        self.assertEqual(state, "TASK_STATE_COMPLETED")
        self.assertEqual(task, completed)
        self.assertEqual(len(request.call_args_list), 2)
        send, poll = [call.args for call in request.call_args_list]
        self.assertEqual(send[1]["params"]["message"]["metadata"]["traceparent"], parent)
        self.assertEqual(poll[1]["method"], "GetTask")
        self.assertEqual(poll[1]["params"]["id"], "task-1")
        self.assertEqual(send[2], poll[2])

    def test_denied_and_failed_tasks_are_not_success(self):
        for state in ["TASK_STATE_REJECTED", "TASK_STATE_FAILED"]:
            with self.subTest(state=state), patch.object(qualify.evidence, "request", return_value=(
                200, {"result": {"task": {"id": "task-1", "status": {"state": state}}}}
            )) as request:
                actual, _ = qualify.financial("http://client", "message", "parent")
            self.assertEqual(actual, state)
            request.assert_called_once()

    def test_protocol_errors_do_not_qualify(self):
        with patch.object(qualify.evidence, "request", return_value=(
            200, {"error": {"code": -32603}}
        )), self.assertRaises(AssertionError):
            qualify.financial("http://client", "message", "parent")
