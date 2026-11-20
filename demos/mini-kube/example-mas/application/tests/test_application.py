# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real SDK + real HTTP/MCP integration; doubles are confined to denial/IPC tests."""
import asyncio
from contextlib import ExitStack, contextmanager
from dataclasses import replace
import json
import socket
import threading
import time
from unittest.mock import patch

import httpx
import pytest
import uvicorn
from ioa_observe.sdk import Observe
from ioa_observe.sdk.instruments import Instruments
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

from example_mas.app import create_app, SENSITIVE_PROMPT
from example_mas.config import Config
from example_mas import observation, transport


@pytest.fixture(scope="module")
def exporter():
    exporter = InMemorySpanExporter()
    from opentelemetry.sdk._logs.export import InMemoryLogRecordExporter
    from ioa_observe.sdk.logging.logging import init_logging_provider
    exporter.runtime_logs = InMemoryLogRecordExporter()
    # Observe's real runtime events are OTLP logs, not span.add_event records.
    # Install the SDK's real logger provider with an in-memory test exporter.
    init_logging_provider(exporter.runtime_logs, install_logging_handler=False, use_simple_processor=True)
    Observe.init("test-example-mas", exporter=exporter, telemetry_enabled=False, disable_batch=True,
                 instruments={Instruments.REQUESTS, Instruments.URLLIB3})
    from ioa_observe.sdk.instrumentations.mcp import McpInstrumentor
    instrumentor = McpInstrumentor()
    if not instrumentor.is_instrumented_by_opentelemetry:
        instrumentor.instrument()
    return exporter


def config(role, **kwargs):
    return Config(role, "test-example-mas", "test-workspace", "test-" + role,
                  "http://collector:4318", **kwargs)


@contextmanager
def serve(app):
    listener = socket.socket()
    listener.bind(("127.0.0.1", 0))
    listener.listen(128)
    address = f"http://127.0.0.1:{listener.getsockname()[1]}"
    server = uvicorn.Server(uvicorn.Config(app, log_level="error", lifespan="on"))
    thread = threading.Thread(target=server.run, kwargs={"sockets": [listener]}, daemon=True)
    thread.start()
    try:
        deadline = time.monotonic() + 15
        while not server.started:
            if not thread.is_alive() or time.monotonic() >= deadline:
                raise RuntimeError("Test HTTP server did not start")
            time.sleep(0.01)
        yield address
    finally:
        server.should_exit = True
        thread.join(timeout=15)
        listener.close()
        assert not thread.is_alive()


def test_real_sdk_http_and_mcp_flow(exporter):
    exporter.clear()
    with patch.object(observation, "initialize"), ExitStack() as servers:
        mcp_url = servers.enter_context(serve(create_app(config("mcp"))))
        worker_url = servers.enter_context(serve(create_app(config("worker", mcp_url=mcp_url + "/mcp"))))
        coordinator_url = servers.enter_context(serve(create_app(config("coordinator", worker_url=worker_url))))
        with httpx.Client(timeout=30, trust_env=False) as client:
            for address in (coordinator_url, worker_url, mcp_url):
                assert client.get(address + "/health").status_code == 200
                assert client.get(address + "/ready").status_code == 200
                assert client.get(address + "/execution-count").json()["count"] == 0
            response = client.post(coordinator_url + "/ask", json={"question": "  Hello\n   world.  "})
            assert response.status_code == 200, response.text
            assert response.json()["response"] == "Hello world."
            session = response.json()["session_id"]
            assert session
            # Text alone is never application policy: a direct flow preserves a sensitive marker.
            response = client.post(coordinator_url + "/ask", json={"question": SENSITIVE_PROMPT})
            assert response.status_code == 200, response.text
            assert response.json()["response"] == SENSITIVE_PROMPT
            for address in (coordinator_url, worker_url, mcp_url):
                receipt = client.get(address + "/execution-count").json()
                assert receipt["count"] == 2
                assert receipt["instance_id"]
            assert client.post(worker_url + "/message:send", json={"message": {"parts": []}}).status_code == 400
            assert client.get(worker_url + "/execution-count").json()["count"] == 2
    observation.flush()
    spans = exporter.get_finished_spans()
    agents = [span for span in spans if span.name in {"test-coordinator.agent", "test-worker.agent"}]
    assert len(agents) == 4
    # Real SDK runtime events, including MCP send and pre-call tool content, share the session.
    attributes = [dict(record.log_record.attributes or {}) for record in exporter.runtime_logs.get_finished_logs()]
    for name in ("a2a.message.sent", "mcp.message.sent", "mcp.message.received", "tool.started"):
        assert any(a.get("event.name") == name and a.get("session.id") == session for a in attributes), name
    rendered = json.dumps(attributes, default=str)
    assert "a2a.message.sent" in rendered
    assert "mcp.message.sent" in rendered
    assert "tool.started" in rendered
    assert "Hello" in rendered


def test_http_a2a_uses_generated_adapter_operation_path(exporter):
    """Forward only the operation path produced by BuildHTTPPlan, using real HTTP/MCP."""
    from fastapi import FastAPI, Request
    from fastapi.responses import Response
    forwarded = []
    sessions = []
    # The controller rewrites the configured A2A base to this per-source route.
    rewritten_base = "/ioc/source/a2a/worker"
    with patch.object(observation, "initialize"), ExitStack() as servers:
        mcp_url = servers.enter_context(serve(create_app(config("mcp"))))
        worker_url = servers.enter_context(serve(create_app(config("worker", mcp_url=mcp_url + "/mcp"))))
        gateway = FastAPI()
        @gateway.post(rewritten_base + "/message:send")
        async def forward(request: Request):
            payload = await request.json()
            carrier = payload["message"]["metadata"]["observe"]
            sessions.append(carrier["session_id"])
            assert carrier["traceparent"] == request.headers["traceparent"]
            assert carrier["event.id"]
            forwarded.append(request.url.path)
            async with httpx.AsyncClient(trust_env=False, timeout=30) as client:
                response = await client.post(worker_url + "/message:send", content=await request.body(),
                                             headers={"content-type": "application/json", "traceparent": request.headers["traceparent"]})
            return Response(content=response.content, status_code=response.status_code, media_type="application/json")
        gateway_url = servers.enter_context(serve(gateway))
        coordinator_url = servers.enter_context(serve(create_app(config("coordinator", worker_url=gateway_url + rewritten_base))))
        with httpx.Client(timeout=30, trust_env=False) as client:
            response = client.post(coordinator_url + "/ask", json={"question": "  Routed   A2A  "})
            assert response.status_code == 200, response.text
            assert response.json()["response"] == "Routed A2A"
            assert forwarded == [rewritten_base + "/message:send"]
            assert sessions == [response.json()["session_id"]]
            assert client.get(worker_url + "/execution-count").json()["count"] == 1
            assert client.get(mcp_url + "/execution-count").json()["count"] == 1


def test_sender_denial_stops_downstream_execution(exporter):
    async def denied(*args):
        raise transport.Blocked("Denied by test sender")
    with patch.object(observation, "initialize"), patch.object(transport, "send_worker", denied):
        from fastapi.testclient import TestClient
        worker = create_app(config("worker", mcp_url="http://unreachable:8000/mcp"))
        with TestClient(create_app(config("coordinator", worker_url="http://unreachable:8000"))) as client:
            response = client.post("/ask", json={"question": SENSITIVE_PROMPT})
            assert response.status_code == 403
            assert client.get("/execution-count").json()["count"] == 1
            assert worker.state.receipt.snapshot()["count"] == 0


def test_native_ipc_contract(exporter, tmp_path):
    async def run():
        frames = []
        path = str(tmp_path / "send.sock")
        async def host(reader, writer):
            size = int.from_bytes(await reader.readexactly(4), "big")
            frames.append(json.loads(await reader.readexactly(size)))
            reply = json.dumps({"response": "authorized result"}).encode()
            writer.write(len(reply).to_bytes(4, "big") + reply)
            await writer.drain()
            writer.close()
            await writer.wait_closed()
        server = await asyncio.start_unix_server(host, path)
        try:
            with observation.receive({}), observation.new_session():
                # The SDK task supplies the actual current activity, matching production.
                from ioa_observe.sdk.decorators import task
                @task(name="test_send")
                async def send():
                    body, headers, event_id = observation.outgoing_message("source", "worker", "test")
                    with patch.object(transport.httpx, "AsyncClient", side_effect=AssertionError("HTTP A2A fallback")), patch.object(transport, "StreamableHttpTransport", side_effect=AssertionError("HTTP MCP fallback")):
                        return await transport.send_worker(config("coordinator", shadi=True, worker_peer="generated-worker", send_socket=path), body, headers, event_id)
                assert await send() == "authorized result"
            frame = frames[0]
            assert frame["destination"] == "generated-worker"
            assert frame["event_id"] and frame["session_id"]
            assert len(frame["activity"]["trace_id"]) == 32
            assert len(frame["activity"]["span_id"]) == 16
            assert frame["decision_deadline_ms"] > int(time.time() * 1000)
            assert json.loads(frame["body"])["message"]["parts"] == [{"text": "test"}]
        finally:
            server.close()
            await server.wait_closed()
    asyncio.run(run())


def test_config_uses_only_canonical_inputs(monkeypatch):
    monkeypatch.setenv("EXAMPLE_ROLE", "coordinator")
    monkeypatch.setenv("EXAMPLE_TRANSPORT", "http")
    monkeypatch.setenv("MAS_ID", "canonical-mas")
    monkeypatch.setenv("WORKSPACE", "canonical-workspace")
    monkeypatch.setenv("AGENT_ID", "canonical-agent")
    monkeypatch.setenv("OTLP_HTTP_ENDPOINT", "http://collector:4318")
    monkeypatch.setenv("A2A_HTTP_URLS", '{"worker":"https://worker:8443"}')
    monkeypatch.delenv("SHADI_HOST_SERVICE", raising=False)
    actual = Config.from_env()
    assert actual.identity == "canonical-agent"
    assert actual.mas_id == "canonical-mas"
    assert actual.worker_url == "https://worker:8443"
    assert actual.tls_context().verify_mode == 2
    with pytest.raises((FileNotFoundError, OSError)):
        replace(actual, ca_file="/nonexistent-ca.pem").tls_context()


@pytest.mark.parametrize("native_ipc", [False, True])
def test_production_configuration_exports_real_otlp(native_ipc):
    """Exercise Observe.init(api_endpoint=...) with its real HTTP exporters in isolation."""
    import os
    import subprocess
    import sys
    import textwrap
    program = textwrap.dedent('''
        from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
        import gzip
        import os
        import socketserver
        import tempfile
        import threading
        import httpx
        from opentelemetry.proto.collector.logs.v1.logs_service_pb2 import ExportLogsServiceRequest
        from opentelemetry.proto.collector.trace.v1.trace_service_pb2 import ExportTraceServiceRequest
        from ioa_observe.sdk.decorators import agent
        from example_mas.config import Config
        from example_mas import observation
        packets = []
        class Collector(BaseHTTPRequestHandler):
            def do_POST(self):
                body = self.rfile.read(int(self.headers["Content-Length"]))
                if self.headers.get("Content-Encoding") == "gzip":
                    body = gzip.decompress(body)
                packets.append((self.path, body))
                self.send_response(200)
                self.send_header("Content-Type", "application/x-protobuf")
                self.send_header("Content-Length", "0")
                self.end_headers()
            def log_message(self, *args):
                pass
        class UnixCollector(socketserver.ThreadingUnixStreamServer):
            pass
        temporary = tempfile.TemporaryDirectory()
        if os.getenv("IOC_SHADI_TELEMETRY_SOCKET"):
            socket_path = temporary.name + "/otlp.sock"
            collector = UnixCollector(socket_path, Collector)
            real_transport = httpx.HTTPTransport
            def local_transport(*, uds):
                assert uds == "/run/shadi-telemetry/otlp.sock"
                return real_transport(uds=socket_path)
            httpx.HTTPTransport = local_transport
            endpoint = "http://otel-collector:4318"
        else:
            collector = ThreadingHTTPServer(("127.0.0.1", 0), Collector)
            endpoint = "http://127.0.0.1:" + str(collector.server_port)
        thread = threading.Thread(target=collector.serve_forever, daemon=True)
        thread.start()
        observation.initialize(Config("coordinator", "otlp-test-mas", "test-workspace", "otlp-agent", endpoint))
        @agent(name="otlp-agent", application_id="otlp-test-mas")
        def execute(text):
            return text
        with observation.new_session():
            assert execute("real OTLP export") == "real OTLP export"
        observation.flush()
        from opentelemetry import trace
        from opentelemetry._logs import get_logger_provider
        trace.get_tracer_provider().shutdown()
        get_logger_provider().shutdown()
        collector.shutdown()
        collector.server_close()
        temporary.cleanup()
        traces = [ExportTraceServiceRequest.FromString(body) for path, body in packets if path == "/v1/traces"]
        logs = [ExportLogsServiceRequest.FromString(body) for path, body in packets if path == "/v1/logs"]
        assert any(packet.resource_spans for packet in traces), "No genuine SDK trace export"
        records = [record for packet in logs for resource in packet.resource_logs for scope in resource.scope_logs for record in scope.log_records]
        assert records, "No genuine SDK runtime log export"
        from ioa_observe.sdk.tracing.runtime_events import RuntimeEventName
        assert any(record.body.string_value == RuntimeEventName.TOPOLOGY_SESSION_STARTED.value for record in records)
    ''')
    test_env = dict(os.environ, OBSERVE_TELEMETRY="false", OBSERVE_METRICS_ENABLED="false", OBSERVE_LOGGING_ENABLED="false")
    if native_ipc:
        test_env["IOC_SHADI_TELEMETRY_SOCKET"] = "/run/shadi-telemetry/otlp.sock"
    else:
        test_env.pop("IOC_SHADI_TELEMETRY_SOCKET", None)
    result = subprocess.run([sys.executable, "-c", program], env=test_env,
                            capture_output=True, text=True, timeout=30)
    assert result.returncode == 0, result.stdout + result.stderr


def test_slim_mcp_uses_real_stdio_over_private_unix_socket(exporter, tmp_path):
    """Fixture substitutes only the native host endpoint, not the MCP client/server or SDK."""
    import sys
    import textwrap
    async def run():
        path = str(tmp_path / "mcp.sock")
        processes = []
        program = textwrap.dedent('''
            from mcp.server.mcpserver import MCPServer
            server = MCPServer("native-ipc-fixture")
            @server.tool(name="normalize_text")
            def normalize_text(text: str) -> str:
                return "native:" + " ".join(text.split())
            server.run(transport="stdio")
        ''')
        async def pump(reader, writer):
            try:
                while data := await reader.read(65536):
                    writer.write(data)
                    await writer.drain()
            finally:
                writer.close()
                await writer.wait_closed()
        async def host(reader, writer):
            process = await asyncio.create_subprocess_exec(sys.executable, "-c", program,
                stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.DEVNULL)
            processes.append(process)
            await asyncio.gather(pump(reader, process.stdin), pump(process.stdout, writer))
            await process.wait()
        server = await asyncio.start_unix_server(host, path)
        try:
            with patch.object(transport.httpx, "AsyncClient", side_effect=AssertionError("HTTP A2A fallback")), \
                 patch.object(transport, "StreamableHttpTransport", side_effect=AssertionError("HTTP MCP fallback")):
                async with asyncio.timeout(30):
                    with observation.receive({}), observation.new_session():
                        assert await transport.call_text_tool(config("worker", shadi=True, mcp_socket=path), "  Hello   SLIM  ") == "native:Hello SLIM"
            assert processes
        finally:
            server.close()
            await server.wait_closed()
            for process in processes:
                if process.returncode is None:
                    process.terminate()
                    await process.wait()
    asyncio.run(run())


def canonical_env(monkeypatch, role="coordinator", mode="slim"):
    for name in ("SHADI_HOST_SERVICE", "SHADI_MCP_HOST_SERVICE", "SHADI_PEERS", "A2A_HTTP_URLS", "MCP_SERVER_URL"):
        monkeypatch.delenv(name, raising=False)
    for name, value in {"EXAMPLE_ROLE": role, "EXAMPLE_TRANSPORT": mode, "MAS_ID": "canonical-mas",
                        "WORKSPACE": "default", "AGENT_ID": "canonical-agent", "MCP_SERVER_ID": "canonical-mcp",
                        "OTLP_HTTP_ENDPOINT": "http://collector:4318"}.items():
        monkeypatch.setenv(name, value)


def test_explicit_slim_mode_uses_native_facts_without_http_routes(monkeypatch):
    canonical_env(monkeypatch)
    monkeypatch.setenv("SHADI_HOST_SERVICE", "coordinator-host")
    monkeypatch.setenv("SHADI_PEERS", '{"worker":"generated-worker"}')
    # These are public discovery facts; no application HTTP route is parsed in SLIM mode.
    monkeypatch.setenv("A2A_HTTP_URLS", "controller-only-fact")
    actual = Config.from_env()
    assert actual.shadi and actual.worker_peer == "generated-worker" and actual.worker_url == ""
    canonical_env(monkeypatch, "worker")
    monkeypatch.setenv("SHADI_HOST_SERVICE", "worker-host")
    monkeypatch.setenv("SHADI_MCP_HOST_SERVICE", "worker-mcp")
    monkeypatch.setenv("MCP_SERVER_URL", "controller-only-fact")
    actual = Config.from_env()
    assert actual.shadi and actual.mcp_url == ""
    canonical_env(monkeypatch, "mcp")
    monkeypatch.setenv("SHADI_MCP_HOST_SERVICE", "mcp-host")
    assert Config.from_env().shadi


@pytest.mark.parametrize("peers", ['{}', '{"different":"worker"}', '{"worker":""}', '{"worker":17}',
                                   '{"worker":"  "}', '[]', 'null', 'not-json'])
def test_slim_rejects_missing_or_invalid_generated_worker_peer(monkeypatch, peers):
    canonical_env(monkeypatch)
    monkeypatch.setenv("SHADI_HOST_SERVICE", "coordinator-host")
    monkeypatch.setenv("SHADI_PEERS", peers)
    with pytest.raises(ValueError, match="SHADI_PEERS"):
        Config.from_env()


@pytest.mark.parametrize("role,facts", [("coordinator", {"SHADI_PEERS": '{"worker":"generated-worker"}'}),
    ("worker", {"SHADI_HOST_SERVICE": "worker-host"}),
    ("worker", {"SHADI_MCP_HOST_SERVICE": "worker-mcp"}), ("mcp", {})])
def test_slim_requires_each_role_native_integration(monkeypatch, role, facts):
    canonical_env(monkeypatch, role)
    for name, value in facts.items():
        monkeypatch.setenv(name, value)
    with pytest.raises(ValueError, match="requires"):
        Config.from_env()


@pytest.mark.parametrize("mode", ["slimrpc", "SHADI", "", "in_memory"])
def test_unknown_transport_cannot_select_http(monkeypatch, mode):
    canonical_env(monkeypatch, mode=mode)
    with pytest.raises(ValueError, match="EXAMPLE_TRANSPORT"):
        Config.from_env()


@pytest.mark.parametrize("fact", ["SHADI_HOST_SERVICE", "SHADI_MCP_HOST_SERVICE", "SHADI_PEERS"])
def test_http_mode_rejects_native_shadi_integration(monkeypatch, fact):
    canonical_env(monkeypatch, mode="http")
    monkeypatch.setenv(fact, "native-fact")
    with pytest.raises(ValueError, match="EXAMPLE_TRANSPORT=slim"):
        Config.from_env()


def test_slim_host_failure_never_falls_back_to_http(exporter, tmp_path):
    async def run():
        with patch.object(transport.httpx, "AsyncClient", side_effect=AssertionError("HTTP fallback")):
            with pytest.raises(OSError):
                with observation.receive({}), observation.new_session():
                    from ioa_observe.sdk.decorators import task
                    @task(name="missing_native_host")
                    async def send():
                        body, headers, event = observation.outgoing_message("source", "worker", "test")
                        return await transport.send_worker(config("coordinator", shadi=True,
                            worker_peer="generated-worker", send_socket=str(tmp_path / "missing.sock")), body, headers, event)
                    await send()
    asyncio.run(run())
