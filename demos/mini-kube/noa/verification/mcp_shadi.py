# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real native MCP/SLIM qualification through the selected Kubernetes workload."""
from datetime import datetime, timezone
import importlib.util
import json
from pathlib import Path
import re
import time
from urllib.parse import urlencode
import uuid
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[4] / 'scripts/demos'))
from check_cf_contract import verify_demo_audits


def _module(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


_identity = _module('noa_native_mcp_identities', 'identities.py')
names = _identity.names
MCP_CASES = _module('noa_native_mcp_cases', 'sdk_events.py').MCP_CASES

IN_CONTAINER = r'''
import asyncio, json, sys
from noa_demo.shadi import native_mcp_client
from ioa_observe.sdk.tracing import session_start
from opentelemetry.context import get_value
from noa_trip_planner.observability import COORDINATOR_APPLICATION_ID, initialize_observe
from noa_trip_planner.tooling.provider import McpToolProvider

async def main(arguments):
    initialize_observe(COORDINATOR_APPLICATION_ID)
    session_start()
    session = get_value("session.id")
    provider = McpToolProvider(native_mcp_client())
    await provider.start()
    tool = {t.name:t for t in provider.tools_for("schedule_agent")}["read_schedule_document"]
    outcomes = []
    for argument in arguments:
        try:
            await tool.ainvoke({"document_name": argument})
            outcomes.append("returned")
        except Exception as error:
            outcomes.append("refused:" + type(error).__name__)
    await asyncio.sleep(6)
    print(json.dumps({"session": session, "outcomes": outcomes}))

asyncio.run(main(json.loads(sys.argv[1])))
'''


def _setting(container, name):
    values = [entry for entry in container.get('env', []) if entry.get('name') == name]
    assert len(values) == 1 and isinstance(values[0].get('value'), str), 'Missing or ambiguous ' + name
    return values[0]['value']


def destination_binding(deployment, pods, identities):
    """Use the actual generated server name and canonical MCP resource binding."""
    selector = deployment['spec']['selector']
    labels = selector.get('matchLabels', {})
    assert labels and not selector.get('matchExpressions'), 'Native MCP requires an exact label selector'
    selected = [pod for pod in pods if not pod['metadata'].get('deletionTimestamp')
                and all(pod['metadata'].get('labels', {}).get(k) == v for k, v in labels.items())]
    assert len(selected) == 1, 'Expected exactly one current MCP destination Pod'
    pod = selected[0]
    assert pod.get('status', {}).get('phase') == 'Running' and any(
        c.get('type') == 'Ready' and c.get('status') == 'True'
        for c in pod.get('status', {}).get('conditions', [])), 'MCP destination is not ready'
    containers = pod['spec']['containers']
    apps = [container for container in containers if container['name'] == 'app']
    assert len(apps) == 1, 'Expected the native MCP application container'
    name = _setting(apps[0], 'SHADI_MCP_HOST_SERVICE')
    owned = json.loads(pod['metadata'].get('annotations', {}).get('ioc.cisco.com/shadi-containers', '{}'))
    assert isinstance(owned, dict) and owned.get(name) is True, 'Destination is not a generated trusted MCP host'
    servers = [container for container in containers if container['name'] == name]
    assert len(servers) == 1 and _setting(servers[0], 'MCP_ROLE') == 'server', 'Missing native MCP server'
    assert _setting(servers[0], 'MAS_ID') == identities.mas_id, 'Destination MAS binding differs'
    assert _setting(servers[0], 'MCP_SERVER_ID') == _identity.member(identities, 'noa-mcp'), 'Destination MCP resource binding differs'
    assert pod['metadata'].get('uid'), 'Destination physical Pod identity is missing'
    return pod['metadata']['name'], name, pod['metadata']['uid']


def _reference(value, length):
    return isinstance(value, str) and re.fullmatch(r'[a-f0-9]{' + str(length) + '}', value) and int(value, 16)


def assert_evidence(result, records, destination, identities):
    """Authorization, reply and independent destination evidence must agree."""
    session = result['session']
    assert isinstance(session, str) and re.fullmatch(r'[A-Za-z0-9_-]{1,128}', session), 'Invalid native session'
    assert len(result.get('outcomes', [])) == len(MCP_CASES), 'Incomplete native MCP client results'
    assert len(records) == 2 * len(MCP_CASES), 'Expected three authorizations and three linked replies'
    assert all(r.get('protocol') == 'mcp'
               and r.get('extra', {}).get('ioc.observe.session_id') == session
               and identities.matches(r, 'noa-schedule-agent', 'noa-mcp')
               for r in records), 'MCP evidence differs from the canonical deployment or session'
    auth = [r for r in records if r.get('authorization')]
    replies = [r for r in records if r.get('responseObservation')]
    assert len(auth) == len(replies) == len(MCP_CASES), 'Incomplete authorization/reply evidence'
    assert all(isinstance(r.get('auditRecordId'), str) and r['auditRecordId'] for r in records), 'Missing audit record identity'
    assert len({r.get('auditRecordId') for r in records}) == len(records), 'Duplicate audit evidence'
    assert all(isinstance(r.get('recordedAt'), str) and r['recordedAt'] for r in auth), 'Missing authorization ordering'
    auth.sort(key=lambda r: r['recordedAt'])
    assert len({(r.get('traceId'), r.get('spanId')) for r in auth}) == len(auth), 'Reused tool activity reference'
    cases = []
    receipt_fields = ('evaluationId', 'messageId', 'sendTraceId', 'sendSpanId')
    for (name, _, expected), outcome, record in zip(MCP_CASES, result['outcomes'], auth):
        assert record['returnedDisposition'] == 'DISPOSITION_ACTION_' + expected, name + ': unexpected disposition'
        assert (outcome == 'returned') == (expected == 'ALLOW'), name + ': client result differs'
        assert record.get('itemKind') == 'mcp.tool_call' and record['extra'].get('ioc.transport') == 'slim', 'Not native MCP sender evidence'
        assert _reference(record.get('traceId'), 32) and _reference(record.get('spanId'), 16), 'Invalid tool activity reference'
        receipt = record['authorization']
        assert all(isinstance(receipt.get(k), str) and receipt[k] for k in receipt_fields), 'Incomplete sender authorization'
        assert receipt['sendTraceId'] == record['traceId'] and _reference(receipt['sendSpanId'], 16)
        assert receipt['sendSpanId'] != record['spanId'], 'Send span reused the held tool activity'
        linked = [r for r in replies if r['responseObservation'].get('authorizationRecordId') == record['auditRecordId']]
        assert len(linked) == 1, name + ': missing or duplicate linked reply'
        reply = linked[0]
        assert (reply.get('traceId'), reply.get('spanId')) == (record['traceId'], record['spanId']), 'Reply changed activity reference'
        observation = reply['responseObservation']
        assert all(observation.get('authorization', {}).get(k) == receipt[k] for k in receipt_fields), 'Reply changed sender authorization'
        assert reply.get('appliedOutcome') == 'APPLIED_OUTCOME_' + ('ALLOWED' if expected == 'ALLOW' else 'BLOCKED'), 'Reply outcome differs'
        assert reply.get('upstreamInvocation') == 'UPSTREAM_INVOCATION_STATE_' + ('COMPLETED' if expected == 'ALLOW' else 'NOT_CALLED'), 'Reply execution state differs'
        if expected == 'ALLOW':
            assert not observation.get('errorCode'), 'Allowed tool did not complete successfully'
        cases.append({'name': name, 'expected': expected, 'outcome': outcome,
                      'authorization_record_id': record['auditRecordId'], 'passed': True})
    received = [row for row in destination if row.get('event') == 'mcp.tool.received' and row.get('session') == session]
    assert len(received) == 1, 'Only the allowed tool may reach the native destination'
    event = received[0]
    assert event.get('tool') == 'read_schedule_document', 'Destination received a different tool'
    carrier = event.get('traceparent', '')
    assert isinstance(carrier, str) and re.fullmatch(r'00-[a-f0-9]{32}-[a-f0-9]{16}-[a-f0-9]{2}', carrier), 'Invalid destination carrier'
    assert carrier.split('-')[1:3] == [auth[0]['traceId'], auth[0]['spanId']], 'Destination effect differs from the allowed activity'
    return cases


def _journal(request, audit, session):
    records, token = [], ''
    for _ in range(20):
        status, page = request(audit + '/v1/audit-records?' + urlencode({'pageSize': 200, 'pageToken': token}))
        assert status == 200, 'Native MCP journal unavailable'
        records.extend(r for r in page.get('records', []) if r.get('protocol') == 'mcp'
                       and r.get('extra', {}).get('ioc.observe.session_id') == session)
        next_token = page.get('nextPageToken')
        if not next_token:
            return records
        assert isinstance(next_token, str) and next_token != token, 'Invalid journal pagination'
        token = next_token
    raise AssertionError('Native MCP journal evidence exceeded the bounded page limit')


def verify(cluster, root, namespace, request):
    """Run each real tool once; repeat evidence reads only while journals settle."""
    out = root / 'integration-results' / ('noa-mini-kube-shadi-mcp-' + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {'passed': False, 'scope': 'native MCP tools/call sender authorization and independent destination effects; LLM unmediated'}
    try:
        identities = _identity.load('shadi', namespace)
        deployment = json.loads(cluster.kubectl('-n', namespace, 'get', 'deployment/' + names.deployment('noa-mcp'), '-o', 'json'))
        selector = deployment['spec']['selector']
        assert not selector.get('matchExpressions') and selector.get('matchLabels'), 'Exact MCP selector required'
        labels = ','.join(k + '=' + v for k, v in sorted(selector['matchLabels'].items()))
        pods = json.loads(cluster.kubectl('-n', namespace, 'get', 'pods', '-l', labels, '-o', 'json'))['items']
        pod, server, uid = destination_binding(deployment, pods, identities)
        evidence['destination_binding'] = {'pod': pod, 'container': server, 'pod_uid': uid}
        started = datetime.now(timezone.utc).isoformat().replace('+00:00', 'Z')
        raw = cluster.kubectl('-n', namespace, 'exec', '-i', 'deployment/' + names.deployment('noa-schedule-agent'), '-c', 'app',
                              '--', '/app/bin/python', '-', json.dumps([c[1] for c in MCP_CASES]), data=IN_CONTAINER)
        result = json.loads(raw.strip().splitlines()[-1])
        evidence['client'] = result
        with cluster.forward('mediation-core', 8082) as audit:
            deadline = time.monotonic() + 45
            while True:
                records = _journal(request, audit, result['session'])
                logs = cluster.kubectl('-n', namespace, 'logs', pod, '-c', server, '--since-time=' + started)
                destination = []
                for line in logs.splitlines():
                    try:
                        row = json.loads(line)
                    except json.JSONDecodeError:
                        continue
                    if isinstance(row, dict) and row.get('event') == 'mcp.tool.received' and row.get('session') == result['session']:
                        destination.append(row)
                evidence.update(records=records, destination=destination)
                try:
                    evidence['cases'] = assert_evidence(result, records, destination, identities)
                    break
                except AssertionError:
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(1)
            with cluster.forward('ioc-scale-cfn-svc', 9002) as cfn:
                evidence['cfn_audit'] = verify_demo_audits(request, audit, cfn, evidence['records'])
        evidence['passed'] = True
        for case in evidence['cases']:
            print('PASS native MCP:', case['name'] + ':', case['expected'], flush=True)
        return evidence
    except Exception as error:
        evidence['error'] = str(error)
        raise
    finally:
        (out / 'evidence.json').write_text(json.dumps(evidence, indent=2) + '\n')
        print('Evidence:', out / 'evidence.json', flush=True)
