"""Use the upstream server and tools; observe actual inbound tool dispatches."""
from collections import Counter
from starlette.responses import JSONResponse
from noa_trip_planner.upstream_mcp_server import mcp, main

tool_dispatches = Counter()


async def observe_dispatch(context, call_next):
    if context.method == "tools/call":
        tool_dispatches[context.params.get("name", "unknown")] += 1
    return await call_next(context)


mcp.middleware.append(observe_dispatch)


@mcp.custom_route("/stats", methods=["GET"])
async def stats(request):
    return JSONResponse({"tool_dispatches": dict(tool_dispatches)})
