# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real native Docker lifecycle with a controlled CF contract receiver, not CFN."""
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
import io
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tarfile
import tempfile
import time
import urllib.request
import uuid

from canonical_controller_e2e import atomic_environment, atomic_json, state_reader, stop_test_controller, await_state, EnrollmentProcess
from .evidence import assert_effect, validate_audit
from .gateway import Gateway, ROOT, PINS, run, write


class LeaseTooShort(AssertionError):
    """A real lease must renew before bounded fault injection can begin."""


def http(url, body=None):
    request = urllib.request.Request(url, data=None if body is None else json.dumps(body).encode(),
                                     headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


def container_json(container, path):
    result = subprocess.run(['docker', 'cp', container + ':' + path, '-'], check=True, capture_output=True, timeout=10)
    assert len(result.stdout) < 4 * 1024 * 1024, 'Oversized runtime metadata'
    with tarfile.open(fileobj=io.BytesIO(result.stdout)) as archive:
        files = [m for m in archive.getmembers() if m.isfile()]
        assert len(files) == 1
        return json.load(archive.extractfile(files[0]))


def reserve_ports(count):
    sockets = [socket.socket() for _ in range(count)]
    try:
        for sock in sockets:
            sock.bind(('0.0.0.0', 0))
        return [sock.getsockname()[1] for sock in sockets]
    finally:
        for sock in sockets:
            sock.close()


class Campaign:
    def __init__(self, directory, output):
        self.directory, self.output = directory, output
        self.project = 'ioc-openshell-ci-' + secrets.token_hex(5)
        self.state = directory / 'native-state'
        self.owner = directory / 'installation.env'
        self.app = directory / 'application.json'
        self.identities = directory / 'identities.json'
        self.images = {'operator': os.getenv('CONTROLLER_OPERATOR_DOCKER_IMAGE', 'ioc-operator-docker:integration'),
                       'fixture': os.getenv('CONTROLLER_APPLICATION_IMAGE', 'ioc-controller-application:integration'),
                       'application': os.getenv('OPENSHELL_APPLICATION_IMAGE', 'ioc-openshell-application:integration'),
                       'middleware': os.getenv('OPENSHELL_MIDDLEWARE_IMAGE', 'ioc-enforcement-openshell-middleware:integration')}
        ports = reserve_ports(5)
        self.gateway = Gateway(directory / 'gateway', self.project, self.images['operator'], ports[:3])
        self.fixture_url, self.provider_url = ['http://127.0.0.1:' + str(p) for p in ports[3:]]
        self.provider_port = ports[4]
        self.runtime_ready = False
        self.closed = False
        self.report = {'passed': False, 'project': self.project, 'cases': [],
                       'scope': 'native NVIDIA Docker gateway/supervisor and public controller; explicit test IDs; '
                                'controlled published CF protocol receiver with in-memory append/readback; '
                                'controlled HTTP A2A/MCP/LLM receivers, no real CFN/CE/OXP/model qualification'}
        self.ports = ports

    def compose(self, *args, bootstrap=False, check=True):
        files = [self.app, ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml']
        if bootstrap:
            files.append(self.directory / 'bootstrap.json')
        argv = ['docker', 'compose', '-p', self.project, '--env-file', self.owner, '--profile', 'openshell']
        for file in files:
            argv.extend(['-f', file])
        return run(*argv, *args, check=check)

    def service(self, name):
        ids = run('docker', 'ps', '-q', '--filter', 'label=com.docker.compose.project=' + self.project,
                  '--filter', 'label=com.docker.compose.service=' + name).stdout.split()
        assert len(ids) == 1, 'Expected exactly one owned service: ' + name
        return ids[0]

    def launcher(self, action, check=True):
        result = subprocess.run(['bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), action],
                                cwd=ROOT, env=os.environ | {'RUNTIME_ENV': str(self.owner), 'DEV_BUILD': 'false'},
                                text=True, capture_output=True, timeout=240)
        (self.output / ('runtime-' + action + '.log')).write_text(result.stdout + result.stderr)
        if check and result.returncode:
            raise RuntimeError('Public runtime ' + action + ' failed; see runtime log')
        return result

    def prepare(self):
        for image in self.images.values():
            run('docker', 'image', 'inspect', image)
        self.gateway.prepare()
        self.report['upstream'] = {'pinned': PINS, 'native_images': self.gateway.images}
        env = {'RUNTIME_ADAPTER': 'openshell', 'RUNTIME_IMAGES': 'local',
               'RUNTIME_IDENTITY_FILE': str(self.identities), 'RUNTIME_INSTALLATION_ID': self.project,
               'RUNTIME_STATE_DIRECTORY': str(self.state), 'COMPOSE_FILE': str(self.app), 'COMPOSE_PROJECT_NAME': self.project,
               'OPERATOR_DOCKER_IMAGE': self.images['operator'], 'OPENSHELL_MIDDLEWARE_IMAGE': self.images['middleware'],
               'CF_ENFORCEMENT_ADDRESS': 'fixture:50051', 'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true',
               'CF_ENFORCEMENT_TIMEOUT': '2s', 'ENFORCEMENT_FAILURE_POSTURE': 'fail_closed',
               'MAX_MEDIATED_BODY_BYTES': '65536', 'AUDIT_CAPTURE_MAX_BYTES': '4096', 'AUDIT_REDACT_PATTERNS': '[]',
               'AUDIT_QUEUE_CAPACITY': '256', 'AUDIT_RPC_TIMEOUT': '2s', 'GITHUB_TOKEN': 'unused-prebuilt-test-input',
               **self.gateway.settings()}
        atomic_environment(self.owner, env)
        application = {'services': {
            'caller': {'image': self.images['application'], 'environment': {
                'A2A_HTTP_URLS': json.dumps({'peer': 'http://peer:8080'}), 'MCP_SERVER_URL': 'http://tools:8080/mcp',
                'AI_GATEWAY_BASE_URL': f'http://host.openshell.internal:{self.provider_port}/v1'},
                'depends_on': {'peer': {'condition': 'service_healthy'}, 'tools': {'condition': 'service_healthy'}}},
            # A healthy native probe deliberately exceeds the former 2s exec
            # budget. Startup and every lease renewal must still qualify it.
            'peer': {'image': self.images['application'],
                     'environment': {'IOC_TEST_READINESS_DELAY_SECONDS': '2.2'}},
            'tools': {'image': self.images['application']},
            'fixture': {'image': self.images['fixture'], 'ports': [f'127.0.0.1:{self.ports[3]}:8080']},
            'provider': {'image': self.images['application'], 'ports': [f'0.0.0.0:{self.provider_port}:8080']},
            'openshell-middleware': {'image': self.images['middleware'], 'user': f'{os.getuid()}:{os.getgid()}',
                                    'depends_on': {'fixture': {'condition': 'service_started'}}}}}
        atomic_json(self.app, application)
        identity = {'workspace': 'default', 'mas_id': 'fixture-mas', 'workloads': [
            {'workload_ref': f'compose:{self.project}/service:{role}', 'kind': 'agent', 'agent_id': actor}
            for role, actor in [('caller', 'fixture-source'), ('peer', 'peer-id')]],
            'external_destinations': [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': 'provider-id'}]}
        identity['workloads'].append({'workload_ref': f'compose:{self.project}/service:tools',
                                      'kind': 'mcp_server', 'mcp_server_id': 'tools-id'})
        atomic_json(self.identities, identity)
        bootstrap = self.directory / 'bootstrap'
        bootstrap.mkdir()
        (self.directory / 'inactive-control').mkdir()
        write(bootstrap / 'config.json', json.dumps({'gateway_id': self.project,
            'audience': 'urn:ioc:openshell:mediation', 'public_key_file': '/run/openshell-trust/gateway-public.pem',
            'activation': {'path': '/etc/ioc/control/control.json', 'epoch': 'bootstrap', 'generation': 'bootstrap'},
            'sandboxes': []}), mode=0o644)
        atomic_json(self.directory / 'bootstrap.json', {'services': {'openshell-middleware': {'volumes': [
            f'{bootstrap}:/run/openshell:ro', f'{self.directory / "inactive-control"}:/etc/ioc/control:ro',
            f'{self.gateway.directory / "tls/jwt/public.pem"}:/run/openshell-trust/gateway-public.pem:ro']}}})
        self.compose('up', '-d', '--no-build', '--pull', 'never', '--wait', 'fixture', 'provider', 'caller', 'peer', 'tools')
        self.originals = [self.service(role) for role in ('caller', 'peer', 'tools')]
        self.compose('up', '-d', '--no-deps', '--no-build', '--pull', 'never', '--wait', 'openshell-middleware', bootstrap=True)
        self.gateway.start()
        self.launcher('up')
        self.runtime_ready = True
        self.reader = state_reader(self.state)
        self.refresh()
        self.report['migration'] = {'original_container_ids': self.originals, 'native': self.sandboxes,
                                    'peer_readiness_delay_seconds': 2.2}
        for original in self.originals:
            assert run('docker', 'inspect', original, check=False).returncode, 'Original application remains outside native isolation'
        print('PASS: public controller migrated three original applications to real native sandboxes', flush=True)

    def refresh(self):
        middleware = self.service('openshell-middleware')
        config = container_json(middleware, '/run/openshell/config.json')
        inventory = {s['id']: s for s in self.gateway.inventory()}
        self.sandboxes = {}
        for binding in config['sandboxes']:
            role = binding['workload_ref'].split('/service:', 1)[1]
            actual = inventory[binding['sandbox_id']]
            assert actual['phase'].lower() == 'ready'
            ids = run('docker', 'ps', '-q', '--filter', 'label=openshell.ai/sandbox-id=' + actual['id'],
                      '--filter', 'label=openshell.ai/isolation-role=sandbox').stdout.split()
            assert len(ids) == 1
            physical = json.loads(run('docker', 'inspect', ids[0]).stdout)[0]
            host = physical['HostConfig']
            assert host['NetworkMode'] == 'none' and not host['Privileged'] and not host.get('CapAdd')
            assert physical['Config']['User'].split(':')[0] not in ('', '0', 'root')
            assert not any(m.get('Destination', '').endswith('docker.sock') for m in physical.get('Mounts', []))
            self.sandboxes[role] = {'id': actual['id'], 'name': actual['name'], 'container_id': ids[0],
                                    'network': 'none', 'image_id': physical['Image']}
        assert set(self.sandboxes) == {'caller', 'peer', 'tools'}
        self.config = config

    def native(self, role, *args):
        raw = run('docker', 'exec', '-i', self.service('openshell-client'), 'openshell', '--gateway', self.project,
                  'sandbox', 'exec', self.sandboxes[role]['name'], '--no-tty', '--no-login-shell', '--timeout', '20',
                  '--', '/usr/local/bin/python3', '/opt/probe.py', *args, timeout=40).stdout
        return json.loads(raw)

    def counter(self, protocol):
        if protocol == 'llm':
            return http(self.provider_url + '/counts')
        return self.native('peer' if protocol == 'a2a' else 'tools', 'counts')

    def register(self, protocol, action):
        trace, span = uuid.uuid4().hex, uuid.uuid4().hex[:16]
        destination = {'a2a': 'peer-id', 'mcp': 'tools-id', 'llm': 'provider-id'}[protocol]
        http(self.fixture_url + '/test/verdict', {'trace_id': trace, 'mas_id': 'fixture-mas',
             'source_agent_id': 'fixture-source', 'destination_agent_id': destination, 'action': action})
        return trace, span, destination

    def records(self, case, action):
        deadline = time.monotonic() + 30
        while True:
            try:
                return validate_audit(http(self.fixture_url + '/audit-records')['records'], case, action,
                                      self.sandboxes['caller']['id'], self.project)
            except AssertionError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(.3)

    def case(self, protocol, action='allow', phase=None):
        trace, span, destination = self.register(protocol, action)
        before = self.counter(protocol)
        result = self.native('caller', 'call', protocol, trace, span)
        after = self.counter(protocol)
        expected = 1 if action == 'allow' else 0
        result.update(destination=destination, action=action, phase=phase or action, before=before, after=after)
        self.report['cases'].append(result)
        assert_effect(before, after, protocol, expected)
        assert (result['result'].get('status') == 200) if expected else result['result'].get('status', 500) >= 400
        result['audit'] = self.records(result, action)
        print('PASS:', phase or action, protocol, 'independent effects:', expected, flush=True)
        return result

    def lease(self, minimum=0):
        lease = container_json(self.service('openshell-middleware'), self.config['activation']['path'])
        assert not lease['revoked'] and all(lease[k] == self.config['activation'][k] for k in ('epoch', 'generation'))
        remaining = (datetime.fromisoformat(lease['expires_at'].replace('Z', '+00:00')) - datetime.now(timezone.utc)).total_seconds()
        if remaining <= minimum:
            raise LeaseTooShort('Lease expiry would confound outage evidence')
        return lease

    def freeze_controller(self, controller, minimum_seconds=12):
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            try:
                self.lease(minimum_seconds)
            except LeaseTooShort:
                time.sleep(.25)
                continue
            run('docker', 'pause', controller)
            try:
                return self.lease(minimum_seconds)
            except LeaseTooShort:
                run('docker', 'unpause', controller)
                time.sleep(.25)
            except BaseException:
                run('docker', 'unpause', controller)
                raise
        raise RuntimeError('Controller did not renew a sufficiently fresh real lease')

    def wait_ready(self):
        # Only observe readiness: never replay or warm with a business request.
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            result = self.launcher('status', check=False)
            status = json.loads(result.stdout) if not result.returncode else {}
            deployments = status.get('deployments', [])
            if status.get('controller_running') and len(deployments) == 1 and deployments[0].get('active'):
                self.refresh()
                try:
                    self.lease(12)
                    return
                except LeaseTooShort:
                    pass
            time.sleep(.25)
        raise RuntimeError('Public runtime did not regain a fresh qualified generation')

    def outage(self, middleware):
        protocol = 'llm'
        trace, span, destination = self.register(protocol, 'allow')
        before = self.counter(protocol)
        controller = self.reader.controller_identity()['container_id']
        target = self.service('openshell-middleware' if middleware else 'fixture')
        paused_controller = paused_target = False
        try:
            if middleware:
                lease = self.freeze_controller(controller)
                paused_controller = True
            run('docker', 'pause', target);paused_target = True
            result = self.native('caller', 'call', protocol, trace, span)
            after = self.counter(protocol)
            assert_effect(before, after, protocol, 0)
            assert result['result'].get('status', 500) >= 400
            result.update(destination=destination, action='unavailable', phase='middleware-outage' if middleware else 'cf-outage',
                          before=before, after=after)
            if middleware:
                assert self.lease() == lease, 'Middleware outage had a revoked, expired or changed lease'
                result['unchanged_valid_lease'] = lease
        finally:
            if paused_target:run('docker', 'unpause', target)
            if paused_controller:run('docker', 'unpause', controller)
        if not middleware:
            result['audit'] = self.records(result, 'unavailable')
        self.report['cases'].append(result)
        print('PASS:', result['phase'], 'zero independent receiver effects', flush=True)
        self.wait_ready()
        self.case('llm', phase='fresh-recovery')

    def execute(self):
        self.prepare()
        readiness = self.native('peer', 'health')
        assert readiness['ready'] and readiness['probe_elapsed_seconds'] >= 2.2, 'Slow healthy readiness regression not exercised'
        self.report['slow_readiness'] = readiness
        print('PASS: native healthy readiness probe exceeds the former two-second execution limit', flush=True)
        for protocol in ('a2a', 'mcp', 'llm'):
            self.case(protocol)
            self.case(protocol, 'block')
            self.case(protocol, phase='fresh-allow-after-denial')
        before = self.counter('llm')
        assert self.native('caller', 'bypass')['raw_tcp_denied']
        assert_effect(before, self.counter('llm'), 'llm', 0)
        self.report['raw_tcp_denied'] = True
        before = self.counter('a2a')
        requests = [self.register('a2a', 'allow') for _ in range(2)]
        with ThreadPoolExecutor(max_workers=2) as pool:
            replies = list(pool.map(lambda request: self.native('caller', 'call', 'a2a', request[0], request[1]), requests))
        after = self.counter('a2a')
        assert_effect(before, after, 'a2a', 2)
        for reply, (_, _, destination) in zip(replies, requests):
            assert reply['result'].get('status') == 200
            reply['destination'] = destination
            reply['audit'] = self.records(reply, 'allow')
        assert len({r['trace'] for r in replies}) == 2
        self.report['concurrent'] = {'before': before, 'after': after, 'runs': replies}
        print('PASS: concurrent native A2A requests, two independent effects and distinct audit references', flush=True)
        self.outage(False)
        self.outage(True)
        controller = self.reader.controller_identity()['container_id']
        generated = Path(self.reader.manifest()['deployments'][0]['output_directory'])
        revision = self.reader.read_json(generated / 'control/control.json')['revision']
        run('docker', 'restart', controller)
        await_state(generated, EnrollmentProcess(self.state),
                    lambda _: self.reader.read_json(generated / 'control/control.json')['revision'] > revision)
        self.report['controller_restarted'] = True
        self.refresh()
        self.case('a2a', phase='controller-restart-recovery')

    def close(self):
        if self.closed:
            return
        errors = []
        def attempt(label, operation):
            try:
                return operation()
            except Exception as error:
                errors.append(label + ': ' + str(error))
                return None
        if self.runtime_ready:
            for role in ('openshell-middleware',):
                try:
                    logs = run('docker', 'logs', self.service(role), check=False)
                    (self.output / (role + '.log')).write_text(logs.stdout + logs.stderr)
                except Exception:
                    pass
            try:
                logs = run('docker', 'logs', self.reader.controller_identity()['container_id'], check=False)
                (self.output / 'controller-diagnostics.log').write_text(logs.stdout + logs.stderr)
            except Exception:
                pass
        if self.owner.exists():
            result = attempt('public retirement', lambda: self.launcher('down', check=False))
            if result is not None and result.returncode and self.runtime_ready:
                errors.append('public retirement returned nonzero')
        if self.gateway.available:
            def retire():
                inventory = self.gateway.inventory()
                deadline = time.monotonic() + 60
                while inventory and time.monotonic() < deadline:
                    time.sleep(1)
                    inventory = self.gateway.inventory()
                if inventory:
                    # Cleanup is scoped to this random fixture gateway. A public
                    # retirement failure still fails the suite even if repaired.
                    errors.append('public retirement left native sandboxes')
                    run('python3', ROOT / 'scripts/runtime/adapter_controller.py', 'stop',
                        '--repo', ROOT, '--directory', self.state / 'controller')
                    for sandbox in inventory:
                        self.gateway.cli('sandbox', 'delete', sandbox['name'])
                    inventory = self.gateway.inventory()
                assert not inventory, 'Native retirement left sandboxes behind'
                self.report['retired_inventory'] = inventory
            attempt('native inventory', retire)
        attempt('controller cleanup', lambda: stop_test_controller(self.state, self.output))
        if self.gateway.prepared:
            def gateway_down():
                result = self.gateway.compose('logs', '--no-color', check=False)
                (self.output / 'gateway.log').write_text(result.stdout + result.stderr)
                self.gateway.compose('down', '--volumes', '--remove-orphans')
            attempt('gateway cleanup', gateway_down)
            # Native Linux bind mounts retain the root gateway's ownership.
            # Restore only this disposable trust tree before host removal.
            attempt('gateway ownership cleanup', lambda: self.gateway.tool(
                'chown', '-R', f'{os.getuid()}:{os.getgid()}', self.gateway.directory, user='0:0'))
        if self.app.exists():
            attempt('application cleanup', lambda: self.compose('down', '--volumes', '--remove-orphans'))
        self.closed = True
        if errors:
            raise RuntimeError('; '.join(errors))


def qualify(output):
    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='ioc-openshell-ci-') as temporary:
        campaign = Campaign(Path(temporary).resolve(), output)
        try:
            campaign.execute()
            campaign.close()
            campaign.report['passed'] = True
        except BaseException as error:
            campaign.report['error'] = str(error)
            try:
                campaign.close()
            except Exception as cleanup_error:
                campaign.report['cleanup_error'] = str(cleanup_error)
            raise
        finally:
            (output / 'evidence.json').write_text(json.dumps(campaign.report, indent=2) + '\n')
