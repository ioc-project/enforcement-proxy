# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Offline NOA OpenShell contracts. No Docker processes or live CF calls."""
import asyncio
from copy import deepcopy
from contextlib import redirect_stderr, redirect_stdout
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
from openshell_identity import OpenShellIdentity, SERVICES

PROJECT = json.loads((DEMO / 'cf-contract.json').read_text())['project']


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


launcher = load('noa_openshell_launcher', ROOT / 'scripts/demos/noa_openshell.py')
configuration = load('noa_openshell_configuration', ROOT / 'scripts/demos/configure_noa.py')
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
    provision.provision(api, BOOTSTRAP_CONFIG, PROJECT, directory, timeout=0,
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


class OpenShellVerifierConfigurationTest(unittest.TestCase):
    def test_ui_requests_use_owner_port_not_import_or_process_environment(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory).resolve()
            canonical_fixture(state / 'provisioning')
            owner = state / 'owner.env'
            for setting, expected in (('NOA_UI_PORT=18190\n', 18190), ('', 18090), ('NOA_UI_PORT=\n', 18090)):
                with self.subTest(setting=setting):
                    owner.write_text('RUNTIME_ADAPTER=openshell\n'
                        f'COMPOSE_PROJECT_NAME={PROJECT}\nDEMO_IDENTITY_DIRECTORY={state / "provisioning"}\n'
                        f'RUNTIME_IDENTITY_FILE={state / "provisioning/identities.json"}\n'
                        f'DEMO_CANONICAL_IDENTITY_FILE={state / "provisioning/identities.json"}\n'
                        f'RUNTIME_IDENTITY_RECEIPT={state / "provisioning/provisioning-receipt.json"}\n' + setting)
                    original = owner.read_bytes()
                    with patch.dict(os.environ, DEMO_ENV_FILE=str(owner), NOA_UI_PORT='19000',
                                    NOA_DEMO_BASE_URL='http://stale-service:19001'), \
                            patch.object(verification.native, 'BASE', 'http://import-time-default:18090'), \
                            patch.object(verification.Runtime, 'service', side_effect=RuntimeError('stop before Docker')):
                        with self.assertRaisesRegex(RuntimeError, 'stop before Docker'):
                            verification.Runtime()
                        with patch.object(verification.native, 'urlopen', return_value=BytesIO(b'{"status":"ready"}')) as http:
                            self.assertEqual(verification.native.request('/healthz'), {'status': 'ready'})
                        self.assertEqual(http.call_args.args[0].full_url, f'http://127.0.0.1:{expected}/healthz')
                    self.assertEqual(owner.read_bytes(), original)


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
        runtime.state_directory, runtime.project = Path('/private/owned-state'), PROJECT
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


class OpenShellConfigurationTest(unittest.TestCase):
    def test_five_native_workloads_and_only_existing_canonical_identities(self):
        source = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())
        with tempfile.TemporaryDirectory() as directory:
            canonical_fixture(directory)
            identity = OpenShellIdentity(Path(directory) / 'identities.json', PROJECT, receipt=Path(directory) / 'provisioning-receipt.json')
            original = (Path(directory) / 'identities.json').read_bytes()
            identities = identity.projection()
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
        for name in SERVICES:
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

    def test_browser_ingress_is_routing_only_and_uses_the_shared_ui_port(self):
        source = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())
        ui = source['services']['demo-noa-ui']
        self.assertEqual(ui['platform'], '${DEMO_PLATFORM}')
        self.assertEqual(ui['ports'], ['127.0.0.1:${NOA_UI_PORT:-18090}:80'])
        self.assertNotIn('demo-noa-ui', SERVICES)
        config = (DEMO / 'openshell/ui.conf').read_text()
        self.assertIn('proxy_pass http://host.docker.internal:18830/', config)
        self.assertNotIn('auth_request', config)

    def test_native_a2a_targets_need_no_envoy_path_rewrite(self):
        source = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())
        targets = json.loads(source['services']['noa']['environment']['A2A_HTTP_URLS'])
        self.assertEqual(targets, {role: f'http://noa-{role.replace("_", "-")}:8000'
                                  for role in ('schedule_agent', 'itinerary_agent', 'concierge_agent')})
        self.assertEqual(source['services']['noa']['environment']['HTTP_CA_FILE'],
                         '/run/openshell-supervisor-ca/material/ca-bundle.crt')

    def test_shared_overlay_owns_backend_ce_and_stable_collector_networks(self):
        common = yaml.safe_load((DEMO / 'compose/compose.yaml').read_text())
        shared = {'postgres', 'mediation-core', 'frontend', 'ioc-scale-cf-demo-ce', 'otel-collector'}
        self.assertTrue(shared <= common['services'].keys())
        for adapter in ('envoy', 'shadi', 'openshell'):
            source = yaml.safe_load((DEMO / f'compose/compose.{adapter}.yaml').read_text())
            self.assertFalse(shared & source['services'].keys(), adapter)
        service = common['services']['ioc-scale-cf-demo-ce']
        self.assertEqual(set(service['environment']), {'CE_MAS_FILE', 'CE_CONTEXT_WAIT', 'CE_EVENT_SERVICE'})
        self.assertEqual(service['environment']['CE_MAS_FILE'], '/demo-state/mas-id')
        mount, = service['volumes']
        self.assertEqual(mount['source'], '${DEMO_IDENTITY_DIRECTORY:?set the canonical identity directory}')
        self.assertEqual(mount['target'], '/demo-state')
        self.assertTrue(mount['read_only'])
        self.assertFalse(mount['bind']['create_host_path'])
        collector = common['services']['otel-collector']
        self.assertEqual(set(collector['networks']), {'default', 'noa-moderator', 'noa-schedule',
                                                    'noa-itinerary', 'noa-concierge', 'noa-mcp'})
        for network in set(collector['networks']) - {'default'}:
            self.assertTrue(common['networks'][network]['internal'])
        self.assertEqual(common['services']['agentbridge']['user'],
                         '${NOA_RUNTIME_UID:-65532}:${NOA_RUNTIME_GID:-65532}')
        middleware = yaml.safe_load((DEMO / 'compose/compose.openshell.yaml').read_text())['services']['openshell-middleware']
        self.assertEqual(middleware['user'], '${NOA_RUNTIME_UID:?set by demo setup}:${NOA_RUNTIME_GID:?set by demo setup}')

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

    def test_gateway_compose_cannot_reload_the_cf_platform_from_ambient_env_files(self):
        install = fixture.Installation(Path('/private/native'), {
            'DOCKER_DEFAULT_PLATFORM': 'linux/amd64',
            'COMPOSE_ENV_FILES': '/cf/.env', 'COMPOSE_FILE': '/cf/compose.yaml',
            'COMPOSE_PROFILES': 'unrelated', 'PATH': '/usr/bin',
        }, {'OPERATOR_DOCKER_IMAGE': 'operator:fixture'})
        with patch.object(fixture.subprocess, 'run') as run:
            install.compose('config', '--quiet')
        environment = run.call_args.kwargs['env']
        self.assertFalse(any(key.startswith('COMPOSE_') or key == 'DOCKER_DEFAULT_PLATFORM'
                             for key in environment))
        self.assertEqual(environment['PATH'], '/usr/bin')

    def test_native_settings_preserve_shared_journal_selection_without_forking_backend(self):
        env = {'JOURNAL_TLS_DIRECTORY': '/shared/noa/journal',
               'AUDIT_JOURNAL_WRITER_IDENTITIES': 'spiffe://noa/journal/shared-writer',
               'DB_PASSWORD': 'shared-db', 'FRONTEND_PORT': '18091',
               'CF_ENFORCEMENT_ADDRESS': 'ioc-scale-cfn-svc:9003'}
        settings = fixture.installation_settings(env, Path('/private/nvidia'))
        for key in ('JOURNAL_TLS_DIRECTORY', 'AUDIT_JOURNAL_WRITER_IDENTITIES'):
            self.assertEqual(settings[key], env[key])
        self.assertFalse({'DB_PASSWORD', 'FRONTEND_PORT', 'CF_ENFORCEMENT_ADDRESS', 'RUNTIME_ADAPTER',
                          'RUNTIME_STATE_DIRECTORY', 'COMPOSE_PROJECT_NAME', 'DEMO_CE_CONFIG_FILE'} & settings.keys())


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

    def test_generated_writer_mismatch_is_rejected_before_credentials_change(self):
        for existing in (False, True):
            with self.subTest(existing=existing):
                self.install.env = {}
                if existing:
                    self.install.journal()
                original = self.snapshot(self.state)
                self.crypto.reset_mock()
                self.install.env['AUDIT_JOURNAL_WRITER_IDENTITIES'] = 'spiffe://noa/journal/other'
                with patch.object(self.install, 'run') as run:
                    for operation in (self.install.journal, self.install.prepare):
                        with self.assertRaisesRegex(ValueError, 'URI SAN must match'):
                            operation()
                    run.assert_not_called()
                self.crypto.assert_not_called()
                self.assertEqual(original, self.snapshot(self.state))
                if not existing:
                    self.assertFalse((self.state / 'journal').exists())

    def test_generated_writer_accepts_allowlist_membership_without_reissuing(self):
        self.install.journal()
        original = self.snapshot(self.state)
        self.install.env['AUDIT_JOURNAL_WRITER_IDENTITIES'] = (
            'spiffe://noa/journal/other, SPIFFE://IOC-NOA-OPENSHELL/journal/openshell-middleware ')
        self.install.journal()
        self.assertEqual(original, self.snapshot(self.state))

    def test_existing_shared_writer_is_checked_without_reissuing(self):
        self.install.journal()
        ca = self.state / 'journal'
        writer = 'spiffe://noa/journal/SharedWriter'
        self.install.leaf(ca / 'client', ca, 'shared-writer', 'URI:' + writer, 'clientAuth')
        (ca / 'ca.key').unlink()
        original = self.snapshot(ca)
        self.install.env['AUDIT_JOURNAL_WRITER_IDENTITIES'] = 'spiffe://other/writer, ' + writer
        self.install.journal()
        self.assertEqual(original, self.snapshot(ca))
        for disallowed in ('spiffe://noa/journal/sharedwriter', fixture.JOURNAL_WRITER, ' , '):
            with self.subTest(disallowed=disallowed):
                self.install.env['AUDIT_JOURNAL_WRITER_IDENTITIES'] = disallowed
                with self.assertRaisesRegex(ValueError, 'URI SAN must match'):
                    self.install.journal()
                self.assertEqual(original, self.snapshot(ca))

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

    def test_external_journal_validation_mounts_only_existing_read_only_trust(self):
        self.install.journal()
        journal = self.state / 'journal'
        (journal / 'ca.key').unlink()
        original = self.snapshot(journal)
        native_state = self.state / 'not-created-yet'
        install = fixture.Installation(native_state, {
            'JOURNAL_TLS_DIRECTORY': str(journal),
            'AUDIT_JOURNAL_WRITER_IDENTITIES': fixture.JOURNAL_WRITER,
        }, self.install.images)

        def run(*args, **kwargs):
            self.assertNotIn('-v', args)
            self.assertEqual(args.count('--mount'), 1)
            self.assertEqual(args[args.index('--mount') + 1],
                             f'type=bind,src={journal},dst={journal},readonly')
            self.assertNotIn(str(native_state), args)
            self.assertFalse(native_state.exists())
            return self.command('/bin/sh', *args[args.index('-ec'):])

        with patch.object(install, 'run', side_effect=run) as docker:
            install.validate_journal_writer()
            install.journal()
        self.assertEqual(docker.call_count, 3)
        self.assertFalse(native_state.exists())
        self.assertEqual(self.snapshot(journal), original)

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


class OpenShellSharedSetupTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.repo = self.root / 'repo'
        self.demo = self.repo / 'demos/docker-compose/noa'
        self.demo.mkdir(parents=True)
        shutil.copy(DEMO / 'cf-contract.json', self.demo / 'cf-contract.json')
        self.cf = self.root / 'cf'
        self.cf.mkdir()
        (self.cf / '.env').write_text('DB_PASSWORD=cf-database-only\n')
        self.owner = self.root / 'owner.env'
        self.runtime = self.root / 'native-runtime'
        self.nvidia = self.root / 'nvidia'
        self.journal = self.root / 'shared-journal'
        self.owner.write_text(f'RUNTIME_STATE_DIRECTORY={self.runtime}\n'
            f'NOA_OPENSHELL_STATE_DIRECTORY={self.nvidia}\nJOURNAL_TLS_DIRECTORY={self.journal}\n'
            'DB_PASSWORD=shared-audit-db\nFRONTEND_PORT=18091\nNOA_UI_PORT=18190\n'
            'AUDIT_JOURNAL_ADDRESS=mediation-core:8081\nAUDIT_JOURNAL_TLS_SERVER_NAME=mediation-core\n'
            'AUDIT_JOURNAL_WRITER_IDENTITIES=spiffe://noa/journal/shared-writer\n'
            'AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL=false\nBFF_GRPC_ALLOW_INSECURE_LOCAL=false\n'
            'CF_ENFORCEMENT_ADDRESS=ioc-scale-cfn-svc:9003\n')
        environment = patch.dict(os.environ, {'PATH': os.environ['PATH'], 'PYTHON': sys.executable,
            'PYTHONDONTWRITEBYTECODE': '1'}, clear=True)
        environment.start()
        self.addCleanup(environment.stop)

    def invoke(self, action):
        with patch.object(launcher, 'ROOT', self.repo), patch.object(launcher, 'DEMO', self.demo), \
                patch.dict(os.environ, DEMO_ENV_FILE=str(self.owner), DEMO_CFN_DEPLOYMENT_ROOT=str(self.cf)), \
                patch.object(sys, 'argv', ['noa_openshell.py', action]), \
                patch.object(launcher, 'Installation') as installation:
            launcher.main()
        return installation

    def test_flavor_changes_keep_one_owner_project_state_and_shared_database_ui(self):
        directory = self.demo / '.local/automatic'
        canonical_fixture(directory)
        artifacts = {name: (directory / name).read_bytes() for name in
                     ('identities.json', 'mas-id', 'ce-config.json', 'provisioning-receipt.json')}
        canonical = str(directory / 'identities.json')
        for adapter in ('envoy', 'openshell', 'shadi', 'openshell', 'envoy'):
            with self.subTest(adapter=adapter):
                context = configuration.configure(self.owner, self.repo, self.cf, adapter, require_identity=True)
                self.assertEqual(context['COMPOSE_PROJECT_NAME'], PROJECT)
                self.assertEqual(context['RUNTIME_CONTROLLER_PROJECT'], PROJECT)
                self.assertEqual(context['RUNTIME_CONTROLLER_NAME'], 'ioc-scale-demo-noa-enforcement-operator')
                self.assertEqual(context['RUNTIME_STATE_DIRECTORY'], str(self.runtime))
                self.assertEqual(context['NOA_RUNTIME_UID'], str(os.getuid()))
                self.assertEqual(context['NOA_RUNTIME_GID'], str(os.getgid()))
                self.assertEqual(context['DEMO_CANONICAL_IDENTITY_FILE'], canonical)
                expected = canonical
                self.assertEqual(context['RUNTIME_IDENTITY_FILE'], expected)
                self.assertEqual(context['DEMO_IDENTITY_DIRECTORY'], str(directory))
                self.assertEqual(context['DEMO_CE_CONFIG_FILE'], str(directory / 'ce-config.json'))
                self.assertEqual(context['COMPOSE_FILE'].split(os.pathsep), [
                    str(self.cf / 'docker-compose.yml'), str(self.demo / 'compose/compose.yaml'),
                    str(self.demo / f'compose/compose.{adapter}.yaml')])
                self.assertEqual(context['COMPOSE_ENV_FILES'], str(self.cf / '.env'))
                environment = configuration.execution_environment(self.owner, self.cf, context,
                    {'DB_PASSWORD': 'stale-shell', 'FRONTEND_PORT': '9999', 'JOURNAL_TLS_DIRECTORY': '/wrong/trust'})
                for key, value in {'DB_PASSWORD': 'shared-audit-db', 'FRONTEND_PORT': '18091',
                    'NOA_UI_PORT': '18190', 'JOURNAL_TLS_DIRECTORY': str(self.journal),
                    'AUDIT_JOURNAL_ADDRESS': 'mediation-core:8081',
                    'AUDIT_JOURNAL_TLS_SERVER_NAME': 'mediation-core',
                    'AUDIT_JOURNAL_WRITER_IDENTITIES': 'spiffe://noa/journal/shared-writer',
                    'AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL': 'false', 'BFF_GRPC_ALLOW_INSECURE_LOCAL': 'false',
                    'CF_ENFORCEMENT_ADDRESS': 'ioc-scale-cfn-svc:9003'}.items():
                    self.assertEqual(environment[key], value)
                owner = configuration.load([self.owner])
                self.assertEqual(owner['RUNTIME_ADAPTER'], adapter)
                self.assertEqual(owner['DEMO_CANONICAL_IDENTITY_FILE'], canonical)
                self.assertEqual(self.owner.stat().st_mode & 0o777, 0o600)
                self.assertEqual({name: (directory / name).read_bytes() for name in artifacts}, artifacts)
        self.assertFalse((self.nvidia / 'installation.env').exists())

    def test_openshell_preview_does_not_write_owner_or_create_another_installation(self):
        original = self.owner.read_bytes()
        context = configuration.configure(self.owner, self.repo, self.cf, 'openshell', preview=True)
        self.assertEqual(context['COMPOSE_PROJECT_NAME'], PROJECT)
        self.assertEqual(context['RUNTIME_STATE_DIRECTORY'], str(self.runtime))
        self.assertEqual(context['JOURNAL_TLS_DIRECTORY'], str(self.journal))
        self.assertEqual(self.owner.read_bytes(), original)
        for path in (self.runtime, self.nvidia, self.journal, self.demo / '.local'):
            self.assertFalse(path.exists())

    def test_external_yaml_uses_original_source_without_provisioning_receipt(self):
        source = self.repo / 'external-owner'
        canonical_fixture(source)
        data = json.loads((source / 'identities.json').read_text())
        identity = self.repo / 'identities.yaml'
        identity.write_text(yaml.safe_dump(data))
        original = identity.read_bytes()
        expected = OpenShellIdentity(identity, PROJECT)
        self.assertEqual(expected.mas_id, data['mas_id'])
        for adapter in ('envoy', 'openshell', 'shadi'):
            context = configuration.configure(self.owner, self.repo, self.cf, adapter,
                                              identity=identity, require_identity=True)
            self.assertEqual(context['RUNTIME_IDENTITY_FILE'], str(identity))
            self.assertEqual(context['RUNTIME_IDENTITY_RECEIPT'], '')
            self.assertEqual(context['DEMO_IDENTITY_DIRECTORY'], str(self.demo / '.local/external'))
            self.assertEqual(identity.read_bytes(), original)

    def test_cross_kind_equal_ids_keep_explicit_workload_roles(self):
        source = self.repo / 'external-owner'
        canonical_fixture(source)
        data = json.loads((source / 'identities.json').read_text())
        moderator = next(item['agent_id'] for item in data['workloads']
                         if item['workload_ref'].endswith('/service:noa-moderator'))
        next(item for item in data['workloads'] if item['kind'] == 'mcp_server')['mcp_server_id'] = moderator
        identity = self.repo / 'identities.yaml'
        identity.write_text(yaml.safe_dump(data))
        expected = OpenShellIdentity(identity, PROJECT)
        self.assertEqual(expected.role(moderator, f'compose:{PROJECT}/service:noa-moderator'), 'moderator')
        self.assertEqual(expected.role(moderator, f'compose:{PROJECT}/service:noa-mcp'), 'mcp')
        with self.assertRaises(ValueError):
            expected.role('wrong-id', f'compose:{PROJECT}/service:noa-mcp')
        configuration.configure(self.owner, self.repo, self.cf, 'openshell', identity=identity,
                                require_identity=True)

    def test_invalid_external_inputs_fail_before_creating_any_output(self):
        source = self.repo / 'external-owner'
        canonical_fixture(source)
        data = json.loads((source / 'identities.json').read_text())
        invalid = []
        for key, value in (('workspace', 'other'), ('mas_id', ''), ('mas_id', ' padded'),
                           ('mas_id', 42), ('external_destinations', []), ('workloads', [])):
            candidate = deepcopy(data)
            candidate[key] = value
            invalid.append(candidate)
        candidate = deepcopy(data)
        candidate['workloads'][0]['agent_id'] = 'bad\ncontrol'
        invalid.append(candidate)
        candidate = deepcopy(data)
        candidate['workloads'][-1]['mcp_server_id'] = ''
        invalid.append(candidate)
        candidate = deepcopy(data)
        candidate['workloads'][1] = candidate['workloads'][0]
        invalid.append(candidate)
        identity = self.repo / 'invalid.yaml'
        before = self.owner.read_bytes()
        for candidate in invalid:
            identity.write_text(yaml.safe_dump(candidate))
            with self.assertRaises(ValueError):
                configuration.configure(self.owner, self.repo, self.cf, 'openshell',
                                        identity=identity, require_identity=True)
            self.assertEqual(self.owner.read_bytes(), before)
            self.assertFalse((self.demo / '.local').exists())

    def test_helper_dispatches_only_native_setup_and_gateway_actions(self):
        original = self.owner.read_bytes()
        methods = {'prepare': 'prepare', 'gateway-up': 'start_gateway', 'gateway-down': 'down'}
        for action, method in methods.items():
            with self.subTest(action=action):
                installation = self.invoke(action)
                state, environment, images = installation.call_args.args
                self.assertEqual(state, self.nvidia)
                self.assertEqual(environment['DEMO_ENV_FILE'], str(self.owner))
                self.assertEqual(environment['COMPOSE_PROJECT_NAME'], PROJECT)
                self.assertEqual(environment['RUNTIME_STATE_DIRECTORY'], str(self.runtime))
                self.assertEqual(environment['DB_PASSWORD'], 'shared-audit-db')
                self.assertEqual(environment['FRONTEND_PORT'], '18091')
                self.assertEqual(images, {'OPERATOR_DOCKER_IMAGE': 'ioc-operator-docker:dev'})
                getattr(installation.return_value, method).assert_called_once_with()
                for other in set(methods.values()) - {method}:
                    getattr(installation.return_value, other).assert_not_called()
                self.assertEqual(self.owner.read_bytes(), original)
        self.assertFalse((self.nvidia / 'installation.env').exists())

    def test_validate_preserves_canonical_receipt_ce_and_exact_ids(self):
        directory = self.demo / '.local/automatic'
        canonical_fixture(directory)
        configuration.configure(self.owner, self.repo, self.cf, 'envoy', require_identity=True)
        original = {name: (directory / name).read_bytes() for name in
                    ('identities.json', 'mas-id', 'ce-config.json', 'provisioning-receipt.json')}
        owner = self.owner.read_bytes()
        installation = self.invoke('validate')
        projected = self.nvidia / 'identities.yaml'
        identity = OpenShellIdentity(Path(directory) / 'identities.json', PROJECT, receipt=Path(directory) / 'provisioning-receipt.json')
        self.assertFalse(projected.exists())
        self.assertEqual(identity.mas_id, 'fresh-mas-id')
        self.assertEqual(self.owner.read_bytes(), owner)
        self.assertEqual({name: (directory / name).read_bytes() for name in original}, original)
        installation.return_value.prepare.assert_not_called()
        installation.return_value.start_gateway.assert_not_called()
        installation.return_value.down.assert_not_called()

    def test_validate_rejects_incomplete_owned_provisioning(self):
        directory = self.demo / '.local/automatic'
        canonical_fixture(directory, deferred=True)
        with self.assertRaisesRegex(ValueError, 'complete owned canonical provisioning receipt'):
            self.invoke('validate')
        self.assertFalse((self.nvidia / 'identities.yaml').exists())

    def test_validate_rejects_receipt_artifact_drift_without_writing_projection(self):
        directory = self.demo / '.local/automatic'
        canonical_fixture(directory)
        (directory / 'mas-id').write_text('different-mas\n')
        with self.assertRaisesRegex(ValueError, 'artifact differs from its receipt'):
            self.invoke('validate')
        self.assertFalse((self.nvidia / 'identities.yaml').exists())

    def test_helper_rejects_shared_lifecycle_actions_before_setup(self):
        for action in ('up', 'down', 'verify', 'status', 'doctor'):
            with self.subTest(action=action), patch.object(sys, 'argv', ['noa_openshell.py', action]), \
                    patch.object(launcher, 'configure') as configure, redirect_stderr(StringIO()):
                with self.assertRaises(SystemExit) as result:
                    launcher.main()
                self.assertEqual(result.exception.code, 2)
                configure.assert_not_called()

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
    @staticmethod
    def response(record):
        return {key: deepcopy(value) for key, value in record.items() if key != 'middlewareAuthorization'} | {
            'auditRecordId': 'response-' + record['auditRecordId'],
            'middlewareResponseObservation': {
                'authorizationRecordId': record['auditRecordId'],
                'context': deepcopy(record['middlewareAuthorization']['context']),
                'statusCode': 200, 'bodyObserved': True, 'streamComplete': True,
                'terminal': 'MIDDLEWARE_SESSION_END_REASON_NORMAL'}}

    def healthy_records(self):
        records, spans = [], []
        for index, (source, destination, protocol) in enumerate(sorted(evidence.canonical_routes(self.identity)), 1):
            record = deepcopy(self.record)
            record.update(auditRecordId=str(index), spanId=f'{index:016x}', sourceAgentId=source,
                          destinationAgentId=destination, protocol=protocol,
                          returnedDisposition='DISPOSITION_ACTION_ALLOW')
            record['middlewareAuthorization']['context'].update(requestId=str(index), evaluationId=str(index))
            records.extend((record, self.response(record)))
            spans.append({'TraceId': record['traceId'], 'SpanId': record['spanId']})
        return records, spans

    def test_healthy_qualification_requires_every_linked_response(self):
        records, spans = self.healthy_records()
        after = {role: dict(value, count=value['count'] + 1) for role, value in self.before.items()}
        result = evidence.validate_allowed(records, spans, self.before, after, identity=self.identity)
        self.assertEqual(len(result['routes']), 10)
        for missing in ('all', 'one', 'repeated-route'):
            with self.subTest(missing=missing):
                incomplete = deepcopy(records)
                if missing == 'all':
                    incomplete = [r for r in incomplete if 'middlewareAuthorization' in r]
                elif missing == 'one':
                    incomplete.pop()
                else:
                    duplicate = deepcopy(records[0])
                    duplicate['auditRecordId'] = 'another-call'
                    duplicate['middlewareAuthorization']['context'].update(requestId='another', evaluationId='another')
                    incomplete.append(duplicate)
                with self.assertRaisesRegex(AssertionError, 'Missing linked response observations'):
                    evidence.validate_allowed(incomplete, spans, self.before, after, identity=self.identity)

    def test_healthy_qualification_rejects_duplicate_or_mismatched_responses(self):
        records, spans = self.healthy_records()
        for failure in ('duplicate', 'authorization_id', 'unknown', 'context', 'trace'):
            with self.subTest(failure=failure):
                invalid = deepcopy(records)
                response = invalid[1]['middlewareResponseObservation']
                if failure == 'duplicate':
                    invalid.append(deepcopy(invalid[1]))
                elif failure == 'authorization_id':
                    invalid[2]['auditRecordId'] = invalid[0]['auditRecordId']
                elif failure == 'unknown':
                    response['authorizationRecordId'] = 'unknown'
                elif failure == 'context':
                    response['context']['requestId'] = 'different'
                else:
                    invalid[1]['traceId'] = 'f' * 32
                with self.assertRaises(AssertionError):
                    evidence.validate_observations(invalid, spans, identity=self.identity)

    def test_healthy_qualification_requires_success_and_completed_capture(self):
        records, spans = self.healthy_records()
        after = {role: dict(value, count=value['count'] + 1) for role, value in self.before.items()}
        for change in ({'statusCode': 500, 'terminal': 'stream_error', 'streamComplete': False},
                       {'statusCode': 302}, {'statusCode': 199}, {'statusCode': None},
                       {'statusCode': '200'}, {'terminal': 'not_reported'}, {'terminal': None},
                       {'terminal': 'MIDDLEWARE_SESSION_END_REASON_UPSTREAM_ERROR'},
                       {'streamComplete': False}, {'bodyObserved': 'true'},
                       {'bodyObserved': False, 'streamComplete': True},
                       {'bodyObserved': False, 'streamComplete': False, 'responseForm': {'body': 'data'}}):
            with self.subTest(change=change):
                invalid = deepcopy(records)
                for record in invalid:
                    if response := record.get('middlewareResponseObservation'):
                        response.update(change)
                with self.assertRaises(AssertionError):
                    evidence.validate_allowed(invalid, spans, self.before, after, identity=self.identity)

    def test_healthy_qualification_accepts_normal_headers_only_responses(self):
        records, spans = self.healthy_records()
        for code in (200, 204):
            with self.subTest(code=code):
                for record in records:
                    if response := record.get('middlewareResponseObservation'):
                        response.update(statusCode=code)
                        response.pop('bodyObserved', None)
                        response.pop('streamComplete', None)
                result = evidence.validate_observations(records, spans, identity=self.identity)
                self.assertEqual(len(result['routes']), 10)

    def test_healthy_qualification_waits_for_response_delivery_but_stays_bounded(self):
        records, spans = self.healthy_records()
        authorizations = [record for record in records if 'middlewareAuthorization' in record]
        check = lambda rows, spans: evidence.validate_observations(rows, spans, identity=self.identity)
        with patch.object(verification.native, 'traces', return_value=spans), \
                patch.object(verification, 'audits', side_effect=[authorizations, records]) as audits, \
                patch.object(verification.time, 'sleep') as sleep:
            _, observed, _ = verification.evidence_for('session', check)
        self.assertEqual(observed, records)
        self.assertEqual(audits.call_count, 2)
        sleep.assert_called_once_with(1)
        with patch.object(verification.native, 'traces', return_value=spans), \
                patch.object(verification, 'audits', return_value=authorizations), \
                patch.object(verification.time, 'monotonic', side_effect=[0, 46]):
            with self.assertRaisesRegex(AssertionError, 'Missing linked response observations'):
                verification.evidence_for('session', check)

    def test_replaced_sandbox_is_a_readiness_failure_not_an_unhandled_lookup(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory).resolve()
            canonical_fixture(state / 'provisioning')
            identity = OpenShellIdentity(state / 'provisioning/identities.json', PROJECT, receipt=state / 'provisioning/provisioning-receipt.json')
            owner = state / 'owner.env'
            owner.write_text('RUNTIME_ADAPTER=openshell\n'
                f'COMPOSE_PROJECT_NAME={PROJECT}\nDEMO_IDENTITY_DIRECTORY={state / "provisioning"}\n'
                f'RUNTIME_IDENTITY_FILE={state / "provisioning/identities.json"}\n'
                f'DEMO_CANONICAL_IDENTITY_FILE={state / "provisioning/identities.json"}\n'
                f'RUNTIME_IDENTITY_RECEIPT={state / "provisioning/provisioning-receipt.json"}\n')
            inspection = [{'Config': {'Env': ['OPENSHELL_MIDDLEWARE_CONFIG=/config.json']}}]
            config = {'sandboxes': [{'mas_id': identity.mas_id,
                'workload_ref': f'compose:{PROJECT}/service:noa-moderator',
                'agent_id': identity.aliases['noa-moderator'], 'sandbox_id': 'replaced'}]}
            with patch.dict(os.environ, DEMO_ENV_FILE=str(owner), NOA_OPENSHELL_STATE_DIRECTORY=str(state)), \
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
        records += [self.response(record) for record in records]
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
        self.identity = OpenShellIdentity(Path(directory.name) / 'identities.json', PROJECT, receipt=Path(directory.name) / 'provisioning-receipt.json')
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
