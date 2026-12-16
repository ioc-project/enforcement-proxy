# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Optional HTTPX clients for buffered OpenAI-compatible chat completions."""
import asyncio
import json

import httpx

from .errors import SetupError
from .runtime import _parent, post_json

# SDKs require a base URL. Only the manifest chooses a network destination.
MODEL_BASE_URL = 'https://model.invalid/v1'


class _ModelTransport(httpx.BaseTransport, httpx.AsyncBaseTransport):
    def __init__(self, setting):
        if setting not in ('OPENAI_BASE_URL', 'AI_GATEWAY_BASE_URL'):
            raise SetupError('expected a model provider setting')
        self.setting = setting

    def handle_request(self, request):
        if (request.method != 'POST' or str(request.url) != MODEL_BASE_URL + '/chat/completions'
                or request.headers.get('content-type', '').split(';')[0].strip().lower() != 'application/json'
                or 'content-encoding' in request.headers):
            raise SetupError('only JSON chat completions through the gateway are supported')
        parent = _parent(None)
        if request.headers.get('traceparent', parent) != parent:
            raise SetupError('conflicting SDK activity context')
        try:
            payload = json.loads(request.read())
        except (ValueError, UnicodeError):
            raise SetupError('invalid model request JSON') from None
        headers = {name: request.headers[name] for name in ('authorization', 'api-key') if name in request.headers}
        timeout = request.extensions.get('timeout', {}).get('read')
        status, body = post_json(self.setting, payload, headers=headers, traceparent=parent,
                                 timeout=30 if timeout is None else timeout)
        return httpx.Response(status, content=body, headers={'content-type': 'application/json'})

    async def handle_async_request(self, request):
        await request.aread()
        return await asyncio.to_thread(self.handle_request, request)


def model_client(setting='OPENAI_BASE_URL'):
    """Supply as the SDK's http_client alongside base_url=MODEL_BASE_URL."""
    return httpx.Client(transport=_ModelTransport(setting), trust_env=False, base_url=MODEL_BASE_URL)


def async_model_client(setting='OPENAI_BASE_URL'):
    """Async counterpart. The worker thread inherits the calling task's context."""
    return httpx.AsyncClient(transport=_ModelTransport(setting), trust_env=False, base_url=MODEL_BASE_URL)
