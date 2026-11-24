# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Configure the native NOA model clients from the operator's SHADi IPC binding."""

from contextlib import asynccontextmanager, contextmanager
from contextvars import ContextVar
import os

import httpx
from langchain_openai import ChatOpenAI
from opentelemetry import trace
from opentelemetry.instrumentation.langchain.callback_handler import TraceloopCallbackHandler
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator


SOCKET = "/run/provider/http.sock"
BASE_URL = "http://provider.local/providers/ai_gateway_base_url"
CHAT_URL = BASE_URL + "/chat/completions"
_model_span = ContextVar("shadi_model_span", default=None)


@contextmanager
def _bind_model_span(run_manager):
    # The Observe callback emits llm.started on this run's span. For async
    # callbacks, that span may never become current in the HTTP client's task.
    if run_manager is not None:
        for handler in run_manager.handlers:
            if isinstance(handler, TraceloopCallbackHandler):
                holder = handler.spans.get(run_manager.run_id)
                if holder is not None:
                    token = _model_span.set(holder.span)
                    try:
                        yield
                    finally:
                        _model_span.reset(token)
                    return
    yield


class _ProviderChatOpenAI(ChatOpenAI):
    def _generate(self, messages, stop=None, run_manager=None, **kwargs):
        with _bind_model_span(run_manager):
            return super()._generate(messages, stop=stop, run_manager=run_manager, **kwargs)

    async def _agenerate(self, messages, stop=None, run_manager=None, **kwargs):
        with _bind_model_span(run_manager):
            return await super()._agenerate(messages, stop=stop, run_manager=run_manager, **kwargs)


def prepare(request):
    if request.method != "POST" or request.url != httpx.URL(CHAT_URL):
        raise ValueError("SHADi model request differs from the configured provider route")
    carrier = {}
    span = _model_span.get()
    context = trace.set_span_in_context(span) if span is not None else None
    TraceContextTextMapPropagator().inject(carrier, context=context)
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
    original_base_model = base_agent.ChatOpenAI
    original_moderator_model = moderator_agent.ChatOpenAI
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
            base_agent.ChatOpenAI = _ProviderChatOpenAI
            moderator_agent.ChatOpenAI = _ProviderChatOpenAI
            try:
                yield
            finally:
                base_agent.model_client_options = original_base_options
                moderator_agent.model_client_options = original_moderator_options
                base_agent.ChatOpenAI = original_base_model
                moderator_agent.ChatOpenAI = original_moderator_model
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
