# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native MCP qualification requires canonical decisions and independent effects."""
import contextlib
import copy
import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import types
import unittest
from unittest.mock import Mock, patch


ROOT = Path(__file__).resolve().parents[3]
SOURCE = ROOT / 'demos/mini-kube/noa/verification/mcp_shadi.py'


def verifier():
    spec = importlib.util.spec_from_file_location('native_mcp_qualification', SOURCE)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def evidence():
    records = []
    for index, disposition in enumerate(('ALLOW', 'BLOCK', 'BLOCK')):
        trace, span, send = f'{index + 1:032x}', f'{index + 1:016x}', f'{index + 101:016x}'
        authorization = {'evaluationId': f'eval-{index}', 'messageId': f'message-{index}',
                         'sendTraceId': trace, 'sendSpanId': send}
        base = {'masId': 'canonical-mas', 'sourceAgentId': 'canonical-schedule',
                'destinationAgentId': 'canonical-mcp-resource', 'protocol': 'mcp',
                'itemKind': 'mcp.tool_call', 'traceId': trace, 'spanId': span,
                'recordedAt': f'2026-11-03T10:00:0{index}Z',
                'extra': {'ioc.transport': 'slim', 'ioc.observe.session_id': 'native-session'}}
        records.append({**base, 'auditRecordId': f'auth-{index}',
                        'returnedDisposition': 'DISPOSITION_ACTION_' + disposition,
                        'authorization': authorization})
        records.append({**base, 'auditRecordId': f'reply-{index}',
                        'appliedOutcome': 'APPLIED_OUTCOME_' + ('ALLOWED' if index == 0 else 'BLOCKED'),
                        'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_' + ('COMPLETED' if index == 0 else 'NOT_CALLED'),
                        'responseObservation': {'authorizationRecordId': f'auth-{index}',
                                                'authorization': authorization, 'errorCode': ''}})
    result = {'session': 'native-session', 'outcomes': ['returned', 'refused:MCPError', 'refused:MCPError']}
    destination = [{'event': 'mcp.tool.received', 'tool': 'read_schedule_document',
                    'session': 'native-session', 'traceparent': '00-' + '1'.zfill(32) + '-' + '1'.zfill(16) + '-01'}]
    return result, records, destination


def identities(module):
    return module._identity.DeploymentIdentity('canonical-mas',
        {'noa-schedule-agent': 'canonical-schedule', 'noa-mcp': 'canonical-mcp-resource'})


def pod_objects():
    server = {'name': 'generated-native-server', 'env': [
        {'name': 'MCP_ROLE', 'value': 'server'}, {'name': 'MAS_ID', 'value': 'canonical-mas'},
        {'name': 'MCP_SERVER_ID', 'value': 'canonical-mcp-resource'}]}
    app = {'name': 'app', 'env': [{'name': 'SHADI_MCP_HOST_SERVICE', 'value': server['name']}]}
    pod = {'metadata': {'name': 'noa-mcp-actual-pod', 'uid': 'physical-pod', 'labels': {'app': 'noa-mcp'},
                        'annotations': {'ioc.cisco.com/shadi-containers': json.dumps({server['name']: True})}},
           'spec': {'containers': [app, server]},
           'status': {'phase': 'Running', 'conditions': [{'type': 'Ready', 'status': 'True'}]}}
    deployment = {'spec': {'selector': {'matchLabels': {'app': 'noa-mcp'}}}}
    return deployment, pod


class NativeMCPQualificationTest(unittest.TestCase):
    def test_decisions_linked_replies_and_single_destination_effect_are_required(self):
        current = verifier()
        result, records, destination = evidence()
        self.assertEqual(len(current.assert_evidence(result, records, destination, identities(current))), 3)
        mutations = [
            lambda r, d: r.pop(),
            lambda r, d: r.append(copy.deepcopy(r[0])),
            lambda r, d: r[0].update(destinationAgentId='wrong-mcp-resource'),
            lambda r, d: (r[0].update(auditRecordId=None), r[1]['responseObservation'].update(authorizationRecordId=None)),
            lambda r, d: r[3]['responseObservation'].update(authorizationRecordId='auth-0'),
            lambda r, d: r[1]['responseObservation'].update(authorization={'evaluationId': 'foreign'}),
            lambda r, d: r[3].update(upstreamInvocation='UPSTREAM_INVOCATION_STATE_COMPLETED'),
            lambda r, d: r[1]['responseObservation'].update(errorCode='remote_error'),
            lambda r, d: d.append(copy.deepcopy(d[0])),
            lambda r, d: d[0].update(traceparent='00-' + 'a' * 32 + '-' + 'b' * 16 + '-01'),
        ]
        for mutate in mutations:
            with self.subTest(mutation=mutate):
                changed, effects = copy.deepcopy(records), copy.deepcopy(destination)
                mutate(changed, effects)
                with self.assertRaises(AssertionError):
                    current.assert_evidence(result, changed, effects, identities(current))

    def test_cfn_reads_follow_pages_instead_of_qualifying_a_partial_page(self):
        current = verifier()
        _, records, _ = evidence()
        def page(items, index):
            return 200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                'audit_information': item} for item in items],
                'pageInfo': {'page': index, 'pageSize': 2, 'totalElements': len(records)}}
        request = Mock(side_effect=[page(records[:2], 0), page(records[2:4], 1), page(records[4:], 2)])
        self.assertEqual(current._journal(request, 'http://cfn', 'native-session'), records)
        self.assertIn('page=2', request.call_args.args[0])
        with self.assertRaisesRegex(AssertionError, 'pagination'):
            current._journal(Mock(return_value=(200, {'data': [], 'pageInfo': {
                'page': 0, 'pageSize': 100, 'totalElements': 101}})), 'http://cfn', 'native-session')

    def test_destination_container_is_selected_from_actual_generated_contract(self):
        current = verifier()
        deployment, pod = pod_objects()
        self.assertEqual(current.destination_binding(deployment, [pod], identities(current)),
                         ('noa-mcp-actual-pod', 'generated-native-server', 'physical-pod'))
        for mutate in (
            lambda p: p['spec']['containers'][1]['env'][2].update(value='wrong-resource'),
            lambda p: p['status']['conditions'][0].update(status='False'),
            lambda p: p['metadata']['annotations'].clear(),
        ):
            changed = copy.deepcopy(pod)
            mutate(changed)
            with self.assertRaises(AssertionError):
                current.destination_binding(deployment, [changed], identities(current))

    def test_verifier_uses_native_app_exec_pod_logs_and_preserves_failure_evidence(self):
        current = verifier()
        result, records, destination = evidence()
        deployment, pod = pod_objects()
        cluster = Mock()
        cluster.forward.return_value = contextlib.nullcontext('http://127.0.0.1:49999')

        def kubectl(*args, **kwargs):
            if 'deployment/ioc-scale-demo-noa-mcp' in args:
                return json.dumps(deployment)
            if 'pods' in args:
                return json.dumps({'items': [pod]})
            if 'exec' in args:
                self.assertIn('deployment/ioc-scale-demo-noa-schedule-agent', args)
                self.assertIn('native_mcp_client', kwargs['data'])
                return json.dumps(result)
            if 'logs' in args:
                self.assertIn('noa-mcp-actual-pod', args)
                self.assertIn('generated-native-server', args)
                return '\n'.join(json.dumps(row) for row in destination)
            self.fail(str(args))

        cluster.kubectl.side_effect = kubectl
        def request(url):
            if '/v1/settings' in url:
                return 200, {'settings': {'auditPersistenceMode': 'AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN'}}
            if '/api/internal/mgmt/audit' in url:
                return 200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                    'audit_information': record} for record in records],
                    'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': len(records)}}
            return 200, {'records': records}
        with tempfile.TemporaryDirectory() as directory, patch.object(current._identity, 'load', return_value=identities(current)):
            current.verify(cluster, Path(directory), 'ioc-noa-demo', request)
            files = list(Path(directory).rglob('evidence.json'))
            self.assertEqual(len(files), 1)
            self.assertTrue(json.loads(files[0].read_text())['passed'])
            self.assertEqual(json.loads(files[0].read_text())['cfn_audit']['audit_record_ids'],
                             sorted(r['auditRecordId'] for r in records))
            self.assertEqual(sum('exec' in call.args for call in cluster.kubectl.call_args_list), 1)
        self.assertNotIn('docker', SOURCE.read_text().lower())
        with tempfile.TemporaryDirectory() as directory, patch.object(current._identity, 'load', return_value=identities(current)):
            cluster.kubectl.side_effect = RuntimeError('application unavailable')
            with self.assertRaisesRegex(RuntimeError, 'application unavailable'):
                current.verify(cluster, Path(directory), 'ioc-noa-demo', request)
            failed = json.loads(next(Path(directory).rglob('evidence.json')).read_text())
            self.assertFalse(failed['passed'])
            self.assertIn('application unavailable', failed['error'])


class NativeMCPDispatchTest(unittest.TestCase):
    def driver(self):
        runtime = ROOT / 'demos/mini-kube/noa/runtime'
        sys.path.insert(0, str(runtime))
        import settings
        references = {key: 'registry.example/' + key + ':dev' for key in settings.ENFORCEMENT_IMAGES}
        spec = importlib.util.spec_from_file_location('native_mcp_dispatch', runtime / 'run.py')
        result = importlib.util.module_from_spec(spec)
        with patch.object(settings, 'environment', return_value={'DEMO_ADAPTER': 'shadi'}), \
                patch.object(settings, 'enforcement_selection', return_value=('local', references)):
            spec.loader.exec_module(result)
        return result

    def modules(self, a2a, mcp, substitution):
        package = types.ModuleType('verification')
        package.__path__ = []
        sender = types.ModuleType('verification.shadi')
        sender.verify = a2a
        tools = types.ModuleType('verification.mcp_shadi')
        tools.verify = mcp
        provider = types.ModuleType('verification.provider_substitution')
        provider.verify = substitution
        return {'verification': package, sender.__name__: sender, tools.__name__: tools,
                provider.__name__: provider}

    def test_public_shadi_verification_requires_no_model_fixture(self):
        order = []
        a2a = Mock(side_effect=lambda *args: order.append('a2a'))
        result = {'passed': True, 'scope': 'native MCP'}
        mcp = Mock(side_effect=lambda *args: order.append('mcp') or result)
        substitution = Mock()
        with patch.object(sys, 'path', list(sys.path)):
            driver = self.driver()
            cluster = Mock()
            modules = self.modules(a2a, mcp, substitution)
            modules['verification.provider_substitution'] = None
            with patch.dict(sys.modules, modules), \
                 patch.object(__import__('identity'), 'demo_config', return_value={'mas_id': 'canonical'}), \
                 patch.object(driver, 'wait_runtime_grants', side_effect=lambda *args: order.append('ready')):
                self.assertEqual(driver.verify(cluster), result)
        self.assertEqual(order, ['ready', 'a2a', 'mcp'])
        a2a.assert_called_once_with(cluster, ROOT, driver.NAMESPACE, driver.request)
        mcp.assert_called_once_with(cluster, ROOT, driver.NAMESPACE, driver.request)
        substitution.assert_not_called()

    def test_substitution_qualification_requires_explicit_receiver(self):
        order = []
        a2a = Mock(side_effect=lambda *args: order.append('a2a'))
        mcp = Mock(side_effect=lambda *args: order.append('mcp'))
        result = {'passed': True, 'scope': 'provider activity substitution'}
        substitution = Mock(side_effect=lambda *args: order.append('substitution') or result)
        receipt_url = 'http://127.0.0.1:18080/count'
        with patch.object(sys, 'path', list(sys.path)):
            driver = self.driver()
            cluster = Mock()
            with patch.dict(driver.ENV, {'NOA_SHADI_PROVIDER_RECEIPT_URL': receipt_url}), \
                 patch.dict(sys.modules, self.modules(a2a, mcp, substitution)), \
                 patch.object(__import__('identity'), 'demo_config', return_value={'mas_id': 'canonical'}), \
                 patch.object(driver, 'wait_runtime_grants', side_effect=lambda *args: order.append('ready')):
                self.assertEqual(driver.verify(cluster), result)
        self.assertEqual(order, ['ready', 'a2a', 'mcp', 'substitution'])
        substitution.assert_called_once_with(cluster, ROOT, driver.NAMESPACE, driver.request, receipt_url)

    def test_mcp_is_not_executed_when_a2a_qualification_fails(self):
        a2a = Mock(side_effect=RuntimeError('A2A qualification failed'))
        mcp = Mock()
        substitution = Mock()
        with patch.object(sys, 'path', list(sys.path)):
            driver = self.driver()
            with patch.dict(sys.modules, self.modules(a2a, mcp, substitution)), \
                 patch.object(__import__('identity'), 'demo_config', return_value={'mas_id': 'canonical'}), \
                 patch.object(driver, 'wait_runtime_grants'):
                with self.assertRaisesRegex(RuntimeError, 'A2A qualification failed'):
                    driver.verify(Mock())
        a2a.assert_called_once()
        mcp.assert_not_called()
        substitution.assert_not_called()


    def test_no_business_runs_before_projection_readiness(self):
        a2a, mcp, substitution = Mock(), Mock(), Mock()
        with patch.object(sys, 'path', list(sys.path)):
            driver = self.driver()
            with patch.dict(sys.modules, self.modules(a2a, mcp, substitution)), \
                 patch.object(__import__('identity'), 'demo_config', return_value={'mas_id': 'canonical'}), \
                 patch.object(driver, 'wait_runtime_grants', side_effect=RuntimeError('projection not delivered')):
                with self.assertRaisesRegex(RuntimeError, 'projection not delivered'):
                    driver.verify(Mock())
        a2a.assert_not_called(); mcp.assert_not_called()
        substitution.assert_not_called()


if __name__ == '__main__':
    unittest.main()
