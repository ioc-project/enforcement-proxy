# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""HTTP and trusted-host IPC transports. Authorization belongs to the proxy/host."""
import asyncio
import json
import time

import httpx
from fastmcp import Client
from fastmcp.client.transports import StdioTransport, StreamableHttpTransport
from opentelemetry.context import get_value


class Blocked(RuntimeError):
    pass


async def send_ipc(config, body, headers, event_id):
    """Existing ioc-shadi-host length-prefixed sender contract, with no local policy."""
    reference = headers.get("traceparent", "").split("-")
    if len(reference) != 4:
        raise RuntimeError("Observe activity unavailable")
    request = {"destination": config.worker_peer, "body": json.dumps(body),
               "activity": {"trace_id": reference[1], "span_id": reference[2]},
               "event_id": event_id, "session_id": get_value("session.id"),
               "decision_deadline_ms": int((time.time() + 2) * 1000)}
    frame = json.dumps(request).encode()
    if len(frame) > 128 * 1024:
        raise ValueError("SHADi IPC frame too large")
    async with asyncio.timeout(180):
        reader, writer = await asyncio.open_unix_connection(config.send_socket)
        try:
            writer.write(len(frame).to_bytes(4, "big") + frame)
            await writer.drain()
            size = int.from_bytes(await reader.readexactly(4), "big")
            if not 0 < size <= 1024 * 1024:
                raise RuntimeError("Invalid SHADi reply frame")
            reply = json.loads(await reader.readexactly(size))
            if reply.get("error") == "blocked":
                raise Blocked("Blocked by SHADi sender enforcement")
            if reply.get("error") or not isinstance(reply.get("response"), str):
                raise RuntimeError("SHADi transport unavailable")
            if reply["response"].startswith("agent error:"):
                raise RuntimeError("Remote worker failed")
            return reply["response"]
        finally:
            writer.close()
            await writer.wait_closed()


async def send_worker(config, body, headers, event_id):
    if config.shadi:
        return await send_ipc(config, body, headers, event_id)
    async with httpx.AsyncClient(verify=config.tls_context(), trust_env=False, timeout=180) as client:
        response = await client.post(config.worker_url.rstrip("/") + "/message:send", json=body, headers=headers)
        if response.status_code == 403:
            raise Blocked("Blocked by sender enforcement")
        response.raise_for_status()
        return response.json()["response"]


async def call_text_tool(config, text):
    if config.shadi:
        transport = StdioTransport(command="python", args=["-m", "example_mas.mcp_stdio"],
                                   env={"EXAMPLE_MCP_SOCKET": config.mcp_socket})
        client = Client(transport, mode="legacy", timeout=180)
    else:
        transport = StreamableHttpTransport(config.mcp_url, verify=config.tls_context())
        client = Client(transport, timeout=180)
    async with client:
        result = await client.call_tool("normalize_text", {"text": text})
        return "\n".join(item.text for item in result.content if getattr(item, "type", "") == "text")
