"""Application-owned proposed activity for the NOA demo enforcement route."""
import asyncio
import hashlib
import json
import re
import time

import httpx
from google.protobuf.json_format import MessageToDict
from opentelemetry.propagate import extract
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter


class ContextUnavailable(RuntimeError):
    pass


def held_message(message):
    data = MessageToDict(message)
    # Go encoding/json sorts keys and uses literal UTF-8, with HTML escaping.
    body = json.dumps(data, sort_keys=True, ensure_ascii=False, separators=(",", ":"))
    for char, escaped in [("&", "\\u0026"), ("<", "\\u003c"), (">", "\\u003e"), ("\u2028", "\\u2028"), ("\u2029", "\\u2029")]:
        body = body.replace(char, escaped)
    if len(body.encode()) > 65536:
        raise ContextUnavailable("Proposed message exceeds capture limit")
    return body


class ProposalPublisher:
    def __init__(self, api, otlp, mas, source, destination):
        self.api, self.mas, self.source, self.destination = api, mas, source, destination
        self.provider = TracerProvider(resource=Resource.create({"service.name": "noa-a2a-proposal"}))
        self.provider.add_span_processor(SimpleSpanProcessor(OTLPSpanExporter(endpoint=otlp.rstrip("/") + "/v1/traces", timeout=3)))
        self.tracer = self.provider.get_tracer("noa.proposal")

    async def publish(self, message, text):
        carrier = dict(message.metadata)
        parent = carrier.get("traceparent")
        if parent and (not re.fullmatch(r"00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}", parent) or int(parent.split("-")[1], 16) == 0 or int(parent.split("-")[2], 16) == 0):
            raise ContextUnavailable("Invalid parent carrier")
        if not parent:
            transport = self.tracer.start_span("noa.a2a.send")
            transport_context = transport.get_span_context()
            parent = f"00-{transport_context.trace_id:032x}-{transport_context.span_id:016x}-01"
            message.metadata.update({"traceparent": parent})
            carrier["traceparent"] = parent
            await asyncio.to_thread(transport.end)
        span = self.tracer.start_span("noa.a2a.proposed", context=extract(carrier))
        sc = span.get_span_context()
        trace, sid = f"{sc.trace_id:032x}", f"{sc.span_id:016x}"
        message.metadata.update({"observe": {"traceparent": f"00-{trace}-{sid}-01"}})
        try:
            body = held_message(message)
            span.set_attributes({"application_id": self.mas, "session.id": trace, "agent_id": self.source,
                "demo.trace_id": trace, "demo.mas_id": self.mas, "demo.source_agent_id": self.source,
                "demo.destination_agent_id": self.destination, "demo.activity.phase": "proposed",
                "demo.activity.text": text, "demo.activity.message": body,
                "demo.activity.sha256": hashlib.sha256(body.encode()).hexdigest()})
        finally:
            await asyncio.to_thread(span.end)
        deadline = time.monotonic() + 5
        async with httpx.AsyncClient(timeout=1) as client:
            while time.monotonic() < deadline:
                try:
                    response = await client.get(self.api.rstrip("/") + "/api/v1/spans/" + sid)
                    if response.status_code == 200:
                        return {"trace_id": trace, "span_id": sid}
                except httpx.HTTPError:
                    pass
                await asyncio.sleep(.05)
        raise ContextUnavailable("Proposed activity unavailable in OXP")

    async def close(self):
        await asyncio.to_thread(self.provider.shutdown)

    async def publish_http(self, body, protocol):
        """Publish exact wire bytes; no fields are injected into MCP/LLM JSON."""
        if not body or len(body) > 65536:
            raise ContextUnavailable("Proposed request exceeds capture limit")
        text = body.decode("utf-8")
        json.loads(text)
        span = self.tracer.start_span("noa." + protocol + ".proposed")
        sc = span.get_span_context()
        trace, sid = f"{sc.trace_id:032x}", f"{sc.span_id:016x}"
        span.set_attributes({"application_id": self.mas, "session.id": trace, "agent_id": self.source,
            "demo.trace_id": trace, "demo.mas_id": self.mas, "demo.source_agent_id": self.source,
            "demo.destination_agent_id": self.destination, "demo.activity.phase": "proposed",
            "demo.activity.text": text, "demo.activity.message": text,
            "demo.activity.sha256": hashlib.sha256(body).hexdigest()})
        await asyncio.to_thread(span.end)
        deadline = time.monotonic() + 5
        async with httpx.AsyncClient(timeout=1, trust_env=False) as client:
            while time.monotonic() < deadline:
                try:
                    response = await client.get(self.api.rstrip("/") + "/api/v1/spans/" + sid)
                    if response.status_code == 200:
                        return {"trace_id": trace, "span_id": sid}
                except httpx.HTTPError:
                    pass
                await asyncio.sleep(.05)
        raise ContextUnavailable("Proposed activity unavailable in OXP")
