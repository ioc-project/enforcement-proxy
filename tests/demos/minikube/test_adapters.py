"""Envoy and SHADi topology, gateway and evidence contracts."""
import importlib.util
import base64
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
import yaml


ROOT = Path(__file__).resolve().parents[3]
RUNTIME = ROOT / 'demos/mini-kube/noa/runtime'
COMPOSE = ROOT / 'demos/docker-compose/noa/config/envoy'
SPEC = importlib.util.spec_from_file_location("noa_minikube_shadi", ROOT / "demos/mini-kube/noa/runtime/shadi.py")
shadi = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(shadi)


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
        snapshot = {role.removeprefix('noa-'): {'instance_id': 'fixture', 'count': 1} for role in roles}
        module.assert_case('block', [llm, blocked], [], roles, require_gateway=True, before=snapshot, after=snapshot)
        with self.assertRaises(AssertionError):
            module.assert_case('block', [llm, blocked], [], roles, require_gateway=True)
        with self.assertRaises(AssertionError):
            module.assert_case('block', [llm, blocked], [{'SpanName': 'concierge_agent.agent'}], roles, require_gateway=True, before=snapshot, after=snapshot)
        module.assert_case('outage', [{**llm, 'appliedOutcome': 'APPLIED_OUTCOME_DEGRADED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_NOT_CALLED'}], [], roles, require_gateway=True, before=snapshot, after=snapshot)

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

    def test_gateway_selection_and_credentials_ignore_yaml_formatting(self):
        module = driver()
        original_read = Path.read_text
        url = 'https://provider.example:9443/api/v1'
        from string import Template
        sources = {
            COMPOSE / 'envoy.yaml': yaml.safe_dump(yaml.safe_load(Template(
                (COMPOSE / 'envoy.yaml').read_text()).substitute(module._gateway_values(url))),
                indent=4, sort_keys=True),
            COMPOSE / 'sidecar-spec.yaml': yaml.safe_dump(yaml.safe_load(
                (COMPOSE / 'sidecar-spec.yaml').read_text()), indent=4, sort_keys=True),
        }
        with patch.object(Path, 'read_text', lambda path, *a, **kw: sources[path]
                          if path in sources else original_read(path, *a, **kw)):
            overlay = module.values_overlay('mas-test', url)
            config = yaml.safe_load(overlay['configs']['envoy.yaml'])
            spec = yaml.safe_load(overlay['configs']['envoy-sidecar-spec.yaml'])
            self.assertEqual({c['name'] for c in config['static_resources']['clusters']}, {'noa-mcp', 'noa-llm'})
            routes = spec['mediation']['outbound']['routes']
            self.assertEqual(len(routes), 10)
            self.assertTrue(all(r['protocol'] != 'a2a' and r['mas_id'] == 'mas-test' for r in routes))
            with tempfile.TemporaryDirectory() as directory:
                secret = module.credentials_secret(directory)
            self.assertEqual(len(secret['stringData']), 11)

    def test_adoption_and_a2a_unchanged_while_each_caller_has_private_credentials(self):
        base = yaml.safe_load((RUNTIME.parent / 'helm/values.yaml').read_text())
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
        objects = [item for item in yaml.safe_load_all(rendered.stdout) if item]
        self.assertFalse(any(o['kind'] == 'Secret' for o in objects))
        service = next(o for o in objects if o['kind'] == 'Service' and o['metadata']['name'] == 'envoy')
        self.assertEqual(service['spec']['ports'], [{'name': 'https', 'port': 8444, 'targetPort': 8444}])
        mas = next(o for o in objects if o['kind'] == 'MultiAgentSystem')
        self.assertEqual({a['kubernetesWorkloadName'] for a in mas['spec']['apps']}, set(driver().CALLERS) - {'noa'})
        gateway = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'envoy')
        self.assertEqual([c['image'] for c in gateway['spec']['template']['spec']['initContainers']], ['local/plugin:override', 'local/wasm:override'])


class ShadiTopologyTests(unittest.TestCase):
    def test_specialists_use_native_mcp_senders_on_the_application_socket(self):
        for role in ('noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'):
            spec = self.workloads[role]['podSpec']
            app = next(c for c in spec['containers'] if c['name'] == 'app')
            self.assertIn('native-mcp-host', {c['name'] for c in spec['containers']})
            sender = next(c for c in spec['containers'] if c['name'] == 'native-mcp-host')
            self.assertEqual(sender['image'], 'test/slim-mcp-host:verified')
            self.assertIn({'name': 'MCP_ROLE', 'value': 'client'}, sender['env'])
            app_socket = next(v for v in app['volumeMounts'] if v['mountPath'] == '/run/mcp')
            host_socket = next(v for v in sender['volumeMounts'] if v['mountPath'] == '/run/host')
            self.assertEqual(app_socket['name'], host_socket['name'])
            self.assertNotIn('/credentials', {v['mountPath'] for v in app['volumeMounts']})

    def test_native_mcp_destination_has_its_own_server_identity_and_port(self):
        self.assertIn('noa-mcp-host', self.workloads)
        spec = self.workloads['noa-mcp-host']['podSpec']
        host = spec['containers'][0]
        self.assertIn({'name': 'MCP_ROLE', 'value': 'server'}, host['env'])
        self.assertEqual(host['ports'][0]['containerPort'], 46357)
        self.assertIn(shadi.credential_volume('noa-mcp'), spec['volumes'])
        self.assertEqual(shadi.build_inputs('native/mas:latest')['slim-mcp-host']['dockerfile'],
                         ROOT / 'deployments/docker/Dockerfile.ioc-slim-mcp-host')

    def setUp(self):
        self.base = yaml.safe_load((ROOT / "demos/mini-kube/noa/helm/values.yaml").read_text())
        self.images = {key: "test/" + key + ":verified" for key in shadi.IMAGES}
        self.values = shadi.values_overlay(self.base, self.images)
        self.workloads = self.values["workloads"]

    def test_six_existing_hosts_and_four_routes(self):
        containers = [c for w in self.workloads.values() for c in w.get("podSpec", {}).get("containers", [])]
        hosts = [c for c in containers if c["name"] == "shadi-host"]
        self.assertEqual(6, len(hosts))
        ingress = [c for c in hosts if {e["name"]: e["value"] for e in c["env"]}["HOST_ROLE"] == "ingress"]
        self.assertEqual(2, len(ingress))
        self.assertEqual(4, len(shadi.ROUTES))
        self.assertIn(("noa-caller", "noa-planner"), shadi.ROUTES)
        for name in shadi.HOSTS[3:]:
            self.assertIn(("noa-moderator", name), shadi.ROUTES)
        self.assertEqual(self.base["workloads"]["noa"]["imageKey"], "noa", "base values mutated")

    def test_sender_unix_sockets_share_pod_volume(self):
        for name, identity in (("noa", "noa-caller"), ("noa-moderator", "noa-moderator")):
            spec = self.workloads[name]["podSpec"]
            self.assertIn({"name": "host-socket", "emptyDir": {}}, spec["volumes"])
            for c in spec["containers"]:
                self.assertIn({"name": "host-socket", "mountPath": "/run/host"}, c["volumeMounts"])
            app, host = spec["containers"]
            self.assertFalse(any(m["mountPath"] == "/credentials" for m in app["volumeMounts"]))
            self.assertIn(shadi.credential_volume(identity), spec["volumes"])
            self.assertEqual(self.images["shadi-host"], host["image"])

    def test_receiver_hosts_deliver_to_real_shadi_runtime(self):
        for identity in ("noa-planner", *shadi.HOSTS[3:]):
            item = self.workloads[identity + "-host"]
            container = item["podSpec"]["containers"][0]
            variables = {e["name"]: e["value"] for e in container["env"]}
            dest = "http://noa-moderator:8000/shadi/ask" if identity == "noa-planner" else f"http://{identity}:8000/shadi/execute"
            self.assertEqual(dest, variables["HOST_EXECUTOR_URL"])
            self.assertEqual(46357, container["ports"][0]["containerPort"])
        for name in ("noa", "noa-moderator", *shadi.HOSTS[3:]):
            item = self.workloads[name]
            self.assertEqual("shadi-mas", item["imageKey"])
            self.assertFalse(item["adoptable"])
            app = item["podSpec"]["containers"][0]
            self.assertEqual(["/app/bin/python", "-m", "noa_demo.shadi"], app["command"])
            self.assertIn({"name": "demo-state", "configMap": {"name": "demo-state"}}, item["podSpec"]["volumes"])
        self.assertEqual(self.base["workloads"]["noa-mcp"], self.workloads["noa-mcp"])

    def test_private_mtls_verifier_and_reference_only_runtime(self):
        spec = self.workloads["enforcement-shadi-verifier"]["podSpec"]
        variables = {e["name"]: e["value"] for e in spec["containers"][0]["env"]}
        self.assertEqual("fail_closed", variables["ENFORCEMENT_FAILURE_POSTURE"])
        self.assertEqual("/credentials/ca.crt", variables["SHADI_VERIFIER_TLS_CA_FILE"])
        self.assertEqual("enforcement-mediation-core:8081", variables["AUDIT_JOURNAL_ADDRESS"])
        self.assertIn(shadi.credential_volume("verifier"), spec["volumes"])
        self.assertNotIn("hostNetwork", spec)
        self.assertEqual("shadi", shadi.build_inputs("native/image:version")["shadi-mas"]["args"][1])

    def test_first_install_has_no_existing_credentials(self):
        class EmptyCluster:
            def kubectl(self, *args, **kwargs):
                return ''  # kubectl get named secrets --ignore-not-found
        self.assertFalse(shadi.credentials_current(EmptyCluster(), 'real-mas', 'test-noa'))

    def test_invalid_credentials_listing_is_not_silently_ignored(self):
        class InvalidCluster:
            def kubectl(self, *args, **kwargs):
                return 'invalid JSON'
        with self.assertRaises(json.JSONDecodeError):
            shadi.credentials_current(InvalidCluster(), 'real-mas', 'test-noa')

    def test_prepare_reuses_compose_generator_and_scopes_secrets(self):
        calls, applied = [], []
        class Cluster:
            def kubectl(self, *args):
                return '{"items": []}'
            def apply(self, objects):
                applied.extend(objects)
        def command(*args):
            calls.append(args)
            output = Path(args[args.index("-v") + 1].split(":/output")[0])
            for identity in (*shadi.IDENTITIES, "verifier"):
                directory = output / identity
                directory.mkdir()
                names = ("ca.crt", "client.crt", "client.key", "config.json") if identity == "verifier" else (
                    "ca.crt", "client.crt", "client.key", "seed", "did", "members", "host.json")
                if identity in shadi.MCP_TOOLS or identity == 'noa-mcp':
                    names += ('mcp.json', 'mcp-secret')
                for name in names:
                    (directory / name).write_text("test identity")
        shadi.prepare(Cluster(), command, self.images, "real-mas", namespace="test-noa")
        self.assertIn("DEMO_HOST_DNS_SUFFIX=-host.test-noa.svc.cluster.local", calls[0])
        self.assertIn("--network", calls[0])
        self.assertIn("runpy.run_path('/opt/setup.py'", calls[0][-1])
        self.assertEqual(8, len(applied))
        self.assertIn('DEMO_MCP_TOOLS=' + json.dumps({
            'noa-schedule-agent': ['list_schedule_documents', 'read_schedule_document'],
            'noa-itinerary-agent': ['query_graph_database', 'calculate'],
            'noa-concierge-agent': ['list_concierge_documents', 'read_concierge_document', 'calculate']}), calls[0])
        class Existing:
            def kubectl(self, *args):
                return json.dumps({"items": applied})
        self.assertFalse(shadi.prepare(Existing(), command, self.images, "real-mas", namespace="test-noa"))
        self.assertFalse(shadi.credentials_current(Existing(), "different-mas", "test-noa"))
        self.assertEqual(1, len(calls))
        for secret in applied:
            self.assertEqual("test-noa", secret["metadata"]["namespace"])
            self.assertNotIn("ca.key", secret["data"])
            self.assertEqual(b"test identity", base64.b64decode(secret["data"]["client.key"]))
        self.assertNotIn("test identity", json.dumps(self.values))
        with self.assertRaises(ValueError):
            shadi.prepare(Cluster(), command, self.images, "", namespace="test-noa")


class ShadiEvidenceTests(unittest.TestCase):
    def test_all_routes_require_linked_authorization_and_real_execution(self):
        spec = importlib.util.spec_from_file_location("noa_minikube_shadi_verification", ROOT / "demos/mini-kube/noa/verification/shadi.py")
        verify = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(verify)
        before = {name: {"instance_id": "fixture", "count": 1} for name in verify.COUNTERS}
        after = {name: {"instance_id": "fixture", "count": 2} for name in verify.COUNTERS}
        records = []
        for index, (source, destination) in enumerate(verify.ROUTES):
            records.append({"sourceAgentId": source, "destinationAgentId": destination,
                            "auditRecordId": str(index), "authorization": {"point": "sender"},
                            "returnedDisposition": "DISPOSITION_ACTION_ALLOW"})
            records.append({"sourceAgentId": source, "destinationAgentId": destination,
                            "responseObservation": {"authorizationRecordId": str(index)}})
        verify.assert_allowed(records, before, after)
        with self.assertRaises(AssertionError):
            verify.assert_allowed(records[:-1], before, after)
        with self.assertRaises(AssertionError):
            verify.assert_allowed(records, before, before)
        records[-1]["responseObservation"]["errorCode"] = "remote_error"
        with self.assertRaises(AssertionError):
            verify.assert_allowed(records, before, after)


if __name__ == "__main__":
    unittest.main()
