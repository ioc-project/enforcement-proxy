"""Existing Credit Bureau fixture exposed using the official MCP server."""
from mcp.server.fastmcp import FastMCP
from .credit_mcp import summarize_credit_file

server = FastMCP("Credit Bureau MCP", host="0.0.0.0", port=8000, stateless_http=True)
server.tool()(summarize_credit_file)

if __name__ == "__main__":
    server.run(transport="streamable-http")
