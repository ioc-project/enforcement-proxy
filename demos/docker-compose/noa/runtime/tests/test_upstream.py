"""Destination-side counters must observe real calls, not proxy audit assertions."""
import asyncio
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import threading
import unittest

import httpx
from fastapi import FastAPI
from noa_demo.upstream import UpstreamCounter, llm_app


class UpstreamTest(unittest.IsolatedAsyncioTestCase):
    async def test_mcp_counter_preserves_the_received_body_and_excludes_health(self):
        destination = FastAPI()
        from fastapi import Request
        received = []
        @destination.post("/mcp")
        async def execute(request: Request):
            received.append(await request.body())
            return {"jsonrpc": "2.0", "id": 1, "result": {}}
        app = UpstreamCounter(destination, {"/mcp"})
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://mcp") as client:
            self.assertEqual((await client.get("/execution-count")).json(), {"count": 0})
            body = b'{ "jsonrpc":"2.0", "method":"tools/call", "id":1 }'
            self.assertEqual((await client.post("/mcp", content=body)).status_code, 200)
            self.assertEqual((await client.get("/execution-count")).json(), {"count": 1})
            self.assertEqual(received, [body])
            await client.get("/ready")
            self.assertEqual((await client.get("/execution-count")).json(), {"count": 1})

    async def test_llm_witness_forwards_exact_bytes_to_the_configured_gateway_only(self):
        received = []
        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                received.append((self.path, self.rfile.read(int(self.headers['Content-Length']))))
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                self.wfile.write(b'data: {"choices":[]}\n\ndata: [DONE]\n\n')
            def log_message(self, *args):
                pass
        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            async with httpx.AsyncClient(trust_env=False) as outbound:
                app = llm_app(f"http://127.0.0.1:{server.server_port}/provider/v1", client=outbound)
                async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://llm") as client:
                    self.assertEqual((await client.get("/execution-count")).json(), {"count": 0})
                    self.assertEqual((await client.post("/arbitrary", json={})).status_code, 404)
                    body = b'{ "model":"fixture", "messages":[], "stream":true }'
                    response = await client.post("/v1/chat/completions", content=body)
                    self.assertEqual(response.status_code, 200)
                    self.assertEqual(response.content, b'data: {"choices":[]}\n\ndata: [DONE]\n\n')
                    self.assertEqual(received, [("/provider/v1/chat/completions", body)])
                    self.assertEqual((await client.get("/execution-count")).json(), {"count": 1})
        finally:
            await asyncio.to_thread(server.shutdown)
            server.server_close()
            worker.join()

    async def test_gateway_credentials_query_and_non_http_scheme_are_rejected(self):
        for url in ("https://user:secret@gateway/v1", "https://gateway/v1?key=secret", "ftp://gateway/v1"):
            with self.subTest(url=url), self.assertRaises(ValueError):
                llm_app(url)
