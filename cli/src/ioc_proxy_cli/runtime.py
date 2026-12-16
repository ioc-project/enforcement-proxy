# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit cooperative client for the local Python Envoy runtime."""
from contextlib import contextmanager
from contextvars import ContextVar
from functools import wraps
from http.client import HTTPSConnection
import inspect
import json
import os
from pathlib import Path
import re
import ssl
from urllib.parse import urlsplit

from .errors import SetupError

_active = ContextVar('ioc_active_agent', default=None)


def _validate_key(key):
    if not isinstance(key, str) or not re.fullmatch('[A-Za-z0-9][A-Za-z0-9_.-]{0,63}', key):
        raise SetupError('invalid logical agent key')


def current_agent():
    """Return the current logical key, or None outside an agent invocation."""
    return _active.get()


def as_agent(key):
    """Bind a plain function, LangChain RunnableLambda entry or LangGraph node."""
    _validate_key(key)

    def decorate(fn):
        if not inspect.isfunction(fn) and not inspect.ismethod(fn):
            raise SetupError('bind a function or method before creating a runnable')
        if inspect.isgeneratorfunction(fn) or inspect.isasyncgenfunction(fn):
            raise SetupError('streaming agent functions are unsupported')
        if inspect.iscoroutinefunction(fn):
            @wraps(fn)
            async def invoke_async(*args, **kwargs):
                with agent(key):
                    return await fn(*args, **kwargs)
            return invoke_async

        @wraps(fn)
        def invoke(*args, **kwargs):
            with agent(key):
                return fn(*args, **kwargs)
        return invoke
    return decorate


@contextmanager
def agent(key):
    """Set a task-local caller. Nested calls and exceptions restore the prior scope."""
    _validate_key(key)
    token = _active.set(key)
    try:
        yield
    finally:
        _active.reset(token)


def agent_middleware(key):
    """Scope LangChain 1.x model and tool handlers, including async execution."""
    _validate_key(key)
    try:
        from langchain.agents.middleware import AgentMiddleware
    except ImportError as exc:
        raise SetupError('agent_middleware requires LangChain 1.x') from exc

    class AgentScope(AgentMiddleware):
        @as_agent(key)
        def wrap_model_call(self, request, handler):
            return handler(request)

        @as_agent(key)
        async def awrap_model_call(self, request, handler):
            return await handler(request)

        @as_agent(key)
        def wrap_tool_call(self, request, handler):
            return handler(request)

        @as_agent(key)
        async def awrap_tool_call(self, request, handler):
            return await handler(request)

    return AgentScope()


def _parent(parent):
    if parent is None:
        try:
            from opentelemetry import trace
        except ImportError:
            raise SetupError('supply an activity traceparent or install opentelemetry-api') from None
        ctx = trace.get_current_span().get_span_context()
        parent = f'00-{ctx.trace_id:032x}-{ctx.span_id:016x}-{int(ctx.trace_flags):02x}'
    if not isinstance(parent, str):
        raise SetupError('invalid activity traceparent')
    match = re.fullmatch(r'00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}', parent)
    if not match or not all(int(part, 16) for part in match.groups()):
        raise SetupError('a valid nonzero activity traceparent is required')
    return parent


def connection(manifest, key, setting, timeout):
    """Resolve the active agent's mTLS transport without trusting a caller-supplied URL."""
    _validate_key(key)
    path = Path(manifest)
    data = json.loads(path.read_text())
    if key not in data['routes'] or setting not in data['routes'][key]:
        raise SetupError('unknown logical agent or undeclared destination')
    url = urlsplit(data['routes'][key][setting])
    host = data.get('host', '127.0.0.1')
    if (url.scheme != 'https' or url.netloc != f"{host}:{data['port']}" or not url.path.startswith('/ioc/')
            or url.query or url.fragment):
        raise SetupError('invalid local gateway endpoint')
    return _transport(path, key, host, data['port'], timeout), url.path


def _transport(path, key, host, port, timeout):
    _validate_key(key)
    if (not isinstance(host, str) or (host != '127.0.0.1' and not re.fullmatch(r'ioc-gw-[a-f0-9]{16}', host))
            or type(port) is not int or not 1024 <= port <= 65535):
        raise SetupError('invalid local gateway address')
    folder = path.parent / ('client-' + key)
    tls = ssl.create_default_context(cafile=str(folder / 'ca.crt'))
    tls.load_cert_chain(folder / 'client.crt', folder / 'client.key')
    return HTTPSConnection(host, port, timeout=timeout, context=tls)


def post_json(setting, payload, *, traceparent=None, headers=None, timeout=30):
    """Send a buffered chat completion or MCP tool call. Return (HTTP status, bytes)."""
    manifest = os.environ.get('IOC_PYTHON_CLIENTS')
    key = current_agent()
    if not manifest or not key:
        raise SetupError('IOC_PYTHON_CLIENTS and an active agent are required')
    if not isinstance(payload, dict):
        raise SetupError('expected a JSON object')
    if setting == 'MCP_SERVER_URL':
        params = payload.get('params')
        if payload.get('method') != 'tools/call' or not isinstance(params, dict):
            raise SetupError('expected an MCP tools/call request')
        meta = params.get('_meta', {})
        if not isinstance(meta, dict):
            raise SetupError('invalid MCP activity metadata')
        parent = _parent(meta.get('traceparent') if traceparent is None else traceparent)
        if meta.get('traceparent', parent) != parent:
            raise SetupError('conflicting MCP activity context')
        payload = dict(payload, params=dict(params, _meta=dict(meta, traceparent=parent)))
    elif setting not in ('OPENAI_BASE_URL', 'AI_GATEWAY_BASE_URL') or payload.get('stream'):
        raise SetupError('unsupported destination or streaming request')
    else:
        parent = _parent(traceparent)
    request_headers = {'Content-Type': 'application/json', 'traceparent': parent}
    for name, value in (headers or {}).items():
        if name.lower() not in ('authorization', 'api-key', 'mcp-session-id', 'mcp-protocol-version', 'accept'):
            raise SetupError('unsupported application header')
        request_headers[name] = value
    client, path = connection(manifest, key, setting, timeout)
    if setting != 'MCP_SERVER_URL':
        path += '/chat/completions'
    try:
        client.request('POST', path, json.dumps(payload, allow_nan=False).encode(), request_headers)
        response = client.getresponse()
        return response.status, response.read()
    finally:
        client.close()
