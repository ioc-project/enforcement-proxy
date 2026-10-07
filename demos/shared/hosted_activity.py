"""Proposed activity exported by the trusted demo host before authorization."""
import asyncio
import hashlib
import json
import os
from pathlib import Path
import re
import sys
import time

import httpx
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import SpanProcessor, TracerProvider
from opentelemetry.sdk.trace.export import SpanExportResult
from opentelemetry.sdk.trace.sampling import ALWAYS_ON
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter

PARENT = re.compile(r"00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}")


class CompletedSpan(SpanProcessor):
    def __init__(self):
        self.span = None

    def on_start(self, span, parent_context=None):
        pass

    def on_end(self, span):
        self.span = span

    def shutdown(self):
        pass

    def force_flush(self, timeout_millis=30000):
        return True


def validate_parent(parent):
    match = PARENT.fullmatch(parent)
    if not match or not int(match[1], 16) or not int(match[2], 16):
        raise ValueError("A protected activity requires a valid parent traceparent")


def canonical_bytes(message: dict) -> bytes:
    data = json.dumps(message, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode("utf-8")
    if len(data) > 65536:
        raise ValueError("Proposed activity exceeds the message limit")
    return data


def publish(source, destination, text, parent, build_message):
    """Create an SDK activity, bind the held message, export, then await visibility."""
    validate_parent(parent)
    mas = Path(os.environ.get("MAS_ID_FILE", "/credentials/mas-id")).read_text().strip()
    if not mas or not text:
        raise ValueError("Activity scope and content are required")
    provider = TracerProvider(resource=Resource.create({"service.name": source}), sampler=ALWAYS_ON)
    completed = CompletedSpan()
    provider.add_span_processor(completed)
    exporter = OTLPSpanExporter(endpoint=os.environ["OXP_OTLP_URL"].rstrip("/") + "/v1/traces", timeout=1)
    try:
        span = provider.get_tracer("hosted.proposed-activity").start_span(
            "demo.a2a.proposed", context=TraceContextTextMapPropagator().extract({"traceparent": parent}))
        context = span.get_span_context()
        trace, sid = f"{context.trace_id:032x}", f"{context.span_id:016x}"
        carrier = f"00-{trace}-{sid}-01"
        try:
            message = build_message(carrier)
            body = canonical_bytes(message).decode("utf-8")
            span.set_attributes({
                "application_id": mas, "session.id": trace, "agent_id": source,
                "demo.trace_id": trace, "demo.mas_id": mas,
                "demo.source_agent_id": source, "demo.destination_agent_id": destination,
                "demo.activity.phase": "proposed", "demo.activity.text": text,
                "demo.activity.message": body,
                "demo.activity.sha256": hashlib.sha256(body.encode()).hexdigest(),
            })
        finally:
            span.end()
        if exporter.export((completed.span,)) != SpanExportResult.SUCCESS:
            raise RuntimeError("Proposed activity export failed")
        deadline = time.monotonic() + 3
        with httpx.Client(timeout=1, trust_env=False) as client:
            while time.monotonic() < deadline:
                response = client.get(os.environ["OXP_API_URL"].rstrip("/") + "/api/v1/spans/" + sid)
                if response.status_code == 200:
                    return carrier, message
                if response.status_code != 404:
                    raise RuntimeError("OXP activity lookup failed")
                time.sleep(.05)
        raise RuntimeError("Proposed activity is not visible in OXP")
    finally:
        exporter.shutdown()
        provider.shutdown()


async def publish_http(source, destination, message, text, parent):
    def bind(carrier):
        message.metadata.update({"observe": {"traceparent": carrier}})
        from google.protobuf.json_format import MessageToDict
        return MessageToDict(message)
    carrier, _ = await asyncio.to_thread(publish, source, destination, text, parent, bind)
    return carrier


if __name__ == "__main__":
    event = json.load(sys.stdin)
    content = event["message"]
    text = content if isinstance(content, str) else content["question"]
    scope = json.loads(Path("/credentials/scope.json").read_text())
    source = scope["source"]
    destination = scope["destinations"][event["destination"]]
    carrier, message = publish(source, destination, text,
        event["parent"], lambda activity: {"message": event["message"],
            "trace_id": activity.split("-")[1], "activity_traceparent": activity})
    print(json.dumps({"traceparent": carrier, "payload": json.dumps(message, ensure_ascii=False, sort_keys=True, separators=(",", ":"))}))
