# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Correlate outage evidence to the request which exercised enforcement."""
import base64
import binascii
from contextlib import contextmanager
import re
import subprocess

CF_FAILURES = {'posture=fail_closed trigger=cf_unreachable', 'posture=fail_closed trigger=cf_timeout'}


@contextmanager
def temporarily_unavailable(container, *, managed=False):
    """Fault a process without fighting the controller's component recovery.

    CF/OXP are external dependencies. The managed verifier keeps its physical
    container and startup identity during this short RPC-unavailability check.
    Restoration is guaranteed even when the request assertion fails.
    """
    interrupt = ['docker', 'kill', '--signal', 'STOP', container] if managed else ['docker', 'stop', container]
    restore = ['docker', 'kill', '--signal', 'CONT', container] if managed else ['docker', 'start', container]
    subprocess.run(interrupt, check=True, stdout=subprocess.DEVNULL)
    try:
        yield
    finally:
        subprocess.run(restore, check=True, stdout=subprocess.DEVNULL)


def _sender_authorization(records, traceparent, identities):
    assert identities is not None, "Authoritative deployment identities are required"
    assert isinstance(traceparent, str), 'Missing outage correlation reference'
    match = re.fullmatch(r'00-([a-f0-9]{32})-([a-f0-9]{16})-01', traceparent)
    assert match and int(match[1], 16) and int(match[2], 16), 'Invalid outage correlation reference'
    matching = [record for record in records
                if record.get('traceId') == match[1] and record.get('spanId') == match[2]
                and identities.matches(record, 'noa-caller', 'noa-planner')
                and record.get('authorization')]
    assert len(matching) == 1, 'Missing or duplicate request-correlated sender authorization for CF outage'
    authorization = matching[0]['authorization']
    # The HTTP/IPC proposal is kept in record.traceId/spanId. The trusted host
    # creates a distinct child send span; Backend Request.validate enforces
    # this same-trace/distinct-span pair before authorization can be journaled.
    assert authorization.get('sendTraceId') == match[1], 'Sender authorization has an unrelated send trace'
    send_span = authorization.get('sendSpanId', '')
    assert (re.fullmatch(r'[a-f0-9]{16}', send_span) and int(send_span, 16)
            and send_span != match[2]), 'Invalid or reused sender authorization send span'
    assert all(isinstance(authorization.get(key), str) and authorization[key]
               and len(authorization[key]) <= 256 and not any(c.isspace() or ord(c) < 32 for c in authorization[key])
               for key in ('evaluationId', 'messageId')), 'Incomplete sender authorization identity'
    return matching[0]


def assert_sender_cf_outage(status, records, traceparent, identities=None):
    assert 400 <= status < 600, 'Unavailable CF did not fail the application request'
    authorization = _sender_authorization(records, traceparent, identities)
    assert authorization.get('degradationReason') in CF_FAILURES, 'Sender authorization did not identify CF unavailable or timeout'
    return [authorization]


def assert_envoy_cf_outage(status, records, marker, identities):
    assert identities is not None, 'Authoritative Envoy identities are required'
    assert re.fullmatch(r'noa-outage-[a-f0-9]{32}', marker), 'Invalid outage marker'
    assert 400 <= status < 600, 'Unavailable CF did not fail the application request'
    matching = []
    for record in records:
        if not identities.matches(record, 'noa-moderator', 'noa-llm'):
            continue
        form = record.get('submittedForm', {})
        try:
            marked = marker.encode() in base64.b64decode(form.get('body', ''), validate=True)
        except (ValueError, binascii.Error):
            continue
        if not marked:
            continue
        assert not form.get('truncated') and not form.get('redacted'), 'Incomplete marked outage request'
        assert re.fullmatch(r'[a-f0-9]{32}', record.get('traceId', '')), 'Invalid outage trace reference'
        assert re.fullmatch(r'[a-f0-9]{16}', record.get('spanId', '')), 'Invalid outage span reference'
        assert record.get('appliedOutcome') == 'APPLIED_OUTCOME_DEGRADED', 'Marked CF outage request was not degraded'
        assert record.get('upstreamInvocation') == 'UPSTREAM_INVOCATION_STATE_NOT_CALLED', 'CF outage request reached upstream'
        assert record.get('degradationReason') in CF_FAILURES, 'Marked request did not identify CF unavailable or timeout'
        matching.append(record)
    assert matching, 'Missing request-correlated CF outage decision'
    return matching


def assert_context_outage(records, adapter, *, marker=None, session=None, traceparent=None, identities=None):
    """A stopped context service qualifies only if this request was held.

    This proves a correlated fail-closed enforcement result while the context
    dependency was stopped; it does not label that result a CF transport outage.
    """
    matching = []
    if adapter == 'shadi':
        assert identities is not None, 'Authoritative deployment identities are required'
        if not session:
            authorization = _sender_authorization(records, traceparent, identities)
            reason = 'posture=fail_closed trigger=cf_error'
            assert authorization.get('degradationReason') == reason, 'Ingress authorization did not identify a fail-closed context failure'
            assert authorization.get('returnedDisposition') == 'DISPOSITION_ACTION_UNSPECIFIED', 'Context-failure authorization returned a disposition'
            linked = [record for record in records
                      if record.get('traceId') == authorization['traceId'] and record.get('spanId') == authorization['spanId']
                      and identities.matches(record, 'noa-caller', 'noa-planner')
                      and (record.get('responseObservation') or {}).get('authorizationRecordId') == authorization.get('auditRecordId')]
            assert authorization.get('auditRecordId') and len(linked) == 1, 'Missing or duplicate linked context-outage response observation'
            reply = linked[0]['responseObservation']
            assert reply.get('errorCode') == 'authorization_unavailable', 'Context-outage reply did not classify authorization unavailability'
            assert linked[0].get('degradationReason') == reason, 'Context-outage reply changed the classified failure'
            assert all(reply.get('authorization', {}).get(key) == authorization['authorization'][key]
                       for key in ('evaluationId', 'messageId', 'sendTraceId', 'sendSpanId')), 'Context-outage reply has unrelated sender authorization metadata'
            return [authorization, linked[0]]
        assert isinstance(session, str) and re.fullmatch(r'[A-Za-z0-9_-]{1,128}', session), 'No application-owned context-outage session'
        for record in records:
            if (not identities.matches(record, 'noa-moderator', 'noa-schedule-agent')
                    or not record.get('authorization')
                    or record.get('extra', {}).get('ioc.observe.session_id') != session):
                continue
            assert (record.get('returnedDisposition') == 'DISPOSITION_ACTION_BLOCK'
                    or record.get('degradationReason', '').startswith('posture=fail_closed trigger=')), 'Context-outage delegation was not held by enforcement'
            matching.append(record)
    else:
        assert adapter == 'envoy' and re.fullmatch(r'noa-outage-[a-f0-9]{32}', marker or ''), 'Invalid context-outage marker'
        assert identities is not None, 'Authoritative Envoy identities are required'
        for record in records:
            if not any(identities.matches(record, 'noa-moderator', destination)
                       for destination in ('noa-llm', 'noa-schedule-agent')):
                continue
            form = record.get('submittedForm', {})
            try:
                marked = marker.encode() in base64.b64decode(form.get('body', ''), validate=True)
            except (ValueError, binascii.Error):
                continue
            if not marked:
                continue
            assert not form.get('truncated') and not form.get('redacted'), 'Incomplete marked context-outage request'
            assert re.fullmatch(r'[a-f0-9]{32}', record.get('traceId', '')), 'Invalid context-outage trace reference'
            assert re.fullmatch(r'[a-f0-9]{16}', record.get('spanId', '')), 'Invalid context-outage span reference'
            assert record.get('appliedOutcome') in {'APPLIED_OUTCOME_BLOCKED', 'APPLIED_OUTCOME_DEGRADED'}, 'Context-outage request was not held by enforcement'
            assert record.get('upstreamInvocation') == 'UPSTREAM_INVOCATION_STATE_NOT_CALLED', 'Context-outage request reached upstream'
            matching.append(record)
    assert matching, 'Missing request-correlated held decision for context outage'
    return matching


def assert_sender_available(receipt):
    """A real successful reply establishes the healthy sender probe's validity."""
    import json
    request = receipt.get('request', {})
    assert isinstance(request.get('destination'), str) and request['destination'] and not any(c.isspace() or ord(c) < 32 for c in request['destination']), 'Missing generated sender transport destination'
    activity = request.get('activity', {})
    assert re.fullmatch(r'[a-f0-9]{32}', activity.get('trace_id', '')) and int(activity['trace_id'], 16), 'Invalid sender probe trace'
    assert re.fullmatch(r'[a-f0-9]{16}', activity.get('span_id', '')) and int(activity['span_id'], 16), 'Invalid sender probe span'
    assert type(request.get('decision_deadline_ms')) is int and request['decision_deadline_ms'] > 0, 'Missing sender probe deadline'
    body = json.loads(request.get('body', '{}'))
    assert body.get('question') and body.get('thread_id') and body.get('debugging') is False, 'Invalid native sender probe body'
    reply = receipt.get('reply', {})
    assert not reply.get('error') and isinstance(reply.get('response'), str), 'Healthy sender probe did not receive a normal authorization result'
    response = json.loads(reply['response'])
    assert response.get('session_id') and response.get('final_answer'), 'Healthy sender probe did not complete the native application'
    return response


def assert_sender_unavailable(control, failure):
    """Private IPC replies are bound to the single synchronous request frame."""
    assert_sender_available(control)
    first, last = control['request'], failure.get('request', {})
    assert last.get('destination') == first['destination'] and last.get('body') == first['body'], 'Sender outage probe changed the known valid request'
    activity = last.get('activity', {})
    assert re.fullmatch(r'[a-f0-9]{32}', activity.get('trace_id', '')) and int(activity['trace_id'], 16), 'Invalid sender outage trace'
    assert re.fullmatch(r'[a-f0-9]{16}', activity.get('span_id', '')) and int(activity['span_id'], 16), 'Invalid sender outage span'
    assert activity['trace_id'] != first['activity']['trace_id'], 'Sender outage reused the healthy activity reference'
    assert type(last.get('decision_deadline_ms')) is int and last['decision_deadline_ms'] > 0, 'Missing sender outage deadline'
    assert failure.get('reply') == {'error': 'authorization_unavailable'}, 'Missing classified trusted-host authorization-unavailable receipt'
    return failure
