"""Ordinary MCP client. Calls are outside A2A mediation coverage."""
import asyncio
import os
import sys

from mcp import ClientSession
from mcp.client.streamable_http import streamablehttp_client


async def credit_evidence(application_id: str, request_id: str = "") -> str:
    async with streamablehttp_client(os.environ.get("MCP_SERVER_URL", "http://credit-bureau-mcp:8000/mcp")) as (read, write, _):
        async with ClientSession(read, write) as session:
            await session.initialize()
            result = await session.call_tool("summarize_credit_file", arguments={"application_id": application_id})
            if result.isError:
                raise RuntimeError("Credit MCP call failed")
            return "\n".join(part.text for part in result.content if part.type == "text")


if __name__ == "__main__":
    print(asyncio.run(asyncio.wait_for(credit_evidence(sys.argv[1]), timeout=30)))
