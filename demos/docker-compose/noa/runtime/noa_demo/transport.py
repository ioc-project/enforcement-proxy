"""Authenticated HTTP steering and pre-decision evidence, not policy evaluation."""
import asyncio
import hashlib
import json
import os
import math
import re
from pathlib import Path
import ssl
import time

import httpx
import httpx2
from ioa_observe.sdk.tracing import get_tracer
from opentelemetry.propagate import extract, inject

SPECIALISTS = ("schedule_agent", "itinerary_agent", "concierge_agent")
IDENTITIES = ("noa-caller", "noa-moderator", *["noa-" + n.replace("_", "-") for n in SPECIALISTS])


class EnforcementDenied(RuntimeError):
    pass


DECISION_DEADLINE_HEADER = "x-ioc-decision-deadline-ms"


class DecisionBudget:
    """One local monotonic budget with an absolute cross-process carrier."""
    def __init__(self, seconds):
        self.deadline_ms = int((time.time() + seconds) * 1000)
        self._deadline = time.monotonic() + seconds

    @classmethod
    def start(cls):
        value = os.getenv("NOA_DECISION_TIMEOUT", "2s")
        units = {"ns": 1e-9, "us": 1e-6, "µs": 1e-6, "ms": 1e-3, "s": 1, "m": 60, "h": 3600}
        parts = list(re.finditer(r"(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)", value))
        if not parts or "".join(p.group() for p in parts) != value:
            raise ValueError("Invalid NOA_DECISION_TIMEOUT duration")
        seconds = sum(float(p.group(1)) * units[p.group(2)] for p in parts)
        if not math.isfinite(seconds) or seconds <= 0:
            raise ValueError("NOA_DECISION_TIMEOUT must be positive")
        return cls(seconds)

    def remaining(self):
        remaining = min(self._deadline - time.monotonic(), self.deadline_ms / 1000 - time.time())
        if remaining <= 0:
            raise TimeoutError("NOA decision deadline expired; request not sent")
        return remaining


class Governance:
    def __init__(self, identity, *, tls=True):
        if identity not in IDENTITIES:
            raise ValueError("Unknown NOA transport identity")
        self.identity = identity
        self.tls = False
        if tls:
            root = Path(os.getenv("NOA_CREDENTIALS", "/credentials"))
            self.tls = ssl.create_default_context(cafile=str(root / "ca.crt"))
            self.tls.load_cert_chain(root / "client.crt", root / "client.key")

    def client(self, **kwargs):
        return httpx.AsyncClient(verify=self.tls, timeout=240, trust_env=False,
            follow_redirects=False, **kwargs)

    @staticmethod
    async def check_response(response):
        if response.status_code == 403:
            await response.aread()
            raise EnforcementDenied("Call blocked by enforcement")
        response.raise_for_status()

    async def publish(self, destination, body, *, method="POST", path="", parent="", budget=None):
        """End/export a proposal before forwarding; native runtime events stay untouched."""
        budget = budget or DecisionBudget.start()
        budget.remaining()
        if len(body) > 65536:
            raise ValueError("Mediated request exceeds 64 KiB")
        # Body-bearing operations must remain valid JSON. Session control has no body.
        message = body.decode() if body else json.dumps({"method": method, "path": path})
        json.loads(message)
        mas = Path(os.getenv("NOA_MAS_ID_FILE", "/demo-state/mas-id")).read_text().strip()
        if not mas:
            raise RuntimeError("Missing MAS identity")
        carrier = {}
        inject(carrier)
        if parent:
            carrier["traceparent"] = parent
        context = extract(carrier) if carrier else None
        def publish_proposal():
            # Reuse the MAS Observe lifecycle. Flush may block, so keep it off
            # the event loop and bound the wait by the original decision budget.
            with get_tracer(flush_on_exit=True) as tracer:
                with tracer.start_span("demo.activity.proposed", context=context) as span:
                    if not span.is_recording():
                        raise RuntimeError("Observe proposal tracing unavailable; request not sent")
                    sc = span.get_span_context()
                    trace_id, span_id = format(sc.trace_id, "032x"), format(sc.span_id, "016x")
                    # Only this fixture span associates session.id with its trace
                    # for Fake CE lookup; the active native session is untouched.
                    span.set_attributes({"application_id": mas, "session.id": trace_id, "demo.trace_id": trace_id,
                        "demo.mas_id": mas, "demo.source_agent_id": self.identity,
                        "demo.destination_agent_id": destination, "demo.activity.phase": "proposed",
                        "demo.activity.text": message, "demo.activity.message": message,
                        "demo.activity.sha256": hashlib.sha256(body).hexdigest()})
            return trace_id, span_id

        trace_id, span_id = await asyncio.wait_for(asyncio.to_thread(publish_proposal), budget.remaining())
        # A collector ACK is not proof that Fake CE can resolve the activity yet.
        async with httpx.AsyncClient(timeout=budget.remaining(), trust_env=False) as client:
            while True:
                response = await asyncio.wait_for(client.get(os.environ["OXP_API_URL"].rstrip("/") + "/api/v1/spans/" + span_id,
                    timeout=budget.remaining()), budget.remaining())
                budget.remaining()
                if response.status_code == 200:
                    break
                if response.status_code != 404:
                    raise RuntimeError("OXP activity lookup failed; request not sent")
                await asyncio.sleep(min(0.05, budget.remaining()))
        return f"00-{trace_id}-{span_id}-01"

    async def prepare_llm(self, request):
        agent = self.identity.removeprefix("noa-").replace("-", "_")
        if request.url.host != "envoy" or request.url.path != f"/llm/{agent}/v1/chat/completions":
            raise ValueError("Unsupported LLM destination; no direct-provider fallback")
        body = await request.aread()
        budget = DecisionBudget.start()
        request.headers["traceparent"] = await self.publish("noa-llm", body, path=request.url.path, budget=budget)
        budget.remaining()
        request.headers[DECISION_DEADLINE_HEADER] = str(budget.deadline_ms)

    async def prepare_a2a(self, request):
        paths = {f"/a2a/{name}/{operation}" for name in SPECIALISTS
                 for operation in ("message:send", "message:stream")}
        if self.identity != "noa-moderator" or request.url.host != "envoy" or request.url.path not in paths:
            raise ValueError("Unsupported A2A destination")
        name = request.url.path.split("/")[2]
        budget = DecisionBudget.start()
        request.headers["traceparent"] = await self.publish("noa-" + name.replace("_", "-"),
            await request.aread(), path=request.url.path, budget=budget)
        budget.remaining()
        request.headers[DECISION_DEADLINE_HEADER] = str(budget.deadline_ms)

    async def prepare_mcp(self, request):
        agent = self.identity.removeprefix("noa-").replace("-", "_")
        if agent not in SPECIALISTS or request.url.host != "envoy" or request.url.path != f"/mcp/{agent}":
            raise ValueError("MCP route does not match workload identity")
        body = await request.aread()
        payload = json.loads(body) if body else {}
        if not isinstance(payload, dict):
            raise ValueError("MCP batch payloads are not supported")
        kind = "call" if payload.get("method") == "tools/call" else "control"
        request.url = request.url.copy_with(path=f"/mcp-{kind}/{agent}")
        budget = DecisionBudget.start()
        request.headers["traceparent"] = await self.publish("noa-mcp", body,
            method=request.method, path=request.url.path, budget=budget)
        budget.remaining()
        request.headers[DECISION_DEADLINE_HEADER] = str(budget.deadline_ms)

    def mcp_client_factory(self, **kwargs):
        # FastMCP uses httpx2; preserve its session-id hook but never redirects.
        hooks = kwargs.pop("event_hooks", {})
        kwargs.pop("follow_redirects", None)
        kwargs.pop("timeout", None)
        hooks["request"] = [*hooks.get("request", []), self.prepare_mcp]
        hooks["response"] = [*hooks.get("response", []), self.check_response]
        return httpx2.AsyncClient(verify=self.tls, trust_env=False, follow_redirects=False,
            timeout=240, event_hooks=hooks, **kwargs)
