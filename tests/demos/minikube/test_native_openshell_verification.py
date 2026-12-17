# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Native OpenShell qualification rejects stale grants and retains restoration evidence."""
import contextlib
import copy
from datetime import datetime, timedelta, timezone
import importlib.util
import json
from pathlib import Path
import tempfile
import types
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[3]
SOURCE = ROOT / 'qualification/mini-kube/noa/verification/openshell.py'


def verifier():
    spec = importlib.util.spec_from_file_location('native_openshell_qualification', SOURCE)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def audit_cluster(broker_replicas=1):
    deployments = {
        'ioc-rabbitmq': broker_replicas,
        'ioc-clickhouse': 1,
        'ioc-otel-collector': 1,
        'ioc-cfn-svc': 1,
    }
    cluster = Mock(context='ioc-noa-isolated')
    cluster.kubectl.return_value = json.dumps({'items': [
        {'metadata': {'name': name}, 'spec': {'replicas': replicas}}
        for name, replicas in deployments.items()
    ]})
    return cluster


def source_binding():
    source = {'metadata': {'name': 'noa-identities', 'uid': 'current-source'},
              'data': {'adapter': 'openshell', 'namespace': 'ioc-noa-demo'}}
    binding = {'metadata': {'name': 'generated-binding', 'uid': 'binding-uid', 'generation': 3,
                'annotations': {'ioc.cisco.com/identity-source': 'noa-identities',
                                'ioc.cisco.com/openshell-source': 'true'}},
               'spec': {'masUID': 'current-source', 'deploymentUID': 'current-source',
                        'masID': 'canonical-mas', 'configurationHash': 'current-generation'},
               'status': {'phase': 'Active', 'observedGeneration': 3,
                          'desiredGeneration': 'current-generation',
                          'runtimeGate': {'revoked': False, 'epoch': 'epoch',
                              'generation': 'current-generation', 'revision': 2,
                              'expires_at': (datetime.now(timezone.utc) + timedelta(seconds=25)).isoformat()}}}
    activation = {'binding_uid': 'binding-uid', 'epoch': 'epoch', 'generation': 'current-generation'}
    return source, binding, activation


def boundary(role):
    return {'metadata': {'uid': role + '-uid', 'name': role + '-pod',
                'labels': {'openshell.ai/boundary-pair': 'sandbox-uuid', 'openshell.ai/boundary-role': role}},
            'spec': {'automountServiceAccountToken': False,
                'securityContext': {'supplementalGroupsPolicy': 'Strict'} if role == 'workload' else {},
                'containers': [{'name': role, 'securityContext': {'runAsNonRoot': True,
                    'allowPrivilegeEscalation': False, 'capabilities': {'drop': ['ALL']}}}]},
            'status': {'containerStatuses': [{'name': role, 'ready': True, 'restartCount': 0,
                'containerID': 'containerd://' + 'a' * 64, 'imageID': 'sha256:image'}]}}


def business_identity(current):
    identity = current.canonical_identity = types.SimpleNamespace(mas_id='canonical-mas')
    identity.aliases = {'noa-' + role: 'canonical-' + role for role in (*current.checks.AGENTS, 'mcp', 'llm')}
    identity.route = lambda source, destination: (identity.aliases[source], identity.aliases[destination])
    return identity


def call_records(identity, index, allowed):
    trace, span = f'{index:032x}', f'{index:016x}'
    context = {'evaluationId': 'evaluation-' + str(index), 'requestId': 'request-' + str(index),
        'gatewayId': 'gateway', 'sandboxId': 'schedule-native-uuid', 'method': 'POST',
        'scheme': 'http', 'host': 'noa-mcp', 'port': 8001, 'path': '/mcp/'}
    base = {'masId': identity.mas_id, 'sourceAgentId': identity.aliases['noa-schedule-agent'],
        'destinationAgentId': identity.aliases['noa-mcp'], 'protocol': 'mcp', 'traceId': trace, 'spanId': span,
        'extra': {'ioc.adapter': 'openshell_middleware'}}
    auth = {**base, 'auditRecordId': 'authorization-' + str(index),
        'returnedDisposition': 'DISPOSITION_ACTION_' + ('ALLOW' if allowed else 'BLOCK'),
        'middlewareAuthorization': {'context': context}}
    rows = [auth]
    if allowed:
        rows.append({**base, 'auditRecordId': 'response-' + str(index), 'middlewareResponseObservation': {
            'authorizationRecordId': auth['auditRecordId'], 'context': context,
            'statusCode': 200, 'terminal': 'MIDDLEWARE_SESSION_END_REASON_NORMAL'}})
    return rows, [{'TraceId': trace, 'SpanId': span}]


class NativeOpenShellVerification(unittest.TestCase):
    def test_binding_is_selected_by_current_source_uid_and_provenance(self):
        current = verifier()
        source, binding, _ = source_binding()
        unrelated = copy.deepcopy(binding)
        unrelated['metadata']['annotations']['ioc.cisco.com/identity-source'] = 'other'
        self.assertEqual(current.select_binding(source, [unrelated, binding], 'canonical-mas'), binding)
        for mutate in (
            lambda b: b['spec'].update(masUID='old-source'),
            lambda b: b['spec'].update(deploymentUID='old-source'),
            lambda b: b['spec'].update(masID='other-mas'),
            lambda b: b['metadata']['annotations'].update({'ioc.cisco.com/openshell-source': 'false'}),
        ):
            bad = copy.deepcopy(binding)
            mutate(bad)
            with self.assertRaises(AssertionError):
                current.select_binding(source, [bad], 'canonical-mas')

    def test_grant_requires_current_uid_epoch_generation_and_freshness(self):
        current = verifier()
        _, binding, activation = source_binding()
        self.assertEqual(current.check_lease(binding, activation, 12)['revision'], 2)
        for mutate in (
            lambda b: b['metadata'].update(uid='replaced-binding'),
            lambda b: b['status']['runtimeGate'].update(epoch='old-epoch'),
            lambda b: b['status']['runtimeGate'].update(revoked=True),
            lambda b: b['status']['runtimeGate'].update(expires_at=(datetime.now(timezone.utc) + timedelta(seconds=3)).isoformat()),
            lambda b: b['status'].update(observedGeneration=2),
        ):
            changed = copy.deepcopy(binding)
            mutate(changed)
            with self.assertRaises(AssertionError):
                current.check_lease(changed, activation, 12)

    def test_strict_groups_are_required_on_workload_but_supervisor_has_own_guards(self):
        current = verifier()
        pods = [boundary('workload'), boundary('supervisor')]
        observed = current.physical_boundaries(pods, 'sandbox-uuid')
        self.assertEqual({item['role'] for item in observed}, {'workload', 'supervisor'})
        for role, mutation in (
            (0, lambda p: p['spec']['securityContext'].clear()),
            (1, lambda p: p['spec'].update(automountServiceAccountToken=True)),
            (1, lambda p: p['spec'].update(volumes=[{'name': 'host', 'hostPath': {'path': '/'}}])),
            (0, lambda p: p['status']['containerStatuses'][0].update(restartCount=1)),
            (1, lambda p: p['spec']['containers'][0]['securityContext'].update(allowPrivilegeEscalation=True)),
        ):
            changed = copy.deepcopy(pods)
            mutation(changed[role])
            with self.assertRaises(AssertionError):
                current.physical_boundaries(changed, 'sandbox-uuid')

    def test_physical_grant_matches_current_middleware_uid_and_every_owner_slot(self):
        current = verifier()
        pod = {'metadata': {'uid': 'current-middleware', 'annotations': {
                    'ioc.cisco.com/configuration-hash': 'current-generation'},
                    'labels': {'ioc.cisco.com/binding': 'generated-binding', 'ioc.cisco.com/openshell-role': 'middleware'}},
               'status': {'conditions': [{'type': 'Ready', 'status': 'True'}]}}
        _, binding, _ = source_binding()
        binding['status']['runtimeGate']['pods'] = {'current-middleware': ['owned-deployment-0']}
        current.check_physical_grant(binding, [pod], {'owned-deployment-0'})
        unavailable = copy.deepcopy(pod)
        unavailable['status']['conditions'][0]['status'] = 'False'
        current.check_physical_grant(binding, [unavailable], {'owned-deployment-0'}, require_ready=False)
        for mutate in (
            lambda b, p: b['status']['runtimeGate'].update(pods={'old-pod': ['owned-deployment-0']}),
            lambda b, p: b['status']['runtimeGate'].update(pods={'current-middleware': ['different-deployment-0']}),
            lambda b, p: p['metadata']['annotations'].update({'ioc.cisco.com/configuration-hash': 'old-generation'}),
            lambda b, p: p['status']['conditions'][0].update(status='False'),
        ):
            changed, physical = copy.deepcopy(binding), copy.deepcopy(pod)
            mutate(changed, physical)
            with self.assertRaises(AssertionError):
                current.check_physical_grant(changed, [physical], {'owned-deployment-0'})

    def test_fault_restores_every_held_task_when_target_pause_or_probe_fails(self):
        current = verifier()
        controller, target = {'container_id': 'controller'}, {'container_id': 'target'}
        for failed_operation in ('target-pause', 'probe'):
            actions = []
            def action(item, operation):
                actions.append((item['container_id'], operation))
                if failed_operation == 'target-pause' and item is target and operation == 'pause':
                    raise RuntimeError('pause verification failed')
                return {'state': 'PAUSED' if operation == 'pause' else 'RUNNING'}
            with tempfile.TemporaryDirectory() as directory:
                path = Path(directory) / 'restoration.json'
                with self.assertRaises(RuntimeError):
                    with current.held_tasks([controller, target], action, path, 'ioc-noa-isolated'):
                        raise RuntimeError('probe failed')
                self.assertEqual(actions[-2:], [('target', 'resume'), ('controller', 'resume')])
                self.assertEqual(json.loads(path.read_text())['resume'], [])

    def test_failed_restore_is_retained_and_other_tasks_are_resumed(self):
        current = verifier()
        tasks = [{'container_id': 'controller'}, {'container_id': 'target'}]
        actions = []
        def action(item, operation):
            actions.append((item['container_id'], operation))
            if item is tasks[1] and operation == 'resume':
                raise RuntimeError('target resume failed')
            return {'state': 'PAUSED' if operation == 'pause' else 'RUNNING'}
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'restoration.json'
            with self.assertRaisesRegex(AssertionError, 'restoration'):
                with current.held_tasks(tasks, action, path, 'ioc-noa-isolated'):
                    pass
            artifact = json.loads(path.read_text())
            self.assertEqual(artifact['resume'], [tasks[1]])
            self.assertIn(('controller', 'resume'), actions)

    def test_public_verifier_saves_failed_evidence_even_when_constructor_fails(self):
        current = verifier()
        env = {'NOA_OPENSHELL_ALLOW_OUTAGE_TESTS': 'true', 'NOA_OPENSHELL_LLM_RECEIPT_URL': 'http://actual-receiver'}
        with tempfile.TemporaryDirectory() as directory, patch.object(current, 'Runtime', side_effect=RuntimeError('native source missing')):
            with self.assertRaisesRegex(RuntimeError, 'native source missing'):
                current.verify(audit_cluster(), Path(directory), 'ioc-noa-demo', Mock(), env)
            artifact = json.loads(next(Path(directory).rglob('evidence.json')).read_text())
            self.assertFalse(artifact['passed'])
            self.assertIn('native source missing', artifact['error'])

    def test_full_qualification_requires_opt_in_and_actual_provider_receipt(self):
        current = verifier()
        for env, reason in (({}, 'OUTAGE'), ({'NOA_OPENSHELL_ALLOW_OUTAGE_TESTS': 'true'}, 'RECEIPT')):
            with tempfile.TemporaryDirectory() as directory, patch.object(current, 'Runtime') as runtime:
                with self.assertRaisesRegex(AssertionError, reason):
                    current.verify(types.SimpleNamespace(context='ioc-noa-isolated'), Path(directory), 'ioc-noa-demo', Mock(), env)
                runtime.assert_not_called()
                self.assertFalse(json.loads(next(Path(directory).rglob('evidence.json')).read_text())['passed'])


class NativeOpenShellBusinessEvidence(unittest.TestCase):
    def test_cfn_outage_pauses_only_cfn_and_preserves_controller_lease_renewal(self):
        current = verifier()
        runtime = Mock(namespace='ioc-noa-demo')
        runtime.cluster.context = 'ioc-noa-isolated'
        runtime.dedicated_controller.return_value = {'container_id': 'controller'}
        target = {'container_id': 'cfn'}
        runtime.task_for.return_value = target
        runtime.counters.return_value = {role: {'instance_id': role, 'count': 0}
                                         for role in current.checks.PROTECTED}
        runtime.active_lease.return_value = {'revision': 2}
        evidence = Mock()
        evidence.model_receipt.return_value = {'llm': {'instance_id': 'model', 'count': 0}}
        evidence.for_session.return_value = ([], [], {})
        trigger = lambda: {'outcome': 'refused: HTTPError', 'session_id': 'native-session'}
        with tempfile.TemporaryDirectory() as directory, patch.object(
                current, 'prepared_model_probe', return_value=contextlib.nullcontext(trigger)):
            current.dependency_outage(runtime, evidence, 'CFN', Path(directory))
        runtime.task_for.assert_called_once_with('ioc-cfn-svc', 'ioc-noa-demo')
        self.assertEqual([call.args for call in runtime.task_action.call_args_list],
                         [(target, 'pause'), (target, 'resume')])

    def test_mcp_verifier_stops_before_sending_traffic_when_broker_is_scaled_down(self):
        current = verifier()
        cluster = audit_cluster(broker_replicas=0)
        with tempfile.TemporaryDirectory() as directory, patch.object(
                current, 'Runtime', side_effect=AssertionError('native runtime started before audit check')) as runtime:
            with self.assertRaisesRegex(AssertionError, 'rabbitmq.*no replicas'):
                current.verify_mcp(cluster, Path(directory), 'ioc-noa-demo', Mock(), {})
            runtime.assert_not_called()
            result = json.loads(next(Path(directory).rglob('evidence.json')).read_text())
            self.assertFalse(result['passed'])
            self.assertEqual(result['cases'], [])

    def test_allowed_observation_requires_real_span_and_exact_linked_response(self):
        current = verifier()
        identity = business_identity(current)
        records, spans = call_records(identity, 1, True)
        self.assertTrue(current.checks.validate_call(records, spans, 'noa-schedule-agent', 'noa-mcp', 'mcp', identity=identity))
        for mutation in (
            lambda rows, activity: activity.clear(),
            lambda rows, activity: rows.pop(),
            lambda rows, activity: rows[1]['middlewareResponseObservation'].update(authorizationRecordId='another-session'),
            lambda rows, activity: rows[1].update(destinationAgentId='different-receiver'),
            lambda rows, activity: rows[1]['middlewareResponseObservation'].update(bodyObserved=True, streamComplete=False),
        ):
            rows, activity = copy.deepcopy(records), copy.deepcopy(spans)
            mutation(rows, activity)
            with self.assertRaises(AssertionError):
                current.checks.validate_call(rows, activity, 'noa-schedule-agent', 'noa-mcp', 'mcp', identity=identity)

    def test_content_block_requires_zero_receiver_effect_and_cf_failure_is_distinct(self):
        current = verifier()
        identity = business_identity(current)
        records, spans = call_records(identity, 2, False)
        before = {'mcp': {'instance_id': 'real-process', 'count': 1}}
        after = copy.deepcopy(before)
        self.assertTrue(current.checks.validate_block(records, spans, before, after, 'noa-mcp', 'mcp', identity=identity))
        after['mcp']['count'] += 1
        with self.assertRaisesRegex(AssertionError, 'reached'):
            current.checks.validate_block(records, spans, before, after, 'noa-mcp', 'mcp', identity=identity)
        records[0]['degradationReason'] = 'posture=fail_closed trigger=cf_timeout'
        with self.assertRaisesRegex(AssertionError, 'authorization failure'):
            current.checks.validate_block(records, spans, before, before, 'noa-mcp', 'mcp', identity=identity)
        receipts = {role: {'instance_id': role, 'count': 0} for role in current.checks.PROTECTED}
        self.assertTrue(current.checks.validate_cf_outage(records, spans, receipts, receipts, identity=identity))
        records[0]['degradationReason'] = 'inactive_runtime_grant'
        with self.assertRaisesRegex(AssertionError, 'classified CF failure'):
            current.checks.validate_cf_outage(records, spans, receipts, receipts, identity=identity)

    def test_concurrency_rejects_cross_session_reference_or_supervisor_request_reuse(self):
        current = verifier()
        runs = [{'session_id': 'one', 'qualification': {'references': [('a', 'b')], 'requests': [('g', 's', 'one')]}},
                {'session_id': 'two', 'qualification': {'references': [('c', 'd')], 'requests': [('g', 's', 'two')]}}]
        current.checks.validate_concurrent(runs)
        for key in ('references', 'requests'):
            changed = copy.deepcopy(runs)
            changed[1]['qualification'][key] = changed[0]['qualification'][key]
            with self.assertRaises(AssertionError):
                current.checks.validate_concurrent(changed)

    def test_focused_mcp_runs_without_outages_or_model_receipts_and_reads_exact_cfn_rows(self):
        current = verifier()
        identity = business_identity(current)
        first, first_spans = call_records(identity, 1, True)
        second, second_spans = call_records(identity, 2, False)
        runtime = types.SimpleNamespace(identity=identity, sandboxes={'mcp': {'id': 'native-mcp'}}, namespace='ioc-noa-demo')
        snapshots = [{'mcp': {'instance_id': 'real-mcp', 'count': count}} for count in (0, 1, 1, 1)]
        runtime.counters = Mock(side_effect=snapshots)
        runtime.execute = Mock(side_effect=[{'session_id': 'allowed-session', 'outcome': 'returned'},
                                            {'session_id': 'blocked-session', 'outcome': 'refused: HTTPError'}])
        runtime.active_lease = lambda: {'revision': 2}
        cluster = audit_cluster()
        cluster.forward.return_value = contextlib.nullcontext('http://cfn')
        runtime.cluster = cluster
        records = first + second
        persisted_reads = []
        def request(url):
            persisted_reads.append(url)
            return 200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY', 'audit_information': row} for row in records],
                'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': len(records)}}
        def query(evidence, sql):
            if "allowed-session" in sql: return first_spans
            if "blocked-session" in sql: return second_spans
            self.fail('Unexpected evidence query')
        with tempfile.TemporaryDirectory() as directory, patch.object(current, 'Runtime', return_value=runtime), patch.object(current.Evidence, 'query', query):
            result = current.verify_mcp(cluster, Path(directory), 'ioc-noa-demo', request, {})
            self.assertTrue(result['passed'])
            self.assertEqual(len(result['cases']), 2)
            self.assertEqual(result['cfn_audit']['audit_record_ids'], sorted(row['auditRecordId'] for row in records))
            self.assertTrue(persisted_reads)
            self.assertTrue(json.loads(next(Path(directory).rglob('evidence.json')).read_text())['passed'])


if __name__ == '__main__':
    unittest.main()
