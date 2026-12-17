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
    ca_file: str = ""
    cert_file: str = ""
    key_file: str = ""

    @classmethod
    def from_env(cls):
        role = os.environ["EXAMPLE_ROLE"]
        if role not in {"coordinator", "worker", "mcp"}:
            raise ValueError("EXAMPLE_ROLE must be coordinator, worker or mcp")
        mode = os.getenv("EXAMPLE_TRANSPORT", "http")
        if mode != "http":
            raise ValueError("EXAMPLE_TRANSPORT must be http; retired transports are unsupported")
        if any(value for name, value in os.environ.items()
               if name.startswith(("SHADI_", "IOC_SHADI_"))):
            raise ValueError("Retired SHADi integration is unsupported")
        worker_url = mcp_url = ""
        if role == "coordinator":
            worker_url = http_url(json.loads(os.environ["A2A_HTTP_URLS"])["worker"])
        elif role == "worker":
            mcp_url = http_url(os.environ["MCP_SERVER_URL"])
        identity = os.environ["MCP_SERVER_ID" if role == "mcp" else "AGENT_ID"]
        return cls(role, os.environ["MAS_ID"], os.environ["WORKSPACE"], identity,
                   http_url(os.environ["OTLP_HTTP_ENDPOINT"]), worker_url, mcp_url,
                   ca_file=os.getenv("HTTP_CA_FILE", ""),
                   cert_file=os.getenv("HTTP_CERT_FILE", ""), key_file=os.getenv("HTTP_KEY_FILE", ""))

    def tls_context(self):
        context = ssl.create_default_context(cafile=self.ca_file or None)
        if self.cert_file:
            context.load_cert_chain(self.cert_file, self.key_file or None)
        return context
