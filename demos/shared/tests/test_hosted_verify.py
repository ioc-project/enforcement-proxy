import base64
import copy
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


class HostedEvidenceTests(unittest.TestCase):
    def test_live_delegation_counts_every_allowed_edge_exactly_once(self):
        import hosted_verify
        response = {'final_answer': 'departures', 'communication_chain': [{'to': 'schedule_agent'}]}
        rows = []
        for sid in ('2' * 16, '3' * 16):
            for point in ('sender', 'receiver'):
                rows.append({'sourceAgentId': 'acme/noa-a2a/moderator', 'destinationAgentId': 'noa-schedule-agent',
                    'traceId': '1' * 32, 'spanId': sid, 'authorization': {'point': point, 'messageId': sid},
                    'returnedDisposition': 'DISPOSITION_ACTION_ALLOW'})
        hosted_verify.assert_live_delegation(response, rows, 2, False)
        for wrong in (1, 3):
            with self.assertRaises(AssertionError):
                hosted_verify.assert_live_delegation(response, rows, wrong, False)

    def test_envoy_allow_cannot_pass_without_completed_upstream_or_with_hook_records(self):
        import hosted_verify
        check = getattr(hosted_verify, 'assert_envoy_edge', None)
        self.assertTrue(callable(check), 'Envoy qualifier is missing')
        row = {'sourceAgentId': 'src', 'destinationAgentId': 'dst',
               'returnedDisposition': 'DISPOSITION_ACTION_ALLOW',
               'appliedOutcome': 'APPLIED_OUTCOME_ALLOWED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_COMPLETED'}
        check([row], 'src', 'dst', False)
        for changed in ({'authorization': {'point': 'sender'}}, {'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_UNSPECIFIED'}):
            with self.assertRaises(AssertionError):
                check([row | changed], 'src', 'dst', False)

    def test_live_delegation_cannot_pass_without_schedule_or_with_execution_on_block(self):
        import hosted_verify
        check = getattr(hosted_verify, 'assert_live_delegation', None)
        self.assertTrue(callable(check), 'Live moderator verification is missing')
        response = {'final_answer': 'denied', 'communication_chain': [{'to': 'schedule_agent'}]}
        sender = {'sourceAgentId': 'acme/noa-a2a/moderator', 'destinationAgentId': 'noa-schedule-agent',
                  'traceId': '1' * 32, 'spanId': '2' * 16, 'authorization': {'point': 'sender', 'messageId': 'm'},
                  'returnedDisposition': 'DISPOSITION_ACTION_BLOCK'}
        check(response, [sender], 0, True)
        with self.assertRaises(AssertionError):
            check(response, [sender], 1, True)
        with self.assertRaises(AssertionError):
            check({'final_answer': 'from memory', 'communication_chain': []}, [sender], 0, True)
        with self.assertRaises(AssertionError):
            check(response, [], 0, True)

    def test_running_oxp_is_not_ready_until_http_responds(self):
        import hosted_verify
        with patch.object(hosted_verify.subprocess, 'run'), \
             patch.object(hosted_verify.subprocess, 'check_output', return_value='running'), \
             patch.object(hosted_verify, 'request', side_effect=[ConnectionError('starting'), (200, {})]) as http, \
             patch.object(hosted_verify.time, 'sleep'):
            hosted_verify.dependency('sre', 'ioc-scale-oxp-api', False)
        self.assertEqual(http.call_count, 2)

    def test_plaintext_journal_delivery_failure_fails_qualification(self):
        import hosted_verify
        with self.assertRaises(AssertionError):
            hosted_verify.check_journal('2026/10/07 WARN hook audit delivery failed')
    def test_receiver_display_is_decoded_without_discarding_payload(self):
        import hosted_verify
        encoded = base64.b64encode(b'task_id: t\npattern: Development\nepoch: 0\nbody:\n{"message":"safe"}').decode()
        self.assertEqual(hosted_verify.decode_receiver_payload(encoded), {'message': 'safe'})

    def test_two_gates_require_same_activity_and_unknown_execution(self):
        import hosted_verify
        sender = {'sourceAgentId': 'src', 'destinationAgentId': 'dst', 'traceId': '1' * 32, 'spanId': '2' * 16,
                  'authorization': {'point': 'sender', 'messageId': 'message'}, 'returnedDisposition': 'DISPOSITION_ACTION_ALLOW'}
        receiver = copy.deepcopy(sender)
        receiver['authorization']['point'] = 'receiver'
        hosted_verify.assert_edge([sender, receiver], 'src', 'dst', 'allow')
        receiver['spanId'] = '3' * 16
        with self.assertRaises(AssertionError):
            hosted_verify.assert_edge([sender, receiver], 'src', 'dst', 'allow')
        with self.assertRaises(AssertionError):
            hosted_verify.assert_execution_delta(0, 1, 0)
