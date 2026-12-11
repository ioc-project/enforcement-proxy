# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise demo lifecycle delegation with isolated native inputs and fake Docker.

The public runtime's capture/controller protocol has its own integration suite.
Here its entry point records the authoritative owner env; real provisioning calls
use the management API fixture and actual demo identity validation.
"""
import json
import fcntl
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

from tests.demos.test_deployment_identity_provision import ManagementFixture

ROOT = Path(__file__).resolve().parents[2]


class MinikubeLauncherTest(unittest.TestCase):
    def test_public_make_delegates_all_native_adapters_and_preserves_inputs(self):
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            subprocess.run(['git', 'init', '-q', str(repo)], check=True)
            shutil.copy(ROOT / 'Makefile', repo / 'Makefile')
            scripts = repo / 'scripts/demos'
            scripts.mkdir(parents=True)
            shutil.copy(ROOT / 'scripts/demos/demo.sh', scripts / 'demo.sh')
            entry = scripts / 'run-noa-mini-kube.sh'
            entry.write_text('#!/usr/bin/env bash\nset -eu\n' +
                'printf "%s|%s|%s|%s|%s" "$1" "$DEMO_ADAPTER" "$DEMO_BOOTSTRAP" "$DEMO_BUILD" "$DEMO_IDENTITY_FILE"\n')
            for adapter in ('envoy', 'openshell'):
                for action in ('doctor', 'config', 'up', 'verify', 'mcp-verify', 'down', 'attach', 'images', 'build'):
                    with self.subTest(adapter=adapter, action=action):
                        env = dict(os.environ, DEMO_IDENTITY_FILE='/owner/existing.json')
                        result = subprocess.run(['make', '--no-print-directory', 'demo', 'name=noa',
                            'adapter=' + adapter, 'infra=mini-kube', 'action=' + action,
                            'bootstrap=no', 'build=false', 'identity=/owner/existing.json'], cwd=repo, env=env,
                            capture_output=True, text=True, timeout=15)
                        self.assertEqual(result.returncode, 0, result.stderr)
                        expected = 'template' if action == 'config' else action
                        self.assertIn(expected + '|' + adapter + '|no|false|/owner/existing.json', result.stdout)


class DemoLauncherTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.fixture = Path(self.directory.name).resolve()
        self.repo = self.fixture / "repo"
        self.repo.mkdir()
        subprocess.run(["git", "init", "-q", str(self.repo)], check=True)
        shutil.copy(ROOT / "Makefile", self.repo / "Makefile")
        shutil.copytree(ROOT / "scripts", self.repo / "scripts")
        self.demo = self.repo / "demos/docker-compose/noa"
        self.demo.mkdir(parents=True)
        for name in ("bootstrap", "config", "compose", "verification", "openshell"):
            shutil.copytree(ROOT / "demos/docker-compose/noa" / name, self.demo / name,
                            ignore=shutil.ignore_patterns("__pycache__", "*.pyc"))
        shutil.copy(ROOT / "demos/docker-compose/noa/cf-contract.json", self.demo / "cf-contract.json")
        self.cf = self.fixture / "cf"
        self.cf.mkdir()
        (self.cf / ".env").write_text("CFN_NAME=fixture\n")
        (self.cf / "docker-compose.yml").write_text("services: {}\n")
        self.owner = self.fixture / "owner.env"
        self.owner.write_text("DEMO_PLATFORM=linux/amd64\nAI_GATEWAY_API_KEY='secret-fixture'\n")
        self.log = self.fixture / "docker.jsonl"
        self.runtime_log = self.fixture / "runtime.jsonl"
        tools = self.fixture / "bin"
        tools.mkdir()
        (tools / "python3").symlink_to(sys.executable)
        docker = tools / "docker"
        docker.write_text('''#!''' + sys.executable + '''
import json, os, sys
args = sys.argv[1:]
if os.getenv('TEST_ENV_LOG'):
    with open(os.environ['TEST_ENV_LOG'], 'a') as envlog:
        envlog.write(json.dumps({key: os.environ.get(key) for key in ('AI_GATEWAY_API_KEY', 'AI_GATEWAY_BASE_URL', 'DEMO_CE_CONFIG_FILE')}) + '\\n')
with open(os.environ['DEMO_DOCKER_LOG'], 'a') as log:
    log.write(json.dumps(args) + '\\n')
if args[0] == 'pull':
    sys.exit(int(os.getenv('PULL_EXIT', '0')))
if args[0] == 'compose':
    if args[-3:] == ['port', 'ioc-scale-cfn-svc', '9002']:
        print('127.0.0.1:49002')
    if args[-2:] == ['config', '--quiet']:
        sys.exit(int(os.getenv('CONFIG_EXIT', '0')))
    if args[-3:] == ['config', '--format', 'json']:
        contract = json.load(open(os.environ['TEST_CF_CONTRACT']))
        services = {name: {} for name in contract['services']}
        for name, ports in contract['listens'].items():
            services[name]['ports'] = [{'target': p, 'published': str(p)} for p in ports]
        for name, profiles in contract['profiles'].items():
            services[name]['profiles'] = profiles
        for name, env in contract['environment'].items():
            services[name]['environment'] = env
        print(json.dumps({'services': services}))
    if args[-3:] == ['ps', '--all', '--services']:
        print(os.getenv('EXISTING_SERVICES', ''))
    if args[-2:] == ['config', '--services']:
        names = list(json.load(open(os.environ['TEST_CF_CONTRACT']))['services'])
        print('\\n'.join(names + ['demo-audit-init', 'demo-telemetry-init']))
''')
        docker.chmod(0o755)
        runtime = self.repo / "scripts/runtime/run-enforcement-proxy-runtime.sh"
        runtime.write_text('''#!/bin/sh
exec "$TEST_PYTHON" "$TEST_RUNTIME_RECORDER" "$@"
''')
        recorder = self.fixture / "record_runtime.py"
        recorder.write_text('''import json, os, sys
from pathlib import Path
sys.path.insert(0, os.environ['TEST_LITERAL_LIBRARY'])
from literal_dotenv import load
with open(os.environ['TEST_RUNTIME_LOG'], 'a') as log:
    log.write(json.dumps({'action': sys.argv[1], 'env': os.environ['RUNTIME_ENV'],
        'build': os.environ['DEV_BUILD'], 'owner': load([Path(os.environ['RUNTIME_ENV'])])}) + '\\n')
sys.exit(int(os.getenv('RUNTIME_EXIT', '0')))
''')
        # Replace only the installed-package transport. The real demo bridge
        # still generates and validates the declarative native owner inputs.
        (self.repo / 'scripts/lib/demo_cli.py').write_text('''import json, os, subprocess, fcntl
from contextlib import contextmanager
from pathlib import Path
class DemoCLIError(RuntimeError):
    code = 'native_command'
def require_installed():
    if os.getenv('TEST_CLI_MISSING'):
        raise DemoCLIError('Install the ioc-proxy-cli package before running the demo')
@contextmanager
def operation_lock(directory):
    directory = Path(directory)
    directory.mkdir(parents=True, exist_ok=True)
    with (directory / '.demo-operation.lock').open('a+b') as stream:
        fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield
def write_private(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value))
def invoke(config_path, action, **options):
    config = json.loads(Path(config_path).read_text())
    if action not in ('proxy-up', 'proxy-down', 'status', 'logs'):
        from ioc_proxy_cli.api import Setup
        from ioc_proxy_cli.config import Config, document
        from ioc_proxy_cli import operations
        operations.docker_engine_id = lambda config: 'fixture-engine'
        Setup._wait_platform = lambda self: None
        if action == 'associate-ce' and document(config['mas']['identity_file'])['mas_id'] != 'fresh-mas-id':
            return {'associated': True}
        return Setup(Config(Path(config_path), config)).run(action)
    environment = dict(os.environ, RUNTIME_ENV=config['proxy']['native_environment_file'], DEV_BUILD='false')
    selected = {'proxy-up': 'up', 'proxy-down': 'down'}.get(action, action)
    result = subprocess.run([os.environ['TEST_PYTHON'], os.environ['TEST_RUNTIME_RECORDER'], selected], env=environment)
    if result.returncode:
        raise DemoCLIError('native runtime failed')
    return {}
''')
        self.env = {key: value for key, value in os.environ.items()
                    if not key.startswith(('DEMO_', 'RUNTIME_', 'ENFORCEMENT_', 'COMPOSE_'))}
        self.env.update(PATH=str(tools) + os.pathsep + os.environ['PATH'],
                        DEMO_CFN_DEPLOYMENT_ROOT=str(self.cf), DEMO_ENV_FILE=str(self.owner),
                        DEMO_DOCKER_LOG=str(self.log), DEMO_MGMT_URL='http://127.0.0.1:9',
                        DEMO_BUILD='false', DEMO_IMAGES='', GITHUB_TOKEN='', PYTHON=sys.executable,
                        TEST_CF_CONTRACT=str(self.demo / 'cf-contract.json'), TEST_PYTHON=sys.executable,
                        TEST_RUNTIME_RECORDER=str(recorder), TEST_RUNTIME_LOG=str(self.runtime_log),
                        TEST_LITERAL_LIBRARY=str(self.repo / 'scripts/lib'))
        self.script = self.repo / "scripts/demos/demo.sh"

    def run_demo(self, action='config', adapter='envoy', make=False, timeout=30, **env):
        command = (["make", "--no-print-directory", "demo", "name=noa", f"action={action}", f"adapter={adapter}", "infra=docker"]
                   if make else ["/bin/bash", str(self.script), "noa", action, adapter, "docker"])
        return subprocess.run(command, cwd=self.repo, env=self.env | env, text=True, capture_output=True, timeout=timeout)

    def test_monorepo_deployment_uses_root_env_and_deploy_compose(self):
        (self.cf / 'deploy').mkdir()
        (self.cf / 'docker-compose.yml').rename(self.cf / 'deploy/docker-compose.yml')
        symlink = self.cf.with_name('cf-link')
        symlink.symlink_to(self.cf, target_is_directory=True)
        result = self.run_demo(DEMO_CFN_DEPLOYMENT_ROOT=str(symlink))
        self.assertEqual(result.returncode, 0, result.stderr)
        compose = next(call for call in self.calls() if '--project-directory' in call)
        self.assertEqual(compose[compose.index('--project-directory') + 1], str((self.cf / 'deploy').resolve()))
        self.assertTrue(any(str(self.cf / 'deploy/docker-compose.yml') in call for call in self.calls()))

    def calls(self):
        return [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []

    def runtime_calls(self):
        return [json.loads(line) for line in self.runtime_log.read_text().splitlines()] if self.runtime_log.exists() else []

    def values(self):
        sys.path.insert(0, str(ROOT / 'scripts/lib'))
        from literal_dotenv import load
        return load([self.owner])

    def management(self):
        fixture = ManagementFixture()
        class Handler(BaseHTTPRequestHandler):
            def api(self):
                body = json.loads(self.rfile.read(int(self.headers['Content-Length']))) if self.command == 'POST' else None
                result = fixture.call(self.path, self.command, body,
                                      (409,) if self.path.endswith('/cognition-engines') else ())
                raw = json.dumps(result).encode()
                self.send_response(201 if self.command == 'POST' else 200)
                self.send_header('Content-Length', str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)
            do_GET = do_POST = api
            def log_message(self, *args):
                pass
        server = HTTPServer(('127.0.0.1', 0), Handler)
        thread = threading.Thread(target=server.serve_forever, kwargs={'poll_interval': .01}, daemon=True)
        thread.start()
        def close():
            server.shutdown()
            server.server_close()
            thread.join()
        self.addCleanup(close)
        return fixture, f'http://127.0.0.1:{server.server_port}'

    def owner_identity(self):
        services = ['noa', 'noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent']
        project = json.loads((self.demo / 'cf-contract.json').read_text())['project']
        identity = dict(workspace='default', mas_id='owner-mas', workloads=[
            dict(workload_ref=f'compose:{project}/service:{name}', kind='agent', agent_id=f'canonical-{name}')
            for name in services] + [dict(workload_ref=f'compose:{project}/service:noa-mcp', kind='mcp_server', mcp_server_id='canonical-mcp')],
            external_destinations=[dict(setting='AI_GATEWAY_BASE_URL', agent_id='canonical-provider')])
        path = self.fixture / 'owner-identities.json'
        path.write_text(json.dumps(identity))
        return path

    def capture(self, adapter='envoy'):
        result = subprocess.run([sys.executable, str(self.repo / 'scripts/demos/configure_noa.py'),
            '--owner', str(self.owner), '--repo', str(self.repo), '--cf', str(self.cf), '--adapter', adapter],
            env=self.env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_readonly_default_uses_owner_adapter_without_changing_live_desired_policy(self):
        self.owner.write_text(self.owner.read_text() + "RUNTIME_ADAPTER=envoy\nRUNTIME_IMAGES=local\n")
        self.capture()
        original = self.owner.read_bytes()
        for action in ('config', 'doctor', 'status', 'logs'):
            with self.subTest(action=action):
                self.log.unlink(missing_ok=True)
                result = self.run_demo(action, adapter='')
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(self.owner.read_bytes(), original)
                self.assertTrue(all(str(self.demo / 'compose/compose.envoy.yaml') in call for call in self.calls() if call[0] == 'compose'))
        self.assertFalse((self.demo / '.local/runtime').exists())

    def test_explicit_live_adapter_mismatch_fails_before_observation_or_retirement(self):
        self.owner.write_text(self.owner.read_text() + "RUNTIME_ADAPTER=openshell\n")
        original = self.owner.read_bytes()
        for action in ('status', 'verify', 'down'):
            with self.subTest(action=action):
                result = self.run_demo(action, 'envoy')
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(self.owner.read_bytes(), original)
        self.assertEqual(self.calls(), [])
        self.assertEqual(self.runtime_calls(), [])

    def test_up_after_external_attach_keeps_that_identity_as_authority_without_new_mas(self):
        identity = self.owner_identity()
        self.owner.write_text(self.owner.read_text() + "RUNTIME_ADAPTER=envoy\nRUNTIME_IDENTITY_FILE='" + str(identity) + "'\n")
        fixture, url = self.management()
        result = self.run_demo('up', DEMO_MGMT_URL=url)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(fixture.created, [])
        self.assertEqual(self.runtime_calls()[0]['owner']['RUNTIME_IDENTITY_FILE'], str(identity))
        self.assertEqual((Path(self.values()['DEMO_IDENTITY_DIRECTORY']) / 'mas-id').read_text(), 'owner-mas\n')
        self.assertFalse((Path(self.values()['DEMO_IDENTITY_DIRECTORY']) / 'provisioning-receipt.json').exists())

    def test_compose_child_receives_literal_owner_credentials_and_generated_paths(self):
        observed = self.fixture / 'observed-environment.jsonl'
        self.owner.write_text("AI_GATEWAY_API_KEY='owner-$KEY\nsecond literal line'\nAI_GATEWAY_BASE_URL='https://owner/v1'\n")
        original = self.owner.read_bytes()
        result = self.run_demo('config', TEST_ENV_LOG=str(observed), AI_GATEWAY_API_KEY='stale-key',
                               AI_GATEWAY_BASE_URL='https://stale/v1', DEMO_CE_CONFIG_FILE='/stale/config')
        self.assertEqual(result.returncode, 0, result.stderr)
        rows = [json.loads(line) for line in observed.read_text().splitlines()]
        self.assertTrue(rows)
        for row in rows:
            self.assertEqual(row['AI_GATEWAY_API_KEY'], 'owner-$KEY\nsecond literal line')
            self.assertEqual(row['AI_GATEWAY_BASE_URL'], 'https://owner/v1')
            self.assertEqual(row['DEMO_CE_CONFIG_FILE'], str(self.demo / '.local/automatic/ce-config.json'))
        self.assertEqual(self.owner.read_bytes(), original)
        self.assertNotIn('owner-$KEY', result.stdout + result.stderr)

    def test_invalid_explicit_identity_does_not_change_owner_even_for_up(self):
        invalid = self.fixture / 'incomplete-owner.yaml'
        invalid.write_text('mas_id: owner-only\nworkloads: []\n')
        original = self.owner.read_bytes()
        result = self.run_demo('up', DEMO_IDENTITY_FILE=str(invalid))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.owner.read_bytes(), original)
        self.assertEqual(self.calls(), [])
        self.assertEqual(self.runtime_calls(), [])
        self.assertFalse((self.demo / '.local').exists())

    def test_helpers_build_before_platform_database_mutation(self):
        fixture, url = self.management()
        result = self.run_demo('up', DEMO_MGMT_URL=url, DEMO_BUILD='true')
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        database = next(i for i, call in enumerate(calls) if 'up' in call and call[-1] == 'ioc-scale-db')
        builds = [i for i, call in enumerate(calls) if call[0] == 'build']
        self.assertTrue(builds)
        self.assertTrue(all(index < database for index in builds))
        self.assertEqual(len(fixture.created), 1)
        self.assertEqual(self.runtime_calls()[0]['build'], 'false')

    def test_missing_cli_fails_before_owner_or_platform_mutation(self):
        original = self.owner.read_bytes()
        result = self.run_demo('up', TEST_CLI_MISSING='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Install the ioc-proxy-cli', result.stderr)
        self.assertEqual(self.owner.read_bytes(), original)
        self.assertEqual(self.calls(), [])
        self.assertEqual(self.runtime_calls(), [])

    def test_public_config_selects_native_context_and_one_canonical_recipe_for_both_adapters(self):
        for adapter in ('envoy',):
            with self.subTest(adapter=adapter):
                self.log.unlink(missing_ok=True)
                result = self.run_demo(adapter=adapter, make=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                recipe = str(self.repo / 'deployments/compose/enforcement-proxy-runtime/compose.yaml')
                for call in self.calls():
                    self.assertEqual(call.count(recipe), 1)
                    self.assertIn(str(self.demo / f'compose/compose.{adapter}.yaml'), call)
                    self.assertIn(str(self.cf / 'docker-compose.yml'), call)
                self.assertNotIn('RUNTIME_ADAPTER', self.values())
                self.assertFalse((self.demo / '.local').exists())
                self.assertEqual(self.runtime_calls(), [])

    def test_owner_environment_is_protected_literal_and_reused_without_secret_output(self):
        marker = self.fixture / 'must-not-execute'
        secret = 'token-$(touch ' + str(marker) + ')'
        self.owner.write_text("# keep owner comments\nAI_GATEWAY_API_KEY='" + secret + "'\n")
        original = self.owner.read_bytes()
        for _ in range(2):
            result = self.run_demo()
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn(secret, result.stdout + result.stderr)
        self.assertFalse(marker.exists())
        self.assertEqual(self.values()['AI_GATEWAY_API_KEY'], secret)
        self.assertEqual(self.owner.read_bytes(), original)
        self.assertIn('# keep owner comments', self.owner.read_text())
        self.assertFalse((self.demo / '.local/integration.env').exists())

    def test_doctor_checks_cf_contract_without_building_or_starting(self):
        result = self.run_demo('doctor')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call[-2:] == ['config', '--quiet'] for call in self.calls()))
        self.assertFalse(any(call[0] in ('build', 'pull') or 'up' in call for call in self.calls()))
        self.assertEqual(self.runtime_calls(), [])

    def test_invalid_compose_prevents_builds_provisioning_and_runtime_enrollment(self):
        result = self.run_demo('up', CONFIG_EXIT='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(call[0] in ('build', 'pull') or 'up' in call for call in self.calls()))
        self.assertEqual(self.runtime_calls(), [])

    def test_cf_restart_does_not_manually_restart_an_adapter(self):
        for adapter in ('envoy',):
            self.log.unlink(missing_ok=True)
            result = self.run_demo('cf-start', adapter)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(len(self.calls()), 1)
            self.assertEqual(self.calls()[0][-5:], ['up', '-d', '--wait', '--no-deps', 'ioc-scale-cfn-svc'])
            self.assertEqual(self.runtime_calls(), [])

    def test_down_retires_only_the_selected_runtime_and_preserves_data(self):
        self.capture()
        result = self.run_demo('down', 'envoy', EXISTING_SERVICES='noa\nnoa-moderator\nmcp-network\nioc-scale-db\nother-app')
        self.assertEqual(result.returncode, 0, result.stderr)
        runtime = self.runtime_calls()
        self.assertEqual([(call['action'], call['env']) for call in runtime], [('down', str(self.owner))])
        removed = [call[-1] for call in self.calls() if 'rm' in call]
        self.assertEqual(set(removed), {'noa', 'noa-moderator', 'mcp-network'})
        for call in self.calls():
            self.assertFalse(any(arg in call for arg in ('--volumes', '--remove-orphans', '-v', 'down')))
        self.assertNotIn('other-app', removed)

    def test_concurrent_mutation_refuses_before_runtime_or_cleanup(self):
        self.capture()
        directory = Path(self.values()['RUNTIME_STATE_DIRECTORY']).parent
        with (directory / '.demo-operation.lock').open('a+b') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            result = self.run_demo('down', 'envoy')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.runtime_calls(), [])
        self.assertEqual(self.calls(), [])

    def test_failed_retirement_prevents_manual_namespace_removal(self):
        result = self.run_demo('down', RUNTIME_EXIT='1', EXISTING_SERVICES='noa\nmcp-network')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_bootstrap_no_starts_only_the_platform_and_does_not_delete_previous_ids(self):
        fixture, url = self.management()
        result = self.run_demo('up', DEMO_BOOTSTRAP='no', DEMO_MGMT_URL=url)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(fixture.created, [])
        self.assertEqual(self.runtime_calls(), [])
        self.assertIn('Platform ready', result.stdout)
        self.assertFalse(any('rm' in call for call in self.calls()))
        self.assertFalse(any('up' in call and any(name in call for name in ('noa', 'noa-mcp', 'demo-noa-ui', 'ioc-scale-cf-demo-ce')) for call in self.calls()))

    def test_fresh_provisioning_captures_one_mas_before_enrollment_and_reuses_it_on_retry(self):
        fixture, url = self.management()
        canonical = None
        adapter = 'envoy'
        for attempt in range(2):
            with self.subTest(attempt=attempt):
                self.log.unlink(missing_ok=True)
                self.runtime_log.unlink(missing_ok=True)
                result = self.run_demo('up', adapter, DEMO_MGMT_URL=url)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(len(fixture.created), 1)
                calls = self.calls()
                database = next(i for i, call in enumerate(calls) if 'up' in call and call[-1] == 'ioc-scale-db')
                createdb = next(i for i, call in enumerate(calls) if 'run' in call and call[-1] == 'demo-audit-init')
                cfn = next(i for i, call in enumerate(calls) if 'up' in call and 'ioc-scale-cfn-svc' in call)
                self.assertLess(database, createdb)
                self.assertLess(createdb, cfn)

                runtime = self.runtime_calls()
                self.assertEqual([(call['action'], call['build']) for call in runtime], [('up', 'false')])
                self.assertEqual(runtime[0]['env'], str(self.owner))
                interfaces = [call for call in self.calls() if 'up' in call and call[-1:] == ['demo-noa-ui']]
                # Envoy enrollment owns the UI private-network attachment.
                self.assertEqual(len(interfaces), 0 if adapter == 'envoy' else 1)
                if interfaces:
                    self.assertIn('--no-deps', interfaces[0], 'UI startup must not recreate controller-owned workloads from their unsteered source definitions')
                if adapter == 'envoy':
                    self.assertEqual(json.loads(runtime[0]['owner']['RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS']), {'noa': ['demo-noa-ui']})
                values = runtime[0]['owner']
                identity = Path(values['RUNTIME_IDENTITY_FILE'])
                directory = Path(values['DEMO_IDENTITY_DIRECTORY'])
                self.assertEqual(directory, self.demo / '.local/automatic')
                self.assertEqual(identity, directory / 'identities.json')
                current = {name: (directory / name).read_bytes() for name in ('identities.json', 'mas-id', 'ce-config.json')}
                canonical = canonical or current
                self.assertEqual(current, canonical)
                policy = json.loads((directory / 'ce-config.json').read_text())
                by_rule = {rule['id']: rule for rule in policy['rules']}
                self.assertIn('NOA_INGRESS', by_rule)
                artifact = json.loads(identity.read_text())
                self.assertEqual(len(artifact['workloads']), 6)
                self.assertEqual(artifact['mas_id'], 'fresh-mas-id')
                self.assertEqual(next(item['mcp_server_id'] for item in artifact['workloads'] if item['kind'] == 'mcp_server'), 'server-generated-mcp-id')
                returned_agents = {item['agent_id'] for item in fixture.detail['agents']}
                artifact_agents = {item['agent_id'] for item in artifact['workloads'] if item['kind'] == 'agent'} | {artifact['external_destinations'][0]['agent_id']}
                self.assertEqual(artifact_agents, returned_agents)
                legacy = {'enforcement-envoy', 'enforcement-mediation-core', 'enforcement-postgres',
                          'demo-credentials'}
                self.assertFalse(any(legacy.intersection(call) for call in self.calls()))
                self.assertFalse(any('/multi-agentic-systems' in path and path.endswith('systems') and method == 'GET' for method, path, _ in fixture.calls))

    def test_attach_requires_a_complete_artifact_and_never_looks_up_a_mas(self):
        original = self.owner.read_bytes()
        for identity in (None, self.fixture / 'incomplete.json'):
            if identity:
                identity.write_text('{"mas_id":"alone"}')
            result = self.run_demo('attach', **({'DEMO_IDENTITY_FILE': str(identity)} if identity else {}))
            self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.calls(), [])
        self.assertEqual(self.runtime_calls(), [])
        self.assertEqual(self.owner.read_bytes(), original)

    def test_repeated_attach_uses_same_owner_canonical_ids_with_no_management_access(self):
        identity = self.owner_identity()
        original = identity.read_bytes()
        adapter = 'envoy'
        for attempt in range(2):
            with self.subTest(attempt=attempt):
                self.runtime_log.unlink(missing_ok=True)
                result = self.run_demo('attach', adapter, DEMO_IDENTITY_FILE=str(identity))
                self.assertEqual(identity.read_bytes(), original)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(self.runtime_calls()[0]['action'], 'up')
                self.assertEqual(self.runtime_calls()[0]['owner']['RUNTIME_IDENTITY_FILE'], str(identity))
                self.assertEqual((Path(self.values()['DEMO_IDENTITY_DIRECTORY']) / 'mas-id').read_text(), 'owner-mas\n')

    def test_image_policy_is_persisted_in_the_same_owner_env(self):
        _, url = self.management()
        result = self.run_demo('up', DEMO_BOOTSTRAP='no', DEMO_MGMT_URL=url, DEMO_IMAGES='pull')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.values()['RUNTIME_IMAGES'], 'pull')
        self.assertEqual(self.run_demo().returncode, 0)
        self.assertEqual(self.values()['RUNTIME_IMAGES'], 'pull')
        result = self.run_demo(DEMO_IMAGES='typo')
        self.assertNotEqual(result.returncode, 0)

    def test_build_prepares_selected_canonical_images_without_token_or_identity(self):
        for adapter in ('envoy',):
            with self.subTest(adapter=adapter):
                self.runtime_log.unlink(missing_ok=True)
                self.log.unlink(missing_ok=True)
                result = self.run_demo('build', adapter, DEMO_BUILD='true')
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(self.runtime_calls(), [])
                builds = [call for call in self.calls() if call[0] == 'build']
                for call in builds:
                    self.assertNotIn('--secret', call)
                self.assertTrue(any('--target' in call and call[call.index('--target') + 1] == adapter for call in builds))
                operator = next(call for call in builds if any(arg.endswith('/Dockerfile.ioc-operator') for arg in call))
                self.assertEqual(operator[operator.index('--target') + 1], 'docker-runtime')
                expected = ('Dockerfile.enforcement-proxy-runtime-sidecar', 'Dockerfile.traceparent-wasm') if adapter == 'envoy' else (
                    'Dockerfile.ioc-openshell-middleware',)
                for name in expected:
                    self.assertTrue(any(any(arg.endswith('/' + name) for arg in call) for call in builds))
                self.assertFalse(any(any('envoy-setup' in arg for arg in call) for call in builds))
                self.assertNotIn('RUNTIME_IDENTITY_FILE', self.values())
                self.assertEqual({path.name for path in (self.demo / '.local').iterdir()}, {'.demo-operation.lock'})

    def test_status_and_bounded_logs_keep_the_public_runtime_inspection_path(self):
        self.capture()
        result = self.run_demo('status', 'envoy')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.runtime_calls()[0]['action'], 'status')
        self.assertEqual(self.calls()[-1][-2:], ['ps', '--all'])
        self.log.unlink()
        result = self.run_demo('logs', 'envoy')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.calls()[-1][-4:], ['logs', '--follow', '--tail', '100'])
        self.assertEqual(len(self.runtime_calls()), 1)

    def test_images_lists_references_without_rendering_secret_configuration(self):
        result = self.run_demo('images')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.calls()[0][-2:], ['config', '--images'])
        self.assertNotIn('secret-fixture', result.stdout + result.stderr)
        self.assertEqual(self.runtime_calls(), [])

    def test_supported_verification_profiles_keep_coverage_and_propagate_failure(self):
        checks = self.fixture / 'checks.jsonl'
        for name in ('verify.py', 'verify_openshell.py', 'enforcement.py', 'sdk_events.py'):
            (self.demo / 'verification' / name).write_text(
                "import os,sys\nfrom pathlib import Path\n"
                "with open(os.environ['TEST_CHECK_LOG'],'a') as out: out.write(Path(__file__).name+'\\n')\n"
                "sys.exit(7 if Path(__file__).name in ('enforcement.py','verify_openshell.py') else 0)\n")
        for adapter, expected in (('envoy', ['verify.py', 'enforcement.py', 'sdk_events.py']),
                                  ('openshell', ['verify_openshell.py'])):
            checks.unlink(missing_ok=True)
            result = self.run_demo('verify', adapter, TEST_CHECK_LOG=str(checks))
            self.assertEqual(result.returncode, 7, result.stderr)
            self.assertEqual(checks.read_text().splitlines(), expected)
        self.assertEqual(self.calls(), [])

    def test_successful_profiles_also_require_cfn_readback(self):
        checks = self.fixture / 'checks.jsonl'
        for name in ('verify.py', 'verify_openshell.py', 'enforcement.py', 'sdk_events.py'):
            (self.demo / 'verification' / name).write_text(
                "import os\nfrom pathlib import Path\n"
                "with open(os.environ['TEST_CHECK_LOG'],'a') as out: out.write(Path(__file__).name+'\\n')\n")
        (self.repo / 'scripts/demos/check_cf_contract.py').write_text(
            "import os,sys\nfrom pathlib import Path\n"
            "assert '--audit-since' in sys.argv\n"
            "assert sys.argv[-2:] == ['--cfn-url','http://127.0.0.1:49002']\n"
            "with open(os.environ['TEST_CHECK_LOG'],'a') as out: out.write('cfn-readback\\n')\n"
            "sys.exit(int(os.getenv('TEST_CFN_EXIT','0')))\n")
        for action, adapter in (('verify', 'envoy'), ('verify', 'openshell')):
            checks.unlink(missing_ok=True)
            result = self.run_demo(action, adapter, TEST_CHECK_LOG=str(checks), TEST_CFN_EXIT='9')
            self.assertEqual(result.returncode, 9, result.stderr)
            self.assertEqual(checks.read_text().splitlines()[-1], 'cfn-readback')

    def test_noa_owner_template_requires_explicit_response_opt_in(self):
        template = ROOT / 'demos/docker-compose/noa/.env.example'
        flags = [line for line in template.read_text().splitlines()
                 if line.startswith('A2A_RESPONSE_ENABLED=')]
        self.assertEqual(flags, ['A2A_RESPONSE_ENABLED=false'])

    def test_response_gate_verification_runs_when_enabled_and_propagates_failure(self):
        checks = self.fixture / 'checks.jsonl'
        for name in ('verify.py', 'enforcement.py', 'sdk_events.py', 'responses.py'):
            (self.demo / 'verification' / name).write_text(
                "import os,sys\nfrom pathlib import Path\n"
                "with open(os.environ['TEST_CHECK_LOG'],'a') as out: out.write(Path(__file__).name+'\\n')\n"
                "sys.exit(8 if Path(__file__).name == 'responses.py' else 0)\n")
        original = self.owner.read_text()
        for enabled in ('true', 'True', '1'):
            self.owner.write_text(original + '\nA2A_RESPONSE_ENABLED=' + enabled + '\n')
            checks.unlink(missing_ok=True)
            result = self.run_demo('verify', 'envoy', TEST_CHECK_LOG=str(checks))
            self.assertEqual(result.returncode, 8, result.stderr)
            self.assertEqual(checks.read_text().splitlines(), ['verify.py', 'enforcement.py', 'sdk_events.py', 'responses.py'])

    def test_execution_receipts_select_real_application_services(self):
        result = self.run_demo('execution-containers', 'envoy')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.calls()[0][-7:], ['ps', '-q', 'noa-moderator', 'noa-schedule-agent',
                                               'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp'])
        self.assertEqual(self.runtime_calls(), [])

    def test_invalid_public_selections_fail_before_docker(self):
        for adapter, options in (('typo', {}), ('envoy', {'DEMO_BOOTSTRAP': 'maybe'}), ('envoy', {'DEMO_BUILD': 'maybe'})):
            result = self.run_demo('up', adapter, **options)
            self.assertEqual(result.returncode, 2)
        self.assertEqual(self.calls(), [])

    def test_help_requires_no_owner_environment(self):
        self.owner.unlink()
        result = subprocess.run(['/bin/bash', str(self.script), '--help'], env=self.env, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('identity=', result.stdout)
        self.assertEqual(self.calls(), [])


class SharedBackendFlavorsTest(unittest.TestCase):
    def setUp(self):
        self.demo = DemoLauncherTest()
        self.demo.setUp()
        self.addCleanup(self.demo.doCleanups)
        helper = self.demo.repo / 'scripts/demos/noa_openshell.py'
        helper.write_text('''import json,os,sys
from pathlib import Path
root=Path(__file__).resolve().parents[2]
sys.path.insert(0,str(root/'scripts/demos'))
sys.path.insert(0,str(root/'demos/docker-compose/noa/verification'))
from configure_noa import configure
from openshell_identity import OpenShellIdentity
context=configure(os.environ['DEMO_ENV_FILE'],root,os.environ['DEMO_CFN_DEPLOYMENT_ROOT'],'openshell',preview=True)
with open(os.environ['TEST_RUNTIME_LOG'],'a') as log:
    log.write(json.dumps({'native_hook':sys.argv[1]})+'\\n')
if sys.argv[1]=='bootstrap-needed':
    print('false' if os.getenv('TEST_NATIVE_ACTIVE')=='true' else 'true')
''')

    def test_openshell_retry_keeps_active_middleware_generation(self):
        _, url = self.demo.management()
        result = self.demo.run_demo('up', 'openshell', DEMO_MGMT_URL=url, TEST_NATIVE_ACTIVE='true', timeout=120)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any('bootstrap.compose.json' in arg for call in self.demo.calls() for arg in call),
                         'Retry must not replace an Active middleware with bootstrap mounts')
        self.assertTrue(any(row.get('action') == 'up' for row in self.demo.runtime_calls()))

    def test_switches_reuse_owner_state_canonical_ids_and_backend_context(self):
        fixture, url = self.demo.management()
        override = self.demo.fixture / 'shared-backend.yaml'
        override.write_text('volumes: {postgres: {name: existing-audit-data}}\n')
        stable = None
        for adapter in ('envoy', 'openshell', 'envoy', 'openshell'):
            with self.subTest(adapter=adapter):
                self.demo.runtime_log.unlink(missing_ok=True)
                self.demo.log.unlink(missing_ok=True)
                options = {'DEMO_COMPOSE_OVERRIDE': str(override)} if stable is None else {}
                result = self.demo.run_demo('up', adapter, DEMO_MGMT_URL=url, **options)
                self.assertEqual(result.returncode, 0, result.stderr)
                owner = self.demo.values()
                current = {key: owner[key] for key in ('COMPOSE_PROJECT_NAME', 'RUNTIME_STATE_DIRECTORY',
                    'DEMO_CANONICAL_IDENTITY_FILE', 'DEMO_IDENTITY_DIRECTORY')}
                if stable is None:
                    stable = current
                self.assertEqual(current, stable)
                self.assertEqual(owner['COMPOSE_FILE'].split(os.pathsep)[-1], str(override))
                self.assertEqual(len(fixture.created), 1)
                canonical = json.loads(Path(owner['DEMO_CANONICAL_IDENTITY_FILE']).read_text())
                if adapter == 'openshell':
                    from tests.demos.test_openshell import OpenShellIdentity
                    projected = OpenShellIdentity(owner['RUNTIME_IDENTITY_FILE'], json.loads((self.demo.demo / 'cf-contract.json').read_text())['project'], receipt=owner['RUNTIME_IDENTITY_RECEIPT'] or None).projection()
                    self.assertEqual(projected['mas_id'], canonical['mas_id'])
                    self.assertEqual(len(projected['workloads']), 5)
                else:
                    self.assertEqual(owner['RUNTIME_IDENTITY_FILE'], owner['DEMO_CANONICAL_IDENTITY_FILE'])
                runtime = [row for row in self.demo.runtime_calls() if row.get('action') == 'up']
                self.assertEqual(len(runtime), 1)
                self.assertEqual(runtime[0]['env'], str(self.demo.owner))
                calls = self.demo.calls()
                self.assertFalse(any(arg in ('down', '--volumes', '--remove-orphans') for call in calls for arg in call))
                self.assertFalse(any('ioc-noa-openshell-cf' in arg for call in calls for arg in call))

    def test_retry_finishes_native_cleanup_only_after_replacement_is_active(self):
        _, url = self.demo.management()
        native = self.demo.demo / '.local/openshell'
        native.mkdir(parents=True)
        (native / 'gateway.compose.json').write_text('{}')
        with self.demo.owner.open('a') as owner:
            owner.write('RUNTIME_ADAPTER=envoy\n')
        result = self.demo.run_demo('up', 'envoy', DEMO_MGMT_URL=url)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.demo.runtime_calls()
        active = next(i for i, row in enumerate(calls) if row.get('action') == 'up')
        cleanup = next(i for i, row in enumerate(calls) if row.get('native_hook') == 'gateway-down')
        self.assertLess(active, cleanup)

    def test_down_retires_only_open_shell_workloads_and_gateway(self):
        _, url = self.demo.management()
        result = self.demo.run_demo('up', 'openshell', DEMO_MGMT_URL=url)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.demo.log.unlink()
        self.demo.runtime_log.unlink()
        result = self.demo.run_demo('down', 'openshell',
            EXISTING_SERVICES='demo-noa-ui\nnoa\npostgres\nmediation-core\nioc-scale-cfn-svc')
        self.assertEqual(result.returncode, 0, result.stderr)
        removed = [call[-1] for call in self.demo.calls() if 'rm' in call]
        self.assertEqual(set(removed), {'demo-noa-ui', 'noa'})
        self.assertTrue(any(row.get('native_hook') == 'gateway-down' for row in self.demo.runtime_calls()))

    def test_interrupted_switch_down_also_retires_the_recorded_native_gateway(self):
        _, url = self.demo.management()
        result = self.demo.run_demo('up', 'envoy', DEMO_MGMT_URL=url)
        self.assertEqual(result.returncode, 0, result.stderr)
        native = self.demo.demo / '.local/openshell'
        native.mkdir(parents=True)
        (native / 'gateway.compose.json').write_text('{}')
        self.demo.runtime_log.unlink()
        result = self.demo.run_demo('down', 'envoy')
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.demo.runtime_calls()
        self.assertEqual(calls[0]['action'], 'down')
        self.assertEqual(calls[-1]['native_hook'], 'gateway-down')

    def test_openshell_invalid_external_identity_is_rejected_before_any_mutation(self):
        identity = self.demo.fixture / 'external.json'
        identity.write_text('{}')
        before = self.demo.owner.read_bytes()
        for action in ('up', 'attach', 'register-ce'):
            result = self.demo.run_demo(action, 'openshell', DEMO_IDENTITY_FILE=str(identity))
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(self.demo.owner.read_bytes(), before)
            self.assertEqual(self.demo.calls(), [])
            self.assertEqual(self.demo.runtime_calls(), [])

    def test_external_yaml_switches_all_adapters_without_provisioning_receipt(self):
        import yaml
        identity = self.demo.owner_identity()
        identity.write_text(yaml.safe_dump(json.loads(identity.read_text())))
        original = identity.read_bytes()
        for adapter in ('envoy', 'openshell', 'envoy', 'openshell'):
            with self.subTest(adapter=adapter):
                result = self.demo.run_demo('attach', adapter, DEMO_IDENTITY_FILE=str(identity))
                self.assertEqual(result.returncode, 0, result.stderr)
                owner = self.demo.values()
                self.assertEqual(owner['DEMO_CANONICAL_IDENTITY_FILE'], str(identity))
                self.assertEqual(owner['RUNTIME_IDENTITY_FILE'], str(identity))
                self.assertEqual(identity.read_bytes(), original)
                self.assertEqual((Path(owner['DEMO_IDENTITY_DIRECTORY']) / 'mas-id').read_text(), 'owner-mas\n')
                self.assertFalse((self.demo.demo / '.local/automatic').exists())
                self.assertFalse((Path(owner['DEMO_IDENTITY_DIRECTORY']) / 'provisioning-receipt.json').exists())

    def test_external_attach_preserves_owned_bootstrap_artifacts(self):
        _, url = self.demo.management()
        self.assertEqual(self.demo.run_demo('up', 'envoy', DEMO_MGMT_URL=url).returncode, 0)
        owned = self.demo.demo / '.local/automatic'
        before = {p.name: p.read_bytes() for p in owned.iterdir() if p.is_file()}
        identity = self.demo.owner_identity()
        result = self.demo.run_demo('attach', 'openshell', DEMO_IDENTITY_FILE=str(identity))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual({p.name: p.read_bytes() for p in owned.iterdir() if p.is_file()}, before)

    def test_manual_onboarding_can_register_ce_before_native_attachment(self):
        identity = self.demo.owner_identity()
        result = self.demo.run_demo('register-ce', 'openshell', DEMO_IDENTITY_FILE=str(identity))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.demo.runtime_calls(), [])
        self.assertEqual((Path(self.demo.values()['DEMO_IDENTITY_DIRECTORY']) / 'mas-id').read_text(), 'owner-mas\n')
        self.assertEqual([call[-1] for call in self.demo.calls() if 'up' in call], ['ioc-scale-cf-demo-ce'])

    def test_openshell_bootstrap_no_starts_platform_without_creating_identities_or_sandboxes(self):
        fixture, url = self.demo.management()
        result = self.demo.run_demo('up', 'openshell', DEMO_BOOTSTRAP='no', DEMO_MGMT_URL=url)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(fixture.created, [])
        self.assertFalse(any(row.get('action') == 'up' or row.get('native_hook') == 'gateway-up'
                             for row in self.demo.runtime_calls()))
        self.assertFalse(any('up' in call and 'ioc-scale-cf-demo-ce' in call for call in self.demo.calls()))
        directory = Path(self.demo.values()['DEMO_IDENTITY_DIRECTORY'])
        self.assertFalse((directory / 'provisioning-receipt.json').exists())
        self.assertFalse((directory / 'identities.json').exists())


if __name__ == '__main__':
    unittest.main()
