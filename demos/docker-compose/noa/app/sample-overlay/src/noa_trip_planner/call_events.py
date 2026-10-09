"""Explicit call lifecycle events, separate from pre-enforcement activities."""
import asyncio
from contextlib import contextmanager, nullcontext
import os

from opentelemetry import trace
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter


def _outcome(error=None, status=None):
    if status == 403 or type(error).__name__ == "AuthorizationDenied":
        return "BLOCKED"
    if isinstance(error, asyncio.CancelledError):
        return "CANCELLED"
    return "ERROR" if error is not None or status is not None and status >= 400 else "COMPLETED"


class CallTelemetry:
    def __init__(self, mas, exporter):
        self.mas = mas
        self.provider = TracerProvider(resource=Resource.create({"service.name": "noa-call-events"}))
        self.provider.add_span_processor(SimpleSpanProcessor(exporter))
        self.tracer = self.provider.get_tracer("noa.calls")

    def _start(self, kind, source, destination):
        span = self.tracer.start_span("noa." + kind.lower() + ".call")
        span.set_attributes({"application_id": self.mas, "session.id": f"{span.get_span_context().trace_id:032x}",
            "demo.mas_id": self.mas, "demo.source_agent_id": source, "demo.destination_agent_id": destination,
            "demo.call.kind": kind, "demo.call.phase": "attempt"})
        span.add_event(kind + "CallStart")
        return span

    @staticmethod
    def _finish(span, kind, error=None, status=None):
        attributes = {"demo.call.outcome": _outcome(error, status)}
        if error is not None:
            attributes["error.type"] = type(error).__name__
        if status is not None:
            attributes["http.response.status_code"] = status
        span.set_attributes(attributes)
        span.add_event(kind + "CallEnd", attributes)
        if attributes["demo.call.outcome"] != "COMPLETED":
            span.set_status(trace.Status(trace.StatusCode.ERROR))
        span.end()

    @contextmanager
    def call(self, kind, source, destination):
        span = self._start(kind, source, destination)
        error = None
        try:
            with trace.use_span(span, end_on_exit=False, record_exception=False, set_status_on_exception=False):
                yield span
        except BaseException as failure:
            error = failure
            raise
        finally:
            self._finish(span, kind, error)

    def wrap_transport(self, module, inner, source, destination, kind, gate=None):
        telemetry = self
        class Transport(module.AsyncBaseTransport):
            async def handle_async_request(self, request):
                # Session channel GET/DELETE is not a tool/model invocation.
                span = telemetry._start(kind, source, destination) if request.method == "POST" else None
                try:
                    with trace.use_span(span, end_on_exit=False, record_exception=False, set_status_on_exception=False) if span else nullcontext():
                        if gate is not None:
                            await gate.before_request(request)
                        response = await inner.handle_async_request(request)
                except BaseException as error:
                    if span is not None:
                        telemetry._finish(span, kind, error)
                    raise
                if span is None:
                    return response
                if response.is_closed or response.is_stream_consumed:
                    telemetry._finish(span, kind, status=response.status_code)
                    return response
                original = response.stream
                class Stream(module.AsyncByteStream):
                    ended = False
                    def finish(self, error=None):
                        if not self.ended:
                            self.ended = True
                            telemetry._finish(span, kind, error, response.status_code)
                    async def __aiter__(self):
                        error = None
                        try:
                            async for chunk in original:
                                yield chunk
                        except BaseException as failure:
                            error = failure
                            raise
                        finally:
                            self.finish(error)
                    async def aclose(self):
                        try:
                            await original.aclose()
                        except BaseException as failure:
                            self.finish(failure)
                            raise
                        finally:
                            self.finish()
                response.stream = Stream()
                return response
            async def aclose(self):
                await inner.aclose()
        return Transport()

    async def close(self):
        await asyncio.to_thread(self.provider.shutdown)


_telemetry = None


def telemetry():
    global _telemetry
    endpoint = os.getenv("OXP_OTLP_URL")
    if not endpoint:
        return None
    if _telemetry is None:
        _telemetry = CallTelemetry(os.environ["MAS_ID"], OTLPSpanExporter(
            endpoint=endpoint.rstrip("/") + "/v1/traces", timeout=3))
    return _telemetry


def agent_call(destination):
    current = telemetry()
    return current.call("Agent", "noa-moderator", destination) if current else nullcontext()


async def close():
    global _telemetry
    if _telemetry is not None:
        await _telemetry.close()
        _telemetry = None
