"""Offline NOA OpenShell contracts. No Docker processes or live CF calls."""
import asyncio
import copy
from contextlib import redirect_stdout
import importlib.util
from io import BytesIO, StringIO
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import tomllib
from types import ModuleType, SimpleNamespace
import unittest
from unittest.mock import AsyncMock, MagicMock, patch
from urllib.parse import parse_qs, urlsplit
from tests.demos.test_deployment_identity_provision import ManagementFixture, provision, CONFIG as BOOTSTRAP_CONFIG

import yaml

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'demos/docker-compose/noa'
sys.path.insert(0, str(DEMO / 'verification'))


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


launcher = load('noa_openshell_launcher', ROOT / 'scripts/demos/noa_openshell.py')
fixture = load('noa_openshell_fixture', DEMO / 'openshell/setup.py')
evidence = load('noa_openshell_evidence', DEMO / 'verification/openshell_evidence.py')
verification = load('noa_openshell_verification', DEMO / 'verification/verify_openshell.py')


class CanonicalManagement(ManagementFixture):
    mcp_id = 'f21628d6-e84e-4a34-81e9-5fd785a6579e'

    def call(self, *args, **kwargs):
        value = super().call(*args, **kwargs)
        if self.detail:
            self.detail['mcp_servers'][0]['id'] = self.mcp_id
        if isinstance(value, dict) and value.get('mcp_servers'):
            value['mcp_servers'][0]['id'] = self.mcp_id
        return value


def canonical_fixture(directory, *, deferred=False):
    api = CanonicalManagement()
    provision.provision(api, BOOTSTRAP_CONFIG, launcher.PROJECT, directory, timeout=0,
                        defer_ce_association=deferred)
    return api


class OpenShellAuditPaginationTest(unittest.TestCase):
    def test_follows_supported_pages_for_each_native_trace(self):
        pages = [{'records': [{'traceId': 'one'}], 'nextPageToken': '100'},
                 {'records': [{'traceId': 'one'}]}, {'records': [{'traceId': 'two'}]}]
        with patch.object(verification, 'urlopen', side_effect=[BytesIO(json.dumps(p).encode()) for p in pages]) as read:
            self.assertEqual([r['traceId'] for r in verification.audits(['one', 'two'])], ['one', 'one', 'two'])
        queries = [parse_qs(urlsplit(call.args[0]).query, keep_blank_values=True) for call in read.call_args_list]
        self.assertEqual([q['page_size'] for q in queries], [['100']] * 3)
        self.assertEqual([q['page_token'] for q in queries], [[''], ['100'], ['']])
        self.assertEqual([q['trace_id'] for q in queries], [['one'], ['one'], ['two']])

    def test_rejects_mixed_traces_and_repeated_tokens(self):
        page = {'records': [{'traceId': 'another'}]}
        with patch.object(verification, 'urlopen', return_value=BytesIO(json.dumps(page).encode())):
            with self.assertRaisesRegex(AssertionError, 'trace filter'):
                verification.audits(['one'])
        page = {'records': [], 'nextPageToken': '100'}
        with patch.object(verification, 'urlopen', side_effect=lambda *a, **kw: BytesIO(json.dumps(page).encode())):
            with self.assertRaisesRegex(AssertionError, 'did not advance'):
                verification.audits(['one'])


class RawBypassProbeTest(unittest.TestCase):
    def test_raw_probe_uses_no_proxy_or_instrumentation_and_requires_http_denial(self):
        for status in (403, 200):
            connection = MagicMock()
            connection.__enter__.return_value = connection
            connection.recv.return_value = f'HTTP/1.1 {status} Result\r\nContent-Length: 0\r\n\r\n'.encode()
            with patch.dict(os.environ, {'AI_GATEWAY_BASE_URL': 'http://target.test:19444/v1',
                                        'HTTP_PROXY': 'http://must-not-use.test:1'}), \
                    patch('socket.create_connection', return_value=connection), \
                    patch('os.path.exists', return_value=False), redirect_stdout(StringIO()) as output:
                if status == 200:
                    with self.assertRaisesRegex(AssertionError, 'was not denied'):
                        exec(verification.BYPASS_CLIENT, {})
                else:
                    exec(verification.BYPASS_CLIENT, {})
                    self.assertNotIn('HTTP_PROXY', os.environ)
                    self.assertTrue(json.loads(output.getvalue())['proxy_variables_removed'])
                    sent = [call.args[0] for call in connection.sendall.call_args_list]
                    self.assertEqual(len(sent), 2)
                    self.assertTrue(sent[0].startswith(b'POST /v1/chat/completions HTTP/1.1'))
                    self.assertTrue(sent[1].startswith(b'POST /v1/not-allowed HTTP/1.1'))
                    self.assertFalse(any(b'traceparent' in payload for payload in sent))


class NativeModelProbeTest(unittest.TestCase):
    def test_a2a_probe_reuses_native_static_cards_and_always_closes_its_client(self):
        def module(**values):
            value = ModuleType('fixture')
            value.__dict__.update(values)
            return value
        for failure in (None, RuntimeError('refused')):
            client = SimpleNamespace(aclose=AsyncMock())
            send = AsyncMock(side_effect=failure)
            cards = {'schedule_agent': object()}
            create_cards = MagicMock(return_value=cards)
            messenger = MagicMock(return_value=SimpleNamespace(send=send))
            settings = SimpleNamespace(slim_namespace='native', slim_group='native')
            modules = {
                'ioa_observe.sdk.tracing': module(session_start=lambda: None),
                'opentelemetry.context': module(get_value=lambda _: 'native-session'),
                'noa_trip_planner.observability': module(initialize_observe=lambda _: None, COORDINATOR_APPLICATION_ID='native'),
                'noa_trip_planner.a2a.cards': module(create_agent_cards=create_cards),
                'noa_trip_planner.a2a.messenger': module(HttpA2AMessenger=messenger),
                'noa_trip_planner.http_clients': module(http_client=lambda _: client),
                'noa_trip_planner.settings': module(Settings=lambda: settings),
            }
            with patch.dict(sys.modules, modules), patch.object(sys, 'argv', ['probe', 'a2a', 'query', 'schedule_agent']), \
                    patch.dict(os.environ, A2A_HTTP_URLS='{"schedule_agent":"http://configured:8000"}'), \
                    patch('asyncio.sleep', new=AsyncMock()), redirect_stdout(StringIO()) as output:
                exec(verification.CLIENT, {})
            create_cards.assert_called_once_with('native', 'native', http_urls={'schedule_agent': 'http://configured:8000'})
            messenger.assert_called_once_with(cards, client)
            send.assert_awaited_once_with('schedule_agent', 'query')
            client.aclose.assert_awaited_once()
            self.assertEqual(json.loads(output.getvalue())['outcome'], 'refused: RuntimeError' if failure else 'returned')

    def test_native_options_keep_one_explicit_no_retry_setting(self):
        def module(**values):
            value = ModuleType('fixture')
            value.__dict__.update(values)
            return value
        invoke = AsyncMock()
        constructor = MagicMock(return_value=SimpleNamespace(ainvoke=invoke))
        transport = object()
        modules = {
            'ioa_observe.sdk.tracing': module(session_start=lambda: None),
            'opentelemetry.context': module(get_value=lambda key: 'native-session'),
            'noa_trip_planner.observability': module(initialize_observe=lambda _: None, COORDINATOR_APPLICATION_ID='native'),
            'noa_trip_planner.http_clients': module(model_client_options=lambda: {'http_async_client': transport, 'max_retries': 0}),
            'langchain_openai': module(ChatOpenAI=constructor),
        }
        with patch.dict(sys.modules, modules), patch.object(sys, 'argv', ['probe', 'llm', 'synthetic']), \
                patch.dict(os.environ, NOA_LLM_MODEL='fixture', AI_GATEWAY_BASE_URL='http://fixture/v1', AI_GATEWAY_API_KEY='test-only'), \
                patch('asyncio.sleep', new=AsyncMock()), redirect_stdout(StringIO()) as output:
            exec(verification.CLIENT, {})
        self.assertEqual(json.loads(output.getvalue())['outcome'], 'returned')
        self.assertEqual(constructor.call_args.kwargs['max_retries'], 0)
        self.assertIs(constructor.call_args.kwargs['http_async_client'], transport)
        invoke.assert_awaited_once_with('synthetic')

    def test_prepared_probe_waits_for_readiness_before_trigger_and_cleans_up(self):
        runtime = SimpleNamespace(cli_command=lambda *args: ['docker', 'owned-probe'],
            sandboxes={'schedule-agent': {'name': 'owned-sandbox'}})
        process = MagicMock()
        process.stdout.fileno.return_value = 42
        process.poll.return_value = 0
        process.returncode = 0
        process.communicate.return_value = (b'{"outcome":"refused: Fixture"}\n', b'')
        with patch.object(verification.subprocess, 'Popen', return_value=process), \
                patch.object(verification.select, 'select', return_value=([process.stdout], [], [])), \
                patch.object(verification.os, 'read', return_value=b'IOC_PROBE_READY\n'):
            with verification.prepared_model_probe(runtime) as trigger:
                process.communicate.assert_not_called()
                self.assertEqual(trigger()['outcome'], 'refused: Fixture')
        process.communicate.assert_called_once_with(input=b'go\n', timeout=20)
        process.terminate.assert_not_called()
        process.reset_mock()
        process.poll.return_value = None
        with patch.object(verification.subprocess, 'Popen', return_value=process), \
                patch.object(verification.select, 'select', return_value=([], [], [])):
            with self.assertRaisesRegex(AssertionError, 'preparation timed out'):
                with verification.prepared_model_probe(runtime):
                    self.fail('unprepared probe was released')
        process.terminate.assert_called_once()

    def test_controller_maintenance_refuses_other_or_shared_installations(self):
        runtime = object.__new__(verification.Runtime)
        runtime.state_directory, runtime.project = Path('/private/owned-state'), 'ioc-noa-openshell'
        for deployments in ([{'project': 'another'}], [{'project': runtime.project}, {'project': 'another'}]):
            reader = MagicMock()
            reader.manifest.return_value = {'deployments': deployments}
            with patch.object(verification, 'StateReader', return_value=reader):
                with self.assertRaisesRegex(AssertionError, 'shared controller'):
                    runtime.dedicated_controller()
            reader.controller_identity.assert_not_called()

    def test_middleware_outage_requires_a_matching_unexpired_real_lease(self):
        runtime = object.__new__(verification.Runtime)
        runtime.middleware = 'owned-middleware'
        runtime.config = {'activation': {'path': '/control/control.json', 'epoch': 'epoch', 'generation': 'generation'}}
        now = verification.datetime(2026, 11, 5, tzinfo=verification.timezone.utc)
        state = {'epoch': 'epoch', 'generation': 'generation', 'revoked': False, 'expires_at': '2026-11-05T00:00:20Z'}
        with patch.object(verification, 'datetime', wraps=verification.datetime) as clock, \
                patch.object(verification, 'container_file', return_value=state):
            clock.now.return_value = now
            self.assertEqual(runtime.active_lease(12), state)
            for changes in ({'revoked': True}, {'generation': 'another'}, {'expires_at': '2026-11-05T00:00:00Z'}):
                with patch.dict(state, changes):
                    with self.assertRaises(AssertionError):
                        runtime.active_lease()


def current_cf_model():
    contract = json.loads((DEMO / 'cf-contract.json').read_text())
    services = {name: {} for name in contract['services']}
    for name, ports in contract['listens'].items():
        services[name]['ports'] = [{'target': port, 'published': str(contract['host_ports'].get(name, port))} for port in ports]
    for name, profiles in contract['profiles'].items():
        services[name]['profiles'] = profiles
    for name, environment in contract['environment'].items():
        services[name]['environment'] = environment
    services['ioc-scale-cf-demo-ce'].update(image='ghcr.io/cisco-eti/ioc-scale-cf-demo-ce/demo-ce:latest',
        environment={'ADVERTISED_GRPC_ADDRESS': 'ioc-scale-cf-demo-ce:18001', 'CE_CONFIG_FILE': '/etc/demo-ce/config.json'},
        ports=[{'target': 18000}, {'target': 18001}],
        volumes=[{'type': 'bind', 'source': str(DEMO / 'config/config.json'), 'target': '/etc/demo-ce/config.json', 'read_only': True}])
    return {'services': services, 'networks': {'default': {}}, 'volumes': {}}


class OpenShellConfigurationTest(unittest.TestCase):
    def test_five_native_workloads_and_only_existing_canonical_identities(self):
        source = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())
        with tempfile.TemporaryDirectory() as directory:
            canonical_fixture(directory)
            identity = launcher.OpenShellIdentity(directory, launcher.PROJECT)
            original = (Path(directory) / 'identities.json').read_bytes()
            identities = launcher.identities(directory)
            self.assertEqual((Path(directory) / 'identities.json').read_bytes(), original)
            self.assertEqual(len(json.loads(original)['workloads']), 6)
        known = set(identity.aliases.values())
        self.assertEqual(len(identities['workloads']), 5)
        self.assertEqual(identities['mas_id'], 'fresh-mas-id')
        for entry in identities['workloads']:
            name = entry['workload_ref'].split('/service:')[1]
            service = source['services'][name]
            self.assertEqual(service['platform'], '${DEMO_PLATFORM:-linux/amd64}')
            self.assertEqual(service['command'], ['/app/bin/python', '-m', 'noa_demo.openshell'])
            self.assertIn(entry.get('agent_id', entry.get('mcp_server_id')), known)
            self.assertFalse({'volumes', 'tmpfs', 'network_mode', 'container_name', 'security_opt'} & service.keys())
            if name in ('noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'):
                self.assertEqual(service['depends_on'], {'noa-mcp': {'condition': 'service_healthy'}})
        self.assertEqual(identities['external_destinations'], [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': identity.aliases['noa-llm']}])
        self.assertEqual(identities['workloads'][-1]['kind'], 'mcp_server')
        self.assertEqual(identities['workloads'][-1]['mcp_server_id'], CanonicalManagement.mcp_id)
        self.assertFalse(any(row.get('agent_id') == identity.aliases['noa-caller'] for row in identities['workloads']))

    def test_native_business_and_telemetry_settings_are_distinct(self):
        source = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())
        for name in launcher.SERVICES:
            env = source['services'][name]['environment']
            self.assertIn('OTLP_HTTP_ENDPOINT', env)
            if name == 'noa-mcp':
                continue
            self.assertEqual(env['A2A_TRANSPORT'], 'http')
            self.assertEqual(env['HTTP_CA_FILE'], '/run/openshell-supervisor-ca/material/ca-bundle.crt')
            self.assertNotIn('HTTP_CERT_FILE', env)
            self.assertNotIn('HTTP_KEY_FILE', env)
            self.assertNotIn('SHADI', json.dumps(env))
            if name != 'noa':
                self.assertEqual(env['MCP_SERVER_URL'], env['MCP_CONTROL_URL'])
        runtime = (DEMO / 'runtime/Dockerfile').read_text().split('FROM ${MAS_IMAGE} AS shadi')[0]
        self.assertNotIn('shadi.py', runtime)
        self.assertIn('AS openshell', runtime)

    def test_pinned_authenticated_gateway_config(self):
        pins = fixture.PINS
        self.assertEqual(pins['version'], '0.1.6')
        for name in ('gateway', 'supervisor', 'sandbox'):
            self.assertRegex(pins[name], r'^ghcr.io/nvidia/openshell/[^:]+:0\.1\.6@sha256:[0-9a-f]{64}$')
        config = tomllib.loads(fixture.gateway_config(Path('/private/noa')))
        gateway = config['openshell']['gateway']
        self.assertFalse(gateway['auth']['allow_unauthenticated_users'])
        self.assertTrue(gateway['mtls_auth']['enabled'])
        self.assertNotIn('disable_tls', gateway)
        registration = config['openshell']['supervisor']['middleware'][0]
        self.assertEqual(registration['max_payload_bytes'], 65536)
        self.assertEqual(registration['binding_policy'], 'exact')
        self.assertEqual(registration['bindings'], ['http_request_pre_credentials', 'http_response_pre_return'])
        self.assertTrue(registration['grpc_endpoint'].startswith('https://'))
        self.assertNotIn('allow_insecure_transport', registration)
        self.assertEqual(config['openshell']['drivers']['docker']['supervisor_network_mode'], 'bridge')
        self.assertNotIn('bind_address', gateway)
        self.assertNotIn('health_bind_address', gateway)

    def test_gateway_registration_matches_middleware_capacity_and_bounds_it(self):
        for limit in (1, 65536, 4 * 1024 * 1024):
            config = tomllib.loads(fixture.gateway_config(Path('/private/noa'), limit))
            self.assertEqual(config['openshell']['supervisor']['middleware'][0]['max_payload_bytes'], limit)
        for invalid in (0, -1, 4 * 1024 * 1024 + 1, True, '65536'):
            with self.subTest(limit=invalid), self.assertRaises(ValueError):
                fixture.gateway_config(Path('/private/noa'), invalid)

    def test_isolated_cf_never_reuses_global_container_names_ports_or_storage(self):
        raw = {'name': 'unrelated', 'services': {
            'ioc-scale-cf-mgmt-svc': {'container_name': 'global-mgmt', 'ports': [{'target': 9000, 'published': '9000'}]},
            'clickhouse-server': {'container_name': 'global-ch', 'ports': [{'target': 8123, 'published': '8123'}]},
            'otel-collector': {}}, 'volumes': {'data': {'name': 'shared'}}, 'networks': {'default': {'name': 'shared'}}}
        original = copy.deepcopy(raw)
        safe = launcher.isolate_platform(raw)
        self.assertEqual(raw, original)
        self.assertFalse(any('container_name' in item for item in safe['services'].values()))
        self.assertEqual(safe['services']['ioc-scale-cf-mgmt-svc']['ports'][0]['published'], '19000')
        self.assertNotIn('ports', safe['services']['clickhouse-server'])
        self.assertEqual(safe['services']['otel-collector']['ports'][0]['published'], '19318')
        self.assertEqual(safe['volumes']['data']['name'], 'ioc-noa-openshell-cf_data')
        raw['volumes']['data']['external'] = True
        with self.assertRaisesRegex(ValueError, 'external'):
            launcher.isolate_platform(raw)

    def test_browser_ingress_is_routing_only_and_has_separate_ui_port(self):
        source = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())
        ui = source['services']['demo-noa-ui']
        self.assertNotIn('platform', ui)
        self.assertIn('18190', ui['ports'][0])
        self.assertNotIn('demo-noa-ui', launcher.SERVICES)
        config = (DEMO / 'openshell/ui.conf').read_text()
        self.assertIn('proxy_pass http://host.docker.internal:18830/', config)
        self.assertNotIn('auth_request', config)
        platform = yaml.safe_load((DEMO / 'compose/compose.openshell-platform.yaml').read_text())
        self.assertFalse(any('shadi' in name or 'explorer' in name for name in platform['services']))

    def test_native_a2a_targets_need_no_envoy_path_rewrite(self):
        source = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())
        targets = json.loads(source['services']['noa']['environment']['A2A_HTTP_URLS'])
        self.assertEqual(targets, {role: f'http://noa-{role.replace("_", "-")}:8000'
                                  for role in ('schedule_agent', 'itinerary_agent', 'concierge_agent')})
        self.assertEqual(source['services']['noa']['environment']['HTTP_CA_FILE'],
                         '/run/openshell-supervisor-ca/material/ca-bundle.crt')

    def test_platform_overlay_keeps_only_noa_specific_ce_settings(self):
        service = yaml.safe_load((DEMO / 'compose/compose.openshell-platform.yaml').read_text())['services']['ioc-scale-cf-demo-ce']
        self.assertEqual(set(service), {'profiles', 'environment', 'volumes'})
        self.assertEqual(set(service['environment']), {'CE_MAS_FILE', 'CE_CONTEXT_WAIT', 'CE_EVENT_SERVICE'})
        self.assertEqual(service['environment']['CE_MAS_FILE'], '/demo-state/mas-id')
        self.assertEqual(service['volumes'], ['${DEMO_IDENTITY_DIRECTORY:?set by the launcher}:/demo-state:ro'])

    def test_cf_preflight_reuses_shared_contract_and_rejects_ce_drift(self):
        env = {'DEMO_CE_CONFIG_FILE': str(DEMO / 'config/config.json')}
        valid = current_cf_model()
        launcher.validate_platform(valid, env)
        for kind in ('legacy image', 'wrong address', 'missing port', 'wrong config mount', 'writable config', 'missing service'):
            changed = copy.deepcopy(valid)
            ce = changed['services']['ioc-scale-cf-demo-ce']
            if kind == 'legacy image': ce['image'] = 'ghcr.io/cisco-eti/ioc-scale-cf-demo-ce/ce-demo:latest'
            elif kind == 'wrong address': ce['environment']['ADVERTISED_GRPC_ADDRESS'] = 'ioc-scale-cf-demo-ce:50051'
            elif kind == 'missing port': ce['ports'] = [{'target': 18000}]
            elif kind == 'wrong config mount': ce['volumes'][0]['source'] = '/unrelated/config.json'
            elif kind == 'writable config': ce['volumes'][0]['read_only'] = False
            else: del changed['services']['oxp-api']
            with self.subTest(kind=kind), self.assertRaisesRegex(ValueError, 'CF contract mismatch before startup'):
                launcher.validate_platform(changed, env)

    def test_bootstrap_generates_no_policy_engine_or_fake_caller(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory)
            for name in ('ca.crt', 'client/tls.crt', 'client/tls.key'):
                path = state / 'tls' / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('certificate fixture')
            (state / 'middleware-tls').mkdir()
            (state / 'middleware-tls/tls.crt').write_text('certificate fixture')
            install = fixture.Installation(state, {}, {'OPERATOR_DOCKER_IMAGE': 'operator:fixture'})
            with patch.object(install, 'run'), patch.object(install, 'journal'):
                install.prepare()
            config = json.loads((state / 'bootstrap/config.json').read_text())
            self.assertEqual(config['sandboxes'], [])
            self.assertFalse((state / 'inactive-control/control.json').exists())
            gateway = json.loads((state / 'gateway.compose.json').read_text())
            self.assertEqual(set(gateway['services']), {'gateway'})
            self.assertEqual(gateway['services']['gateway']['command'],
                ['--bind-address', '0.0.0.0', '--port', '18820', '--health-port', '18821'])
            self.assertTrue(gateway['services']['gateway']['environment']['OPENSHELL_DB_URL'].startswith('sqlite:'))
            self.assertEqual((state / 'bootstrap/config.json').stat().st_mode & 0o777, 0o600)

    def test_fixture_requires_journal_mtls_even_with_stale_plaintext_environment(self):
        settings = fixture.installation_settings({'AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL': 'true',
            'BFF_GRPC_ALLOW_INSECURE_LOCAL': 'true',
            'AUDIT_JOURNAL_ADDRESS': 'enforcement-mediation-core:8081'}, Path('/private/noa'))
        self.assertEqual(settings['AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL'], 'false')
        self.assertEqual(settings['BFF_GRPC_ALLOW_INSECURE_LOCAL'], 'false')
        self.assertEqual(settings['AUDIT_JOURNAL_TLS_SERVER_NAME'], fixture.JOURNAL_SERVER)
        self.assertEqual(settings['AUDIT_JOURNAL_WRITER_IDENTITIES'], fixture.JOURNAL_WRITER)
        self.assertEqual(settings['AUDIT_JOURNAL_ADDRESS'], 'mediation-core:8081')


@unittest.skipUnless(shutil.which('openssl'), 'OpenSSL is required for certificate fixture checks')
class OpenShellCredentialTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.state = Path(self.directory.name)
        self.install = fixture.Installation(self.state, {}, {'OPERATOR_DOCKER_IMAGE': 'operator:fixture'})
        # Execute the exact packaged OpenSSL scripts locally; only ownership differs from the container UID.
        def crypto(script, *arguments, **kwargs):
            return self.command('/bin/sh', '-ec', script, 'setup', *arguments)
        self.crypto = patch.object(self.install, 'crypto', side_effect=crypto).start()
        self.addCleanup(patch.stopall)
        patch.object(fixture, 'JOURNAL_SERVER_OWNER', f'{os.getuid()}:{os.getgid()}').start()

    def command(self, *args, check=True):
        return subprocess.run([str(item) for item in args], check=check, capture_output=True, text=True)

    def create_ca(self, path):
        path.mkdir(exist_ok=True)
        self.command('openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '30',
            '-subj', '/CN=Gateway test CA', '-addext', 'basicConstraints=critical,CA:TRUE',
            '-addext', 'keyUsage=critical,keyCertSign,cRLSign', '-keyout', path / 'ca.key', '-out', path / 'ca.crt')

    def snapshot(self, directory):
        return {str(path.relative_to(directory)): path.read_bytes() for path in directory.rglob('*')
                if path.is_file() and path.name in ('tls.crt', 'tls.key', 'ca.crt', 'ca.key')}

    def test_journal_server_and_client_have_valid_purposes_and_stable_private_keys(self):
        self.install.journal()
        journal = self.state / 'journal'
        for name, purpose in (('server', 'sslserver'), ('client', 'sslclient')):
            self.command('openssl', 'verify', '-x509_strict', '-purpose', purpose, '-CAfile',
                         journal / 'ca.crt', journal / name / 'tls.crt')
            self.assertEqual((journal / name / 'tls.key').stat().st_mode & 0o777, 0o600)
            self.assertFalse((journal / name / 'ca.key').exists())
        self.command('openssl', 'verify', '-verify_hostname', fixture.JOURNAL_SERVER,
            '-CAfile', journal / 'ca.crt', journal / 'server/tls.crt')
        identity = self.command('openssl', 'x509', '-in', journal / 'client/tls.crt', '-noout', '-ext', 'subjectAltName').stdout
        self.assertIn('URI:' + fixture.JOURNAL_WRITER, identity)
        self.assertEqual((journal / 'server').stat().st_mode & 0o777, 0o755)
        self.assertEqual((journal / 'client').stat().st_mode & 0o777, 0o700)
        original = self.snapshot(journal)
        self.install.journal()
        self.assertEqual(original, self.snapshot(journal))
        self.assertTrue(any(call.kwargs.get('root') for call in self.crypto.call_args_list))

    def test_middleware_leaf_is_reused_until_ca_changes_then_reissued(self):
        ca = self.state / 'tls'
        directory = self.state / 'middleware-tls'
        self.create_ca(ca)
        def leaf():
            self.install.leaf(directory, ca, 'host.docker.internal', 'DNS:host.docker.internal', 'serverAuth')
        leaf()
        original = self.snapshot(directory)
        leaf()
        self.assertEqual(original, self.snapshot(directory))
        self.create_ca(ca)
        leaf()
        self.assertNotEqual(original['tls.crt'], (directory / 'tls.crt').read_bytes())
        self.assertEqual((ca / 'ca.crt').read_bytes(), (directory / 'ca.crt').read_bytes())
        self.command('openssl', 'verify', '-x509_strict', '-verify_hostname', 'host.docker.internal',
                     '-CAfile', ca / 'ca.crt', directory / 'tls.crt')

    def test_mismatched_leaf_key_is_repaired_not_reused(self):
        self.install.journal()
        journal = self.state / 'journal'
        key = journal / 'client/tls.key'
        self.command('openssl', 'genpkey', '-algorithm', 'RSA', '-pkeyopt', 'rsa_keygen_bits:2048', '-out', key)
        mismatched = key.read_bytes()
        self.install.journal()
        self.assertNotEqual(mismatched, key.read_bytes())
        self.command('openssl', 'verify', '-x509_strict', '-purpose', 'sslclient',
                     '-CAfile', journal / 'ca.crt', journal / 'client/tls.crt')

    def test_partial_journal_ca_fails_without_replacing_existing_trust(self):
        self.create_ca(self.state / 'source')
        journal = self.state / 'journal'
        journal.mkdir()
        original = (self.state / 'source/ca.crt').read_bytes()
        (journal / 'ca.crt').write_bytes(original)
        with self.assertRaises(subprocess.CalledProcessError):
            self.install.journal()
        self.assertEqual((journal / 'ca.crt').read_bytes(), original)
        self.assertFalse((journal / 'ca.key').exists())


class OpenShellLauncherTest(unittest.TestCase):
    def mocked_main(self, action, root, **overrides):
        cf = root / 'cf'
        cf.mkdir(exist_ok=True)
        (cf / '.env').write_text('')
        config = root / 'demo.env'
        config.write_text('DEMO_AUDIT_DB_PASSWORD=local-test-password\nAI_GATEWAY_BASE_URL=https://provider.example/v1\nAI_GATEWAY_API_KEY=fixture-only\n')
        state = root / 'state'
        commands = []
        raw = current_cf_model()
        management = CanonicalManagement()
        def execute(command, **kwargs):
            command = [str(item) for item in command]
            commands.append((command, kwargs))
            output = ''
            if 'config' in command and '--format' in command:
                rendered = copy.deepcopy(raw)
                rendered['services']['ioc-scale-cf-demo-ce']['volumes'][0]['source'] = kwargs['env']['DEMO_CE_CONFIG_FILE']
                output = json.dumps(rendered)
            if command[:2] == ['docker', 'compose'] and 'ps' in command:
                output = command[-1] + '-fixture\n'
            if str(DEMO / 'bootstrap/provision.py') in command:
                option = lambda key: command[command.index(key) + 1]
                output = provision.provision(management, BOOTSTRAP_CONFIG, option('--project'), option('--output'),
                    timeout=0, defer_ce_association='--defer-ce-association' in command,
                    recover_mas_id=option('--recover-mas-id') if '--recover-mas-id' in command else None,
                    ce_template_path=option('--ce-template'), management_origin=option('--management-origin')) + '\n'
            return subprocess.CompletedProcess(command, 0, output, '')
        env = {'PATH': os.environ['PATH'], 'DEMO_ENV_FILE': str(config), 'DEMO_CFN_DEPLOYMENT_ROOT': str(cf),
               'NOA_OPENSHELL_STATE_DIRECTORY': str(state), 'DEMO_BUILD': 'false', **overrides}
        images = {'MEDIATION_CORE_IMAGE': 'core:fixture', 'OPENSHELL_MIDDLEWARE_IMAGE': 'middleware:fixture',
                  'OPERATOR_DOCKER_IMAGE': 'operator:fixture', 'FRONTEND_IMAGE': 'frontend:fixture'}
        with patch.dict(os.environ, env, clear=True), patch.object(sys, 'argv', ['noa_openshell.py', action]), \
                patch.object(launcher.subprocess, 'run', side_effect=execute), \
                patch.object(launcher, 'resolve_images', return_value=images), patch.object(launcher, 'Installation') as installation:
            launcher.main()
        return state, commands, installation

    def test_verification_queries_cf_scope_without_replacing_application_scope(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            state, _, _ = self.mocked_main('up', root)
            _, calls, _ = self.mocked_main('verify', root)
            _, options = next((command, options) for command, options in calls
                              if str(DEMO / 'verification/verify_openshell.py') in command)
            self.assertEqual(options['env']['COMPOSE_PROJECT_NAME'], launcher.CF_PROJECT)
            self.assertEqual(options['env']['OXP_CLICKHOUSE_CONTAINER'], 'clickhouse-server-fixture')
            settings = launcher.load_environment([state / 'installation.env'])
            self.assertEqual(settings['COMPOSE_PROJECT_NAME'], launcher.PROJECT)

    def test_up_generates_installation_and_uses_same_middleware_before_gateway_then_controller(self):
        with tempfile.TemporaryDirectory() as directory:
            state, calls, fixture_class = self.mocked_main('up', Path(directory))
            self.assertEqual(fixture_class.return_value.prepare.call_count, 1)
            self.assertEqual(fixture_class.return_value.start_gateway.call_count, 1)
            settings = launcher.load_environment([state / 'installation.env'])
            self.assertEqual(settings['RUNTIME_ADAPTER'], 'openshell')
            self.assertEqual(settings['OPENSHELL_MIDDLEWARE_PORT'], '15091')
            self.assertEqual(settings['FRONTEND_IMAGE'], 'frontend:fixture')
            self.assertEqual(settings['FRONTEND_PORT'], '18191')
            self.assertEqual(settings['DOCKER_DEFAULT_PLATFORM'], '')
            self.assertEqual(settings['AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL'], 'false')
            self.assertEqual(json.loads((state / 'identities.yaml').read_text())['mas_id'], 'fresh-mas-id')
            self.assertEqual(settings['DEMO_CE_CONFIG_FILE'], str((state / 'provisioning/ce-config.json').resolve()))
            self.assertEqual(json.loads((state / 'provisioning/provisioning-receipt.json').read_text())['state'], 'complete')
            bootstrap = [i for i, (command, _) in enumerate(calls) if str(DEMO / 'bootstrap/provision.py') in command]
            ce = next(i for i, (command, _) in enumerate(calls) if command[-1] == 'ioc-scale-cf-demo-ce' and 'up' in command)
            cfn = next(i for i, (command, _) in enumerate(calls) if 'up' in command and 'ioc-scale-cf-mgmt-svc' in command)
            self.assertLess(cfn, bootstrap[0])
            self.assertLess(bootstrap[0], ce)
            self.assertLess(ce, bootstrap[1])
            self.assertIn('--defer-ce-association', calls[bootstrap[0]][0])
            self.assertNotIn('--defer-ce-association', calls[bootstrap[1]][0])
            self.assertFalse(any('ensure' in command or '--adapter' in command for command, _ in calls if 'provision.py' in ' '.join(command)))
            self.assertEqual((state / 'installation.env').stat().st_mode & 0o777, 0o600)
            self.assertFalse((state / 'cf.compose.json').read_text().find('container_name') >= 0)
            stage = next(i for i, (command, _) in enumerate(calls) if command[-1] == 'openshell-middleware')
            enroll = next(i for i, (command, _) in enumerate(calls) if command[-2:] == [str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), 'up'])
            ui = next(i for i, (command, _) in enumerate(calls) if command[-1] == 'demo-noa-ui')
            self.assertLess(stage, enroll)
            self.assertLess(enroll, ui)
            frontend = next(i for i, (command, _) in enumerate(calls) if command[-1] == 'frontend')
            self.assertLess(enroll, frontend)
            self.assertFalse(any('down' in command or '--volumes' in command or '--remove-orphans' in command for command, _ in calls))

    def test_frontend_image_is_built_or_pulled_with_selected_mode(self):
        for overrides, operation in (({'DEMO_BUILD': 'true', 'GITHUB_TOKEN': 'fixture'}, 'build'),
                                     ({'DEMO_IMAGES': 'pull'}, 'pull')):
            with self.subTest(operation=operation), tempfile.TemporaryDirectory() as directory:
                _, calls, _ = self.mocked_main('up', Path(directory), **overrides)
                self.assertTrue(any(command[:2] == ['docker', operation] and 'frontend:fixture' in command for command, _ in calls))

    def test_application_build_platform_is_explicit_and_cf_default_cannot_override_it(self):
        for selected in (None, '', 'linux/amd64', 'linux/arm64'):
            with self.subTest(platform=selected), tempfile.TemporaryDirectory() as directory:
                overrides = {'DEMO_BUILD': 'true', 'GITHUB_TOKEN': 'fixture',
                    'DOCKER_DEFAULT_PLATFORM': 'linux/amd64'}
                if selected is not None:
                    overrides['DEMO_PLATFORM'] = selected
                state, calls, _ = self.mocked_main('up', Path(directory), **overrides)
                application = next(command for command, _ in calls
                    if command[:2] == ['docker', 'build'] and '--target' in command
                    and command[command.index('--target') + 1] == 'openshell')
                self.assertEqual(application.count('--platform'), 1)
                self.assertEqual(application[application.index('--platform') + 1], selected or 'linux/amd64')
                settings = launcher.load_environment([state / 'installation.env'])
                self.assertEqual(settings.get('DEMO_PLATFORM'), selected)
                self.assertEqual(settings['DOCKER_DEFAULT_PLATFORM'], '')
                for command, options in calls:
                    if command[:2] == ['docker', 'build'] and '--secret' in command:
                        self.assertNotIn('--platform', command)
                        self.assertNotIn('DOCKER_DEFAULT_PLATFORM', options['env'])
                    if command[-2:] == [str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), 'up']:
                        self.assertNotIn('DOCKER_DEFAULT_PLATFORM', options['env'])
                        self.assertEqual(options['env'].get('DEMO_PLATFORM'), selected)

    def test_generated_journal_tls_and_frontend_port_override_stale_compose_environment(self):
        with tempfile.TemporaryDirectory() as directory:
            _, calls, _ = self.mocked_main('up', Path(directory),
                BFF_GRPC_ALLOW_INSECURE_LOCAL='true', AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL='true', FRONTEND_PORT='5175')
            for command, options in calls:
                if command[-1] in ('mediation-core', 'openshell-middleware', 'frontend'):
                    self.assertEqual(options['env']['BFF_GRPC_ALLOW_INSECURE_LOCAL'], 'false')
                    self.assertEqual(options['env']['AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL'], 'false')
                    self.assertEqual(options['env']['FRONTEND_PORT'], '18191')

    def test_up_bounds_subprocesses_pulls_and_compose_health_waits(self):
        with tempfile.TemporaryDirectory() as directory:
            _, calls, _ = self.mocked_main('up', Path(directory),
                DEMO_COMMAND_TIMEOUT='300', DEMO_PULL_TIMEOUT='90', DEMO_WAIT_TIMEOUT='60')
            for command, options in calls:
                self.assertGreater(options['timeout'], 0)
                if command[:2] == ['docker', 'pull']:
                    self.assertEqual(options['timeout'], 90)
                if command[:2] == ['docker', 'compose'] and '--wait' in command:
                    self.assertEqual(command[command.index('--wait-timeout') + 1], '60')
                if command[:2] == ['docker', 'compose'] and '--profile' in command and 'up' in command:
                    self.assertEqual(command[command.index('--pull') + 1], 'never')

    def test_controller_reads_application_compose_inputs_only_from_protected_runtime(self):
        with tempfile.TemporaryDirectory() as directory:
            state, calls, _ = self.mocked_main('up', Path(directory), DOCKER_DEFAULT_PLATFORM='linux/amd64')
            command, options = next((command, options) for command, options in calls
                if command[-2:] == [str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), 'up'])
            self.assertEqual(Path(options['env']['RUNTIME_ENV']), (state / 'installation.env').resolve())
            self.assertNotIn('DOCKER_DEFAULT_PLATFORM', options['env'])
            self.assertFalse(any(key.startswith('COMPOSE_') for key in options['env']))
            settings = launcher.load_environment([state / 'installation.env'])
            self.assertEqual(settings['COMPOSE_PROJECT_NAME'], launcher.PROJECT)
            self.assertEqual(settings['DOCKER_DEFAULT_PLATFORM'], '')

    def test_doctor_passes_platform_override_without_writing_state_or_starting(self):
        with tempfile.TemporaryDirectory() as directory:
            state, calls, fixture_class = self.mocked_main('doctor', Path(directory), DEMO_COMPOSE_OVERRIDE='/fixture/isolated.yaml')
            self.assertFalse(state.exists())
            self.assertFalse(fixture_class.called)
            self.assertEqual(len(calls), 1)
            self.assertIn('/fixture/isolated.yaml', calls[0][0])
            self.assertNotIn('up', calls[0][0])

    def test_switch_rejects_unrelated_legacy_source_and_never_stops_it(self):
        calls = []
        def run(command, **kwargs):
            calls.append(command)
            output = 'container-id' if 'ps' in command else json.dumps([{'Config': {'Labels': {
                'com.docker.compose.service': 'envoy',
                'com.docker.compose.project': 'ioc-scale-cf-deployment',
                'com.docker.compose.project.config_files': '/unrelated/compose.yaml',
                'com.docker.compose.project.working_dir': '/unrelated'}}}])
            return subprocess.CompletedProcess(command, 0, output, '')
        with tempfile.TemporaryDirectory() as directory:
            owner = Path(directory) / 'owner.env'
            owner.write_text('RUNTIME_ADAPTER=envoy\n')
            with self.assertRaisesRegex(ValueError, 'unrelated'):
                launcher.switch_from_legacy({'DEMO_ENV_FILE': str(owner)}, run, Path('/fixture/cf'))
        self.assertTrue(all('down' not in command for command in calls))

    def test_switch_retires_only_proven_native_scope_and_checks_running_remainder(self):
        for adapter in ('envoy', 'shadi'):
            for remains in (False, True):
                with self.subTest(adapter=adapter, remains=remains), tempfile.TemporaryDirectory() as directory:
                    owner = Path(directory).resolve() / 'owner.env'
                    cf = Path('/fixture/cf')
                    files = [str(cf / 'docker-compose.yml'), str(DEMO / 'compose/compose.yaml'),
                             str(DEMO / f'compose/compose.{adapter}.yaml')]
                    expected = [*files, str(launcher.RECIPE)]
                    owner.write_text(f'RUNTIME_ADAPTER={adapter}\nCOMPOSE_PROJECT_NAME=ioc-scale-cf-deployment\n'
                        f'COMPOSE_FILE={os.pathsep.join(files)}\nRUNTIME_STATE_DIRECTORY=/fixture/state\n')
                    entry = {'project': 'ioc-scale-cf-deployment', 'environment_file': str(owner),
                             'project_directory': str(cf), 'files': expected, 'output_directory': '/fixture/output'}
                    labels = {'com.docker.compose.project': entry['project'],
                              'com.docker.compose.service': 'envoy' if adapter == 'envoy' else 'agentbridge',
                              'com.docker.compose.oneoff': 'False',
                              'com.docker.compose.project.working_dir': str(cf),
                              'com.docker.compose.project.config_files': ','.join(expected +
                                  ['/fixture/output/generations/current/compose.override.json'])}
                    services = ('demo-noa-ui', 'noa', 'noa-moderator', 'noa-schedule-agent',
                                'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp',
                                'mcp-ingress-guard', 'mcp-network')
                    containers = {'owned': labels, **{service: dict(labels,
                        **{'com.docker.compose.service': service,
                           'com.docker.compose.project.config_files': ','.join(expected)}) for service in services},
                        'cf': {'com.docker.compose.service': 'ioc-scale-cfn-svc',
                               'com.docker.compose.project.config_files': '/independent/cf.yaml'}}
                    calls, retired = [], False
                    def run(command, **kwargs):
                        nonlocal retired
                        calls.append((command, kwargs))
                        output = ''
                        if command[:2] == ['docker', 'ps']:
                            self.assertIn('-q' if retired else '-aq', command)
                            self.assertEqual(command[-1], 'label=com.docker.compose.project=ioc-scale-cf-deployment')
                            output = '\n'.join(containers if not retired else (['owned', 'cf'] if remains else ['cf']))
                        elif command[:2] == ['docker', 'inspect']:
                            output = json.dumps([{'Config': {'Labels': containers[key]}} for key in command[2:]])
                        elif command[:2] == ['docker', 'info']:
                            output = 'engine'
                        elif 'down' in command:
                            retired = True
                            self.assertEqual(command[-4:], ['noa', 'down', adapter, 'docker'])
                            self.assertEqual(kwargs['env']['DEMO_ENV_FILE'], str(owner))
                            self.assertNotIn('RUNTIME_ENV', kwargs['env'])
                            self.assertNotIn('COMPOSE_PROJECT_NAME', kwargs['env'])
                        return subprocess.CompletedProcess(command, 0, output, '')
                    reader = SimpleNamespace(locator={'engine_id': 'engine', 'transport': {}},
                                             manifest=lambda: {'deployments': [entry]})
                    with patch.object(launcher, 'StateReader', return_value=reader):
                        if remains:
                            with self.assertRaisesRegex(ValueError, 'left owned'):
                                launcher.switch_from_legacy({'DEMO_ENV_FILE': str(owner)}, run, cf)
                        else:
                            launcher.switch_from_legacy({'DEMO_ENV_FILE': str(owner)}, run, cf)
                    self.assertEqual(sum('down' in command for command, _ in calls), 1)

    def test_switch_rejects_foreign_removal_candidates_before_down(self):
        for service, stopped in (('demo-noa-ui', False), ('demo-noa-ui', True),
                                 ('mcp-ingress-guard', False), ('mcp-network', True),
                                 ('noa-schedule-agent', True)):
            with self.subTest(service=service, stopped=stopped), tempfile.TemporaryDirectory() as directory:
                owner = Path(directory).resolve() / 'owner.env'
                cf = Path('/fixture/cf')
                files = [str(cf / 'docker-compose.yml'), str(DEMO / 'compose/compose.yaml'),
                         str(DEMO / 'compose/compose.envoy.yaml')]
                expected = [*files, str(launcher.RECIPE)]
                owner.write_text('RUNTIME_ADAPTER=envoy\nCOMPOSE_PROJECT_NAME=ioc-scale-cf-deployment\n'
                    f'COMPOSE_FILE={os.pathsep.join(files)}\nRUNTIME_STATE_DIRECTORY=/fixture/state\n')
                entry = {'project': 'ioc-scale-cf-deployment', 'environment_file': str(owner),
                         'project_directory': str(cf), 'files': expected, 'output_directory': '/fixture/output'}
                labels = {'com.docker.compose.project': entry['project'], 'com.docker.compose.service': 'envoy',
                          'com.docker.compose.oneoff': 'False', 'com.docker.compose.project.working_dir': str(cf),
                          'com.docker.compose.project.config_files': ','.join(expected)}
                containers = {'owned': labels, 'foreign': dict(labels, **{'com.docker.compose.service': service,
                    'com.docker.compose.project.config_files': '/another-checkout/compose.yaml'})}
                calls, retired = [], False
                def run(command, **kwargs):
                    nonlocal retired
                    calls.append(command)
                    output = ''
                    if command[:2] == ['docker', 'ps']:
                        ids = ['owned'] if stopped and '-q' in command else list(containers)
                        output = '' if retired else '\n'.join(ids)
                    elif command[:2] == ['docker', 'inspect']:
                        output = json.dumps([{'Config': {'Labels': containers[key]}} for key in command[2:]])
                    elif command[:2] == ['docker', 'info']:
                        output = 'engine'
                    elif 'down' in command:
                        retired = True
                    return subprocess.CompletedProcess(command, 0, output, '')
                reader = SimpleNamespace(locator={'engine_id': 'engine', 'transport': {}},
                                         manifest=lambda: {'deployments': [entry]})
                with patch.object(launcher, 'StateReader', return_value=reader):
                    with self.assertRaisesRegex(ValueError, 'unrelated native NOA container'):
                        launcher.switch_from_legacy({'DEMO_ENV_FILE': str(owner)}, run, cf)
                self.assertFalse(any('down' in command for command in calls))

    def test_isolated_render_preserves_explicit_scoped_recovery_volume(self):
        name = launcher.CF_PROJECT + '_ioc_scale_db_data_recovery'
        raw = {'services': {}, 'volumes': {'ioc_scale_db_data_recovery': {'name': name}}}
        self.assertEqual(launcher.isolate_platform(raw)['volumes']['ioc_scale_db_data_recovery']['name'], name)
        self.assertEqual(raw['volumes']['ioc_scale_db_data_recovery']['name'], name)

    def test_unsupported_infra_and_action_fail_before_docker(self):
        for args in (('noa', 'up', 'openshell', 'mini-kube'), ('noa', 'mcp-verify', 'openshell', 'docker')):
            with self.subTest(args=args):
                result = subprocess.run(['bash', str(ROOT / 'scripts/demos/demo.sh'), *args],
                                        cwd=ROOT, env=dict(os.environ, PYTHON=sys.executable), capture_output=True, text=True)
                self.assertEqual(result.returncode, 2)

    def test_images_use_shared_resolver_not_a_demo_fork(self):
        images = launcher.resolve_images(dict(os.environ, DEMO_IMAGES='pull', CF_REGISTRY='registry.example.test/team',
            ENFORCEMENT_OPENSHELL_TAG='approved', OPENSHELL_MIDDLEWARE_IMAGE=''))
        self.assertEqual(images['OPENSHELL_MIDDLEWARE_IMAGE'],
                         'registry.example.test/team/ioc-scaling-enforcement-proxy-openshell-middleware:approved')
        self.assertTrue(images['FRONTEND_IMAGE'].startswith('registry.example.test/team/'))

    def test_cleanup_refuses_unrecorded_scope(self):
        with tempfile.TemporaryDirectory() as directory:
            for action in ('down', 'status'):
                result = subprocess.run([sys.executable, str(ROOT / 'scripts/demos/noa_openshell.py'), action],
                    env=dict(os.environ, NOA_OPENSHELL_STATE_DIRECTORY=directory), capture_output=True, text=True)
                self.assertEqual(result.returncode, 2)
                self.assertIn('refusing unscoped', result.stderr)

    def test_verification_cannot_stop_services_without_coordination(self):
        result = subprocess.run([sys.executable, str(DEMO / 'verification/verify_openshell.py')],
            env=dict(os.environ, NOA_OPENSHELL_ALLOW_OUTAGE_TESTS='false'), capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Coordinate live verification', result.stderr)


class IndependentToolReceiptTest(unittest.TestCase):
    def test_native_entrypoint_observes_the_actual_upstream_mcp_server(self):
        runtime = load('noa_openshell_runtime_entrypoint', DEMO / 'runtime/noa_demo/openshell.py')
        server = ModuleType('noa_trip_planner.tooling.mcp_server')
        server.mcp = SimpleNamespace(middleware=[])
        started = []
        entrypoint = SimpleNamespace(load=lambda: lambda: started.append(True))
        with patch.dict(sys.modules, {'noa_trip_planner.tooling.mcp_server': server}), \
                patch.dict(os.environ, {'AGENT_ROLE': 'mcp'}), \
                patch.object(runtime, 'instrument_tools') as instrument, \
                patch.object(runtime, 'entry_points', return_value=[entrypoint]):
            runtime.main()
        instrument.assert_called_once_with(server.mcp)
        self.assertEqual(started, [True])

    def test_receipt_counts_real_native_tool_entry_and_failure(self):
        runtime = load('noa_openshell_runtime', DEMO / 'runtime/noa_demo/openshell.py')
        server = SimpleNamespace(middleware=[])
        async def call_next(context):
            if context.method == 'tools/call' and context.fail:
                raise RuntimeError('native tool failed')
            return 'native result'
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'receipt.json'
            runtime.instrument_tools(server, path)
            receive = server.middleware[0]
            initial = json.loads(path.read_text())
            self.assertEqual(initial['count'], 0)
            self.assertEqual(asyncio.run(receive(SimpleNamespace(method='tools/call', fail=False), call_next)), 'native result')
            with self.assertRaises(RuntimeError):
                asyncio.run(receive(SimpleNamespace(method='tools/call', fail=True), call_next))
            asyncio.run(receive(SimpleNamespace(method='server/discover'), call_next))
            self.assertEqual(json.loads(path.read_text()), dict(initial, count=2))


class NativeEvidenceTest(unittest.TestCase):
    def test_replaced_sandbox_is_a_readiness_failure_not_an_unhandled_lookup(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory).resolve()
            canonical_fixture(state / 'provisioning')
            identity = launcher.OpenShellIdentity(state / 'provisioning', launcher.PROJECT)
            projected = state / 'identities.yaml'
            projected.write_text(json.dumps(identity.projection()))
            (state / 'installation.env').write_text('RUNTIME_ADAPTER=openshell\n'
                f'COMPOSE_PROJECT_NAME={launcher.PROJECT}\nDEMO_IDENTITY_DIRECTORY={state / "provisioning"}\n'
                f'RUNTIME_IDENTITY_FILE={projected}\n')
            inspection = [{'Config': {'Env': ['OPENSHELL_MIDDLEWARE_CONFIG=/config.json']}}]
            config = {'sandboxes': [{'mas_id': identity.mas_id,
                'agent_id': identity.aliases['noa-moderator'], 'sandbox_id': 'replaced'}]}
            with patch.dict(os.environ, NOA_OPENSHELL_STATE_DIRECTORY=str(state)), \
                    patch.object(verification.Runtime, 'service', return_value='owned'), \
                    patch.object(verification.Runtime, 'cli', return_value=SimpleNamespace(stdout='{"sandboxes":[]}')), \
                    patch.object(verification, 'run', return_value=SimpleNamespace(stdout=json.dumps(inspection))), \
                    patch.object(verification, 'container_file', return_value=config):
                with self.assertRaisesRegex(AssertionError, 'inventory changed'):
                    verification.Runtime()

    def test_focused_probe_keeps_its_a2a_gate_and_never_masks_authorization_failure(self):
        records, spans = [], []
        for index, (source, destination, protocol) in enumerate(sorted(evidence.canonical_routes(self.identity)), 1):
            if protocol == 'mcp' and destination == self.identity.aliases['noa-mcp'] and source == self.identity.aliases['noa-concierge-agent']:
                continue
            span = f'{index:016x}'
            spans.append({'TraceId': 'a' * 32, 'SpanId': span})
            records.append({'auditRecordId': str(index), 'traceId': 'a' * 32, 'spanId': span,
                'masId': self.identity.mas_id, 'sourceAgentId': source, 'destinationAgentId': destination,
                'protocol': protocol, 'extra': {'ioc.adapter': 'openshell_middleware'},
                'returnedDisposition': 'DISPOSITION_ACTION_ALLOW', 'middlewareAuthorization': {'context': {
                    'evaluationId': str(index), 'requestId': str(index), 'gatewayId': 'gateway',
                    'sandboxId': source, 'method': 'POST', 'scheme': 'http', 'host': 'peer', 'path': '/', 'port': 80}}})
        after = {role: {'instance_id': value['instance_id'], 'count': value['count'] + 1}
                 for role, value in self.before.items()}
        evidence.validate_call(records, spans, 'noa-moderator', 'noa-schedule-agent', 'a2a', identity=self.identity)
        with self.assertRaisesRegex(AssertionError, 'Missing actual native route'):
            evidence.validate_allowed(records, spans, self.before, after, identity=self.identity)
        with self.assertRaisesRegex(AssertionError, 'Missing actual native route'):
            evidence.validate_call([r for r in records if r['protocol'] != 'a2a'], spans,
                                   'noa-moderator', 'noa-schedule-agent', 'a2a', identity=self.identity)
        records[0]['degradationReason'] = 'cf_timeout'
        with self.assertRaises(AssertionError):
            evidence.validate_call(records, spans, 'noa-moderator', 'noa-schedule-agent', 'a2a', identity=self.identity)

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        canonical_fixture(directory.name)
        self.identity = launcher.OpenShellIdentity(directory.name, launcher.PROJECT)
        source, destination = self.identity.route('noa-moderator', 'noa-schedule-agent')
        self.spans = [{'TraceId': 'a' * 32, 'SpanId': 'b' * 16}]
        self.record = {'auditRecordId': 'record', 'traceId': 'a' * 32, 'spanId': 'b' * 16,
            'masId': self.identity.mas_id, 'sourceAgentId': source, 'destinationAgentId': destination, 'protocol': 'a2a',
            'extra': {'ioc.adapter': 'openshell_middleware'}, 'returnedDisposition': 'DISPOSITION_ACTION_BLOCK',
            'middlewareAuthorization': {'context': {'evaluationId': 'eval', 'requestId': 'request', 'gatewayId': 'gateway',
                'sandboxId': 'actual-sandbox', 'method': 'POST', 'scheme': 'http', 'host': 'real', 'port': 8000, 'path': '/schedule_agent/message:send'}}}
        self.before = {role: {'instance_id': role, 'count': 1} for role in (*evidence.AGENTS, 'mcp')}

    def test_content_denial_needs_native_ref_cf_block_and_no_execution(self):
        evidence.validate_block([self.record], self.spans, self.before, self.before, 'noa-schedule-agent', 'a2a', identity=self.identity)
        for records, spans, after in (([], self.spans, self.before), ([self.record], [], self.before),
            ([dict(self.record, returnedDisposition='DISPOSITION_ACTION_ALLOW')], self.spans, self.before),
            ([dict(self.record, degradationReason='cf_error')], self.spans, self.before),
            ([self.record], self.spans, dict(self.before, **{'schedule-agent': {'instance_id': 'schedule-agent', 'count': 2}}))):
            with self.subTest(records=records), self.assertRaises(AssertionError):
                evidence.validate_block(records, spans, self.before, after, 'noa-schedule-agent', 'a2a', identity=self.identity)

    def test_native_ref_must_match_exact_span_not_just_trace(self):
        with self.assertRaises(AssertionError):
            evidence.native_reference(self.record, [{'TraceId': 'a' * 32, 'SpanId': 'c' * 16}])

    def test_outage_requires_classified_failure_and_stable_execution_receipts(self):
        record = dict(self.record, returnedDisposition='DISPOSITION_ACTION_UNSPECIFIED', degradationReason='posture=fail_closed trigger=cf_timeout')
        evidence.validate_cf_outage([record], self.spans, self.before, self.before, identity=self.identity)
        with self.assertRaises(AssertionError):
            evidence.validate_cf_outage([self.record], self.spans, self.before, self.before, identity=self.identity)
        changed = dict(self.before, mcp={'instance_id': 'restarted', 'count': 1})
        with self.assertRaises(AssertionError):
            evidence.validate_cf_outage([record], self.spans, self.before, changed, identity=self.identity)

    def test_concurrency_rejects_shared_sessions_references_and_request_ids(self):
        first = {'session_id': 'native-1', 'qualification': {'references': [['a', 'b']], 'requests': [['gateway', 'sandbox', 'request']]}}
        second = {'session_id': 'native-2', 'qualification': {'references': [['c', 'd']], 'requests': [['gateway', 'sandbox', 'request-2']]}}
        evidence.validate_concurrent([first, second])
        for invalid in (dict(second, session_id=first['session_id']),
                        dict(second, qualification=dict(second['qualification'], references=[['a', 'b']])),
                        dict(second, qualification=dict(second['qualification'], requests=[['gateway', 'sandbox', 'request']]))):
            with self.assertRaises(AssertionError):
                evidence.validate_concurrent([first, invalid])


if __name__ == '__main__':
    unittest.main()
