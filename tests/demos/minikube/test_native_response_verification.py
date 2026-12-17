# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Response campaigns must prove separate execution/delivery and restore policy."""
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'scripts/qualification'))
import noa_response_gates as gates


class Identity:
    def route(self, source, destination):
        return source, destination

    def matches(self, record, source, destination):
        return (record['sourceAgentId'], record['destinationAgentId']) == (source, destination)


class ResponseCampaignTest(unittest.TestCase):
    def campaign(self, failure=False, hops=1, corruption=None, delayed=False, fail_restore=False):
        state = {'policy': '{"rules":[],"content_rules":[]}', 'count': 0, 'calls': 0, 'restarts': 0}
        original = state['policy']
        records = []
        def write(value):
            state['policy'] = value
        def restart():
            state['restarts'] += 1
            if fail_restore and state['restarts'] == 2:
                raise RuntimeError('restore restart failed')
        def invoke(question):
            state['calls'] += 1
            if failure and state['calls'] == 3:
                raise RuntimeError('native client failed')
            blocked_request = question == gates.SENSITIVE
            blocked_response = bool(json.loads(state['policy'])['content_rules'])
            if not blocked_request:
                state['count'] += 1
            common = {'extra': {'ioc.observe.session_id': 'session', 'ioc.observe.event_id': 'sent'}, 'traceId': 'trace'}
            requests = [common | {'direction': 'DIRECTION_REQUEST', 'sourceAgentId': 'noa-moderator', 'destinationAgentId': 'noa-schedule-agent',
                'spanId': 'request-span', 'auditRecordId': 'request-audit-' + str(i),
                'returnedDisposition': 'DISPOSITION_ACTION_BLOCK' if blocked_request else 'DISPOSITION_ACTION_ALLOW',
                'upstreamInvocation': 'UPSTREAM_INVOCATION_NOT_CALLED' if blocked_request else 'UPSTREAM_INVOCATION_COMPLETED'}
                for i in range(1 if blocked_request else hops)]
            responses = [] if blocked_request else [common | {
                'direction': 'DIRECTION_RESPONSE', 'sourceAgentId': 'noa-moderator', 'destinationAgentId': 'noa-schedule-agent',
                'extra': dict(common['extra'], **{'ioc.enforcement.phase':'a2a_response'}),
                'spanId': 'request-span', 'auditRecordId': 'response-audit-' + str(i),
                'returnedDisposition': 'DISPOSITION_ACTION_BLOCK' if blocked_response else 'DISPOSITION_ACTION_ALLOW',
                'upstreamInvocation': 'UPSTREAM_INVOCATION_NOT_CALLED' if blocked_response else 'UPSTREAM_INVOCATION_ATTEMPTED',
                'boundaryEvidence': {'request_audit_record_id': 'request-audit-' + str(i),
                                     'request_span_id': 'request-span', 'request_upstream_invocation': 'completed'}}
                for i in reversed(range(hops))]
            if responses and corruption:
                if corruption == 'missing_response': responses.pop()
                elif corruption == 'duplicate_audit': responses[0]['auditRecordId'] = requests[0]['auditRecordId']
                elif corruption == 'wrong_event': responses[0]['extra']['ioc.observe.event_id'] = 'foreign'
                elif corruption == 'unknown_parent': responses[0]['boundaryEvidence']['request_audit_record_id'] = 'foreign'
                elif corruption == 'duplicate_parent': responses[0]['boundaryEvidence']['request_audit_record_id'] = responses[1]['boundaryEvidence']['request_audit_record_id']
                elif corruption == 'wrong_request_span': responses[0]['boundaryEvidence']['request_span_id'] = 'foreign'
                elif corruption == 'wrong_disposition': responses[0]['returnedDisposition'] = 'DISPOSITION_ACTION_BLOCK'
                elif corruption == 'wrong_request_disposition': requests[1]['returnedDisposition'] = 'DISPOSITION_ACTION_BLOCK'
                elif corruption == 'fresh_response_span': responses[0]['spanId'] = 'fabricated-span'
                elif corruption == 'request_not_completed': requests[1]['upstreamInvocation'] = 'UPSTREAM_INVOCATION_ATTEMPTED'
                elif corruption == 'wrong_trace': responses[0]['traceId'] = 'foreign'
                elif corruption == 'extra_request': requests.append(dict(requests[0], auditRecordId='extra-request'))
            records[:] = requests + responses
            state['reads'] = 0
            blocked = blocked_request or blocked_response
            return {'session': 'session', 'answer': '' if blocked else 'Train at 09:30',
                    'wire': [{'status': 403 if blocked else 200,
                              'body': json.dumps({'error': {'message': 'Response blocked by enforcement'}}) if blocked else '{"result":"Train at 09:30"}'}]}
        def recent_records():
            state['reads'] += 1
            if delayed and state['reads'] == 1 and len(records) > 1:
                return records[:1] + records[-1:]
            return records
        evidence = {'cases': []}
        try:
            gates.qualify(Identity(), lambda: state['policy'], write, restart,
                          lambda: {'instance_id': 'process', 'count': state['count']}, invoke,
                          recent_records, evidence, expected_hops=hops)
        except RuntimeError:
            if not (failure or fail_restore):
                raise
        self.assertEqual(state['policy'], original)
        self.assertTrue(evidence['policy_restored'])
        return state, evidence

    def test_real_case_assertions_distinguish_request_and_response_blocks(self):
        state, evidence = self.campaign()
        self.assertTrue(evidence['passed'])
        self.assertEqual([c['invocation_delta'] for c in evidence['cases']], [1, 0, 1, 1])
        self.assertEqual([c['client']['wire'][0]['status'] for c in evidence['cases']], [200, 403, 403, 200])
        self.assertEqual(state['restarts'], 2)

    def test_two_native_hops_keep_each_linked_request_and_response(self):
        state, evidence = self.campaign(hops=2)
        self.assertTrue(evidence['passed'])
        self.assertEqual([len(c['requests']) for c in evidence['cases']], [2, 1, 2, 2])
        self.assertEqual([len(c['responses']) for c in evidence['cases']], [2, 0, 2, 2])
        self.assertEqual([c['invocation_delta'] for c in evidence['cases']], [1, 0, 1, 1])
        self.assertEqual(state['restarts'], 2)

    def test_native_polling_waits_for_every_physical_hop(self):
        with patch.object(gates.time, 'sleep'):
            _, evidence = self.campaign(hops=2, delayed=True)
        self.assertTrue(evidence['passed'])
        self.assertEqual(len(evidence['cases'][-1]['responses']), 2)

    def test_native_rejects_missing_extra_duplicate_and_mislinked_observations(self):
        import itertools
        for corruption in ('missing_response', 'duplicate_audit', 'wrong_event', 'unknown_parent',
                           'duplicate_parent', 'wrong_request_span', 'wrong_disposition', 'wrong_trace', 'extra_request',
                           'wrong_request_disposition', 'fresh_response_span', 'request_not_completed'):
            with self.subTest(corruption=corruption), \
                 patch.object(gates.time, 'monotonic', side_effect=itertools.count(0, 30)):
                with self.assertRaises(AssertionError):
                    self.campaign(hops=2, corruption=corruption)

    def test_client_failure_restores_original_policy_and_restarts_ce(self):
        state, evidence = self.campaign(failure=True)
        self.assertFalse(evidence.get('passed', False))
        self.assertEqual(state['restarts'], 2)
        self.assertEqual(evidence['cases'][-1]['name'], 'response allowed after policy recovery')

    def test_restore_restart_retried_even_if_original_file_already_written(self):
        state, evidence = self.campaign(fail_restore=True)
        self.assertEqual(state['restarts'], 3)
        self.assertFalse(evidence['passed'])
        self.assertTrue(evidence['policy_restored'])
        self.assertEqual(evidence['cases'][-1]['name'], 'response allowed after policy recovery')


class NativeEvidenceTest(unittest.TestCase):
    def test_both_helm_policies_evaluate_output_on_the_original_delegation(self):
        for filename in ('config.json', 'provision-policy.json'):
            with self.subTest(filename=filename):
                policy = json.loads((ROOT / 'qualification/mini-kube/noa/helm/files' / filename).read_text())
                delegation = next(r for r in policy['rules'] if r['id'] == 'NOA_APPROVED_DELEGATION')
                output = next(r for r in policy['content_rules'] if r['id'] == 'NOA_RESPONSE_SENSITIVE_DATA_EXPOSURE')
                self.assertEqual(output['evidence'], 'a2a_response_output')
                for field in ('sources', 'destinations'):
                    self.assertEqual(output[field], delegation[field])

    def test_native_verifier_rejects_changed_running_ce_image_and_saves_evidence(self):
        import contextlib
        import importlib
        import tempfile
        from unittest.mock import Mock
        sys.path.insert(0, str(ROOT / 'qualification/mini-kube/noa'))
        native = importlib.import_module('verification.responses')
        reads = 0
        def kubectl(*args, **kwargs):
            nonlocal reads
            if 'get' in args and 'pods' in args:
                reads += 1
                return json.dumps({'items': [{'status': {'containerStatuses': [
                    {'name': 'app', 'imageID': 'sha256:' + ('a' if reads == 1 else 'b') * 64}]}}]})
            return json.dumps({'spec': {'template': {'spec': {'containers': [{'name': 'app', 'image': 'ce:fixed'}]}}}})
        cluster = Mock(kubectl=Mock(side_effect=kubectl),
                       forward=Mock(return_value=contextlib.nullcontext('http://cfn')))
        def qualify(*args, **kwargs):
            args[-1]['passed'] = True
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(native.identity, 'load', return_value=Identity()), \
             patch.object(native, 'qualify', side_effect=qualify):
            with self.assertRaisesRegex(AssertionError, 'CE image changed'):
                native.verify(cluster, Path(directory), 'ioc-noa-demo', Mock())
            evidence = json.loads(next(Path(directory).rglob('evidence.json')).read_text())
            self.assertFalse(evidence['passed'])
            self.assertNotEqual(evidence['ce_image_before'], evidence['ce_image_after'])
