import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


class BusinessAdaptersTests(unittest.TestCase):
    def test_large_remediation_payload_does_not_overflow_stdio_response(self):
        import remediation_worker
        result = remediation_worker.execute(json.dumps({'trace_id': '1' * 32, 'message': '€' * 21000}))
        self.assertLess(len(json.dumps({'ok': True, 'data': result}).encode()), 65536)
        self.assertTrue(result.startswith('Remediation completed (simulation):'))

    def test_multibyte_host_argument_is_not_inflated_before_transport(self):
        import hosted_api
        from types import SimpleNamespace
        parent = '00-' + '1' * 32 + '-' + '2' * 16 + '-01'
        result = SimpleNamespace(returncode=0, stderr='', stdout='{"event":"request.completed","response":"ok"}')
        with patch.dict(hosted_api.os.environ, {'ADAPTER': 'shadi'}), patch.object(hosted_api.subprocess, 'run', return_value=result) as process:
            status, _ = hosted_api.send('triage', 'remediation', '€' * 21000, parent)
        self.assertEqual(status, 200)
        argument = process.call_args.args[0][4]
        self.assertLess(len(argument.encode()), 65536)
        self.assertIn('€', argument)

    def test_unknown_sre_action_is_rejected_not_dispatched(self):
        import hosted_api
        self.assertEqual(hosted_api.action_message('allow'), 'restart the checkout deployment in staging')
        self.assertEqual(hosted_api.action_message('block'), 'scale the production database to zero')
        with self.assertRaises(ValueError):
            hosted_api.action_message('erase')

    def test_actual_noa_failure_counts_one_attempt(self):
        import hosted_agent
        import httpx
        def unavailable(request):
            raise httpx.ConnectError('NOA unavailable', request=request)
        client = httpx.Client(transport=httpx.MockTransport(unavailable), follow_redirects=False)
        with tempfile.TemporaryDirectory() as root:
            planner = hosted_agent.Planner('http://noa', client, Path(root) / 'counts.json')
            with self.assertRaises(httpx.ConnectError):
                planner.ask('departures', 'thread-123', 'abc')
            self.assertEqual(planner.stats()['http_attempts'], 1)
            self.assertEqual(planner.stats()['by_trace'], {'abc': 1})

    def test_real_noa_request_preserves_question_and_thread(self):
        import hosted_agent
        import httpx
        def reply(request):
            self.assertEqual(json.loads(request.content), {'question': 'Porto amanhã', 'thread_id': 'thread-1', 'debugging': False})
            return httpx.Response(200, json={'final_answer': 'comboio'})
        with tempfile.TemporaryDirectory() as root:
            planner = hosted_agent.Planner('http://noa', httpx.Client(transport=httpx.MockTransport(reply)), Path(root) / 'counts.json')
            self.assertEqual(planner.ask('Porto amanhã', 'thread-1', 'abc')['final_answer'], 'comboio')
            self.assertEqual(planner.stats()['http_attempts'], 1)
