# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Strict native effects and published CF protocol-receiver readback checks."""
import base64

PATHS = {'a2a': '/message:send', 'mcp': '/mcp', 'llm': '/v1/chat/completions'}


def assert_effect(before, after, protocol, expected):
    assert before.get('instance_id') and before['instance_id'] == after.get('instance_id'), 'Receiver restarted during observation'
    first, last = before['counts'].get(PATHS[protocol], 0), after['counts'].get(PATHS[protocol], 0)
    assert type(first) is int and type(last) is int and first >= 0 and last >= 0, 'Invalid receiver counter'
    assert last - first == expected, 'Unexpected independent receiver effect'


def validate_audit(records, case, action, sandbox, gateway):
    rows = [r for r in records if r.get('traceId') == case['trace']]
    authorizations = [r for r in rows if r.get('middlewareAuthorization')]
    responses = [r for r in rows if r.get('middlewareResponseObservation')]
    assert len(authorizations) == 1, 'Missing or duplicate middleware authorization'
    authorization = authorizations[0]
    expected = {'masId': 'fixture-mas', 'sourceAgentId': 'fixture-source',
                'destinationAgentId': case['destination'], 'protocol': case['protocol'], 'spanId': case['span']}
    assert all(authorization.get(k) == v for k, v in expected.items()), 'Canonical identity or activity reference differs'
    context = authorization['middlewareAuthorization']['context']
    assert context['sandboxId'] == sandbox and context['gatewayId'] == gateway, 'Native sandbox/gateway context differs'
    disposition = {'allow': 'ALLOW', 'block': 'BLOCK', 'unavailable': 'UNSPECIFIED'}[action]
    assert authorization.get('returnedDisposition', 'DISPOSITION_ACTION_UNSPECIFIED') == 'DISPOSITION_ACTION_' + disposition
    if action == 'unavailable':
        assert authorization.get('degradationReason') in ('posture=fail_closed trigger=cf_unreachable',
                                                         'posture=fail_closed trigger=cf_timeout')
    if action == 'allow':
        assert len(responses) == 1, 'Missing or duplicate linked response observation'
        response = responses[0]
        assert all(response.get(k) == v for k, v in expected.items()), 'Response canonical references differ'
        observation = response['middlewareResponseObservation']
        assert observation['context'] == context and observation['authorizationRecordId'] == authorization['auditRecordId']
        assert observation['statusCode'] == 200 and observation['terminal'] == 'MIDDLEWARE_SESSION_END_REASON_NORMAL'
        assert observation.get('bodyObserved') and observation.get('streamComplete')
        assert base64.b64decode(observation['responseForm']['body'], validate=True) == case['result']['body'].encode()
    else:
        assert not responses, 'Denied request produced an upstream response observation'
    return rows
