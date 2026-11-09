#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Isolated Docker controller lifecycle qualification, without demos or CFN reads.

Uses explicit test owner IDs and the published-contract protocol fixture image.
Images must already be rebuilt from current source; this never pulls/builds them.
"""
import argparse
from datetime import datetime, timezone
import json
import importlib.util
import shutil
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time

from composed_envoy_e2e import ROOT, docker


def atomic_json(path, value):
    pending = path.with_suffix('.pending.json')
    with pending.open('w') as output:
        json.dump(value, output)
        output.flush()
        os.fsync(output.fileno())
    os.replace(pending, path)


def snapshot(root, reader=None):
    try:
        read = reader.read_json if reader is not None else lambda path: json.loads(path.read_text())
        state = read(root / 'state.json')
        control = read(root / 'control/control.json')
        if (state['phase'] == 'Active' and not control['revoked']
                and state['generation'] == control['generation']
                and state['epoch'] == control['epoch']
                and datetime.fromisoformat(control['expires_at'].replace('Z', '+00:00')) > datetime.now(timezone.utc)):
            return state
    except (OSError, ValueError, KeyError):
        pass
    return None


def await_state(root, process, predicate, timeout=180):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if process.poll() is not None:
            raise RuntimeError('controller exited before qualification; see controller.log')
        state = snapshot(root, getattr(process, "reader", None))
        if state and predicate(state):
            return state
        time.sleep(0.25)
    raise RuntimeError('controller did not qualify expected generation; see controller.log')


def members(project):
    ids = docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + project).split()
    result = {}
    for cid in ids:
        service = docker('inspect', '--format', '{{index .Config.Labels "com.docker.compose.service"}}', cid)
        if service not in ('caller', 'peer'):
            continue
        values = json.loads(docker('inspect', '--format', '{{json .Config.Env}}', cid))
        selected = dict(value.split('=', 1) for value in values if value.startswith(('MAS_ID=', 'AGENT_ID=', 'MCP_SERVER_ID=', 'WORKSPACE=')))
        if selected.get('AGENT_ID'):
            result[selected['AGENT_ID']] = {'id': cid, 'identity': selected}
    return result


def state_reader(root):
    spec = importlib.util.spec_from_file_location('canonical_native_storage', ROOT / 'scripts/runtime/native_storage.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.StateReader(root)


class EnrollmentProcess:
    """Observe the owned supervisor through bounded nonsecret metadata only."""
    def __init__(self, root):
        self.reader = state_reader(root)

    def poll(self):
        return self.reader.poll()


def stop_test_controller(root, output):
    if not root.exists():
        return
    reader = state_reader(root)
    try:
        identity = reader.controller_identity()
    except FileNotFoundError:
        return
    subprocess.run(['python3', str(ROOT / 'scripts/runtime/adapter_controller.py'), 'stop',
        '--repo', str(ROOT), '--directory', str(root / 'controller')], check=True, timeout=30)
    if identity['kind'] == 'docker-volume':
        (output / 'controller.log').write_text(docker('logs', identity['container_id'], check=False))
        # This helper is only used for random disposable qualification roots.
        # Normal public down deliberately retains persistent controller state.
        docker('rm', identity['container_id'])
        docker('volume', 'rm', identity['volume'])
    elif (root / 'controller/controller.log').exists():
        shutil.copyfile(root / 'controller/controller.log', output / 'controller.log')


def atomic_environment(path, values):
    pending = path.with_suffix('.pending.env')
    with open(pending, 'w', opener=lambda name, flags: os.open(name, flags, 0o600)) as output:
        for key, value in values.items():
            # All test values are literal single-line data (paths may contain spaces).
            output.write(key + '=' + str(value) + '\n')
        output.flush()
        os.fsync(output.fileno())
    os.replace(pending, path)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--adapter', choices=('envoy', 'shadi'), default='envoy')
    parser.add_argument('--output', type=Path)
    args = parser.parse_args()
    output = (args.output or ROOT / 'integration-results' / ('canonical-controller' if args.adapter == 'envoy' else 'canonical-controller-shadi')).resolve()
    output.mkdir(parents=True, exist_ok=True)
    (output / 'evidence.json').unlink(missing_ok=True)
    project = 'ioc-controller-test-' + secrets.token_hex(5)
    base = ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'
    images = {'app': os.environ.get('CONTROLLER_APPLICATION_IMAGE', 'ioc-controller-application:integration'),
              'core': os.environ.get('COMPOSED_MEDIATION_CORE_IMAGE', 'ioc-scaling-enforcement-mediation:integration'),
              'operator': os.environ.get('CONTROLLER_OPERATOR_DOCKER_IMAGE', 'ioc-operator-docker:dev')}
    if args.adapter == 'envoy':
        images.update(sidecar=os.environ.get('COMPOSED_SIDECAR_IMAGE', 'ioc-composed-sidecar:integration'),
                      wasm=os.environ.get('COMPOSED_WASM_IMAGE', 'ioc-composed-wasm:integration'))
    else:
        images.update(host=os.environ.get('SHADI_TEST_HOST_IMAGE', 'ioc-enforcement-shadi-host:dev'),
                      verifier=os.environ.get('SHADI_TEST_VERIFIER_IMAGE', 'ioc-enforcement-shadi-verifier:dev'))
    required_images = [*images.values(), 'postgres:17-alpine']
    if args.adapter == 'envoy':
        required_images.append('envoyproxy/envoy:contrib-v1.38.0')
    for image in required_images:
        docker('image', 'inspect', image)
    report = {'passed': False, 'scope': 'public env + canonical identity + native Compose launcher, actual Docker controller/applier and native ' + args.adapter + '; explicit test IDs; no CFN registry; no demos'}
    with tempfile.TemporaryDirectory(prefix=project) as temporary:
        directory = Path(temporary).resolve()
        app_directory = directory / 'application'
        app_directory.mkdir()
        state_root = directory / 'private-state'
        identity_path = directory / 'identities.json'
        application = app_directory / 'compose.json'
        env_path = directory / 'installation.env'
        for name in ('server', 'client'):
            (directory / 'journal' / name).mkdir(parents=True)
        # This fixture asserts records through the internal debug audit API.
        environment = {'AUDIT_PERSISTENCE_MODE': 'AUDIT_PERSISTENCE_MODE_INTERNAL',
            'DB_PASSWORD': secrets.token_hex(20), 'CF_ENFORCEMENT_ADDRESS': 'fixture:50051',
            'CF_ENFORCEMENT_TIMEOUT': '2s', 'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true', 'AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL': 'true',
            'BFF_GRPC_ALLOW_INSECURE_LOCAL': 'true', 'JOURNAL_TLS_DIRECTORY': str(directory / 'journal'),
            'AUDIT_REDACT_PATTERNS': '[]', 'MAX_MEDIATED_BODY_BYTES': '65536', 'AUDIT_CAPTURE_MAX_BYTES': '4096',
            'MEDIATION_CORE_IMAGE': images['core'], 'OPERATOR_DOCKER_IMAGE': images['operator'], 'RUNTIME_ADAPTER': args.adapter, 'RUNTIME_IMAGES': 'local',
            'RUNTIME_IDENTITY_FILE': str(identity_path), 'RUNTIME_INSTALLATION_ID': project,
            'RUNTIME_STATE_DIRECTORY': str(state_root), 'COMPOSE_FILE': str(application), 'COMPOSE_PROJECT_NAME': project,
            'GITHUB_TOKEN': 'unused-test-build-input'}
        app = {'services': {'caller': {'image': images['app'], 'environment': {'A2A_HTTP_URLS': json.dumps({'peer': 'http://peer:8080'})}},
            'peer': {'image': images['app']}, 'fixture': {'image': images['app']}}}
        gateway = 'envoy'
        if args.adapter == 'envoy':
            environment.update(SIDECAR_IMAGE=images['sidecar'], TRACEPARENT_WASM_IMAGE=images['wasm'])
            app['services']['envoy'] = {'depends_on': {'fixture': {'condition': 'service_started'}}}
        else:
            gateway = 'agentbridge'
            environment.update(SHADI_VERIFIER_IMAGE=images['verifier'], SHADI_HOST_IMAGE=images['host'])
            app['services']['agentbridge'] = {'depends_on': {'fixture': {'condition': 'service_started'}}}
            app['volumes'] = {'caller-ipc': {}}
            app['services']['caller']['environment'] = {'A2A_HTTP_URLS': json.dumps({'peer': 'http://peer:8080/agent-execute'}), 'SHADI_HOST_SERVICE': 'caller-host'}
            app['services']['caller']['volumes'] = ['caller-ipc:/run/host']
            app['services']['caller']['depends_on'] = {'caller-host': {'condition': 'service_started'}}
            app['services']['peer']['environment'] = {'SHADI_HOST_SERVICE': 'peer-host'}
            app['services']['caller-host'] = {'image': images['host'], 'environment': {'HOST_ROLE': 'ingress'}, 'volumes': ['caller-ipc:/run/host']}
            app['services']['peer-host'] = {'image': images['host'], 'environment': {'HOST_ROLE': 'http-executor', 'HOST_EXECUTOR_URL': 'http://peer:8080/agent-execute'}}
        atomic_json(application, app)
        identities = {'workspace': 'default', 'mas_id': 'fixture-mas', 'workloads': [
            {'workload_ref': 'compose:' + project + '/service:caller', 'kind': 'agent', 'agent_id': 'fixture-source'},
            {'workload_ref': 'compose:' + project + '/service:peer', 'kind': 'agent', 'agent_id': 'inbound-allow'}]}
        atomic_json(identity_path, identities)
        atomic_environment(env_path, environment)
        launcher = ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'
        launch_environment = os.environ | {'RUNTIME_ENV': str(env_path), 'DEV_INFRA': 'docker', 'DEV_BUILD': 'false',
            'RUNTIME_WAIT_TIMEOUT': '240', 'SIDECAR_IMAGE': 'must-not-use-inherited:old', 'SHADI_HOST_IMAGE': 'must-not-use-inherited:old'}
        compose = ['docker', 'compose', '--project-name', project, '--project-directory', str(app_directory),
            '--env-file', str(env_path), '-f', str(application), '-f', str(base), '--profile', args.adapter]
        attempted = False
        with (output / 'launcher.log').open('w') as launcher_log:
            def invoke(action, check=True):
                return subprocess.run(['bash', str(launcher), action], cwd=directory, env=launch_environment,
                    stdout=launcher_log, stderr=subprocess.STDOUT, timeout=300, check=check)
            try:
                attempted = True
                invoke('up')
                reader = state_reader(state_root)
                inventory = reader.manifest()
                assert len(inventory['deployments']) == 1, 'unexpected private enrollment scope'
                entry = inventory['deployments'][0]
                generated = Path(entry['output_directory'])
                process = EnrollmentProcess(state_root)
                initial = await_state(generated, process, lambda _: True)
                assert initial['engine_id'] == json.loads(docker('info', '--format', '{{json .ID}}')), 'daemon identity was not bound'
                first_members = members(project)
                assert set(first_members) == {'fixture-source', 'inbound-allow'}, first_members
                assert all(value['identity']['MAS_ID'] == 'fixture-mas' and value['identity']['WORKSPACE'] == 'default' for value in first_members.values())
                time.sleep(12)
                stable = await_state(generated, process, lambda _: True)
                assert stable['generation'] == initial['generation'], 'unchanged desired state rolled out'
                assert {key:value['id'] for key,value in members(project).items()} == {key:value['id'] for key,value in first_members.items()}, 'no-op replaced containers'
                # Restart the packaged controller against the same native volume.
                # The persisted revision must advance through revocation and
                # fresh qualification; an old active receipt cannot pass.
                controller_before_restart = reader.controller_identity()
                revision_before_restart = reader.read_json(generated / 'control/control.json')['revision']
                docker('restart', controller_before_restart['container_id'])
                recovered_controller = await_state(generated, process, lambda state: reader.read_json(generated / 'control/control.json')['revision'] > revision_before_restart)
                revision_after_restart = reader.read_json(generated / 'control/control.json')['revision']
                assert reader.controller_identity()['volume'] == controller_before_restart['volume'], 'restart discarded native durable storage'
                environment['CF_ENFORCEMENT_TIMEOUT'] = '1500ms'
                atomic_environment(env_path, environment)
                configured = await_state(generated, process, lambda state: state['generation'] != recovered_controller['generation'])
                gateway_id = docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + project, '--filter', 'label=com.docker.compose.service=' + gateway)
                gateway_env = json.loads(docker('inspect', '--format', '{{json .Config.Env}}', gateway_id))
                assert 'CF_ENFORCEMENT_TIMEOUT=1500ms' in gateway_env, 'owner env update remained shadowed by process exports'
                identities['workloads'][1]['agent_id'] = 'explicit-peer-replacement'
                atomic_json(identity_path, identities)
                changed = await_state(generated, process, lambda state: state['generation'] != configured['generation'])
                changed_members = members(project)
                assert set(changed_members) == {'fixture-source', 'explicit-peer-replacement'}, changed_members
                caller = changed_members['fixture-source']['id']
                docker('restart', caller)
                restarted = await_state(generated, process, lambda state: state['generation'] != changed['generation'])
                assert members(project)['fixture-source']['id'] != caller, 'unqualified restarted process reused old grant'
                retained_workloads = identities['workloads']
                identities['workloads'] = []
                atomic_json(identity_path, identities)
                deadline = time.monotonic() + 60
                while time.monotonic() < deadline:
                    retired = reader.read_json(generated / 'state.json')
                    control = reader.read_json(generated / 'control/control.json')
                    if retired['phase'] == 'Retired' and control['revoked'] and not members(project):
                        break
                    time.sleep(0.25)
                else:
                    raise RuntimeError('empty desired membership did not retire managed workloads')
                assert not docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + project,
                                  '--filter', 'label=com.docker.compose.service=' + gateway), 'retired gateway still running'
                # Re-activate, stop the owned controller, then remove all owner
                # sources. Explicit down must recover from captured durable scope
                # and retire those active workloads without consulting source files.
                identities['workloads'] = retained_workloads
                atomic_json(identity_path, identities)
                restored = await_state(generated, process, lambda _: True)
                assert members(project), 'reactivation did not restore workload membership'
                controller = reader.controller_identity()
                docker('stop', '--time', '15', controller['container_id'])
                saved_inputs = {path: path.read_bytes() for path in (env_path, identity_path, application)}
                for path in saved_inputs:
                    path.unlink()
                launch_environment['RUNTIME_STATE_DIRECTORY'] = str(state_root)
                try:
                    invoke('down')
                    assert not members(project), 'source-gone down retained owned workloads'
                    assert not reader.manifest()['deployments'], 'public down retained enrollment'
                    docker('volume', 'inspect', controller['volume'])
                finally:
                    for path, content in saved_inputs.items():
                        path.write_bytes(content)
                        path.chmod(0o600)
                controller = reader.controller_identity()
                report.update(passed=True, cases=['public env/identity/native Compose enrollment', 'active canonical propagation',
                    'stable no-op', 'native controller restart and durable revision recovery', 'live owner environment update', 'explicit agent ID update',
                    'physical restart requalification', 'explicit membership retirement', 'stopped controller/source-gone retirement', 'public scoped down'],
                    generations=[initial['generation'], recovered_controller['generation'], configured['generation'], changed['generation'], restarted['generation']],
                    engine_id=initial['engine_id'], operator_sha256=controller['binary_sha256'], controller=controller,
                    durable_restart={'volume_retained': True, 'previous_revision': revision_before_restart, 'qualified_revision': revision_after_restart},
                    retirement={'phase': retired['phase'], 'revoked': control['revoked'], 'managed_components_stopped': True},
                    images={key: {'tag':tag, 'id':docker('image', 'inspect', '--format', '{{.Id}}', tag)} for key,tag in images.items()})
            finally:
                if attempted:
                    invoke('down', check=False)
                stop_test_controller(state_root, output)
                containers = docker('ps', '-aq', '--filter', 'label=com.docker.compose.project=' + project).split()
                for cid in containers:
                    (output / (cid + '.log')).write_text(docker('logs', cid, check=False))
                subprocess.run([*compose, 'down', '--remove-orphans', '--volumes'], cwd=ROOT,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
                (output / 'evidence.json').write_text(json.dumps(report, indent=2) + '\n')
    print('Public canonical controller Docker lifecycle passed:', output)


if __name__ == '__main__':
    main()
