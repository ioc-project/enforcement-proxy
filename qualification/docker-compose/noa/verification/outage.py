# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Correlate outage evidence to the request which exercised enforcement."""
import base64
import binascii
from contextlib import ExitStack, contextmanager
import re
import subprocess

CF_FAILURES = {'posture=fail_closed trigger=cf_unreachable', 'posture=fail_closed trigger=cf_timeout'}


@contextmanager
def temporarily_unavailable(*containers):
    """Restore each stopped dependency, including after a partial stop."""
    with ExitStack() as recovery:
        for container in containers:
            subprocess.run(['docker', 'stop', container], check=True, stdout=subprocess.DEVNULL)
            recovery.callback(subprocess.run, ['docker', 'start', container], check=True, stdout=subprocess.DEVNULL)
        yield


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
