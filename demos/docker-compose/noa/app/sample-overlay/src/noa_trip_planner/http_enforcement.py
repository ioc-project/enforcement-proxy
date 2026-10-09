"""Agent-scoped clients: hold the original request until OXP has its activity."""
import json
import os
import ssl

import httpx
from langchain_openai import ChatOpenAI

from noa_trip_planner.enforcement import ContextUnavailable, ProposalPublisher
from noa_trip_planner.call_events import telemetry


AGENTS = ("moderator", "schedule_agent", "itinerary_agent", "concierge_agent")
_publishers = []
_llms = {}
_llm_clients = []


class RequestGate:
    def __init__(self, agent, protocol, publisher):
        if agent not in AGENTS or protocol not in ("llm", "mcp"):
            raise ValueError("Unknown protected agent or protocol")
        self.agent, self.protocol, self.publisher = agent, protocol, publisher

    async def before_request(self, request):
        body = await request.aread()
        for header in ("authorization", "x-api-key", "api-key", "cookie"):
            request.headers.pop(header, None)
        if self.protocol == "mcp" and request.method in ("GET", "DELETE"):
            # Optional SSE session channel is disabled at Envoy (405); DELETE is
            # locally acknowledged (202). Neither reaches a tool execution.
            path = f"/mcp-session/{self.agent}"
        else:
            if request.method != "POST" or not body or len(body) > 65536:
                raise ContextUnavailable("Unsupported protected request")
            try:
                payload = json.loads(body)
            except (ValueError, UnicodeDecodeError) as error:
                raise ContextUnavailable("Protected request must be JSON") from error
            if not isinstance(payload, dict):
                raise ContextUnavailable("Protected request must be a JSON object")
            if self.protocol == "llm":
                if not request.url.path.endswith("/chat/completions"):
                    raise ContextUnavailable("Unsupported LLM operation")
                path = f"/llm/{self.agent}/v1/chat/completions"
            else:
                kind = "mcp-call" if payload.get("method") == "tools/call" else "mcp-control"
                path = f"/{kind}/{self.agent}"
            activity = await self.publisher.publish_http(body, self.protocol)
            request.headers["traceparent"] = f'00-{activity["trace_id"]}-{activity["span_id"]}-01'
        request.url = type(request.url)("https://envoy:8443" + path)
        request.headers["host"] = "envoy:8443"


def _gate(agent, protocol):
    destination = "noa-mcp" if protocol == "mcp" else "noa-llm"
    publisher = ProposalPublisher(os.environ["OXP_API_URL"],
        os.environ["OXP_OTLP_URL"], os.environ["MAS_ID"],
        "noa-" + agent.replace("_", "-"), destination)
    _publishers.append(publisher)
    return RequestGate(agent, protocol, publisher)


def _tls(agent):
    directory = os.environ.get("ENVOY_CREDENTIALS", "/credentials") + "/noa-" + agent.replace("_", "-")
    context = ssl.create_default_context(cafile=directory + "/ca.crt")
    context.load_cert_chain(directory + "/client.crt", directory + "/client.key")
    return context


def make_llm(agent):
    if agent in _llms:
        return _llms[agent]
    governed = os.getenv("A2A_ENFORCE_ALL", "").lower() == "true"
    gate = _gate(agent, "llm") if governed else None
    transport = httpx.AsyncHTTPTransport(verify=_tls(agent) if governed else True, trust_env=False)
    current = telemetry()
    if current:
        transport = current.wrap_transport(httpx, transport, "noa-" + agent.replace("_", "-"), "noa-llm", "LLM", gate)
    elif gate:
        raise ContextUnavailable("Governed HTTP clients require telemetry configuration")
    client = httpx.AsyncClient(transport=transport, trust_env=False, follow_redirects=False, timeout=120)
    _llm_clients.append(client)
    llm = ChatOpenAI(model=os.getenv("NOA_LLM_MODEL", "azure/gpt-4o"), temperature=0,
        base_url=f"https://envoy:8443/llm/{agent}/v1" if governed else os.getenv("AI_GATEWAY_BASE_URL"),
        api_key="envoy-workload-identity" if governed else os.getenv("AI_GATEWAY_API_KEY"),
        http_async_client=client, max_retries=0)
    _llms[agent] = llm
    return llm


def mcp_client(agent, target=None):
    # FastMCP's installed SDK uses httpx2, distinct from OpenAI's httpx.
    import httpx2
    from fastmcp import Client
    from fastmcp.client.transports import StreamableHttpTransport
    governed = os.getenv("A2A_ENFORCE_ALL", "").lower() == "true"
    gate = _gate(agent, "mcp") if governed else None
    def factory(**kwargs):
        transport = httpx2.AsyncHTTPTransport(verify=_tls(agent) if governed else True, trust_env=False)
        current = telemetry()
        if current:
            transport = current.wrap_transport(httpx2, transport, "noa-" + agent.replace("_", "-"), "noa-mcp", "MCP", gate)
        elif gate:
            raise ContextUnavailable("Governed HTTP clients require telemetry configuration")
        kwargs.update(transport=transport, trust_env=False, follow_redirects=False)
        return httpx2.AsyncClient(**kwargs)
    url = f"https://envoy:8443/mcp-control/{agent}" if governed else target or os.environ["MCP_SERVER_URL"]
    return Client(StreamableHttpTransport(url, httpx_client_factory=factory))


async def close_clients():
    for client in _llm_clients:
        await client.aclose()
    for publisher in _publishers:
        await publisher.close()
    _llm_clients.clear()
    _publishers.clear()
    _llms.clear()
