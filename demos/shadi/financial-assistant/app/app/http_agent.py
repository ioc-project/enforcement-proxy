"""Official A2A HTTP runtime and shared Chat ingress, without an enforcement SDK."""
import asyncio
import json
import os
import re
import ssl
import uuid

import httpx
import uvicorn
from fastapi import FastAPI
from a2a.client.transports.jsonrpc import JsonRpcTransport
from a2a.server.agent_execution.agent_executor import AgentExecutor
from a2a.server.request_handlers import DefaultRequestHandler
from a2a.server.routes import add_a2a_routes_to_fastapi, create_agent_card_routes, create_jsonrpc_routes
from a2a.server.tasks import InMemoryTaskStore, TaskUpdater
from a2a.types import AgentCapabilities, AgentCard, AgentInterface, Message, Part, Role, SendMessageConfiguration, SendMessageRequest, Task, TaskState, TaskStatus

from . import context as correlation
from .core import LOAN_ADVISOR, call_llm, run_advisor, run_specialist
from .mcp_client import credit_evidence
from .activity import publish_http

ROLE = os.environ.get("AGENT_ROLE", LOAN_ADVISOR)
ADAPTER = os.environ.get("ADAPTER", "envoy")
EXECUTIONS = {}
TRACE = re.compile(r"^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$")


def traceparent(raw):
    match = TRACE.fullmatch(raw)
    if match and int(match[1], 16) and int(match[2], 16):
        return raw
    return f"00-{uuid.uuid4().hex}-{uuid.uuid4().hex[:16]}-01"


def card(name, url):
    return AgentCard(name=name, description="Financial Assistant", version="1.0.0",
                     capabilities=AgentCapabilities(), default_input_modes=["text/plain"],
                     default_output_modes=["text/plain"], supported_interfaces=[
                         AgentInterface(protocol_binding="JSONRPC", protocol_version="1.0", url=url)])


async def send_http(destination, text, request_id):
    routes = {"loan-advisor": "loan", "credit-bureau-agent": "credit", "fraud-agent": "fraud"}
    url = f"https://envoy:8443/{routes[destination]}"
    tls = ssl.create_default_context(cafile="/credentials/ca.crt")
    tls.load_cert_chain("/credentials/client.crt", "/credentials/client.key")
    message = Message(message_id=str(uuid.uuid4()), role=Role.ROLE_USER, parts=[Part(text=text)])
    activity = await publish_http(ROLE, destination, message, text, traceparent(correlation.current_traceparent()))
    headers = {"A2A-Version": "1.0", "traceparent": activity, "x-request-id": request_id}
    async with httpx.AsyncClient(verify=tls, timeout=240, trust_env=False, follow_redirects=False, headers=headers) as http:
        transport = JsonRpcTransport(http, card(destination, url), url)
        response = await transport.send_message(SendMessageRequest(
            message=message,
            configuration=SendMessageConfiguration(return_immediately=False)))
    if response.HasField("task"):
        task = response.task
        if task.status.state != TaskState.TASK_STATE_COMPLETED:
            raise RuntimeError("Specialist unavailable or blocked; no evidence returned")
        return "\n".join(part.text for artifact in task.artifacts for part in artifact.parts if part.text)
    return "\n".join(part.text for part in response.message.parts if part.text)


async def send_shadi(text, parent):
    process = await asyncio.create_subprocess_exec("hooks-host", "financial-send", text, parent,
                                                  stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
    try:
        stdout, stderr = await asyncio.wait_for(process.communicate(), 240)
    except BaseException:
        process.kill()
        await process.wait()
        raise
    if process.returncode:
        raise RuntimeError("Loan Advisor unavailable or blocked by authorization")
    for line in reversed(stdout.decode().splitlines()):
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if event.get("event") == "request.completed":
            return event["response"]
    raise RuntimeError("SHADi sender returned no response")


class Executor(AgentExecutor):
    async def cancel(self, context, event_queue):
        await TaskUpdater(event_queue, context.task_id, context.context_id).cancel()

    async def execute(self, context, event_queue):
        headers = context.call_context.state.get("headers", {})
        parent = traceparent(headers.get("traceparent", ""))
        trace = parent.split("-")[1]
        request_id = headers.get("x-request-id") or str(uuid.uuid4())
        trace_token = correlation.traceparent.set(parent)
        request_token = correlation.request_id.set(request_id)
        updater = TaskUpdater(event_queue, context.task_id, context.context_id)
        try:
            await event_queue.enqueue_event(Task(id=context.task_id, context_id=context.context_id,
                status=TaskStatus(state=TaskState.TASK_STATE_SUBMITTED), metadata={"trace_id": trace}))
            await updater.start_work()
            message = context.get_user_input()
            if not message.strip() or len(message) > 24000:
                raise ValueError("message must contain 1 to 24000 characters")
            if ROLE == "chat-client":
                result = await send_shadi(message, parent) if ADAPTER == "shadi" else await send_http(LOAN_ADVISOR, message, request_id)
            else:
                EXECUTIONS[trace] = EXECUTIONS.get(trace, 0) + 1
                print(json.dumps({"event": "agent.executing", "agent": ROLE, "trace_id": trace}), flush=True)
                if ROLE == LOAN_ADVISOR:
                    result = await run_advisor(message, request_id, call_llm, send_http)
                else:
                    result = await run_specialist(ROLE, message, request_id, call_llm, credit_evidence)
            await updater.add_artifact(parts=[Part(text=result)], name="response", last_chunk=True)
            await updater.complete()
        except Exception as error:
            await updater.failed(message=updater.new_agent_message(parts=[Part(text=str(error))]))
        finally:
            correlation.traceparent.reset(trace_token)
            correlation.request_id.reset(request_token)


def app():
    application = FastAPI()
    rpc_url = "/agent/" if ROLE == "chat-client" else "/"
    agent_card = card("Loan Advisor" if ROLE == "chat-client" else ROLE, rpc_url)
    handler = DefaultRequestHandler(agent_executor=Executor(), task_store=InMemoryTaskStore(), agent_card=agent_card)
    add_a2a_routes_to_fastapi(application,
        jsonrpc_routes=create_jsonrpc_routes(handler, rpc_url=rpc_url),
        agent_card_routes=create_agent_card_routes(agent_card, card_url=("/agent" if ROLE == "chat-client" else "") + "/.well-known/agent-card.json"))

    @application.get("/healthz")
    def health():
        return {"ready": True}

    @application.get("/demo/executions")
    def executions():
        return EXECUTIONS

    return application


if __name__ == "__main__":
    uvicorn.run(app(), host="0.0.0.0", port=8080 if ROLE == "chat-client" else 8082)
