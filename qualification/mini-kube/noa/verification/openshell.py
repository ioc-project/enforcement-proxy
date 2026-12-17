# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Opt-in native Kubernetes OpenShell business and fail-closed qualification."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager, ExitStack
from datetime import datetime, timezone
import importlib.util
import json
import os
from pathlib import Path
import re
import select
import subprocess
import sys
import time
from urllib.request import urlopen
import uuid
import yaml

ROOT = Path(__file__).resolve().parents[4]
OPERATOR_NAMESPACE = 'ioc-noa-operator'
SOURCE = 'noa-identities'
NATIVE_EVENTS = frozenset({'llm.started', 'llm.completed', 'topology.node.started',
    'topology.node.completed', 'a2a.message.sent', 'a2a.message.received', 'mcp.message.sent'})


def _module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


checks = _module('noa_native_openshell_evidence', Path(__file__).with_name('openshell_evidence.py'))
probes = _module('noa_native_openshell_probes', Path(__file__).with_name('openshell_probes.py'))
sys.path.insert(0, str(Path(__file__).parents[1] / 'runtime'))
canonical = _module('noa_native_openshell_identity', Path(__file__).parents[1] / 'runtime/identity.py')
contract = _module('noa_native_openshell_cf_contract', ROOT / 'scripts/qualification/check_cf_contract.py')


def select_binding(source, bindings, mas_id):
    """Require current immutable source identity, never a name-only retained binding."""
    meta = source['metadata']
    assert meta.get('name') == SOURCE and meta.get('uid') and not meta.get('deletionTimestamp'), 'Current owned identity source is unavailable'
    assert source['data'].get('adapter') == 'openshell', 'Identity source selects another adapter'
    matches = [b for b in bindings if b['metadata'].get('annotations', {}).get('ioc.cisco.com/identity-source') == SOURCE]
    assert len(matches) == 1, 'Expected one source-owned OpenShell binding'
    binding = matches[0]
    assert binding['metadata'].get('annotations', {}).get('ioc.cisco.com/openshell-source') == 'true', 'Binding provenance is not OpenShell'
    assert not binding['metadata'].get('deletionTimestamp') and binding['metadata'].get('uid'), 'Binding is retiring or unidentified'
    assert binding['spec'].get('masUID') == binding['spec'].get('deploymentUID') == meta['uid'], 'Binding belongs to an old identity source UID'
    assert binding['spec'].get('masID') == mas_id, 'Binding canonical MAS differs'
    return binding


def check_lease(binding, activation, minimum_seconds=0):
    meta, spec, status = binding['metadata'], binding['spec'], binding['status']
    gate = status['runtimeGate']
    assert status.get('phase') == 'Active' and status.get('observedGeneration') == meta['generation'], 'Binding status is not current and Active'
    assert status.get('desiredGeneration') == spec['configurationHash'], 'Binding desired generation is stale'
    assert activation.get('binding_uid') == meta['uid'], 'Activation belongs to another binding UID'
    assert gate.get('revoked') is False and gate.get('generation') == activation.get('generation') == spec['configurationHash'], 'No matching active configuration lease'
    assert gate.get('epoch') and gate['epoch'] == activation.get('epoch'), 'Activation epoch differs'
    assert type(gate.get('revision')) is int and gate['revision'] > 0, 'Activation revision is missing'
    expires = datetime.fromisoformat(gate['expires_at'].replace('Z', '+00:00'))
    assert expires.tzinfo is not None and (expires - datetime.now(timezone.utc)).total_seconds() > minimum_seconds, 'Insufficient fresh native activation lease'
    return gate


def check_physical_grant(binding, pods, expected_slots, *, require_ready=True):
    name, generation = binding['metadata']['name'], binding['spec']['configurationHash']
    middleware = [p for p in pods if not p['metadata'].get('deletionTimestamp')
        and p['metadata'].get('labels', {}).get('ioc.cisco.com/binding') == name
        and p['metadata']['labels'].get('ioc.cisco.com/openshell-role') == 'middleware']
    assert len(middleware) == 1, 'Expected one current owned middleware Pod'
    pod = middleware[0]
    assert pod['metadata'].get('annotations', {}).get('ioc.cisco.com/configuration-hash') == generation, 'Middleware Pod generation is stale'
    if require_ready:
        assert any(c['type'] == 'Ready' and c['status'] == 'True' for c in pod['status'].get('conditions', [])), 'Middleware Pod is not Ready'
    grants = binding['status']['runtimeGate'].get('pods', {})
    assert set(grants) == {pod['metadata']['uid']}, 'Runtime grant belongs to another middleware Pod UID'
    slots = grants[pod['metadata']['uid']]
    assert len(slots) == len(expected_slots) and set(slots) == set(expected_slots), 'Runtime grant does not match every current owner slot'


def physical_boundaries(pods, sandbox_id):
    observed = []
    for role in ('workload', 'supervisor'):
        matched = [p for p in pods if p['metadata'].get('labels', {}).get('openshell.ai/boundary-pair') == sandbox_id
            and p['metadata']['labels'].get('openshell.ai/boundary-role') == role
            and not p['metadata'].get('deletionTimestamp')]
        assert len(matched) == 1, 'Expected one native UUID-owned ' + role + ' Pod'
        pod = matched[0]
        spec = pod['spec']
        assert pod['metadata'].get('uid'), 'Physical boundary has no immutable Pod UID'
        if role == 'workload':
            assert spec.get('securityContext', {}).get('supplementalGroupsPolicy') == 'Strict', 'Workload supplementary groups are not Strict'
        assert spec.get('automountServiceAccountToken') is False, 'API token reached a native boundary'
        assert not any('hostPath' in volume for volume in spec.get('volumes', [])), 'Host path reached a native boundary'
        containers = spec.get('containers', []) + spec.get('initContainers', [])
        assert containers, 'Native boundary has no containers'
        for container in containers:
            security = container.get('securityContext', {})
            assert security.get('runAsNonRoot') is True and security.get('runAsUser', 1) != 0, 'Native boundary is not explicitly nonroot'
            assert security.get('allowPrivilegeEscalation') is False and not security.get('privileged'), 'Native boundary permits privilege escalation'
            assert not security.get('capabilities', {}).get('add') and 'ALL' in security.get('capabilities', {}).get('drop', []), 'Native boundary capabilities are not dropped'
        statuses = pod.get('status', {}).get('containerStatuses', [])
        assert len(statuses) == len(spec['containers']) and all(s.get('ready') is True and s.get('restartCount') == 0 for s in statuses), 'Native boundary is unready or restarted'
        observed.append({'uid': pod['metadata']['uid'], 'name': pod['metadata']['name'], 'role': role,
            'security_context': spec.get('securityContext', {}),
            'containers': [{key: status.get(key) for key in ('name', 'imageID', 'containerID', 'ready', 'restartCount')} for status in statuses]})
    return observed


@contextmanager
def held_tasks(tasks, action, path, profile, after_pause=None):
    """Record restoration intent before any pause, including ambiguous pause failures."""
    held, states = [], []
    def save(errors=None):
        path.write_text(json.dumps({'profile': profile, 'resume': held, 'errors': errors or []}, indent=2) + '\n')
    try:
        for task in tasks:
            held.append(task)
            save()
            states.append(action(task, 'pause'))
            if after_pause:
                after_pause(task)
        yield states
    finally:
        failures = []
        for task in reversed(held[:]):
            try:
                action(task, 'resume')
                held.remove(task)
            except Exception as error:
                failures.append(str(error))
            save(failures)
        assert not failures, 'Native fault restoration failed: ' + '; '.join(failures)


class Identity:
    def __init__(self, env, namespace):
        assert namespace == canonical.NAMESPACE, 'Unsupported native NOA namespace'
        self.data = canonical.demo_config(env=env)
        self.mas_id = self.data['mas_id']
        self.roles, self.aliases = {}, {}
        for role in (*checks.AGENTS, 'mcp'):
            alias = 'noa-' + role
            reference = f'kubernetes:{namespace}/Deployment:' + canonical.names.deployment(alias, env)
            entry = next(w for w in self.data['workloads'] if w['workload_ref'] == reference)
            identifier = entry.get('agent_id') or entry['mcp_server_id']
            self.roles[reference] = identifier, role
            self.aliases[alias] = identifier
        self.aliases['noa-llm'] = self.data['external_destinations'][0]['agent_id']

    def route(self, source, destination):
        return self.aliases[source], self.aliases[destination]

    def matches(self, record, source, destination):
        return record.get('masId') == self.mas_id and (record.get('sourceAgentId'), record.get('destinationAgentId')) == self.route(source, destination)

    def role(self, identifier, reference):
        assert reference in self.roles and self.roles[reference][0] == identifier, 'Wrong canonical workload identity'
        return self.roles[reference][1]


class Runtime:
    def __init__(self, cluster, namespace, env):
        self.cluster, self.namespace, self.env = cluster, namespace, dict(env)
        self.identity = Identity(env, namespace)
        self.binding = self.current_binding()
        self.name = self.binding['metadata']['name']
        self.client, self.middleware = self.name + '-client', self.name + '-middleware'
        deployment = self.get('deployment', self.middleware)
        assert deployment['metadata'].get('labels', {}).get('ioc.cisco.com/binding') == self.name, 'Middleware ownership differs'
        volume = next(v for v in deployment['spec']['template']['spec']['volumes'] if v['name'] == 'config')
        configmap = self.get('configmap', volume['configMap']['name'])
        assert configmap['metadata'].get('labels', {}).get('ioc.cisco.com/binding') == self.name, 'Middleware configuration ownership differs'
        self.config = json.loads(configmap['data']['middleware.json'])
        self.active_lease()
        listing = json.loads(self.cli('sandbox', 'list', '--output', 'json', '--page-size', '1000').stdout)
        assert not listing.get('next_page_token'), 'Native sandbox inventory is incomplete'
        by_id = {item['id']: item for item in listing['sandboxes']}
        assert len(by_id) == len(listing['sandboxes']), 'Duplicate native UUID inventory'
        pods, self.sandboxes = self.get('pods')['items'], {}
        for sandbox in self.config['sandboxes']:
            assert sandbox['mas_id'] == self.identity.mas_id, 'Sandbox belongs to another canonical MAS'
            role = self.identity.role(sandbox['agent_id'], sandbox['workload_ref'])
            assert role not in self.sandboxes, 'Duplicate native NOA sandbox role'
            actual = by_id[sandbox['sandbox_id']]
            assert actual['phase'].lower() == 'ready', 'Native OpenShell sandbox is not ready'
            self.sandboxes[role] = {key: actual[key] for key in ('id', 'name', 'phase', 'workspace')}
            self.sandboxes[role]['physical'] = physical_boundaries(pods, actual['id'])
        assert set(self.sandboxes) == {*checks.AGENTS, 'mcp'}, 'Missing real native NOA sandboxes'

    def get(self, kind, name='', namespace=None):
        return json.loads(self.cluster.kubectl('-n', namespace or self.namespace, 'get', kind, *([name] if name else []), '-o', 'json'))

    def current_binding(self):
        source = self.get('configmap', SOURCE, OPERATOR_NAMESPACE)
        assert source['data'].get('namespace') == self.namespace, 'Identity source namespace differs'
        expected = canonical.projection(self.identity.data, 'openshell', self.env)
        assert yaml.safe_load(source['data']['identity.yaml']) == expected, 'Current source differs from the owner identity projection'
        return select_binding(source, self.get('mediationbindings')['items'], self.identity.mas_id)

    def active_lease(self, minimum_seconds=0, *, require_ready=True):
        binding = self.current_binding()
        gate = check_lease(binding, self.config['activation']['kubernetes'], minimum_seconds)
        expected = {reference.rsplit('/Deployment:', 1)[1] + '-0' for reference in self.identity.roles}
        check_physical_grant(binding, self.get('pods')['items'], expected, require_ready=require_ready)
        return gate

    def cli_command(self, *args):
        return ['kubectl', '--context', self.cluster.context, '-n', self.namespace, 'exec', '-i',
            'deployment/' + self.client, '-c', 'ioc-openshell-client', '--', 'openshell', '--gateway', 'kubernetes', *args]

    def cli(self, *args):
        return subprocess.run(self.cli_command(*args), check=True, capture_output=True, timeout=270, text=True)

    def execute(self, role, code, *args):
        result = self.cli('sandbox', 'exec', '--name', self.sandboxes[role]['name'], '--no-tty', '--no-login-shell',
            '--', '/app/bin/python', '-c', code, *args)
        return json.loads(result.stdout.strip().splitlines()[-1])

    def counters(self):
        result = {}
        for role in (*checks.AGENTS, 'mcp'):
            code = ("print(open('/tmp/noa-execution.json').read())" if role == 'mcp' else
                "import json,urllib.request; print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:8000/execution-count',timeout=3))))")
            result[role] = self.execute(role, code)
        return result

    def task_for(self, deployment, namespace):
        target = self.get('deployment', deployment, namespace)
        labels = target['spec']['selector']['matchLabels']
        assert labels and not target['spec']['selector'].get('matchExpressions'), 'Fault selector is not exact'
        pods = [p for p in self.get('pods', namespace=namespace)['items']
            if all(p['metadata'].get('labels', {}).get(key) == value for key, value in labels.items())
            and not p['metadata'].get('deletionTimestamp')]
        assert len(pods) == 1, 'Fault target must have exactly one current Pod'
        pod = pods[0]
        assert pod['spec']['nodeName'] == self.cluster.context, 'Fault target is not on the selected isolated Minikube node'
        statuses = pod['status']['containerStatuses']
        assert len(statuses) == 1 and statuses[0]['ready'], 'Fault target must have one ready container'
        identifier = statuses[0]['containerID']
        assert re.fullmatch(r'containerd://[a-f0-9]{64}', identifier), 'Fault target is not a native containerd task'
        return {'namespace': namespace, 'deployment': deployment, 'pod': pod['metadata']['name'],
            'pod_uid': pod['metadata']['uid'], 'container_id': identifier.removeprefix('containerd://')}

    def task_action(self, target, action):
        assert action in ('pause', 'resume'), 'Invalid native task action'
        prefix = ['minikube', 'ssh', '-p', self.cluster.context, '--', 'sudo', 'ctr', '-n', 'k8s.io', 'tasks']
        subprocess.run([*prefix, action, target['container_id']], check=True, capture_output=True, timeout=20, text=True)
        output = subprocess.run([*prefix, 'list'], check=True, capture_output=True, timeout=20, text=True).stdout
        rows = [line.split() for line in output.splitlines() if line.startswith(target['container_id'] + ' ')]
        assert len(rows) == 1 and rows[0][-1] == ('PAUSED' if action == 'pause' else 'RUNNING'), 'Native task state did not match fault operation'
        return {'container_id': target['container_id'], 'state': rows[0][-1]}

    def dedicated_controller(self):
        deployments = self.get('deployments', namespace=OPERATOR_NAMESPACE)['items']
        candidates = [d for d in deployments if d['spec']['selector']['matchLabels'].get('app.kubernetes.io/name') == 'ioc-operator']
        assert len(candidates) == 1, 'Need one dedicated owned native operator'
        deployment = candidates[0]
        configuration = {item['name']: item.get('value') for container in deployment['spec']['template']['spec']['containers'] for item in container.get('env', [])}
        assert configuration.get('INSTALLATION_ID') == 'noa-minikube' and configuration.get('WORKLOAD_NAMESPACES') == self.namespace, 'Refusing maintenance of another operator installation'
        sources = self.get('configmaps', namespace=OPERATOR_NAMESPACE)['items']
        identities = [s for s in sources if s['metadata'].get('labels', {}).get('ioc.cisco.com/identity-config') == 'true']
        assert len(identities) == 1 and identities[0]['metadata']['name'] == SOURCE, 'Refusing maintenance of a shared identity controller'
        return self.task_for(deployment['metadata']['name'], OPERATOR_NAMESPACE)


@contextmanager
def prepared_model_probe(runtime):
    command = runtime.cli_command('sandbox', 'exec', '--name', runtime.sandboxes['schedule-agent']['name'],
        '--no-tty', '--no-login-shell', '--', '/app/bin/python', '-c', probes.CLIENT,
        'llm', 'List morning departures briefly.', 'prepared')
    process = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        output, deadline = b'', time.monotonic() + 90
        while b'IOC_PROBE_READY\n' not in output:
            remaining = deadline - time.monotonic()
            assert remaining > 0 and len(output) < 65536, 'Native probe did not prepare within bounds'
            ready, _, _ = select.select([process.stdout], [], [], remaining)
            assert ready, 'Native probe preparation timed out'
            chunk = os.read(process.stdout.fileno(), 4096)
            assert chunk, 'Native probe exited before preparation'
            output += chunk
        def trigger():
            stdout, stderr = process.communicate(input=b'go\n', timeout=20)
            if process.returncode:
                raise subprocess.CalledProcessError(process.returncode, command, stdout, stderr)
            return json.loads(stdout.strip().splitlines()[-1])
        yield trigger
    finally:
        if process.poll() is None:
            process.terminate()
            try:
                process.communicate(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.communicate(timeout=5)


class Evidence:
    def __init__(self, runtime, request, ui, audit, env):
        self.runtime, self.request, self.ui, self.audit, self.env = runtime, request, ui, audit, env

    def query(self, sql):
        raw = self.runtime.cluster.kubectl('-n', self.runtime.namespace, 'exec',
            'deployment/' + canonical.names.deployment('clickhouse-server', self.env), '--', 'sh', '-c',
            'clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --query "$1"', 'evidence', sql)
        return [json.loads(line) for line in raw.splitlines() if line.strip()]

    def traces(self, session):
        assert isinstance(session, str) and re.fullmatch('[a-zA-Z0-9_-]{1,128}', session), 'Missing or invalid native Observe session'
        return self.query("SELECT TraceId, SpanId, ParentSpanId, ServiceName, SpanName, StatusCode, SpanAttributes, ResourceAttributes, `Events.Name` AS event_names, SpanAttributes['gen_ai.operation.name'] AS operation, SpanAttributes['agent.name'] AS agent FROM default.otel_traces WHERE TraceId IN (SELECT DISTINCT TraceId FROM default.otel_traces WHERE SpanAttributes['session.id']='" + session + "' OR TraceId='" + session + "') ORDER BY Timestamp FORMAT JSONEachRow")

    def events(self, session):
        assert re.fullmatch('[a-zA-Z0-9_-]{1,128}', session), 'Invalid native Observe session'
        rows = self.query("SELECT LogAttributes['event.name'] AS event, count() AS count FROM default.otel_logs WHERE LogAttributes['session.id']='" + session + "' GROUP BY event ORDER BY event FORMAT JSONEachRow")
        return {row['event']: int(row['count']) for row in rows}

    def for_session(self, session, check):
        deadline = time.monotonic() + 45
        while True:
            spans = self.traces(session)
            traces = sorted({span['TraceId'] for span in spans})
            assert all(re.fullmatch('[a-f0-9]{32}', trace) for trace in traces), 'Invalid native OXP trace'
            records = [row for trace in traces for row in contract.audit_records(self.request, self.audit, trace_id=trace)
                if row.get('masId') == self.runtime.identity.mas_id]
            try:
                checked = check(records, spans)
                assert checked, 'Required native CF evidence is not available'
                return spans, records, checked
            except AssertionError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(1)

    def model_receipt(self):
        endpoint = self.env.get('NOA_OPENSHELL_LLM_RECEIPT_URL')
        assert endpoint, 'NOA_OPENSHELL_LLM_RECEIPT_URL must name an actual independent model receiver counter'
        with urlopen(endpoint, timeout=5) as response:
            return {'llm': json.load(response)}

    def healthy(self):
        runtime = self.runtime
        before = runtime.counters()
        status, response = self.request(self.ui + '/api/ask', json.dumps({'question': probes.QUESTION,
            'thread_id': 'noa-os-' + uuid.uuid4().hex, 'debugging': False}).encode(), {'Content-Type': 'application/json'})
        assert status == 200 and response.get('final_answer'), 'Allowed native moderator request failed'
        after = runtime.counters()
        spans, records, qualification = self.for_session(response['session_id'], lambda rows, spans:
            checks.validate_allowed(rows, spans, before, after, identity=runtime.identity))
        completed = [s for s in spans if s.get('StatusCode') in ('Unset', 'Ok', 'OK')]
        successful = {s['SpanName'] for s in completed if s.get('ServiceName') == 'noa-trip-planner-mas'}
        for name in ('schedule_agent', 'itinerary_agent', 'concierge_agent'):
            assert {name + '.agent', name.removesuffix('_agent').title() + ' Agent.agent'} & successful, 'No completed native specialist execution: ' + name
        assert 'ChatOpenAI.chat' in successful, 'No completed native model execution'
        assert any(s.get('ServiceName') == 'noa-trip-planner-mcp' and s['SpanName'].endswith('.tool') for s in completed), 'No completed native MCP tool execution'
        events = self.events(response['session_id'])
        assert NATIVE_EVENTS <= events.keys(), 'Missing actual native Observe events'
        return {'session_id': response['session_id'], 'before': before, 'after': after,
            'qualification': qualification, 'records': records, 'spans': spans, 'events': events}

    def a2a_probe(self, question):
        reply = self.runtime.execute('moderator', probes.CLIENT, 'a2a', question, 'schedule_agent')
        assert reply['outcome'] == 'returned', 'Native focused A2A failed'
        spans, rows, qualification = self.for_session(reply['session_id'], lambda rows, spans:
            checks.validate_call(rows, spans, 'noa-moderator', 'noa-schedule-agent', 'a2a', identity=self.runtime.identity))
        return {**reply, 'qualification': qualification, 'records': rows, 'spans': spans}

    def model_healthy(self):
        before = self.model_receipt()
        reply = self.runtime.execute('schedule-agent', probes.CLIENT, 'llm', 'Reply with OK. Do not use tools.')
        after = self.model_receipt()
        assert reply['outcome'] == 'returned', 'Native same-route model control failed'
        checks.assert_delta(before, after, ('llm',), executed=True)
        spans, rows, qualification = self.for_session(reply['session_id'], lambda rows, spans:
            checks.validate_call(rows, spans, 'noa-schedule-agent', 'noa-llm', 'llm', identity=self.runtime.identity))
        return {**reply, 'provider_before': before, 'provider_after': after,
            'qualification': qualification, 'records': rows, 'spans': spans}

    def selected_call(self, protocol, argument, allowed):
        runtime = self.runtime
        before = self.model_receipt() if protocol == 'llm' else runtime.counters()
        reply = runtime.execute('schedule-agent', probes.CLIENT, protocol, argument)
        after = self.model_receipt() if protocol == 'llm' else runtime.counters()
        assert reply['outcome'] == 'returned' if allowed else reply['outcome'].startswith('refused:'), 'Unexpected native client outcome'
        checks.assert_delta(before, after, (protocol,), executed=allowed)
        destination = 'noa-llm' if protocol == 'llm' else 'noa-mcp'
        def check(rows, spans):
            if not allowed:
                return checks.validate_block(rows, spans, before, after, destination, protocol, identity=runtime.identity)
            return checks.validate_call(rows, spans, 'noa-schedule-agent', destination, protocol, identity=runtime.identity)
        spans, rows, qualification = self.for_session(reply['session_id'], check)
        prefix = 'provider_' if protocol == 'llm' else ''
        return {**reply, prefix + 'before': before, prefix + 'after': after,
            'qualification': qualification, 'records': rows, 'spans': spans}


def dependency_outage(runtime, evidence, dependency, out):
    assert dependency in ('middleware', 'CFN'), 'Invalid dependency fault'
    # Pausing middleware can trigger grant revocation. CFN reachability does
    # not control the grant, so keep the operator renewing its leader lease.
    controller = runtime.dedicated_controller() if dependency == 'middleware' else None
    deployment = runtime.middleware if dependency == 'middleware' else canonical.names.deployment('ioc-scale-cfn-svc')
    target = runtime.task_for(deployment, runtime.namespace)
    tasks = [controller, target] if controller is not None else [target]
    before, provider_before = runtime.counters(), evidence.model_receipt()
    lease_before = None
    def paused(task):
        nonlocal lease_before
        if task is tasks[0]:
            lease_before = runtime.active_lease(12)
    with prepared_model_probe(runtime) as trigger:
        deadline = time.monotonic() + 60
        while True:
            try:
                runtime.active_lease(16)
                break
            except AssertionError:
                assert time.monotonic() < deadline, 'No sufficiently fresh native lease for controlled outage'
                time.sleep(.25)
        with held_tasks(tasks, runtime.task_action, out / 'fault-restoration.json', runtime.cluster.context, paused) as states:
            reply = trigger()
            assert reply['outcome'].startswith('refused:'), 'Dependency outage did not refuse the native request'
            lease_after = runtime.active_lease(require_ready=dependency != 'middleware')
            after, provider_after = runtime.counters(), evidence.model_receipt()
            checks.assert_delta(provider_before, provider_after, ('llm',), executed=False)
            checks.assert_delta(before, after, checks.PROTECTED, executed=False)
            result = {'dependency': dependency, 'target': target, 'controller': controller,
                'unavailable_state': states[-1], 'reply': reply, 'before': before, 'after': after,
                'provider_before': provider_before, 'provider_after': provider_after,
                'lease_before': lease_before, 'lease_after': lease_after}
    if dependency == 'CFN':
        # The current port-forward remains bound to the same paused/resumed task.
        spans, rows, _ = evidence.for_session(reply['session_id'], lambda rows, spans:
            checks.validate_cf_outage(rows, spans, before, after, identity=runtime.identity))
        result.update(records=rows, spans=spans)
    return result


def _verify(cluster, root, namespace, request, env, *, mcp_only):
    out = Path(root) / 'integration-results' / ('noa-mini-kube-openshell-' + uuid.uuid4().hex)
    out.mkdir(parents=True)
    result = {'passed': False, 'adapter': 'openshell', 'profile': cluster.context,
        'scope': 'native MCP allow/block' if mcp_only else 'native NOA A2A/MCP/model allow/block, bypass, dependency outage and recovery', 'cases': []}
    def persist():
        (out / 'evidence.json').write_text(json.dumps(result, indent=2) + '\n')
    def save(case, **value):
        result['cases'].append({'case': case, **value})
        persist()
        print('PASS:', case, flush=True)
    try:
        if not mcp_only:
            assert env.get('NOA_OPENSHELL_ALLOW_OUTAGE_TESTS') == 'true', 'Set NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true for coordinated controlled outages'
            assert env.get('NOA_OPENSHELL_LLM_RECEIPT_URL'), 'NOA_OPENSHELL_LLM_RECEIPT_URL must name an actual independent model receiver counter'
        # ClickHouse publishes completed sessions through RabbitMQ. A Collector
        # that accepts OTLP can still fail to persist traces while it is down.
        audit_roles = ('rabbitmq', 'clickhouse-server', 'otel-collector', 'ioc-scale-cfn-svc')
        deployments = [canonical.names.deployment(role, env) for role in audit_roles]
        snapshot = json.loads(cluster.kubectl('-n', namespace, 'get',
                                              *('deployment/' + name for name in deployments), '-o', 'json'))
        replicas = {item['metadata']['name']: item['spec'].get('replicas', 1) for item in snapshot['items']}
        for role, name in zip(audit_roles, deployments, strict=True):
            assert replicas.get(name, 0) > 0, f'Audit pipeline deployment {name} has no replicas'
            cluster.wait(role, namespace)
        runtime = Runtime(cluster, namespace, env)
        result.update(mas_id=runtime.identity.mas_id, canonical_ids=runtime.identity.aliases, native_sandboxes=runtime.sandboxes)
        persist()
        with ExitStack() as stack:
            audit = stack.enter_context(cluster.forward('ioc-scale-cfn-svc', 9002, namespace=namespace))
            ui = None if mcp_only else stack.enter_context(cluster.forward('noa-ui', 80, namespace=namespace))
            evidence = Evidence(runtime, request, ui, audit, env)
            if not mcp_only:
                save('native full flow', **evidence.healthy())
                before = runtime.counters()
                with ThreadPoolExecutor(max_workers=2) as pool:
                    runs = list(pool.map(evidence.a2a_probe, ['Reply briefly with OK for probe ' + uuid.uuid4().hex + '. Do not use tools.' for _ in range(2)]))
                after = runtime.counters()
                checks.assert_delta(before, after, ('schedule-agent',), executed=True)
                assert after['schedule-agent']['count'] - before['schedule-agent']['count'] == 2, 'Concurrent native A2A count differs'
                checks.validate_concurrent(runs)
                save('concurrent native A2A sessions', runs=runs, before=before, after=after)
                before = runtime.counters()
                reply = runtime.execute('moderator', probes.CLIENT, 'a2a', 'Check fares for the traveler with card 4111 1111 1111 1111', 'concierge_agent')
                assert reply['outcome'].startswith('refused:'), 'A2A content denial was not enforced'
                after = runtime.counters()
                spans, rows, _ = evidence.for_session(reply['session_id'], lambda rows, spans:
                    checks.validate_block(rows, spans, before, after, 'noa-concierge-agent', 'a2a', identity=runtime.identity))
                save('native A2A content denial', reply=reply, records=rows, spans=spans, before=before, after=after)
            for argument, allowed in (('train_table.txt', True), (probes.SENSITIVE, False)):
                save('native MCP allow' if allowed else 'native MCP content denial', **evidence.selected_call('mcp', argument, allowed))
            if not mcp_only:
                for prompt, allowed in (('List morning departures in one short sentence.', True), (probes.SENSITIVE, False)):
                    save('LLM allow' if allowed else 'LLM content denial', **evidence.selected_call('llm', prompt, allowed))
                before = evidence.model_receipt()
                bypass = runtime.execute('schedule-agent', probes.BYPASS_CLIENT)
                after = evidence.model_receipt()
                checks.assert_delta(before, after, ('llm',), executed=False)
                save('raw TCP and alternate-route bypass denied', reply=bypass, provider_before=before, provider_after=after)
                for dependency in ('middleware', 'CFN'):
                    save('same-route positive control before ' + dependency + ' outage', **evidence.model_healthy())
                    save(dependency + ' outage', **dependency_outage(runtime, evidence, dependency, out))
                    deadline = time.monotonic() + 180
                    while True:
                        try:
                            runtime = Runtime(cluster, namespace, env)
                            evidence.runtime = runtime
                            recovered = evidence.model_healthy()
                            break
                        except (AssertionError, OSError, RuntimeError, subprocess.CalledProcessError):
                            if time.monotonic() >= deadline:
                                raise
                            time.sleep(3)
                    save('fresh same-route recovery after ' + dependency + ' outage', **recovered)
            selected = []
            for case in result['cases']:
                selected.extend(case.get('records', []))
                for run in case.get('runs', []):
                    selected.extend(run.get('records', []))
            result['cfn_audit'] = contract.verify_demo_audits(request, audit, selected)
            assert result['cfn_audit']['passed'], 'Exact CFN persisted audit readback failed'
            result['final_lease'] = runtime.active_lease()
            result['passed'] = True
            return result
    except Exception as error:
        result['error'] = f'{type(error).__name__}: {error}'
        raise
    finally:
        persist()
        print('Evidence:', out / 'evidence.json', flush=True)


def verify(cluster, root, namespace, request, env):
    return _verify(cluster, root, namespace, request, env, mcp_only=False)


def verify_mcp(cluster, root, namespace, request, env):
    return _verify(cluster, root, namespace, request, env, mcp_only=True)
