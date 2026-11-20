# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Publish the Example MAS request endpoint to the local Compose host."""

import http.client
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Ingress(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path != "/ask":
            self.send_error(404)
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            self.send_error(400)
            return
        if not 0 < length <= 65536:
            self.send_error(413)
            return
        headers = {
            name: self.headers[name]
            for name in ("Content-Type", "traceparent")
            if name in self.headers
        }
        upstream = http.client.HTTPConnection("coordinator", 8000, timeout=150)
        try:
            upstream.request("POST", "/ask", self.rfile.read(length), headers)
            response = upstream.getresponse()
            status = response.status
            content_type = response.getheader("Content-Type", "application/json")
            body = response.read()
        except (OSError, http.client.HTTPException):
            status = 502
            content_type = "application/json"
            body = json.dumps({"error": "Example coordinator unavailable"}).encode()
        finally:
            upstream.close()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", 8080), Ingress).serve_forever()
