# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native SDK activities retain every consistent caller/receiver observation."""
import copy
from datetime import datetime, timedelta, timezone
import importlib.util
import json
from pathlib import Path
import unittest
from unittest.mock import Mock, patch


ROOT = Path(__file__).resolve().parents[3]
VERIFICATION = ROOT / 'demos/mini-kube/noa/verification'


def module(name):
    spec = importlib.util.spec_from_file_location('native_sdk_' + name, VERIFICATION / (name + '.py'))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def observations():
    records, events = [], []
    for index, expected in enumerate(('ALLOW', 'BLOCK', 'BLOCK'), 1):
        trace, span, event = f'{index:032x}', f'{index:016x}', f'event-{index}'
        for hop in range(2 if expected == 'ALLOW' else 1):
            records.append({'masId': 'canonical-mas', 'sourceAgentId': 'canonical-source',
                'destinationAgentId': 'canonical-mcp', 'auditRecordId': f'record-{index}-{hop}',
                'traceId': trace, 'spanId': span, 'protocol': 'mcp', 'route': '/mcp',
                'itemKind': 'tool_call', 'recordedAt': f'2026-11-03T10:00:0{index}Z',
                'returnedDisposition': 'DISPOSITION_ACTION_' + expected,
                'appliedOutcome': 'APPLIED_OUTCOME_' + ('ALLOWED' if expected == 'ALLOW' else 'BLOCKED'),
                'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_' + ('COMPLETED' if expected == 'ALLOW' else 'NOT_CALLED'),
                'extra': {'ioc.observe.event_id': event, 'ioc.observe.session_id': 'sdk-session',
                          'ioc.item.kind': 'tool_call', 'ioc.transport': 'http'}})
        events.extend([
            {'TraceId': trace, 'SpanId': span, 'EventId': 'tool-' + event, 'ParentEventId': event,
             'EventName': 'tool.started', 'EventTime': f'2026-11-03T10:00:0{index}Z'},
            {'TraceId': trace, 'SpanId': f'{index + 10:016x}', 'EventId': event, 'ParentEventId': '',
             'EventName': 'mcp.message.sent', 'EventTime': f'2026-11-03T10:00:0{index}Z'},
        ])
    return records, events


class NativeSDKActivityTest(unittest.TestCase):
    def check(self, records, events):
        sdk = module('sdk_events')
        result = []
        sdk.check('MCP tool call', sdk.MCP_CASES, ['returned', 'refused: Error', 'refused: Error'],
                  records, result, events=events,
                  expected_identity=('canonical-mas', 'canonical-source', 'canonical-mcp'))
        return result

    def test_two_allowed_hops_and_two_blocked_activities_preserve_all_raw_records(self):
        records, events = observations()
        result = self.check(list(reversed(records)), events)
        self.assertEqual(len(result), 3)
        self.assertEqual([len(row['records']) for row in result], [2, 1, 1])
        self.assertEqual({r['auditRecordId'] for row in result for r in row['records']},
                         {r['auditRecordId'] for r in records})

    def test_conflicts_missing_events_duplicate_ids_and_wrong_scope_never_qualify(self):
        records, events = observations()
        mutations = (
            lambda r, e: r.pop(0),
            lambda r, e: r[1].update(returnedDisposition='DISPOSITION_ACTION_BLOCK'),
            lambda r, e: r[1].update(upstreamInvocation='UPSTREAM_INVOCATION_STATE_NOT_CALLED'),
            lambda r, e: r[1].update(auditRecordId=r[0]['auditRecordId']),
            lambda r, e: r[0].update(masId='different-mas'),
            lambda r, e: r[0].update(sourceAgentId='different-source'),
            lambda r, e: r[0].update(destinationAgentId='different-resource'),
            lambda r, e: r[0]['extra'].update({'ioc.observe.event_id': 'unexplained'}),
            lambda r, e: e.pop(1),
            lambda r, e: e.pop(0),
            lambda r, e: e[0].update(ParentEventId='unrelated'),
        )
        for mutate in mutations:
            with self.subTest(mutation=mutate):
                changed, changed_events = copy.deepcopy(records), copy.deepcopy(events)
                mutate(changed, changed_events)
                with self.assertRaises(AssertionError):
                    self.check(changed, changed_events)

    def test_probe_executes_once_and_keeps_raw_evidence_on_validation_failure(self):
        current = module('verify')
        records, events = observations()
        ids = current._identity.DeploymentIdentity('canonical-mas',
            {'noa-schedule-agent': 'canonical-source', 'noa-mcp': 'canonical-mcp'})
        cluster = Mock()
        cluster.kubectl.return_value = json.dumps({'session': 'sdk-session',
            'outcomes': ['returned', 'refused: Error', 'refused: Error']})
        evidence = []
        current.verify_sdk_events(cluster, ROOT, 'ioc-noa-demo',
            Mock(return_value=(200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY', 'audit_information': record} for record in records], 'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': len(records)}})), 'http://audit', Mock(return_value=events),
            include_llm=False, identities=ids, evidence=evidence)
        self.assertEqual(cluster.kubectl.call_count, 1)
        self.assertTrue(evidence[0]['passed'])
        self.assertEqual(evidence[0]['records'], records)
        self.assertEqual(len(evidence[0]['cases']), 3)
        records[0]['appliedOutcome'] = 'APPLIED_OUTCOME_BLOCKED'
        failed = []
        clock = [0]
        def query_after_deadline(_):
            clock[0] = 100
            return events
        with patch.object(current.time, 'monotonic', side_effect=lambda: clock[0]), self.assertRaises(AssertionError):
            current.verify_sdk_events(cluster, ROOT, 'ioc-noa-demo',
                Mock(return_value=(200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY', 'audit_information': record} for record in records], 'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': len(records)}})), 'http://audit', query_after_deadline,
                include_llm=False, identities=ids, evidence=failed)
        self.assertFalse(failed[0]['passed'])
        self.assertEqual(failed[0]['records'], records)


def bindings(now):
    result = []
    for workload in ('noa-schedule-agent', 'noa-mcp'):
        uid = 'uid-' + workload
        unsupported = ['OpaqueHTTPSProvider:AI_GATEWAY_BASE_URL'] if workload != 'noa-mcp' else []
        result.append({'metadata': {'name': 'binding-' + workload, 'uid': uid, 'generation': 2},
            'spec': {'workloadName': workload, 'masID': 'canonical-mas', 'configurationHash': 'current-cfg'},
            'status': {'observedGeneration': 2, 'desiredGeneration': 'current-cfg',
                'coverage': {'mediated': 2, 'unsupported': unsupported},
                'runtimeGate': {'epoch': 'noa-minikube:' + uid, 'generation': 'current-cfg',
                    'revision': 10, 'revoked': False, 'pods': {'actual-pod-uid': ['10.0.0.2']},
                    'expires_at': (now + timedelta(seconds=30)).isoformat()},
                'conditions': [{'type': kind, 'status': 'True', 'observedGeneration': 2}
                    for kind in ('ProxyReady', 'DeploymentPatched')] + [
                    {'type': 'Qualified', 'status': 'False' if unsupported else 'True',
                     'reason': 'PartialUnsupportedCoverage' if unsupported else 'VerifiedProxyGeneration',
                     'observedGeneration': 2}]}})
    return result


class NativeSDKCoverageTest(unittest.TestCase):
    def setUp(self):
        self.current = module('verify')
        self.ids = self.current._identity.DeploymentIdentity('canonical-mas', {'noa-llm': 'provider-id'})
        self.now = datetime.now(timezone.utc)
        self.expected = {'noa-schedule-agent', 'noa-mcp'}

    def test_current_partial_https_coverage_is_explicit_without_full_qualified_claim(self):
        result = self.current.assert_binding_coverage(bindings(self.now), self.expected, self.ids, now=self.now)
        self.assertEqual(result[0]['unsupported'], ['OpaqueHTTPSProvider:AI_GATEWAY_BASE_URL'])
        self.assertFalse(result[0]['fully_qualified'])
        self.assertTrue(result[1]['fully_qualified'])

    def test_expired_revoked_wrong_uid_cfg_or_extra_unsupported_scope_is_rejected(self):
        mutations = (
            lambda b: b[0]['status']['runtimeGate'].update(revoked=True),
            lambda b: b[0]['status']['runtimeGate'].update(expires_at=(self.now - timedelta(seconds=1)).isoformat()),
            lambda b: b[0]['status']['runtimeGate'].update(epoch='noa-minikube:replaced-uid'),
            lambda b: b[0]['status']['runtimeGate'].update(generation='stale-cfg'),
            lambda b: b[0]['status']['coverage'].update(unsupported=['NoSupportedMediatedConnection']),
            lambda b: b[0]['status']['coverage'].update(unsupported=['OpaqueHTTPSProvider:OPENAI_BASE_URL']),
            lambda b: b[0]['spec'].update(masID='foreign-mas'),
        )
        for mutate in mutations:
            changed = bindings(self.now)
            mutate(changed)
            with self.subTest(mutation=mutate), self.assertRaises(AssertionError):
                self.current.assert_binding_coverage(changed, self.expected, self.ids, now=self.now)

    def test_final_assessment_calls_real_runtime_barrier_before_proxy_and_api_snapshot(self):
        order = []
        cluster = Mock()
        cluster.kubectl.side_effect = lambda *args: order.append('bindings') or json.dumps({'items': bindings(self.now)})
        runtime = lambda: order.append('runtime')
        proxy = lambda value: order.append('proxy')
        actual, coverage = self.current.current_bindings(cluster, 'ioc-noa-demo', self.expected,
                                                        self.ids, proxy, runtime)
        self.assertEqual(order, ['runtime', 'proxy', 'bindings'])
        self.assertEqual(len(actual), 2)
        self.assertFalse(coverage[0]['fully_qualified'])
        with self.assertRaisesRegex(AssertionError, 'runtime'):
            self.current.current_bindings(cluster, 'ioc-noa-demo', self.expected, self.ids, proxy, None)


if __name__ == '__main__':
    unittest.main()
