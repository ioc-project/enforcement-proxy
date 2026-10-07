import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


class BusinessAdaptersTests(unittest.TestCase):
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
