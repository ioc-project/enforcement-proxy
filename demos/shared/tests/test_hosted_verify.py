import base64
import copy
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


class HostedEvidenceTests(unittest.TestCase):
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
