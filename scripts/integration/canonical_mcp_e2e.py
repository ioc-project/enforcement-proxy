#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Required real MCP and simultaneous-MAS qualification through the public setup.

CF is an explicitly controlled published-contract TEST FIXTURE. MCP effects,
actual received CF references and stored audit identities are independent checks.
No demo or CFN registry is provisioned or consulted.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

from canonical_controller_e2e import ROOT, atomic_environment, atomic_json, state_reader, stop_test_controller
from composed_envoy_e2e import docker


def read_json(url, value=None):
    data = None if value is None else json.dumps(value).encode()
    request = urllib.request.Request(url, data=data, headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


def wait(check, label, timeout=240):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = check()
        if result:
            return result
        time.sleep(.25)
    raise RuntimeError('timed out waiting for ' + label)



def fresh_state(reader, directory):
    try:
        state = reader.read_json(directory / 'state.json')
        control = reader.read_json(directory / 'control/control.json')
        from datetime import datetime, timezone
        if (state['phase'] == 'Active' and not control['revoked']
                and state['generation'] == control['generation'] and state['epoch'] == control['epoch']
                and datetime.fromisoformat(control['expires_at'].replace('Z', '+00:00')) > datetime.now(timezone.utc)):
            return state
    except (OSError, ValueError, KeyError, TypeError, RuntimeError):
        pass
    return None


def audit_ready(installation, trace):
    try:
        return installation.audit(trace)
    except (OSError, ValueError, urllib.error.URLError):
        return None


class Installation:
    def __init__(self, master, state_root, label, adapter, images, output):
        self.project = 'ioc-mcp-' + label + '-' + secrets.token_hex(5)
        self.directory = master / label
        self.directory.mkdir()
        self.application_directory = self.directory / 'application'
        self.application_directory.mkdir()
        self.application_file = self.application_directory / 'compose.json'
        self.environment_file = self.directory / 'installation.env'
        self.identity_file = self.directory / 'identities.json'
        self.state_root, self.adapter, self.images, self.output = state_root, adapter, images, output
        self.reader = state_reader(state_root)
        self.generated = None
        self.invoked = False
        self.identities = {'workspace': 'default', 'mas_id': 'canonical-mas-' + label, 'workloads': [
            {'workload_ref': 'compose:' + self.project + '/service:caller', 'kind': 'agent', 'agent_id': 'canonical-caller-' + label},
            {'workload_ref': 'compose:' + self.project + '/service:peer', 'kind': 'agent', 'agent_id': 'canonical-peer-' + label},
            {'workload_ref': 'compose:' + self.project + '/service:tools', 'kind': 'mcp_server', 'mcp_server_id': 'canonical-tools-' + label}]}
        self.environment = {'RUNTIME_ADAPTER': adapter, 'RUNTIME_IMAGES': 'local',
            'RUNTIME_INSTALLATION_ID': self.project, 'RUNTIME_STATE_DIRECTORY': str(state_root),
            'RUNTIME_IDENTITY_FILE': str(self.identity_file), 'COMPOSE_FILE': str(self.application_file),
            'COMPOSE_PROJECT_NAME': self.project, 'OPERATOR_DOCKER_IMAGE': images['operator'],
            'CF_ENFORCEMENT_ADDRESS': 'fixture:50051', 'CF_ENFORCEMENT_TIMEOUT': '2s',
            'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true', 'AUDIT_QUEUE_CAPACITY': '256', 'AUDIT_RPC_TIMEOUT': '2s',
            'MAX_MEDIATED_BODY_BYTES': '65536', 'AUDIT_CAPTURE_MAX_BYTES': '4096', 'AUDIT_REDACT_PATTERNS': '[]'}
        caller = {'image': images['app'], 'environment': {'A2A_HTTP_URLS': json.dumps({'peer': 'http://peer:8080/agent-execute'}), 'MCP_SERVER_URL': 'http://tools:8080/mcp'}}
        self.application = {'services': {'caller': caller, 'peer': {'image': images['app']}, 'tools': {'image': images['app'], 'ports': ['127.0.0.1::8080']},
            'fixture': {'image': images['app'], 'ports': ['127.0.0.1::8080']}}}
        gateway = 'envoy' if adapter == 'envoy' else 'agentbridge'
        self.application['services'][gateway] = {'depends_on': {'fixture': {'condition': 'service_started'}}}
        if adapter == 'envoy':
            self.environment.update(SIDECAR_IMAGE=images['sidecar'], TRACEPARENT_WASM_IMAGE=images['wasm'])
        else:
            self.environment.update(SHADI_VERIFIER_IMAGE=images['verifier'], SHADI_HOST_IMAGE=images['host'], SLIM_MCP_HOST_IMAGE=images['mcp'])
            caller['environment'].update(SHADI_HOST_SERVICE='caller-host', SHADI_MCP_HOST_SERVICE='caller-native', SHADI_MCP_TOOLS='["calculate"]', MCP_NATIVE_SOCKET='/run/mcp/mcp.sock')
            caller['volumes'] = ['caller-ipc:/run/host', 'caller-mcp:/run/mcp']
            caller['depends_on'] = {name: {'condition': 'service_started'} for name in ('caller-host', 'caller-native')}
            self.application['volumes'] = {'caller-ipc': {}, 'caller-mcp': {}}
            self.application['services']['peer']['environment'] = {'SHADI_HOST_SERVICE': 'peer-host'}
            self.application['services']['tools']['environment'] = {'SHADI_MCP_HOST_SERVICE': 'tools-native'}
            self.application['services'].update({
                'caller-host': {'image': images['host'], 'environment': {'HOST_ROLE': 'ingress'}, 'volumes': ['caller-ipc:/run/host']},
                'peer-host': {'image': images['host'], 'environment': {'HOST_ROLE': 'http-executor', 'HOST_EXECUTOR_URL': 'http://peer:8080/agent-execute'}},
                'caller-native': {'image': images['mcp'], 'environment': {'MCP_ROLE': 'client'}, 'volumes': ['caller-mcp:/run/host']},
                'tools-native': {'image': images['mcp'], 'environment': {'MCP_ROLE': 'server'}}})
        self.save()

    def save(self):
        atomic_environment(self.environment_file, self.environment)
        atomic_json(self.application_file, self.application)
        atomic_json(self.identity_file, self.identities)

    def invoke(self, action, check=True):
        self.invoked = True
        environment = os.environ | {'RUNTIME_ENV': str(self.environment_file), 'DEV_BUILD': 'false', 'DEV_INFRA': 'docker', 'RUNTIME_WAIT_TIMEOUT': '300'}
        with (self.output / (self.project + '-launcher.log')).open('a') as log:
            return subprocess.run(['bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), action], cwd=self.directory,
                env=environment, stdout=log, stderr=subprocess.STDOUT, timeout=360, check=check)

    def resolve(self):
        self.reader = state_reader(self.state_root)
        entries = self.reader.manifest()['deployments']
        entry = next(entry for entry in entries if entry['project'] == self.project)
        self.generated = Path(entry['output_directory'])
        return self.active()

    def active(self):
        if self.reader.poll() is not None:
            raise RuntimeError('owned shared controller exited')
        return fresh_state(self.reader, self.generated)

    def changed(self, old):
        return wait(lambda: (state if (state := self.active()) and state['generation'] != old['generation'] else None), self.project + ' replacement generation')

    def container(self, service, running=True):
        ids = docker('ps', '-q' if running else '-aq', '--filter', 'label=com.docker.compose.project=' + self.project,
                     '--filter', 'label=com.docker.compose.service=' + service).split()
        if not ids and self.adapter == 'envoy' and service in ('caller', 'peer', 'tools'):
            # Observe the generated replica through its canonical identity; the
            # logical source services are intentionally disabled by containment.
            member = next(m for m in self.identities['workloads'] if m['workload_ref'].endswith('/service:' + service))
            key = 'MCP_SERVER_ID' if member['kind'] == 'mcp_server' else 'AGENT_ID'
            expected = member['mcp_server_id' if key == 'MCP_SERVER_ID' else 'agent_id']
            candidates = docker('ps', '-q' if running else '-aq', '--filter', 'label=com.docker.compose.project=' + self.project).split()
            for candidate in candidates:
                values = json.loads(docker('inspect', '--format', '{{json .Config.Env}}', candidate))
                if key + '=' + expected in values:
                    ids.append(candidate)
        if len(ids) != 1:
            raise RuntimeError('expected exactly one scoped ' + service + ' instance')
        return ids[0]

    def endpoint(self, service, port):
        return 'http://' + docker('port', self.container(service), str(port) + '/tcp')

    def effects(self):
        # Trusted test observation reads the backend's independent counter from
        # its own namespace; isolated bridges grant no host publication path.
        raw = docker('exec', self.container('tools'), '/fixture', '--counts')
        return json.loads(raw)['upstream'].get('/mcp/tools/call', 0)

    def references(self):
        return read_json(self.endpoint('fixture', 8080) + '/requests') or []

    def audit(self, trace):
        records = read_json(self.endpoint('fixture', 8080) + '/audit-records').get('records', [])
        return [record for record in records if record.get('traceId') == trace]

    def call(self, action, local_block=False, expect_audit=True):
        trace, span = secrets.token_hex(16), secrets.token_hex(8)
        expected = {'trace_id': trace, 'mas_id': self.identities['mas_id'], 'source_agent_id': self.identities['workloads'][0]['agent_id'],
                    'destination_agent_id': self.identities['workloads'][2]['mcp_server_id'], 'action': action}
        read_json(self.endpoint('fixture', 8080) + '/test/verdict', expected)
        before, received = self.effects(), len(self.references())
        message = 'actual-effect-' + trace
        body = {'jsonrpc': '2.0', 'id': 2, 'method': 'tools/call', 'params': {'name': 'calculate', 'arguments': {'message': message},
            '_meta': {'traceparent': '00-' + trace + '-' + span + '-01', 'event.id': 'event-' + trace}}}
        process = subprocess.run(['docker', 'exec', self.container('caller'), '/fixture', '--mcp-call', json.dumps(body)],
            text=True, capture_output=True, timeout=35)
        response = json.loads(process.stdout) if process.returncode == 0 else {'transport_error': True}
        if not local_block and process.returncode:
            raise RuntimeError('active MCP source transport failed: ' + process.stderr[-1000:])
        if local_block:
            assert self.effects() == before and len(self.references()) == received, 'inactive MAS reached CF or executed a tool'
            assert not isinstance(response.get('response'), dict) or 'result' not in response['response'], 'inactive MCP call returned a tool result'
            return {'trace_id': trace, 'local_fence': True, 'effects_delta': 0}
        observed = [value for value in self.references() if value['trace_id'] == trace]
        assert len(observed) == 1, observed
        for key in ('mas_id', 'source_agent_id', 'destination_agent_id'):
            assert observed[0][key] == expected[key], (key, observed)
        assert observed[0]['extra']['ioc.item.kind'] == 'tool_call', observed
        assert observed[0]['extra']['ioc.transport'] == ('http' if self.adapter == 'envoy' else 'slim'), observed
        assert self.effects() - before == (1 if action == 'allow' else 0), 'actual MCP tool effect disagrees with CF disposition'
        if action == 'allow':
            result = response['response']['result']
            assert result['content'][0]['text'] == message, response
        else:
            assert not isinstance(response.get('response'), dict) or 'result' not in response['response'], response
        if not expect_audit:
            return {'trace_id': trace, 'decision': action, 'cfn_audit_unavailable': True, 'effects_delta': self.effects() - before}
        records = wait(lambda: (values if (values := self.audit(trace)) and
            (len(values) >= 2 if self.adapter == 'shadi' else any(value.get('appliedOutcome') for value in values)) else None), 'final canonical MCP audit', 30)
        for record in records:
            assert record['masId'] == expected['mas_id'] and record['sourceAgentId'] == expected['source_agent_id'] and record['destinationAgentId'] == expected['destination_agent_id'], record
        finals = [value for value in records if value.get('appliedOutcome') in ('APPLIED_OUTCOME_ALLOWED', 'APPLIED_OUTCOME_BLOCKED')]
        assert len(finals) == 1 and finals[0]['appliedOutcome'] == ('APPLIED_OUTCOME_ALLOWED' if action == 'allow' else 'APPLIED_OUTCOME_BLOCKED'), records
        return {'trace_id': trace, 'mas_id': expected['mas_id'], 'source_agent_id': expected['source_agent_id'], 'mcp_server_id': expected['destination_agent_id'],
            'decision': action, 'effects_delta': self.effects() - before, 'audit_record_ids': [value['auditRecordId'] for value in records]}

    def remove_mcp(self):
        self.identities['workloads'] = self.identities['workloads'][:2]
        caller = self.application['services']['caller']
        caller['environment'].pop('MCP_SERVER_URL')
        if self.adapter == 'shadi':
            for key in ('SHADI_MCP_HOST_SERVICE', 'SHADI_MCP_TOOLS', 'MCP_NATIVE_SOCKET'):
                caller['environment'].pop(key)
            caller['volumes'] = ['caller-ipc:/run/host']
            caller['depends_on'].pop('caller-native')
            for name in ('caller-native', 'tools-native'):
                self.application['services'].pop(name)
        self.application['services'].pop('tools')
        self.save()

    def cleanup(self):
        if self.invoked:
            self.invoke('down', check=False)
        ids = docker('ps', '-aq', '--filter', 'label=com.docker.compose.project=' + self.project).split()
        for cid in ids:
            (self.output / (cid + '.log')).write_text(docker('logs', cid, check=False))
        compose = ['docker', 'compose', '--project-name', self.project, '--project-directory', str(self.application_directory),
            '--env-file', str(self.environment_file), '-f', str(self.application_file), '-f', str(ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'), '--profile', self.adapter]
        subprocess.run([*compose, 'down', '--remove-orphans', '--volumes'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)


def images_from_environment(adapter):
    images = {'app': os.environ.get('CONTROLLER_APPLICATION_IMAGE', 'ioc-controller-application:integration'),
              'operator': os.environ.get('CONTROLLER_OPERATOR_DOCKER_IMAGE', 'ioc-operator-docker:dev')}
    if adapter == 'envoy':
        images.update(sidecar=os.environ.get('COMPOSED_SIDECAR_IMAGE', 'ioc-composed-sidecar:integration'), wasm=os.environ.get('COMPOSED_WASM_IMAGE', 'ioc-composed-wasm:integration'))
    else:
        images.update(host=os.environ.get('SHADI_TEST_HOST_IMAGE', 'ioc-enforcement-shadi-host:dev'),
            verifier=os.environ.get('SHADI_TEST_VERIFIER_IMAGE', 'ioc-enforcement-shadi-verifier:dev'),
            mcp=os.environ.get('SLIM_MCP_HOST_IMAGE', 'ioc-enforcement-slim-mcp-host:dev'))
    return images


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--adapter', choices=('envoy', 'shadi'), required=True)
    parser.add_argument('--output', type=Path)
    args = parser.parse_args()
    output = (args.output or ROOT / 'integration-results' / ('canonical-mcp-' + args.adapter)).resolve()
    output.mkdir(parents=True, exist_ok=True)
    images = images_from_environment(args.adapter)
    for image in images.values():
        docker('image', 'inspect', image)
    report = {'passed': False, 'scope': args.adapter + ' real MCP transport/controller lifecycle and two independently identified MAS in one supervisor; test-only published CF contract, not production policy', 'calls': [], 'cases': []}
    installations = []
    with tempfile.TemporaryDirectory(prefix='ioc-mcp-qualification-') as temporary:
        master = Path(temporary).resolve()
        state_root = master / 'private-state'
        try:
            first = Installation(master, state_root, 'alpha', args.adapter, images, output)
            second = Installation(master, state_root, 'beta', args.adapter, images, output)
            installations = [first, second]
            first.invoke('up')
            a = wait(first.resolve, 'first MAS Active')
            supervisor = first.reader.controller_identity()
            second.invoke('up')
            b = wait(second.resolve, 'second MAS Active')
            assert first.reader.controller_identity() == supervisor, 'second enrollment replaced the shared supervisor'
            assert first.active()['generation'] == a['generation'], 'second MAS enrollment rolled the first MAS'
            assert len(first.reader.manifest()['deployments']) == 2, 'MAS contexts were not independently enrolled'
            report['cases'].append('two simultaneous independently identified MAS, unchanged shared supervisor')
            for installation in installations:
                report['calls'] += [installation.call('allow'), installation.call('block')]
            old_audit = first.audit(report['calls'][0]['trace_id'])
            audit_generation = first.active()['generation']
            read_json(first.endpoint('fixture', 8080) + '/test/audit-availability', {'available': False})
            time.sleep(7)
            assert first.active()['generation'] == audit_generation, 'CFN append outage changed admission generation'
            report['calls'] += [first.call('allow', expect_audit=False), first.call('block', expect_audit=False)]
            assert all(not first.audit(call['trace_id']) for call in report['calls'][-2:]), 'unavailable CFN append unexpectedly stored records'
            read_json(first.endpoint('fixture', 8080) + '/test/audit-availability', {'available': True})
            wait(lambda: all(audit_ready(first, call['trace_id']) for call in report['calls'][-2:]), 'queued CFN delivery after recovery', 30)
            report['cases'].append('CFN append outage preserves independent Active enforcement and real allow/block effects; volatile queue recovers')
            baseline_b = second.active()
            baseline_control_b = second.reader.read_json(second.generated / 'control/control.json')
            fenced_ids = [first.container(name) for name in ('caller', 'peer', 'tools')]
            references_before_revocation = len(first.references())
            first.identity_file.write_text('{invalid owner identity')
            wait(lambda: first.reader.read_json(first.generated / 'control/control.json')['revoked'], 'invalid first leaf revoked', 30)
            if args.adapter == 'envoy':
                # Physical Envoy containment stops compromised/invalid members;
                # absence of a running process is the enforced deny result.
                wait(lambda: all(docker('inspect', '--format', '{{.State.Running}}', cid) == 'false'
                                 for cid in fenced_ids), 'invalid Envoy membership processes stopped', 30)
                assert len(first.references()) == references_before_revocation, 'revoked processes emitted CF requests'
            else:
                report['calls'].append(first.call('allow', local_block=True))
            report['calls'].append(second.call('allow'))
            time.sleep(7)
            assert second.active()['generation'] == baseline_b['generation'], 'unrelated invalid leaf rolled healthy MAS'
            assert second.reader.read_json(second.generated / 'control/control.json')['revision'] > baseline_control_b['revision'], 'unrelated MAS lease did not renew'
            report['cases'].append('invalid first identity leaf fences MCP while unrelated MAS continues forwarding and renewing')
            first.identities['workloads'][0]['agent_id'] = 'replacement-caller-alpha'
            first.identities['workloads'][2]['mcp_server_id'] = 'replacement-tools-alpha'
            first.save()
            a = first.changed(a)
            report['calls'] += [first.call('allow'), first.call('block')]
            assert first.audit(report['calls'][0]['trace_id']) == old_audit, 'stored historical identities changed after owner ID replacement'
            report['cases'].append('agent and MCP ID replacement propagate to actual CF requests, effects and immutable audit')
            first.environment['CF_ENFORCEMENT_TIMEOUT'] = '1500ms'
            first.save()
            a = first.changed(a)
            report['calls'].append(first.call('allow'))
            old_tools = first.container('tools')
            docker('restart', old_tools)
            a = first.changed(a)
            assert first.container('tools') != old_tools, 'restarted MCP process inherited old startup qualification'
            report['calls'].append(first.call('allow'))
            report['cases'].append('owner configuration update and physical MCP backend restart require fresh generation')
            first.remove_mcp()
            a = first.changed(a)
            assert not docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + first.project, '--filter', 'label=com.docker.compose.service=tools'), 'removed MCP backend still running'
            if args.adapter == 'shadi':
                for service in ('caller-native', 'tools-native'):
                    assert not docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + first.project, '--filter', 'label=com.docker.compose.service=' + service), 'removed native MCP host still running'
            report['calls'].append(second.call('allow'))
            assert second.active()['generation'] == baseline_b['generation'], 'first MAS lifecycle altered unrelated MAS generation'
            report['cases'].append('partial MCP membership/connection removal retires backend and native hosts, unrelated MAS remains active')
            first.invoke('down')
            assert len(second.reader.manifest()['deployments']) == 1 and second.active(), 'scoped down retired unrelated MAS'
            report['calls'].append(second.call('allow'))
            report['cases'].append('one-MAS public down preserves unrelated active MAS and actual forwarding')
            second.invoke('down')
            assert not second.reader.manifest()['deployments'], 'final public down did not retire both contexts'
            report.update(passed=True, supervisor=supervisor, images={key:{'tag':value,'id':docker('image','inspect','--format','{{.Id}}',value)} for key,value in images.items()})
        finally:
            for installation in installations:
                installation.cleanup()
            stop_test_controller(state_root, output)
            (output / 'evidence.json').write_text(json.dumps(report, indent=2) + '\n')
    print('Canonical MCP and shared-MAS qualification passed:', output)


if __name__ == '__main__':
    main()
