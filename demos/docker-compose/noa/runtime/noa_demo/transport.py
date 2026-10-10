"""Authenticated HTTP steering and pre-decision evidence, not policy evaluation."""
import asyncio
import hashlib
import json
import os
from pathlib import Path
import ssl
import time

import httpx
import httpx2
from opentelemetry import trace
from opentelemetry.propagate import extract, inject
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor, SpanExportResult
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter

SPECIALISTS = ("schedule_agent", "itinerary_agent", "concierge_agent")
IDENTITIES = ("noa-caller", "noa-moderator", *["noa-" + n.replace("_", "-") for n in SPECIALISTS])


class EnforcementDenied(RuntimeError):
    pass


class Governance:
    def __init__(self, identity, *, tls=True):
        if identity not in IDENTITIES:
            raise ValueError("Unknown NOA transport identity")
        self.identity = identity
        self.tls = False
        if tls:
            root = Path(os.getenv("NOA_CREDENTIALS", "/credentials"))
            self.tls = ssl.create_default_context(cafile=str(root / "ca.crt"))
            self.tls.load_cert_chain(root / "client.crt", root / "client.key")

    def client(self, **kwargs):
        return httpx.AsyncClient(verify=self.tls, timeout=240, trust_env=False,
            follow_redirects=False, **kwargs)

    @staticmethod
    async def check_response(response):
        if response.status_code == 403:
            await response.aread()
            raise EnforcementDenied("Call blocked by enforcement")
        response.raise_for_status()

    async def publish(self, destination, body, *, method="POST", path="", parent=""):
        """End/export a proposal before forwarding; native runtime events stay untouched."""
        if len(body) > 65536:
            raise ValueError("Mediated request exceeds 64 KiB")
        # Body-bearing operations must remain valid JSON. Session control has no body.
        message = body.decode() if body else json.dumps({"method": method, "path": path})
        json.loads(message)
        mas = Path(os.getenv("NOA_MAS_ID_FILE", "/demo-state/mas-id")).read_text().strip()
        if not mas:
            raise RuntimeError("Missing MAS identity")
        carrier = {}
        inject(carrier)
        if parent:
            carrier["traceparent"] = parent
        context = extract(carrier) if carrier else None
        provider = TracerProvider(resource=Resource.create({"service.name": self.identity}))
        memory = InMemorySpanExporter()
        provider.add_span_processor(SimpleSpanProcessor(memory))
        span = provider.get_tracer("ioc-noa-demo-proposal").start_span("demo.activity.proposed", context=context)
        sc = span.get_span_context()
        trace_id, span_id = format(sc.trace_id, "032x"), format(sc.span_id, "016x")
        span.set_attributes({"application_id": mas, "session.id": trace_id, "demo.trace_id": trace_id,
            "demo.mas_id": mas, "demo.source_agent_id": self.identity,
            "demo.destination_agent_id": destination, "demo.activity.phase": "proposed",
            "demo.activity.text": message, "demo.activity.message": message,
            "demo.activity.sha256": hashlib.sha256(body).hexdigest()})
        span.end()
        endpoint = os.environ["OTLP_HTTP_ENDPOINT"].rstrip("/") + "/v1/traces"
        exporter = OTLPSpanExporter(endpoint=endpoint, timeout=3)
        try:
            result = await asyncio.to_thread(exporter.export, memory.get_finished_spans())
            if result != SpanExportResult.SUCCESS:
                raise RuntimeError("Proposal export failed; request not sent")
        finally:
            exporter.shutdown()
            provider.shutdown()
        # A collector ACK is not proof that Fake CE can resolve the activity yet.
        deadline = time.monotonic() + float(os.getenv("NOA_PUBLICATION_TIMEOUT", "10"))
        async with httpx.AsyncClient(timeout=2, trust_env=False) as client:
            while True:
                response = await client.get(os.environ["OXP_API_URL"].rstrip("/") + "/api/v1/spans/" + span_id)
                if response.status_code == 200:
                    break
                if response.status_code != 404:
                    raise RuntimeError("OXP activity lookup failed; request not sent")
                if time.monotonic() >= deadline:
                    raise RuntimeError("Proposal not visible; request not sent")
                await asyncio.sleep(0.05)
        return f"00-{trace_id}-{span_id}-01"

    async def prepare_llm(self, request):
        agent = self.identity.removeprefix("noa-").replace("-", "_")
        if request.url.host != "envoy" or request.url.path != f"/llm/{agent}/v1/chat/completions":
            raise ValueError("Unsupported LLM destination; no direct-provider fallback")
        body = await request.aread()
        request.headers["traceparent"] = await self.publish("noa-llm", body, path=request.url.path)

    async def prepare_a2a(self, request):
        paths = {f"/a2a/{name}/{operation}" for name in SPECIALISTS
                 for operation in ("message:send", "message:stream")}
        if self.identity != "noa-moderator" or request.url.host != "envoy" or request.url.path not in paths:
            raise ValueError("Unsupported A2A destination")
        name = request.url.path.split("/")[2]
        request.headers["traceparent"] = await self.publish("noa-" + name.replace("_", "-"),
            await request.aread(), path=request.url.path)

    async def prepare_mcp(self, request):
        agent = self.identity.removeprefix("noa-").replace("-", "_")
        if agent not in SPECIALISTS or request.url.host != "envoy" or request.url.path != f"/mcp/{agent}":
            raise ValueError("MCP route does not match workload identity")
        body = await request.aread()
        payload = json.loads(body) if body else {}
        if not isinstance(payload, dict):
            raise ValueError("MCP batch payloads are not supported")
        kind = "call" if payload.get("method") == "tools/call" else "control"
        request.url = request.url.copy_with(path=f"/mcp-{kind}/{agent}")
        request.headers["traceparent"] = await self.publish("noa-mcp", body,
            method=request.method, path=request.url.path)

    def mcp_client_factory(self, **kwargs):
        # FastMCP uses httpx2; preserve its session-id hook but never redirects.
        hooks = kwargs.pop("event_hooks", {})
        kwargs.pop("follow_redirects", None)
        kwargs.pop("timeout", None)
        hooks["request"] = [*hooks.get("request", []), self.prepare_mcp]
        hooks["response"] = [*hooks.get("response", []), self.check_response]
        return httpx2.AsyncClient(verify=self.tls, trust_env=False, follow_redirects=False,
            timeout=240, event_hooks=hooks, **kwargs)
