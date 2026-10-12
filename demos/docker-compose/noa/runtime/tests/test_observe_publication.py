"""Proposal evidence must use the MAS Observe pipeline, not a second provider."""
import asyncio
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import tempfile
from threading import Thread
import unittest
from unittest.mock import patch

import httpx
from ioa_observe.sdk import Observe
from ioa_observe.sdk.tracing import get_tracer
from opentelemetry.context import attach, detach, get_value, set_value
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

from noa_demo.shadi_evidence import Governance


class ObservePublicationTest(unittest.IsolatedAsyncioTestCase):
    async def test_proposal_uses_existing_observe_pipeline_and_preserves_parent(self):
        exporter = InMemorySpanExporter()
        Observe.init("native-noa-test", exporter=exporter, instruments=set(), telemetry_enabled=False)

        # The old parallel exporter gets a real collector ACK, but cannot place
        # evidence in the existing SDK pipeline. Only production spans count.
        class Collector(BaseHTTPRequestHandler):
            def do_POST(self):
                self.rfile.read(int(self.headers["Content-Length"]))
                self.send_response(200)
                self.end_headers()
            def log_message(self, *args):
                pass
        collector = ThreadingHTTPServer(("127.0.0.1", 0), Collector)
        thread = Thread(target=collector.serve_forever, daemon=True)
        thread.start()
        async def close_collector():
            await asyncio.to_thread(collector.shutdown)
            collector.server_close()
        self.addAsyncCleanup(close_collector)
        body = b'{ "question": "Plan Porto" }'
        seen = []
        async def oxp(request):
            proposals = [s for s in exporter.get_finished_spans() if s.name == "demo.activity.proposed"]
            self.assertEqual(len(proposals), 1, "Proposal bypassed the existing Observe pipeline")
            seen.append(proposals[0])
            self.assertTrue(request.url.path.endswith(format(proposals[0].context.span_id, "016x")))
            return httpx.Response(200)

        original_client = httpx.AsyncClient
        with tempfile.TemporaryDirectory() as directory:
            mas = Path(directory) / "mas"
            mas.write_text("registered-mas")
            with patch.dict(os.environ, {"NOA_MAS_ID_FILE": str(mas),
                    "OTLP_HTTP_ENDPOINT": f"http://127.0.0.1:{collector.server_port}", "OXP_API_URL": "http://oxp"}), \
                    patch("noa_demo.shadi_evidence.httpx.AsyncClient", side_effect=lambda **kw: original_client(transport=httpx.MockTransport(oxp), **kw)):
                token = attach(set_value("session.id", "native-session"))
                try:
                    with get_tracer() as tracer, tracer.start_as_current_span("native.agent") as parent:
                        reference = await Governance("noa-caller", tls=False).publish("noa-planner", body)
                        self.assertEqual(get_value("session.id"), "native-session")
                        self.assertEqual(seen[0].parent.span_id, parent.get_span_context().span_id)
                        self.assertEqual(seen[0].context.trace_id, parent.get_span_context().trace_id)
                    span = seen[0]
                    self.assertEqual(reference, f"00-{span.context.trace_id:032x}-{span.context.span_id:016x}-01")
                    self.assertEqual(span.resource.attributes["service.name"], "native-noa-test")
                    self.assertEqual(span.attributes["demo.activity.message"], body.decode())
                    self.assertEqual(span.attributes["demo.activity.sha256"], hashlib.sha256(body).hexdigest())
                    self.assertEqual(span.attributes["demo.mas_id"], "registered-mas")
                finally:
                    detach(token)
