"""Ungoverned demo MCP, using the existing credit dataset and tool."""
from mcp.server.fastmcp import FastMCP
from app.credit_mcp import summarize_credit_file

server = FastMCP("Credit Bureau")
server.tool()(summarize_credit_file)

if __name__ == "__main__":
    server.run(transport="stdio")
