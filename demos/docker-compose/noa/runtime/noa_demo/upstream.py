"""Demo-owned destination witnesses; they count arrival, never make policy decisions."""
from contextlib import asynccontextmanager
import os
from urllib.parse import urlsplit

import httpx
from fastapi import FastAPI, HTTPException, Request
from starlette.background import BackgroundTask
from starlette.responses import JSONResponse, StreamingResponse
import uvicorn


class UpstreamCounter:
    def __init__(self, app, paths):
        self.app, self.paths, self.count = app, frozenset(paths), 0

    async def __call__(self, scope, receive, send):
        if scope["type"] == "http":
            if scope["method"] == "GET" and scope["path"] in ("/execution-count", "/ready"):
                payload = {"count": self.count} if scope["path"] == "/execution-count" else {"status": "ready"}
                await JSONResponse(payload)(scope, receive, send)
                return
            if scope["path"].rstrip("/") in self.paths:
                self.count += 1
        await self.app(scope, receive, send)


def llm_app(base_url, *, client=None):
    gateway = urlsplit(base_url)
    if (gateway.scheme not in ("http", "https") or not gateway.hostname or
            gateway.username is not None or gateway.query or gateway.fragment):
        raise ValueError("The witness requires a plain HTTP(S) gateway base URL")
    gateway.port  # Validate the configured port before any request is accepted.
    target = base_url.rstrip("/") + "/chat/completions"

    @asynccontextmanager
    async def lifespan(app):
        async with httpx.AsyncClient(timeout=240, trust_env=False, follow_redirects=False) as owned:
            app.state.client = client or owned
            yield

    app = FastAPI(lifespan=lifespan)
    if client is not None:
        app.state.client = client
    # Hop-by-hop headers and the private authorization deadline must not escape.
    excluded = {"host", "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
        "te", "trailer", "transfer-encoding", "upgrade", "x-ioc-decision-deadline-ms"}

    @app.post("/v1/chat/completions")
    async def forward(request: Request):
        body = await request.body()
        if len(body) > 65536:
            raise HTTPException(413, "Request exceeds the demo body limit")
        headers = {k: v for k, v in request.headers.items() if k.lower() not in excluded}
        outgoing = app.state.client.build_request("POST", target, content=body, headers=headers)
        try:
            response = await app.state.client.send(outgoing, stream=True)
        except httpx.HTTPError:
            raise HTTPException(503, "Configured LLM gateway unavailable")
        return StreamingResponse(response.aiter_raw(), status_code=response.status_code,
            headers={k: v for k, v in response.headers.items() if k.lower() not in excluded},
            background=BackgroundTask(response.aclose))

    return UpstreamCounter(app, {"/v1/chat/completions"})


def main():
    role = os.environ["NOA_UPSTREAM_ROLE"]
    if role == "mcp":
        from noa_trip_planner.observability import initialize_observe, MCP_APPLICATION_ID
        from noa_trip_planner.tooling.mcp_server import mcp
        initialize_observe(MCP_APPLICATION_ID)
        app = UpstreamCounter(mcp.streamable_http_app(host="0.0.0.0"), {"/mcp"})
        port = 8001
    elif role == "llm":
        app = llm_app(os.environ["AI_GATEWAY_BASE_URL"])
        port = 8002
    else:
        raise ValueError("Unsupported upstream witness role")
    uvicorn.run(app, host="0.0.0.0", port=port)


if __name__ == "__main__":
    main()
