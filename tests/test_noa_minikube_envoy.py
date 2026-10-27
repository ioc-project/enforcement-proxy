"""Compose-derived MCP/LLM gateway contracts; no cluster mutation."""
import importlib.util
import base64
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import yaml

ROOT = Path(__file__).resolve().parents[1]
RUNTIME = ROOT / 'demos/mini-kube/noa/runtime'
COMPOSE = ROOT / 'demos/docker-compose/noa/config/envoy'


def driver():
    spec = importlib.util.spec_from_file_location('noa_envoy', RUNTIME / 'envoy.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def verification():
    spec = importlib.util.spec_from_file_location('noa_gateway_verification', RUNTIME.parent / 'verification/verify.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class EnvoyParityTest(unittest.TestCase):
    def outage_record(self):
        marker = 'noa-outage-' + 'a' * 32
        return marker, {'auditRecordId': 'record-1', 'sourceAgentId': 'noa-moderator',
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
        records = [{'destinationAgentId': name, 'appliedOutcome': 'APPLIED_OUTCOME_ALLOWED',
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

    def test_block_permits_allowed_model_calls_and_outage_can_stop_at_model(self):
        roles, records, _ = self.case_data()
        llm = records[-1]
        blocked = {**next(r for r in records if r['destinationAgentId'] == 'noa-concierge-agent'),
                   'appliedOutcome': 'APPLIED_OUTCOME_BLOCKED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED'}
        module = verification()
        module.assert_case('block', [llm, blocked], [], roles, require_gateway=True)
        with self.assertRaises(AssertionError):
            module.assert_case('block', [llm, blocked], [{'SpanName': 'concierge_agent.agent'}], roles, require_gateway=True)
        module.assert_case('outage', [{**llm, 'appliedOutcome': 'APPLIED_OUTCOME_DEGRADED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED'}], [], roles, require_gateway=True)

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
                self.records = [{'sourceAgentId': 'noa-schedule-agent', 'destinationAgentId': kind,
                                 'traceId': 'a' * 32, 'spanId': str(i) * 16, 'recordedAt': '2099-01-01T00:00:0' + str(i) + 'Z',
                                 'returnedDisposition': 'DISPOSITION_ACTION_' + ('ALLOW' if i == 1 else 'BLOCK'),
                                 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_' + ('COMPLETED' if i == 1 else 'NOT_CALLED'),
                                 'extra': {'ioc.item.kind': 'tool_call', 'ioc.observe.session_id': 'sdk-session'}}
                                for i in range(1, len(values) + 1)]
                return json.dumps({'session': 'sdk-session', 'outcomes': ['returned'] + ['refused: Error'] * (len(values) - 1)})

        cluster = Cluster()

        def query(sql):
            self.assertIn('default.otel_logs', sql)
            return [{'TraceId': r['traceId'], 'SpanId': r['spanId'],
                     'EventName': 'tool.started' if r['destinationAgentId'] == 'noa-mcp' else 'llm.started'} for r in cluster.records]

        with patch('builtins.print'):
            evidence = verification().verify_sdk_events(cluster, ROOT, 'ioc-noa-demo',
                         lambda url: (200, {'records': cluster.records}), 'http://audit', query)
        self.assertEqual(len(evidence), 5)
        self.assertEqual(len(cluster.calls), 2)
        for args, script in cluster.calls:
            self.assertEqual(args[:7], ('-n', 'ioc-noa-demo', 'exec', '-i', 'deployment/noa-schedule-agent', '-c', 'app'))
            self.assertIn('initialize_observe', script)
            self.assertIn('session_start()', script)

    def test_ten_gateway_routes_preserve_authoritative_compose_bindings(self):
        overlay = driver().values_overlay('mas-test', 'https://provider.example:9443/api/v1')
        config = yaml.safe_load(overlay['configs']['envoy.yaml'])
        spec = yaml.safe_load(overlay['configs']['envoy-sidecar-spec.yaml'])
        original = yaml.safe_load((COMPOSE / 'sidecar-spec.yaml').read_text())
        expected = [r for r in original['mediation']['outbound']['routes'] if r['protocol'] != 'a2a']
        for route in expected:
            route['mas_id'] = 'mas-test'
        self.assertEqual(spec['mediation']['outbound']['routes'], expected)
        self.assertEqual(len(expected), 10)
        resources = config['static_resources']
        hcm = resources['listeners'][0]['filter_chains'][0]['filters'][0]['typed_config']
        routes = hcm['route_config']['virtual_hosts'][0]['routes']
        self.assertEqual({r['match']['path'] for r in routes}, {r['path'] for r in expected})
        self.assertEqual({c['name'] for c in resources['clusters']}, {'noa-mcp', 'noa-llm'})
        tls = next(c for c in resources['clusters'] if c['name'] == 'noa-llm')['transport_socket']['typed_config']
        self.assertEqual(tls['sni'], 'provider.example')
        self.assertEqual(tls['common_tls_context']['validation_context']['match_typed_subject_alt_names'][0]['matcher']['exact'], 'provider.example')
        for route in routes:
            if route['route']['cluster'] == 'noa-llm':
                self.assertEqual(route['route']['prefix_rewrite'], '/api/v1/chat/completions')
                self.assertEqual(route['route']['host_rewrite_literal'], 'provider.example:9443')
        self.assertEqual([f['name'] for f in hcm['http_filters']], ['envoy.filters.http.wasm', 'envoy.filters.http.golang', 'envoy.filters.http.router'])

    def test_adoption_and_a2a_unchanged_while_each_caller_has_private_credentials(self):
        base = json.loads((RUNTIME.parent / 'helm/values.yaml').read_text())
        overlay = driver().values_overlay('mas-test', 'http://provider.example/v1')
        for name in ('noa', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'):
            workload = overlay['workloads'][name]
            self.assertEqual(workload['adoptable'], base['workloads'][name]['adoptable'])
            app = workload['podSpec']['containers'][0]
            env = {e['name']: e for e in app['env']}
            original_env = {e['name']: e for e in base['workloads'][name]['podSpec']['containers'][0]['env']}
            self.assertEqual(env['A2A_HTTP_URLS'], original_env['A2A_HTTP_URLS'])
            role = env['AGENT_ROLE']['value']
            self.assertEqual(env['AI_GATEWAY_BASE_URL']['value'], 'https://envoy:8444/llm/' + role + '/v1')
            self.assertEqual(env['HTTP_CERT_FILE']['value'], '/credentials/client.crt')
            projection = workload['podSpec']['volumes'][-1]['secret']
            self.assertEqual(projection['secretName'], 'noa-envoy-credentials')
            self.assertEqual({i['key'] for i in projection['items']}, {'ca.crt', ('noa-moderator' if name == 'noa' else name) + '.crt', ('noa-moderator' if name == 'noa' else name) + '.key'})
        gateway = overlay['workloads']['envoy']['podSpec']
        self.assertEqual(len(gateway['initContainers']), 2)
        env = {e['name']: e['value'] for e in gateway['containers'][0]['env']}
        self.assertEqual(env['ENFORCEMENT_FAILURE_POSTURE'], 'fail_closed')

    def test_secret_reuses_compose_generator_and_does_not_publish_ca_private_key(self):
        with tempfile.TemporaryDirectory() as temp:
            module = driver()
            secret = module.credentials_secret(Path(temp), namespace='isolated-demo')
            self.assertEqual(secret['metadata']['namespace'], 'isolated-demo')
            self.assertNotIn('ca.key', secret['stringData'])
            self.assertEqual(len(secret['stringData']), 11)
            check = subprocess.run(['openssl', 'x509', '-in', str(Path(temp) / 'noa-schedule-agent/client.crt'), '-noout', '-ext', 'subjectAltName'], capture_output=True, text=True, check=True)
            self.assertIn('URI:spiffe://noa-a2a-demo/noa-schedule-agent', check.stdout)
            self.assertEqual(module.credentials_secret(Path(temp)), {**secret, 'metadata': {**secret['metadata'], 'namespace': 'ioc-noa-demo'}})

    def test_provider_credentials_and_invalid_urls_are_rejected(self):
        for url in ('https://secret@provider.example/v1', 'file:///tmp/gateway', 'https://provider/v1?secret=x'):
            with self.subTest(url=url), self.assertRaises(ValueError):
                driver().values_overlay('mas', url)

    def test_helm_renders_gateway_service_without_changing_operator_adoption(self):
        overlay = driver().values_overlay('mas-test', images={'plugin': 'local/plugin:override', 'wasm': 'local/wasm:override'})
        overlay['mas'] = {'id': 'mas-test'}
        rendered = subprocess.run(['helm', 'template', 'noa-demo', str(RUNTIME.parent / 'helm'),
                                   '--namespace', 'ioc-noa-demo', '--values', '-'],
                                  input=json.dumps(overlay), text=True, capture_output=True, check=True)
        objects = [json.loads(part[part.index('{'):]) for part in rendered.stdout.split('\n---') if '{' in part]
        self.assertFalse(any(o['kind'] == 'Secret' for o in objects))
        service = next(o for o in objects if o['kind'] == 'Service' and o['metadata']['name'] == 'envoy')
        self.assertEqual(service['spec']['ports'], [{'name': 'https', 'port': 8444, 'targetPort': 8444}])
        mas = next(o for o in objects if o['kind'] == 'MultiAgentSystem')
        self.assertEqual({a['kubernetesWorkloadName'] for a in mas['spec']['apps']}, set(driver().CALLERS) - {'noa'})
        gateway = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'envoy')
        self.assertEqual([c['image'] for c in gateway['spec']['template']['spec']['initContainers']], ['local/plugin:override', 'local/wasm:override'])


if __name__ == '__main__':
    unittest.main()
