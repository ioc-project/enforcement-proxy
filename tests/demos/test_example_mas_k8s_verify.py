# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Live verifier consumer contracts; fixture evidence stays confined to these tests."""
from copy import deepcopy
import importlib.util
import json
from pathlib import Path
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    'example_mas_k8s_verify_under_test', ROOT / 'qualification/mini-kube/example-mas/scripts/verify.py')
verify = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(verify)


def identities():
    return {'mas_id': 'owned-mas', 'workloads': [
        {'workload_ref': f'kubernetes:{verify.PROJECT}/Deployment:ioc-example-mas-coordinator', 'agent_id': 'owned-coordinator'},
        {'workload_ref': f'kubernetes:{verify.PROJECT}/Deployment:ioc-example-mas-worker', 'agent_id': 'owned-worker'},
        {'workload_ref': f'kubernetes:{verify.PROJECT}/Deployment:ioc-example-mas-mcp', 'mcp_server_id': 'owned-toolbox'}]}


def records(disposition='ALLOW'):
    return [
        {'auditRecordId': 'a2a-record', 'masId': 'owned-mas',
         'sourceAgentId': 'owned-coordinator', 'destinationAgentId': 'owned-worker',
         'returnedDisposition': 'DISPOSITION_ACTION_' + disposition},
        {'auditRecordId': 'mcp-record', 'masId': 'owned-mas',
         'sourceAgentId': 'owned-worker', 'destinationAgentId': 'owned-toolbox',
         'returnedDisposition': 'DISPOSITION_ACTION_ALLOW'}]


def counts(worker=7, mcp=11):
    return {'worker': {'pod_uid': 'stable-pod', 'instance_id': 'worker-instance', 'count': worker},
            'mcp': {'pod_uid': 'stable-pod', 'instance_id': 'mcp-instance', 'count': mcp}}


class ExampleMasVerifyTest(unittest.TestCase):
    def test_envoy_reads_independent_counters_from_the_trusted_proxy(self):
        for role, port in (('worker', 8000), ('mcp', 8001)):
            with self.subTest(role=role):
                cluster = Mock()
                cluster.kubectl.side_effect = [json.dumps({'items': [{
                    'metadata': {'name': 'actual-pod', 'uid': 'physical-uid'},
                    'status': {'conditions': [{'type': 'Ready', 'status': 'True'}]},
                }]}), json.dumps({'instance_id': 'application-instance', 'count': 7})]
                self.assertEqual(verify.counter(role, cluster, 'envoy'), {
                    'pod_uid': 'physical-uid', 'instance_id': 'application-instance', 'count': 7})
                self.assertEqual(cluster.kubectl.call_args.args, (
                    '-n', verify.PROJECT, 'exec', 'actual-pod', '-c', 'istio-proxy', '--',
                    '/usr/bin/curl', '--fail', '--silent', '--show-error', '--max-time', '5',
                    f'http://127.0.0.1:{port}/execution-count'))

    def test_retired_adapter_counter_rejects_before_cluster_access(self):
        cluster = Mock()
        with self.assertRaisesRegex(ValueError, 'adapter must be'):
            verify.counter('worker', cluster, 'shadi')
        cluster.kubectl.assert_not_called()

    def test_allow_requires_both_cfn_edges_and_independent_execution_deltas(self):
        verify.assert_case('allow', 200, records(), counts(), counts(worker=8, mcp=12), identities())

    def test_response_block_requires_both_linked_observations_and_one_execution(self):
        evidence = []
        for proxy in ('source', 'destination'):
            parent = dict(records()[0], auditRecordId=proxy, direction='DIRECTION_REQUEST',
                          traceId='trace', spanId=proxy)
            response = dict(parent, auditRecordId=proxy + '-response', direction='DIRECTION_RESPONSE',
                            returnedDisposition='DISPOSITION_ACTION_BLOCK', appliedOutcome='APPLIED_OUTCOME_BLOCKED',
                            upstreamInvocation='UPSTREAM_INVOCATION_STATE_NOT_CALLED',
                            boundaryEvidence={'request_audit_record_id': proxy, 'request_upstream_invocation': 'completed'})
            evidence.extend([parent, response])
        def verify_block(rows, after):
            verify.assert_case('response-block', 403, rows, counts(), after, identities(), check_responses=True)

        verify_block(evidence, counts(worker=8, mcp=12))
        with self.assertRaises(AssertionError):
            verify_block(evidence[:-1], counts(worker=8, mcp=12))
        with self.assertRaises(AssertionError):
            verify_block(evidence, counts(worker=9, mcp=12))
        evidence[-1]['spanId'] = 'unrelated'
        with self.assertRaises(AssertionError):
            verify_block(evidence, counts(worker=8, mcp=12))

    def test_block_requires_cfn_denial_and_zero_destination_effects(self):
        verify.assert_case('block', 403, records('BLOCK')[:1], counts(), counts(), identities())

    def test_http_refusal_without_cfn_block_is_rejected(self):
        for evidence in ([], records(), records('ALLOW')[:1]):
            with self.subTest(evidence=evidence), self.assertRaises(AssertionError):
                verify.assert_case('block', 403, evidence, counts(), counts(), identities())

    def test_transport_failures_never_count_as_policy_denial(self):
        for status in (500, 502, 503, 504):
            with self.subTest(status=status), self.assertRaises(AssertionError):
                verify.assert_case('block', status, records('BLOCK')[:1], counts(), counts(), identities())

    def test_allow_rejects_failed_http_workflow_even_with_cfn_allow(self):
        for status in (403, 500, 503):
            with self.subTest(status=status), self.assertRaises(AssertionError):
                verify.assert_case('allow', status, records(), counts(), counts(worker=8, mcp=12), identities())

    def test_foreign_or_missing_mas_evidence_is_rejected(self):
        for action, status, after in (('allow', 200, counts(worker=8, mcp=12)),
                                      ('block', 403, counts())):
            for mas in ('another-mas', None):
                evidence = records('ALLOW' if action == 'allow' else 'BLOCK')
                evidence[0]['masId'] = mas
                with self.subTest(action=action, mas=mas), self.assertRaises(AssertionError):
                    verify.assert_case(action, status, evidence, counts(), after, identities())

    def test_allow_rejects_either_missing_governed_edge(self):
        for evidence in (records()[:1], records()[1:]):
            with self.subTest(evidence=evidence), self.assertRaises(AssertionError):
                verify.assert_case('allow', 200, evidence, counts(), counts(worker=8, mcp=12), identities())

    def test_allow_requires_allow_disposition_on_each_exact_edge(self):
        for index in (0, 1):
            evidence = records()
            evidence[index]['returnedDisposition'] = 'DISPOSITION_ACTION_BLOCK'
            with self.subTest(edge=index), self.assertRaises(AssertionError):
                verify.assert_case('allow', 200, evidence, counts(), counts(worker=8, mcp=12), identities())

    def test_changed_application_instance_invalidates_evidence(self):
        for action, status in (('allow', 200), ('block', 403)):
            for role in ('worker', 'mcp'):
                after = counts(worker=8, mcp=12) if action == 'allow' else counts()
                after[role]['instance_id'] = 'replacement-instance'
                with self.subTest(action=action, role=role), self.assertRaises(AssertionError):
                    verify.assert_case(action, status, records('ALLOW' if action == 'allow' else 'BLOCK'),
                                       counts(), after, identities())

    def test_any_destination_effect_on_block_is_rejected(self):
        for after in (counts(worker=8), counts(mcp=12), counts(worker=8, mcp=12)):
            with self.subTest(after=after), self.assertRaises(AssertionError):
                verify.assert_case('block', 403, records('BLOCK')[:1], counts(), after, identities())

    def test_missing_execution_effect_on_allow_is_rejected(self):
        for after in (counts(), counts(worker=8), counts(mcp=12)):
            with self.subTest(after=after), self.assertRaises(AssertionError):
                verify.assert_case('allow', 200, records(), counts(), after, identities())

    def test_duplicate_cfn_record_cannot_supply_independent_evidence(self):
        evidence = records()
        evidence.append(deepcopy(evidence[0]))
        with self.assertRaises(AssertionError):
            verify.assert_case('allow', 200, evidence, counts(), counts(worker=8, mcp=12), identities())

    def test_unsupported_adapter_refuses_before_any_cluster_or_http_operation(self):
        cluster = Mock()
        with self.assertRaises(ValueError):
            verify.run(cluster, {'DEMO_ADAPTER': 'unsupported'}, identities())
        cluster.forward.assert_not_called()
