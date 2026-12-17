# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Strict NOA OpenShell evidence checks, independent of disposition application claims."""
import re
import importlib.util
from pathlib import Path
_spec = importlib.util.spec_from_file_location('noa_native_openshell_execution', Path(__file__).with_name('execution.py'))
_execution = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(_execution)
assert_delta = _execution.assert_delta
COUNTER_ROLES = {'noa-' + role: role for role in ('moderator', 'schedule-agent', 'itinerary-agent', 'concierge-agent', 'mcp')}

AGENTS = ('moderator', 'schedule-agent', 'itinerary-agent', 'concierge-agent')
PROTECTED = (*AGENTS[1:], 'mcp')
SOURCES = ('noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent')
ROUTES = ({('noa-moderator', 'noa-' + role, 'a2a') for role in AGENTS[1:]} |
          {('noa-' + role, 'noa-mcp', 'mcp') for role in AGENTS[1:]} |
          {(source, 'noa-llm', 'llm') for source in SOURCES})


def canonical_routes(identity):
    return {(*identity.route(source, destination), protocol) for source, destination, protocol in ROUTES}


def native_route(record, identity):
    assert record.get('masId') == identity.mas_id, 'Audit belongs to a different canonical MAS'
    route = (record.get('sourceAgentId'), record.get('destinationAgentId'), record.get('protocol'))
    assert route in canonical_routes(identity), 'Audit does not match a provisioned native business route'
    return route


def native_reference(record, spans):
    trace, span = record.get('traceId', ''), record.get('spanId', '')
    assert re.fullmatch('[0-9a-f]{32}', trace) and int(trace, 16), 'Invalid native trace reference'
    assert re.fullmatch('[0-9a-f]{16}', span) and int(span, 16), 'Invalid native span reference'
    assert (trace, span) in {(s.get('TraceId'), s.get('SpanId')) for s in spans}, \
        'CF activity reference does not resolve to an actual native OXP span'
    return trace, span


def context(record):
    value = record['middlewareAuthorization']['context']
    assert all(isinstance(value.get(key), str) and value[key] for key in
               ('evaluationId', 'requestId', 'gatewayId', 'sandboxId', 'method', 'scheme', 'host', 'path'))
    assert value['method'] == 'POST' and value['scheme'] in ('http', 'https')
    assert type(value.get('port')) is int and 0 < value['port'] < 65536
    return value


def validate_observations(records, spans, *, identity):
    authorizations = [r for r in records if r.get('middlewareAuthorization')]
    assert authorizations, 'No native middleware authorizations'
    routes, references, requests = set(), set(), set()
    for record in authorizations:
        assert record.get('extra', {}).get('ioc.adapter') == 'openshell_middleware'
        assert record.get('returnedDisposition') == 'DISPOSITION_ACTION_ALLOW'
        assert not record.get('degradationReason'), 'Allowed flow includes an authorization failure'
        references.add(native_reference(record, spans))
        value = context(record)
        key = (value['gatewayId'], value['sandboxId'], value['requestId'])
        assert key not in requests, 'Duplicate or ambiguously correlated authorization'
        requests.add(key)
        routes.add(native_route(record, identity))
    by_id = {r['auditRecordId']: r for r in authorizations}
    assert len(by_id) == len(authorizations), 'Duplicate authorization record ID'
    responses = set()
    for record in records:
        response = record.get('middlewareResponseObservation')
        if not response:
            continue
        authorization = by_id.get(response.get('authorizationRecordId'))
        assert authorization, 'Response linked to a different authorization/session'
        assert response['authorizationRecordId'] not in responses, 'Duplicate response observation'
        responses.add(response['authorizationRecordId'])
        assert all(record.get(key) == authorization.get(key) for key in
                   ('masId', 'sourceAgentId', 'destinationAgentId', 'protocol')), 'Mismatched canonical response identities'
        assert response['context'] == authorization['middlewareAuthorization']['context'], 'Mismatched native response context'
        assert (record['traceId'], record['spanId']) == (authorization['traceId'], authorization['spanId'])
        status = response.get('statusCode')
        assert type(status) is int and 200 <= status < 300, 'Expected successful upstream HTTP response'
        assert response.get('terminal') == 'MIDDLEWARE_SESSION_END_REASON_NORMAL', \
            'Response observation did not terminate normally'
        observed, complete = response.get('bodyObserved', False), response.get('streamComplete', False)
        assert type(observed) is bool and type(complete) is bool, 'Invalid response completion evidence'
        if observed:
            assert complete, 'Observed response body is incomplete'
        else:
            # Headers-only callbacks have a normal terminal event but no body
            # completion claim; omitted protobuf booleans mean false.
            assert not complete and not response.get('responseForm'), 'Inconsistent headers-only response evidence'
    missing = by_id.keys() - responses
    assert not missing, 'Missing linked response observations: ' + repr(sorted(missing))
    return {'routes': sorted(routes), 'references': sorted(references), 'requests': sorted(requests)}


def validate_allowed(records, spans, before, after, *, identity):
    assert_delta(before, after, (*AGENTS, 'mcp'), executed=True)
    qualification = validate_observations(records, spans, identity=identity)
    missing = canonical_routes(identity) - set(qualification['routes'])
    assert not missing, 'Missing actual native route authorizations: ' + repr(missing)
    return qualification


def validate_call(records, spans, source, destination, protocol, *, identity):
    qualification = validate_observations(records, spans, identity=identity)
    expected = (*identity.route(source, destination), protocol)
    assert expected in qualification['routes'], 'Missing actual native route authorization'
    return qualification


def validate_block(records, spans, before, after, destination, protocol, *, identity):
    canonical_destination = identity.route(destination, destination)[0]
    held = [r for r in records if r.get('middlewareAuthorization') and
            r.get('destinationAgentId') == canonical_destination and r.get('protocol') == protocol]
    assert held, 'No request-correlated CF content denial (an LLM refusal is not enforcement)'
    for record in held:
        native_route(record, identity)
        assert record.get('returnedDisposition') == 'DISPOSITION_ACTION_BLOCK'
        assert not record.get('degradationReason'), 'Content denial was actually an authorization failure'
        native_reference(record, spans)
        context(record)
    role = COUNTER_ROLES.get(destination)
    if role in PROTECTED:
        assert_delta(before, after, (role,), executed=False)
    return held


def validate_cf_outage(records, spans, before, after, *, identity):
    held = [r for r in records if r.get('middlewareAuthorization') and
            any(reason in r.get('degradationReason', '') for reason in ('cf_timeout', 'cf_unreachable', 'cf_error'))]
    assert held, 'No request-correlated classified CF failure'
    for record in held:
        native_route(record, identity)
        assert record.get('returnedDisposition') != 'DISPOSITION_ACTION_ALLOW'
        native_reference(record, spans)
        context(record)
    assert_delta(before, after, PROTECTED, executed=False)
    return held


def validate_concurrent(runs):
    assert len(runs) >= 2, 'Concurrency qualification requires overlapping independent requests'
    sessions, references, requests = set(), set(), set()
    for run in runs:
        session = run.get('session_id')
        assert session and session not in sessions, 'Reused native Observe session'
        current = {tuple(ref) for ref in run['qualification']['references']}
        calls = {tuple(ref) for ref in run['qualification']['requests']}
        assert current and not references & current, 'Concurrent sessions share activity references'
        assert calls and not requests & calls, 'Concurrent sessions share supervisor request correlation'
        sessions.add(session)
        references.update(current)
        requests.update(calls)
