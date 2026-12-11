# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""HTTP transports. Authorization belongs to the enforcement adapter."""

import httpx
from fastmcp import Client
from fastmcp.client.transports import StreamableHttpTransport


class Blocked(RuntimeError):
    pass


async def send_worker(config, body, headers, event_id):
    async with httpx.AsyncClient(verify=config.tls_context(), trust_env=False, timeout=180) as client:
        response = await client.post(config.worker_url.rstrip("/") + "/message:send", json=body, headers=headers)
        if response.status_code == 403:
            raise Blocked("Blocked by sender enforcement")
        response.raise_for_status()
        return response.json()["response"]


async def call_text_tool(config, text):
    transport = StreamableHttpTransport(config.mcp_url, verify=config.tls_context())
    client = Client(transport, timeout=180)
    async with client:
        result = await client.call_tool("normalize_text", {"text": text})
        return "\n".join(item.text for item in result.content if getattr(item, "type", "") == "text")
