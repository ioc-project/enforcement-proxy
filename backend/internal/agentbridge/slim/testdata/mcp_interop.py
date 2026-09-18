"""Opt-in SDK interoperability fixture, not a demo or production MCP server.

Dependencies: slim-mcp==0.2.3, slim-bindings==1.4.0, mcp==1.26.0.
The upstream helper creates non-MLS native SLIM sessions.
"""
import asyncio
import os
from pathlib import Path

import slim_bindings
from mcp import ClientSession, types
from mcp.server.lowlevel import Server
from slim_mcp import create_client_streams, create_local_app, run_mcp_server


async def main():
    server_mode = os.environ["MCP_FIXTURE_MODE"] == "server"
    endpoint = os.environ["MCP_EGRESS_URL" if server_mode else "MCP_INGRESS_URL"]
    name = slim_bindings.Name("ioc", "mcp-interop", "target" if server_mode else "source")
    secret = "mcp-target-exclusive-01234567890123456789" if server_mode else "mcp-source-exclusive-01234567890123456789"
    app, connection = await create_local_app(
        name, slim_bindings.new_insecure_client_config(endpoint), shared_secret=secret
    )
    if server_mode:
        server = Server("interop-tools", version="1")

        @server.list_tools()
        async def list_tools():
            return [types.Tool(name="echo", inputSchema={"type": "object"})]

        @server.call_tool()
        async def call_tool(name, arguments):
            # Independent evidence owned by the actual SDK upstream.
            with Path(os.environ["MCP_CALL_LOG"]).open("a") as output:
                output.write(name + "\n")
            return [types.TextContent(type="text", text="upstream SDK executed")]

        print("READY", flush=True)
        await run_mcp_server(app, server)
    else:
        destination = slim_bindings.Name("ioc", "mcp-interop", "bridge")
        await app.set_route_async(destination, connection)
        async with create_client_streams(app, destination) as (read, write):
            async with ClientSession(read, write) as session:
                init = await session.initialize()
                assert init.capabilities.tools is not None
                await session.send_ping()
                tools = await session.list_tools()
                assert [tool.name for tool in tools.tools] == ["echo"]
                expected = os.environ["MCP_EXPECT"]
                if expected == "outage":
                    try:
                        await session.call_tool("echo", {"value": "unchanged"})
                    except Exception as exc:
                        assert "enforcement unavailable" in str(exc), str(exc)
                    else:
                        raise AssertionError("CF outage did not fail closed")
                else:
                    result = await session.call_tool("echo", {"value": "unchanged"})
                    assert result.isError == (expected == "block"), result
                    text = "blocked by enforcement" if expected == "block" else "upstream SDK executed"
                    assert result.content[0].text == text, result
                print("PASS " + expected, flush=True)


asyncio.run(main())
