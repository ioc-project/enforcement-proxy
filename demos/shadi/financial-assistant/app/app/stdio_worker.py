"""Existing financial decisions behind SHADi's generic-stdio adapter.

Workers own prompts, not credentials or transport. MCP runs locally over the
official stdio transport and remains outside sender authorization coverage.
"""
import asyncio
import json
import sys

from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

from app import core


async def mcp_evidence(application_id, _request_id):
    params = StdioServerParameters(command=sys.executable, args=["-m", "app.mcp_stdio"])
    async with stdio_client(params) as (read, write):
        async with ClientSession(read, write) as session:
            await session.initialize()
            result = await session.call_tool("summarize_credit_file", {"application_id": application_id})
            if result.isError:
                raise RuntimeError("credit MCP failed")
            return "\n".join(part.text for part in result.content if hasattr(part, "text"))


async def step(role, value):
    message = value["message"]
    if not isinstance(message, str) or len(message.encode()) > 65536:
        raise ValueError("invalid message")
    if role == core.LOAN_ADVISOR and value["stage"] == "start":
        return {"action": "specialists"}

    async def llm(agent, prompt, _request_id):
        return {"action": "llm", "system": core.system_prompt(agent), "prompt": prompt}

    async def specialist(agent, _message, _request_id):
        return value["credit" if agent == core.CREDIT_AGENT else "fraud"]

    if role == core.LOAN_ADVISOR and value["stage"] == "summarize":
        return await core.run_advisor(message, "", llm, specialist)
    if role in core.SPECIALIST_ROLES and value["stage"] == "start":
        return await core.run_specialist(role, message, "", llm, mcp_evidence)
    raise ValueError("invalid workflow stage")


def main():
    role = sys.argv[1]
    if role not in core.AGENT_ROLES:
        raise ValueError("unknown financial role")
    for line in sys.stdin:
        try:
            if len(line.encode()) > 1024 * 1024:
                raise ValueError("oversized input")
            request = json.loads(line)
            if request.get("cmd") != "execute":
                raise ValueError("unsupported command")
            result = asyncio.run(step(role, json.loads(request["prompt"])))
            print(json.dumps({"ok": True, "data": json.dumps(result)}), flush=True)
        except Exception as error:
            print(json.dumps({"ok": False, "error": type(error).__name__}), flush=True)


if __name__ == "__main__":
    main()
