import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location(
    "qualify_sender", ROOT / "demos/shared/qualify_sender.py"
)
qualify = importlib.util.module_from_spec(spec)
spec.loader.exec_module(qualify)


class SenderQualificationTests(unittest.TestCase):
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
