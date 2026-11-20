# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Configure the native NOA model clients from the operator's SHADi IPC binding."""

from contextlib import asynccontextmanager
import os

import httpx
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator


SOCKET = "/run/provider/http.sock"
BASE_URL = "http://provider.local/providers/ai_gateway_base_url"
CHAT_URL = BASE_URL + "/chat/completions"


def prepare(request):
    if request.method != "POST" or request.url != httpx.URL(CHAT_URL):
        raise ValueError("SHADi model request differs from the configured provider route")
    carrier = {}
    TraceContextTextMapPropagator().inject(carrier)
    if "traceparent" not in carrier:
        raise RuntimeError("SHADi provider requires a current Observe trace")
    request.headers["traceparent"] = carrier["traceparent"]


async def prepare_async(request):
    prepare(request)


@asynccontextmanager
async def model_provider():
    socket = os.getenv("IOC_SHADI_PROVIDER_SOCKET")
    base_url = os.getenv("IOC_SHADI_PROVIDER_AI_GATEWAY_BASE_URL")
    if (socket, base_url) != (SOCKET, BASE_URL):
        raise RuntimeError("Native SHADi NOA requires its generated AI gateway IPC binding")

    from noa_trip_planner.agents import base_agent, moderator_agent

    model_env = "AI_GATEWAY_BASE_URL"
    original_url = os.environ.get(model_env)
    original_base_options = base_agent.model_client_options
    original_moderator_options = moderator_agent.model_client_options
    # Both upstream constructors accept this options hook. Limit the override
    # to those constructors in the dedicated native SHADi process.
    with httpx.Client(
        transport=httpx.HTTPTransport(uds=socket), trust_env=False,
        follow_redirects=False, timeout=120, event_hooks={"request": [prepare]},
    ) as sync_client:
        async with httpx.AsyncClient(
            transport=httpx.AsyncHTTPTransport(uds=socket), trust_env=False,
            follow_redirects=False, timeout=120, event_hooks={"request": [prepare_async]},
        ) as async_client:
            def options():
                return {
                    "http_client": sync_client,
                    "http_async_client": async_client,
                    "max_retries": 0,
                    "use_responses_api": False,
                }

            os.environ[model_env] = base_url
            base_agent.model_client_options = options
            moderator_agent.model_client_options = options
            try:
                yield
            finally:
                base_agent.model_client_options = original_base_options
                moderator_agent.model_client_options = original_moderator_options
                if original_url is None:
                    os.environ.pop(model_env, None)
                else:
                    os.environ[model_env] = original_url


def with_model_provider(app):
    lifespan = app.router.lifespan_context

    @asynccontextmanager
    async def managed(app):
        async with model_provider(), lifespan(app) as state:
            yield state

    app.router.lifespan_context = managed
    return app
