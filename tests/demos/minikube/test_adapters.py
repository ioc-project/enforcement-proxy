# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Envoy topology, gateway and evidence contracts."""
import importlib.util
import functools
import base64
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
import yaml
from datetime import datetime, timedelta, timezone


ROOT = Path(__file__).resolve().parents[3]
RUNTIME = ROOT / 'qualification/mini-kube/noa/runtime'


def driver():
    spec = importlib.util.spec_from_file_location('noa_envoy', RUNTIME / 'protected.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def verification():
    spec = importlib.util.spec_from_file_location('noa_gateway_verification', RUNTIME.parent / 'verification/verify.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    identities = fixture_identities(module)
    for name in ('assert_case', 'assert_native_events', 'outage_session', 'verify_sdk_events'):
        setattr(module, name, functools.partial(getattr(module, name), identities=identities))
    return module


def fixture_identities(module):
    roles = ('noa-caller','noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent','noa-mcp','noa-llm')
    return module._identity.DeploymentIdentity('fixture-mas', {role: role for role in roles})


class EnvoyParityTest(unittest.TestCase):
    def outage_record(self):
        marker = 'noa-outage-' + 'a' * 32
        return marker, {'masId': 'fixture-mas', 'auditRecordId': 'record-1', 'sourceAgentId': 'noa-moderator',
                        'destinationAgentId': 'noa-llm', 'traceId': 'b' * 32, 'spanId': 'c' * 16,
                        'submittedForm': {'body': base64.b64encode(('question ' + marker).encode()).decode()},
                        'appliedOutcome': 'APPLIED_OUTCOME_DEGRADED',
                        'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED',
                        'degradationReason': 'posture=fail_closed trigger=cf_unreachable'}

    def test_outage_session_is_read_from_native_spans_not_inferred_from_trace_id(self):
        marker, record = self.outage_record()
        result = verification().outage_session([record], marker,
                    lambda sql: [{'SpanId': 'c' * 16, 'Session': 'native-session'}])
        self.assertEqual(result, {'session_id': 'native-session', 'audit_record_ids': ['record-1']})

    def test_outage_recovery_requires_marker_degradation_and_exact_native_span(self):
        marker, record = self.outage_record()
        module = verification()
        self.assertIsNone(module.outage_session([record], 'noa-outage-' + 'd' * 32, lambda sql: []))
        with self.assertRaises(AssertionError):
            module.outage_session([dict(record, appliedOutcome='APPLIED_OUTCOME_ALLOWED')], marker, lambda sql: [])
        self.assertIsNone(module.outage_session([record], marker,
                         lambda sql: [{'SpanId': 'd' * 16, 'Session': 'native-session'}]))
        with self.assertRaises(AssertionError):
            module.outage_session([record], marker, lambda sql: [
                {'SpanId': 'c' * 16, 'Session': 'first-session'}, {'SpanId': 'd' * 16, 'Session': 'other-session'}])

    def case_data(self):
        roles = set(driver().CALLERS) - {'noa'}
        destinations = sorted(roles) + ['noa-mcp', 'noa-llm']
        records = [{'masId':'fixture-mas','sourceAgentId':'noa-moderator', 'destinationAgentId': name, 'protocol':'mcp' if name=='noa-mcp' else ('llm' if name=='noa-llm' else 'a2a'), 'appliedOutcome': 'APPLIED_OUTCOME_ALLOWED',
                    'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_COMPLETED', 'traceId': 'a' * 32,
                    'spanId': str(i) * 16, 'extra': {'ioc.item.kind': 'tool_call' if name == 'noa-mcp' else 'l9_message'}}
                   for i, name in enumerate(destinations, 1)]
        spans = [{'TraceId': r['traceId'], 'SpanId': r['spanId'], 'StatusCode': 'Ok',
                  'SpanName': r['destinationAgentId'].removeprefix('noa-').replace('-', '_') + '.agent'} for r in records]
        return roles, records, spans

    def test_verification_requires_gateway_decisions_in_addition_to_specialists(self):
        roles, records, spans = self.case_data()
        module = verification()
        module.assert_case('allow', records, spans, roles, require_gateway=True)
        for missing in ('noa-mcp', 'noa-llm'):
            with self.subTest(missing=missing), self.assertRaises(AssertionError):
                module.assert_case('allow', [r for r in records if r['destinationAgentId'] != missing], spans, roles, require_gateway=True)
        with self.assertRaises(AssertionError):
            module.assert_case('allow', records, spans[:-1], roles, require_gateway=True)

    def test_response_allow_links_delivery_to_the_completed_request(self):
        roles, records, spans = self.case_data()
        parent = records[0]
        parent.update(direction='DIRECTION_REQUEST', auditRecordId='request')
        delivery = dict(parent, direction='DIRECTION_RESPONSE', auditRecordId='response',
                        upstreamInvocation='UPSTREAM_INVOCATION_STATE_ATTEMPTED',
                        boundaryEvidence={'request_audit_record_id': 'request', 'request_upstream_invocation': 'completed'})
        module = verification()
        module.assert_case('allow', [*records, delivery], spans, roles)
        delivery['boundaryEvidence']['request_audit_record_id'] = 'unrelated'
        with self.assertRaises(AssertionError):
            module.assert_case('allow', [*records, delivery], spans, roles)

    def test_published_specialist_display_names_keep_completion_requirements(self):
        roles, records, spans = self.case_data()
        for span in spans:
            if span['SpanName'].endswith('_agent.agent'):
                span['SpanName'] = span['SpanName'].removesuffix('_agent.agent').title() + ' Agent.agent'
        module = verification()
        module.assert_case('allow', records, spans, roles, require_gateway=True)
        for name in ('Schedule Agent.agent', 'Itinerary Agent.agent', 'Concierge Agent.agent'):
            with self.subTest(name=name), self.assertRaises(AssertionError):
                module.assert_case('allow', records, [dict(s, StatusCode='Error') if s['SpanName'] == name else s
                                                    for s in spans], roles, require_gateway=True)

    def test_published_concierge_execution_is_rejected_even_with_unchanged_receipts(self):
        roles, records, _ = self.case_data()
        blocked = {**next(r for r in records if r['destinationAgentId'] == 'noa-concierge-agent'),
                   'appliedOutcome': 'APPLIED_OUTCOME_BLOCKED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED'}
        snapshot = {role.removeprefix('noa-'): {'instance_id': 'fixture', 'count': 1} for role in roles}
        with self.assertRaisesRegex(AssertionError, 'reached a protected specialist'):
            verification().assert_case('block', [blocked], [{'SpanName': 'Concierge Agent.agent'}], roles,
                                       before=snapshot, after=snapshot)

    def test_block_permits_allowed_model_calls_and_outage_can_stop_at_model(self):
        roles, records, _ = self.case_data()
        llm = records[-1]
        blocked = {**next(r for r in records if r['destinationAgentId'] == 'noa-concierge-agent'),
                   'appliedOutcome': 'APPLIED_OUTCOME_BLOCKED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED'}
        module = verification()
        snapshot = {role.removeprefix('noa-'): {'instance_id': 'fixture', 'count': 1} for role in roles}
        module.assert_case('block', [llm, blocked], [], roles, require_gateway=True, before=snapshot, after=snapshot)
        with self.assertRaises(AssertionError):
            module.assert_case('block', [llm, blocked], [], roles, require_gateway=True)
        with self.assertRaises(AssertionError):
            module.assert_case('block', [llm, blocked], [{'SpanName': 'concierge_agent.agent'}], roles, require_gateway=True, before=snapshot, after=snapshot)
        module.assert_case('outage', [{**llm, 'returnedDisposition': 'DISPOSITION_ACTION_UNSPECIFIED', 'appliedOutcome': 'APPLIED_OUTCOME_DEGRADED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED', 'degradationReason': 'posture=fail_closed trigger=cf_unreachable'}], [], roles, require_gateway=True, before=snapshot, after=snapshot, http_status=503)

    def test_cf_outage_can_return_http_200_only_with_real_failure_and_no_execution(self):
        roles, records, _ = self.case_data()
        snapshot = {role.removeprefix('noa-'): {'instance_id': 'fixture', 'count': 1} for role in roles}
        failed = {**records[0], 'appliedOutcome': 'APPLIED_OUTCOME_DEGRADED',
                  'returnedDisposition': 'DISPOSITION_ACTION_UNSPECIFIED',
                  'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED',
                  'degradationReason': 'posture=fail_closed trigger=cf_unreachable'}
        module = verification()
        module.assert_case('outage', [failed], [], roles, before=snapshot, after=snapshot, http_status=200)
        for bad in (dict(failed, degradationReason='local_validation'),
                    dict(failed, upstreamInvocation='UPSTREAM_INVOCATION_STATE_COMPLETED'),
                    records[0]):
            with self.subTest(record=bad), self.assertRaises(AssertionError):
                module.assert_case('outage', [bad], [], roles, before=snapshot, after=snapshot, http_status=200)
        changed = {role: dict(receipt, count=receipt['count'] + 1) for role, receipt in snapshot.items()}
        with self.assertRaises(AssertionError):
            module.assert_case('outage', [failed], [], roles, before=snapshot, after=changed, http_status=200)
        with self.assertRaises(AssertionError):
            module.assert_case('outage', [], [], roles, before=snapshot, after=snapshot, http_status=200)

    def test_identity_only_caller_keeps_zero_coverage_and_fresh_physical_grant(self):
        module = verification()
        now = datetime.now(timezone.utc)
        binding = {'metadata': {'uid': 'caller-binding', 'generation': 2},
            'spec': {'workloadName': 'noa', 'masID': 'fixture-mas', 'configurationHash': 'current'},
            'status': {'observedGeneration': 2, 'desiredGeneration': 'current', 'phase': 'Prepared',
                'coverage': {'mediated': 0, 'unsupported': ['NoSupportedMediatedConnection']},
                'conditions': [{'type': kind, 'status': status, 'reason': 'PartialUnsupportedCoverage', 'observedGeneration': 2}
                    for kind, status in [('ProxyReady', 'True'), ('DeploymentPatched', 'True'), ('Qualified', 'False')]],
                'runtimeGate': {'generation': 'current', 'epoch': 'noa-minikube:caller-binding', 'revision': 1,
                    'revoked': False, 'expires_at': (now + timedelta(seconds=30)).isoformat(),
                    'pods': {'actual-pod-uid': ['10.0.0.2']}}}}
        identities = fixture_identities(module)
        result = module.assert_binding_coverage([binding], ['noa'], identities, now=now)
        self.assertEqual(result[0]['mediated'], 0)
        self.assertFalse(result[0]['fully_qualified'])
        for field, value in [('phase', 'Active'), ('runtimeGate', {**binding['status']['runtimeGate'], 'revoked': True}),
                             ('coverage', {'mediated': 0, 'unsupported': []})]:
            bad = json.loads(json.dumps(binding)); bad['status'][field] = value
            with self.subTest(field=field), self.assertRaises(AssertionError):
                module.assert_binding_coverage([bad], ['noa'], identities, now=now)

    def test_native_pre_call_events_must_match_exact_audit_references(self):
        _, records, _ = self.case_data()
        gateway = records[-2:]
        events = [{'TraceId': r['traceId'], 'SpanId': r['spanId'], 'EventName': event}
                  for r, event in zip(gateway, ('tool.started', 'llm.started'))]
        verification().assert_native_events(gateway, events)
        with self.assertRaises(AssertionError):
            verification().assert_native_events(gateway, events[:-1])
        with self.assertRaises(AssertionError):
            verification().assert_native_events(gateway, [{**e, 'SpanId': 'f' * 16} for e in events])

    def test_controlled_sdk_cases_use_kubernetes_native_application_clients(self):
        class Cluster:
            calls = []
            records = []

            def kubectl(self, *args, data):
                self.calls.append((args, data))
                kind = 'noa-mcp' if 'McpToolProvider' in data else 'noa-llm'
                values = json.loads(args[-1])
                self.records = [{'masId':'fixture-mas','protocol':'mcp' if kind=='noa-mcp' else 'llm', 'sourceAgentId': 'noa-schedule-agent', 'destinationAgentId': kind,
                                 'auditRecordId': f'{kind}-{i}-{hop}',
                                 'traceId': 'a' * 32, 'spanId': str(i) * 16, 'recordedAt': '2099-01-01T00:00:0' + str(i) + 'Z',
                                 'returnedDisposition': 'DISPOSITION_ACTION_' + ('ALLOW' if i == 1 else 'BLOCK'),
                                 'appliedOutcome': 'APPLIED_OUTCOME_' + ('ALLOWED' if i == 1 else 'BLOCKED'),
                                 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_' + ('COMPLETED' if i == 1 else 'NOT_CALLED'),
                                 'itemKind': 'tool_call' if kind=='noa-mcp' else 'l9_message',
                                 'extra': {'ioc.item.kind': 'tool_call' if kind=='noa-mcp' else 'l9_message', 'ioc.observe.session_id': 'sdk-session',
                                           'ioc.observe.event_id': f'event-{kind}-{i}'}}
                                for i in range(1, len(values) + 1)
                                for hop in range(2 if kind == 'noa-mcp' and i == 1 else 1)]
                return json.dumps({'session': 'sdk-session', 'outcomes': ['returned'] + ['refused: Error'] * (len(values) - 1)})

        cluster = Cluster()

        def query(sql):
            self.assertIn('default.otel_logs', sql)
            events = []
            for r in {r['spanId']: r for r in cluster.records}.values():
                mcp = r['destinationAgentId'] == 'noa-mcp'
                event = r['extra']['ioc.observe.event_id']
                events.append({'TraceId': r['traceId'], 'SpanId': r['spanId'],
                     'EventId': 'tool-' + event if mcp else event, 'ParentEventId': event if mcp else '',
                     'EventTime': r['recordedAt'], 'EventName': 'tool.started' if mcp else 'llm.started'})
                if mcp:
                    events.append({'TraceId': r['traceId'], 'SpanId': 'f' * 16,
                        'EventId': event, 'ParentEventId': '', 'EventTime': r['recordedAt'], 'EventName': 'mcp.message.sent'})
            return events

        with patch('builtins.print'):
            evidence = verification().verify_sdk_events(cluster, ROOT, 'ioc-noa-demo',
                         lambda url: (200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY', 'audit_information': record} for record in cluster.records], 'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': len(cluster.records)}}), 'http://audit', query)
        self.assertEqual(len(evidence), 2)
        self.assertEqual(sum(len(probe['cases']) for probe in evidence), 5)
        self.assertEqual(len(evidence[0]['records']), 4)
        self.assertEqual(len(cluster.calls), 2)
        for args, script in cluster.calls:
            self.assertEqual(args[:7], ('-n', 'ioc-noa-demo', 'exec', '-i', 'deployment/ioc-noa-schedule-agent', '-c', 'app'))
            self.assertIn('initialize_observe', script)
            self.assertIn('session_start()', script)












if __name__ == "__main__":
    unittest.main()
