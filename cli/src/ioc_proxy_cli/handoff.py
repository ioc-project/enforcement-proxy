# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit authorization for calls between logical agents in one process."""
import asyncio
from contextlib import contextmanager
from functools import wraps
import inspect
import json
import logging
import os
from pathlib import Path
import re

from .errors import SetupError
from .runtime import _parent, _transport, _validate_key, as_agent, current_agent


class HandoffDenied(PermissionError):
    """CF explicitly blocked the call. The target has not executed."""


@contextmanager
def _activity(target):
    before = _parent(None)
    from opentelemetry import trace
    with trace.get_tracer(__name__).start_as_current_span('ioc.handoff.' + target):
        parent = _parent(None)
        if before.split('-')[1] != parent.split('-')[1] or before.split('-')[2] == parent.split('-')[2]:
            raise SetupError('a distinct, correlated handoff span is required')
        yield parent


def _send(endpoint, path, headers):
    client = _transport(*endpoint, timeout=10)
    try:
        client.request('POST', path, headers=headers)
        response = client.getresponse()
        response.read()
        return response.status, response.getheader('Ioc-Receipt')
    finally:
        client.close()


def _authorize(target, parent):
    source = current_agent()
    path = os.environ.get('IOC_PYTHON_CLIENTS')
    if not path or not source or source == target:
        raise SetupError('handoff requires a gateway and two distinct agents')
    data = json.loads(Path(path).read_text())
    port = data.get('internal_port')
    if (not port or port == data['port'] or source not in data['agents'] or target not in data['agents']):
        raise SetupError('enable internal_port and declare both agents in this workload')
    endpoint = (Path(path), source, data['host'], port)
    status, receipt = _send(endpoint, '/authorize/' + target, {'traceparent': parent})
    if status == 403:
        raise HandoffDenied('CF blocked the internal agent call')
    if status != 204 or not re.fullmatch('[a-f0-9-]{36}', receipt or ''):
        raise SetupError('internal authorization unavailable')
    return endpoint, receipt


def _finish(permit, outcome):
    endpoint, receipt = permit
    try:
        status, _ = _send(endpoint, '/finish/' + receipt, {'Ioc-Outcome': outcome})
        if status != 204:
            raise SetupError('unconfirmed receipt')
    except Exception:
        # Never replay a completed application operation on an audit failure.
        logging.getLogger(__name__).warning('Internal agent completion could not be confirmed')


async def _permit(key, parent):
    # Canceling an asyncio worker cannot interrupt its blocking TLS call.
    # Reconcile any late ALLOW without invoking the application.
    pending = asyncio.create_task(asyncio.to_thread(_authorize, key, parent))
    try:
        return await asyncio.shield(pending)
    except asyncio.CancelledError:
        try:
            permit = await pending
        except Exception:
            pass
        else:
            await asyncio.to_thread(_finish, permit, 'canceled')
        raise


def internal_agent(key):
    """Authorize one selected handoff before entering the callee's identity scope."""
    _validate_key(key)

    def decorate(fn):
        scoped = as_agent(key)(fn)
        if inspect.iscoroutinefunction(fn):
            @wraps(fn)
            async def invoke_async(*args, **kwargs):
                with _activity(key) as parent:
                    permit = await _permit(key, parent)
                    outcome = 'attempted'
                    try:
                        result = await scoped(*args, **kwargs)
                        outcome = 'completed'
                        return result
                    finally:
                        await asyncio.to_thread(_finish, permit, outcome)
            return invoke_async

        @wraps(fn)
        def invoke(*args, **kwargs):
            with _activity(key) as parent:
                permit = _authorize(key, parent)
                outcome = 'attempted'
                try:
                    result = scoped(*args, **kwargs)
                    outcome = 'completed'
                    return result
                finally:
                    _finish(permit, outcome)
        return invoke
    return decorate
