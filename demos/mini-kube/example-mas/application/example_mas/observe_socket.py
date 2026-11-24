# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Use the native SHADi collector socket for the Observe SDK's OTLP exporters."""
from contextlib import ExitStack, contextmanager
import inspect
import os
from unittest.mock import patch
from urllib.parse import urlsplit

import httpx
import requests


class _UnixSession(requests.Session):
    def __init__(self, socket_path, endpoint):
        super().__init__()
        self._endpoint = endpoint
        self._client = httpx.Client(transport=httpx.HTTPTransport(uds=socket_path), trust_env=False)

    def send(self, request, **kwargs):
        destination = urlsplit(request.url)
        expected = urlsplit(self._endpoint)
        if (request.method != "POST" or (destination.scheme, destination.netloc) != (expected.scheme, expected.netloc)
                or destination.path not in {"/v1/traces", "/v1/metrics", "/v1/logs"}
                or destination.query or destination.fragment):
            raise requests.exceptions.InvalidURL("Unexpected OTLP destination for SHADi IPC")
        headers = {key: request.headers[key] for key in ("Content-Type", "Content-Encoding") if key in request.headers}
        try:
            reply = self._client.post("http://collector" + destination.path, content=request.body,
                                      headers=headers, timeout=kwargs.get("timeout", 5))
        except httpx.HTTPError as exc:
            raise requests.exceptions.ConnectionError("SHADi OTLP socket unavailable") from exc
        result = requests.Response()
        result.status_code = reply.status_code
        result.headers.update(reply.headers)
        result._content = reply.content
        result._content_consumed = True
        result.request = request
        result.url = request.url
        return result

    def close(self):
        self._client.close()
        super().close()


@contextmanager
def socket_exporters(endpoint):
    socket_path = os.getenv("IOC_SHADI_TELEMETRY_SOCKET")
    if not socket_path:
        yield
        return
    if socket_path != "/run/shadi-telemetry/otlp.sock" or endpoint != "http://otel-collector:4318":
        raise ValueError("Unexpected SHADi OTLP socket or collector endpoint")
    from ioa_observe import sdk
    from ioa_observe.sdk.tracing.runtime_event_emitter import _ensure_runtime_event_logger

    # Observe 1.1.1 owns three HTTP factories. Give those exporters their own
    # sessions during initialization and leave all other HTTP clients alone.
    factories = (sdk.TracerWrapper, sdk.LoggerWrapper, sdk.init_metrics_exporter)
    with ExitStack() as stack:
        stack.enter_context(patch.dict(os.environ, {"OBSERVE_TELEMETRY": "false"}))
        for item in factories:
            module = inspect.getmodule(item)
            exporter = module.HTTPExporter

            def local_exporter(*args, original=exporter, **kwargs):
                return original(*args, **kwargs, session=_UnixSession(socket_path, endpoint))

            stack.enter_context(patch.object(module, "HTTPExporter", local_exporter))
        yield
        # The first topology event otherwise constructs its exporter after startup.
        _ensure_runtime_event_logger()
