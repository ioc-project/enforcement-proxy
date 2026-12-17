# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native SDK activities retain every consistent caller/receiver observation."""
import copy
import base64
from datetime import datetime, timedelta, timezone
import importlib.util
import json
from pathlib import Path
import unittest
from unittest.mock import Mock, patch


ROOT = Path(__file__).resolve().parents[3]
VERIFICATION = ROOT / 'qualification/mini-kube/noa/verification'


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

    def model_observations(self):
        source,_=observations()
        records=[copy.deepcopy(source[0]),copy.deepcopy(source[2])]
        events=[]
        for index,record in enumerate(records):
            record.update(protocol='llm',itemKind='l9_message',destinationAgentId='canonical-model')
            record['extra']={'ioc.item.kind':'l9_message','ioc.transport':'http'}
            events.append({'TraceId':record['traceId'],'SpanId':record['spanId'],'EventName':'llm.started',
                           'EventId':'original-model-event-'+str(index),'EventTime':record['recordedAt']})
        return records,events

    def check_model(self,records,events):
        sdk=module('sdk_events');evidence=[]
        sdk.check('model request',sdk.LLM_CASES,['returned','refused: Error'],records,evidence,
                  events=events,expected_identity=('canonical-mas','canonical-source','canonical-model'))
        return evidence

    def test_model_http_contract_uses_exact_native_event_without_audit_event_extra(self):
        records,events=self.model_observations()
        result=self.check_model(records,events)
        self.assertEqual(len(result),2)
        self.assertEqual([r['activity']['event_id'] for r in result],[e['EventId'] for e in events])
        self.assertTrue(all('ioc.observe.event_id' not in r['extra'] for r in records))

    def test_model_missing_ambiguous_wrong_and_reused_native_events_never_qualify(self):
        for mutate in (
            lambda r,e:e.pop(),lambda r,e:e.append(copy.deepcopy(e[0])),
            lambda r,e:e[0].update(TraceId='f'*32),lambda r,e:e[0].update(SpanId='f'*16),
            lambda r,e:e[0].update(EventName='other.event'),lambda r,e:e[0].pop('EventId'),
            lambda r,e:e[1].update(EventId=e[0]['EventId']),lambda r,e:r[0].update(protocol='a2a'),
            lambda r,e:r[0].update(itemKind='tool_call'),lambda r,e:r[0].update(sourceAgentId='other'),
        ):
            records,events=self.model_observations();mutate(records,events)
            with self.subTest(mutation=mutate),self.assertRaises(AssertionError):self.check_model(records,events)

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

    def test_full_campaign_rejects_partial_provider_and_requires_active_grants(self):
        with self.assertRaisesRegex(AssertionError, 'qualified provider'):
            self.current.assert_binding_coverage(bindings(self.now), self.expected, self.ids, now=self.now, require_full=True)
        fully = bindings(self.now)
        for binding in fully:
            binding['status']['coverage']['unsupported'] = []
            binding['status']['phase'] = 'Active'
            next(c for c in binding['status']['conditions'] if c['type']=='Qualified')['status'] = 'True'
        result = self.current.assert_binding_coverage(fully, self.expected, self.ids, now=self.now, require_full=True)
        self.assertTrue(all(item['fully_qualified'] for item in result))
        fully[0]['status']['phase'] = 'Prepared'
        with self.assertRaisesRegex(AssertionError, 'active physical grant'):
            self.current.assert_binding_coverage(fully, self.expected, self.ids, now=self.now, require_full=True)

    def test_operational_only_caller_is_qualified_without_claiming_business_routes(self):
        binding = bindings(self.now)[0]
        binding["spec"]["workloadName"] = "noa"
        binding["status"].update(phase="Active", coverage={"mediated": 0, "unsupported": [], "operationalOnly": True})
        next(c for c in binding["status"]["conditions"] if c["type"] == "Qualified").update(status="True", reason="VerifiedProxyGeneration")
        result = self.current.assert_binding_coverage([binding], {"noa"}, self.ids, now=self.now, require_full=True)
        self.assertEqual(result[0]["mediated"], 0)
        self.assertTrue(result[0]["operational_only"])
        for field, value in (("phase", "Prepared"), ("coverage", {"mediated": 0, "unsupported": []}),
                             ("coverage", {"mediated": 0, "unsupported": ["NoSupportedMediatedConnection"], "operationalOnly": True})):
            bad = json.loads(json.dumps(binding)); bad["status"][field] = value
            with self.subTest(field=field, value=value), self.assertRaises(AssertionError):
                self.current.assert_binding_coverage([bad], {"noa"}, self.ids, now=self.now)
        binding["spec"]["workloadName"] = "noa-mcp"
        with self.assertRaises(AssertionError):
            self.current.assert_binding_coverage([binding], {"noa-mcp"}, self.ids, now=self.now)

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
        with self.assertRaisesRegex(AssertionError, 'qualified provider'):
            self.current.current_bindings(cluster, 'ioc-noa-demo', self.expected,
                                          self.ids, proxy, runtime, require_full=True)
        with self.assertRaisesRegex(AssertionError, 'runtime'):
            self.current.current_bindings(cluster, 'ioc-noa-demo', self.expected, self.ids, proxy, None)


class NativeTrustedCounterTest(unittest.TestCase):
    def test_exact_specialist_receipts_use_only_trusted_fixed_transport(self):
        current=module('verify')
        cluster=Mock()
        roles=('noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent')
        cluster.kubectl.side_effect=[json.dumps({'instance_id':role,'count':index}) for index,role in enumerate(roles)]
        counters=current.execution_counters(cluster,'ioc-noa-demo',roles)
        self.assertEqual(set(counters),{role.removeprefix('noa-') for role in roles})
        self.assertEqual(cluster.kubectl.call_count,3)
        for call,role in zip(cluster.kubectl.call_args_list,roles):
            self.assertEqual(call.args,('-n','ioc-noa-demo','exec','deployment/'+current.names.deployment(role),
                '-c','istio-proxy','--','/usr/bin/curl','--fail','--silent','--show-error','--max-time','5',
                'http://127.0.0.1:8000/execution-count'))
        self.assertEqual(counters['schedule-agent'],{'instance_id':'noa-schedule-agent','count':0})

    def test_receipt_parse_and_transport_failures_propagate(self):
        current=module('verify')
        for response in ('not-json',RuntimeError('trusted read failed')):
            cluster=Mock()
            if isinstance(response,Exception):cluster.kubectl.side_effect=response
            else:cluster.kubectl.return_value=response
            with self.subTest(response=response),self.assertRaises((ValueError,RuntimeError)):
                current.execution_counters(cluster,'ioc-noa-demo',['noa-schedule-agent'])
        cluster=Mock()
        with self.assertRaises(AssertionError):
            current.execution_counters(cluster,'ioc-noa-demo',['foreign-workload'])
        cluster.kubectl.assert_not_called()


class NativeContextOutageTest(unittest.TestCase):
    def exercise(self, *, upstream='UPSTREAM_INVOCATION_STATE_NOT_CALLED', changed_counter=False, request_error=False):
        current = module('verify')
        cluster = Mock()
        cluster.kubectl.side_effect = lambda *args: json.dumps({'spec': {'replicas': 2}}) if 'deployment' in args else json.dumps({'items': []})
        identities = current._identity.DeploymentIdentity('canonical-mas', {'noa-moderator': 'moderator-id', 'noa-llm': 'model-id', 'noa-schedule-agent': 'schedule-id'})
        records = []
        def request(url, body, headers):
            for dependency in ('ioc-analytics-api', 'event-exporter'):
                cluster.kubectl.assert_any_call('-n', 'ioc-noa-demo', 'scale',
                    'deployment/' + current.names.deployment(dependency), '--replicas=0')
            if request_error:
                raise RuntimeError('request failed')
            records.append({'masId': 'canonical-mas', 'sourceAgentId': 'moderator-id', 'destinationAgentId': 'model-id',
                'auditRecordId': 'context-held', 'traceId': 'a'*32, 'spanId': 'b'*16,
                'submittedForm': {'body': base64.b64encode(body).decode()},
                'appliedOutcome': 'APPLIED_OUTCOME_BLOCKED', 'upstreamInvocation': upstream})
            return 503, {}
        before = {'schedule-agent': {'instance_id': 'same-process', 'count': 4}}
        after = copy.deepcopy(before)
        if changed_counter:
            after['schedule-agent']['count'] += 1
        evidence=[]
        try:
            with patch.object(current, 'audit_records', side_effect=lambda *_: records), patch.object(current.time, 'monotonic', side_effect=[0,0,100]):
                current.verify_context_outage(cluster, 'ioc-noa-demo', ['noa-schedule-agent'], request,
                    'http://ui', 'http://audit', Mock(side_effect=[before,after]), identities, evidence)
        finally:
            for dependency in ('ioc-analytics-api', 'event-exporter'):
                cluster.kubectl.assert_any_call('-n', 'ioc-noa-demo', 'scale',
                    'deployment/' + current.names.deployment(dependency), '--replicas=2')
                cluster.wait.assert_any_call(dependency)
            self.assertEqual(cluster.wait.call_count, 2)
        return evidence

    def test_evidence_outage_requires_exact_held_audit_and_no_execution(self):
        evidence=self.exercise()
        self.assertTrue(evidence[0]['passed'])
        self.assertEqual(evidence[0]['audit'][0]['destinationAgentId'], 'model-id')
        for changes in ({'upstream':'UPSTREAM_INVOCATION_STATE_COMPLETED'}, {'changed_counter':True}):
            with self.subTest(changes=changes), self.assertRaises(AssertionError):
                self.exercise(**changes)

    def test_both_sources_are_restored_even_when_the_native_request_fails(self):
        with self.assertRaisesRegex(RuntimeError, 'request failed'):
            self.exercise(request_error=True)


if __name__ == '__main__':
    unittest.main()
