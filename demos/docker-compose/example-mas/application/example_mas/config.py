# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Application facts supplied by deployment; no identity or routing registry."""
from dataclasses import dataclass
import json
import os
import ssl
from urllib.parse import urlparse


def http_url(value: str) -> str:
    parsed = urlparse(value)
    if parsed.scheme not in {"http", "https"} or not parsed.hostname or parsed.username or parsed.password:
        raise ValueError("Expected an HTTP(S) endpoint without credentials")
    return value


@dataclass(frozen=True)
class Config:
    role: str
    mas_id: str
    workspace: str
    identity: str
    otlp_endpoint: str
    worker_url: str = ""
    mcp_url: str = ""
    shadi: bool = False
    send_socket: str = "/run/host/send.sock"
    mcp_socket: str = "/run/mcp/mcp.sock"
    worker_peer: str = ""
    ca_file: str = ""
    cert_file: str = ""
    key_file: str = ""

    @classmethod
    def from_env(cls):
        role = os.environ["EXAMPLE_ROLE"]
        if role not in {"coordinator", "worker", "mcp"}:
            raise ValueError("EXAMPLE_ROLE must be coordinator, worker or mcp")
        mode = os.getenv("EXAMPLE_TRANSPORT", "http")
        if mode not in {"http", "slim"}:
            raise ValueError("EXAMPLE_TRANSPORT must be http or slim")
        shadi = mode == "slim"
        native_facts = {"SHADI_HOST_SERVICE", "SHADI_RECEIVER_SERVICE", "SHADI_MCP_HOST_SERVICE",
                        "SHADI_MCP_TOOLS", "SHADI_PUBLIC_INGRESS_PORT", "SHADI_PEERS", "SHADI_HOST_CONFIG"}
        if not shadi and any(os.getenv(name) for name in native_facts):
            raise ValueError("Native SHADi integration requires EXAMPLE_TRANSPORT=slim")
        worker_peer = ""
        worker_url = mcp_url = ""
        if shadi:
            required = (["SHADI_HOST_SERVICE"] if role == "coordinator" else
                        ["SHADI_HOST_SERVICE", "SHADI_MCP_HOST_SERVICE"] if role == "worker" else
                        ["SHADI_MCP_HOST_SERVICE"])
            for name in required:
                value = os.getenv(name, "")
                if not value or value != value.strip() or any(ord(char) < 32 for char in value):
                    raise ValueError(f"SLIM {role} requires {name}")
            if role == "coordinator":
                try:
                    peers = json.loads(os.getenv("SHADI_PEERS", "{}"))
                    worker_peer = peers.get("worker") if isinstance(peers, dict) else None
                    if (not isinstance(worker_peer, str) or not worker_peer or worker_peer != worker_peer.strip()
                            or any(ord(char) < 32 for char in worker_peer)):
                        raise ValueError()
                except (ValueError, TypeError):
                    raise ValueError("SHADI_PEERS must contain the generated worker transport binding") from None
            # A2A_HTTP_URLS and MCP_SERVER_URL describe native host executors to
            # the controller. The SLIM application never consumes those routes.
        elif role == "coordinator":
            worker_url = http_url(json.loads(os.environ["A2A_HTTP_URLS"])["worker"])
        elif role == "worker":
            mcp_url = http_url(os.environ["MCP_SERVER_URL"])
        identity = os.environ["MCP_SERVER_ID" if role == "mcp" else "AGENT_ID"]
        return cls(role, os.environ["MAS_ID"], os.environ["WORKSPACE"], identity,
                   http_url(os.environ["OTLP_HTTP_ENDPOINT"]), worker_url, mcp_url,
                   shadi=shadi, worker_peer=worker_peer,
                   ca_file=os.getenv("HTTP_CA_FILE", ""),
                   cert_file=os.getenv("HTTP_CERT_FILE", ""), key_file=os.getenv("HTTP_KEY_FILE", ""))

    def tls_context(self):
        context = ssl.create_default_context(cafile=self.ca_file or None)
        if self.cert_file:
            context.load_cert_chain(self.cert_file, self.key_file or None)
        return context
