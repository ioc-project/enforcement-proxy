# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""A fake CFN management plane for the tests that run run-noa-docker.sh.

The launcher binds the workspace and creates the MAS from the host (qualification/docker-compose/noa/bootstrap/bootstrap.py) against
DEMO_MGMT_URL, which is http://localhost:9000, the real management plane of a running CF stack, unless a test says
otherwise. Every test that runs run-noa-docker.sh must therefore point DEMO_MGMT_URL at one of these."""
import json
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

CE_ADDRESS = "ioc-scale-cf-demo-ce:18001"


class ManagementPlane:
    """One workspace, the online CFNs, the given MAS list and the demo CE registered.

    The PUTs it received are in .puts and the POSTs in .posts, as (path, body)."""

    def __init__(self, systems, workspace_cfn="cfn", nodes=None):
        self.puts, self.posts = [], []
        nodes = nodes or [{"id": "cfn", "name": "fixture-cfn", "status": "online"}]
        puts, posts = self.puts, self.posts

        class Handler(BaseHTTPRequestHandler):
            def reply(self, body, status=200):
                data = json.dumps(body).encode()
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def do_GET(self):
                if self.path == "/api/workspaces":
                    self.reply({"workspaces": [{"id": "ws", "name": "Default Workspace", "cfn_id": workspace_cfn}]})
                elif self.path == "/api/cognition-fabric-nodes":
                    self.reply({"nodes": nodes})
                elif self.path == "/api/cognition-engines":
                    self.reply({"cognition_engines": [{"id": "ce", "ce_type": "CASA", "enforcing_url": CE_ADDRESS}]})
                elif self.path == "/api/workspaces/ws/multi-agentic-systems":
                    self.reply({"systems": systems})
                else:
                    self.send_error(404)

            def do_PUT(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                puts.append((self.path, body))
                self.reply({"id": "ws", **body})

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                posts.append((self.path, body))
                self.reply({"id": "created-mas"}, 201)

            def log_message(self, format, *args):
                pass

        self.server = HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()
        self.url = f"http://127.0.0.1:{self.server.server_port}"

    def close(self):
        self.server.shutdown()
        self.server.server_close()
