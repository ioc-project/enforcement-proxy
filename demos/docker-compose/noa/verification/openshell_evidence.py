"""Strict NOA OpenShell evidence checks, independent of disposition application claims."""
import re
from execution import assert_delta

AGENTS = ('moderator', 'schedule-agent', 'itinerary-agent', 'concierge-agent')
PROTECTED = (*AGENTS[1:], 'mcp')
SOURCES = ('noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent')
ROUTES = ({('noa-moderator', 'noa-' + role, 'a2a') for role in AGENTS[1:]} |
          {('noa-' + role, 'noa-mcp', 'mcp') for role in AGENTS[1:]} |
          {(source, 'noa-llm', 'llm') for source in SOURCES})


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


def validate_allowed(records, spans, before, after, *, all_routes=True):
    assert_delta(before, after, (*AGENTS, 'mcp'), executed=True)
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
        routes.add((record.get('sourceAgentId'), record.get('destinationAgentId'), record.get('protocol')))
    if all_routes:
        assert ROUTES <= routes, 'Missing actual native route authorizations: ' + repr(ROUTES - routes)
    by_id = {r['auditRecordId']: r for r in authorizations}
    for record in records:
        response = record.get('middlewareResponseObservation')
        if not response:
            continue
        authorization = by_id.get(response.get('authorizationRecordId'))
        assert authorization, 'Response linked to a different authorization/session'
        assert response['context'] == authorization['middlewareAuthorization']['context'], 'Mismatched native response context'
        assert (record['traceId'], record['spanId']) == (authorization['traceId'], authorization['spanId'])
    return {'routes': sorted(routes), 'references': sorted(references), 'requests': sorted(requests)}


def validate_block(records, spans, before, after, destination, protocol):
    held = [r for r in records if r.get('middlewareAuthorization') and
            r.get('destinationAgentId') == destination and r.get('protocol') == protocol]
    assert held, 'No request-correlated CF content denial (an LLM refusal is not enforcement)'
    for record in held:
        assert record.get('returnedDisposition') == 'DISPOSITION_ACTION_BLOCK'
        assert not record.get('degradationReason'), 'Content denial was actually an authorization failure'
        native_reference(record, spans)
        context(record)
    role = 'mcp' if destination == 'noa-mcp' else destination.removeprefix('noa-')
    if role in PROTECTED:
        assert_delta(before, after, (role,), executed=False)
    return held


def validate_cf_outage(records, spans, before, after):
    held = [r for r in records if r.get('middlewareAuthorization') and
            any(reason in r.get('degradationReason', '') for reason in ('cf_timeout', 'cf_unreachable', 'cf_error'))]
    assert held, 'No request-correlated classified CF failure'
    for record in held:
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
