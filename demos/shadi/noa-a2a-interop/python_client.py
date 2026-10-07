"""Native A2A 1.0 SLIMRPC client using the pinned NOA sample dependencies."""

import asyncio
import base64
import json
import os
from pathlib import Path
from typing import Any

import httpx
import slim_bindings
from a2a.helpers import get_stream_response_text, new_text_message
from a2a.types.a2a_pb2 import AgentCapabilities, AgentCard, AgentInterface, Role, SendMessageRequest
from slima2a.client_transport import ClientConfig, MultiAgentClientFactory, slimrpc_channel_factory
from slima2a import initialize_slim_service


TOP_LEVEL_TRACEPARENT = "00-0123456789abcdef0123456789abcdef-1111111111111111-01"
ACTIVITY_TRACEPARENT = "00-0123456789abcdef0123456789abcdef-2222222222222222-01"
EXPECTED_GO_JSON = b'{"messageId":"message-1","metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-2222222222222222-01"},"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"},"parts":[{"text":"Find Celestia schedule"}],"role":"ROLE_USER"}'
SECRET = "secretsecretsecretsecretsecretsecret"


def bridge_card() -> AgentCard:
    return AgentCard(
        name="Go bridge probe",
        description="Native A2A/SLIMRPC compatibility probe",
        version="1.0.0",
        supported_interfaces=[AgentInterface(url="acme/noa-a2a-interop/go-bridge", protocol_binding="slimrpc", protocol_version="1.0")],
        default_input_modes=["text/plain"],
        default_output_modes=["text/plain"],
        capabilities=AgentCapabilities(streaming=True),
    )


async def wait_ready(url: str) -> None:
    async with httpx.AsyncClient(timeout=1) as client:
        for _ in range(50):
            try:
                if (await client.get(url + "/healthz")).status_code == 200:
                    return
            except httpx.HTTPError:
                pass
            await asyncio.sleep(0.1)
    raise RuntimeError("Go probe did not become ready")


async def send(factory: MultiAgentClientFactory, *, text: str, streaming: bool) -> tuple[str, str]:
    client = factory.create(card=bridge_card())
    message = new_text_message(text, role=Role.ROLE_USER)
    message.message_id = "message-1" if not streaming else "message-stream-1"
    message.metadata.update({"traceparent": TOP_LEVEL_TRACEPARENT, "observe": {"traceparent": ACTIVITY_TRACEPARENT}})
    output = ""
    state = "completed"
    async for event in client.send_message(request=SendMessageRequest(message=message)):
        text_part = get_stream_response_text(event).strip()
        if text_part:
            output = text_part
        if "TASK_STATE_FAILED" in str(event):
            state = "failed"
    return output, state


async def run() -> dict[str, Any]:
    slim_endpoint = os.environ.get("SLIM_ENDPOINT", "http://slim:46357")
    capture_url = os.environ.get("CAPTURE_URL", "http://go-bridge:8080")
    await wait_ready(capture_url)
    service = await initialize_slim_service(log_level="warn")
    connection = await service.connect_async(slim_bindings.new_insecure_client_config(slim_endpoint))
    name = slim_bindings.Name("acme", "noa-a2a-interop", "python-client")
    app = service.create_app_with_secret(name, SECRET)
    await app.subscribe_async(name, connection)
    http_client = httpx.AsyncClient(timeout=10)
    try:
        unary_factory = MultiAgentClientFactory(ClientConfig(supported_protocol_bindings=["slimrpc"], streaming=False, httpx_client=http_client, slimrpc_channel_factory=slimrpc_channel_factory(app, connection)))
        stream_factory = MultiAgentClientFactory(ClientConfig(supported_protocol_bindings=["slimrpc"], streaming=True, httpx_client=http_client, slimrpc_channel_factory=slimrpc_channel_factory(app, connection)))
        unary_text, _ = await send(unary_factory, text="Find Celestia schedule", streaming=False)
        async with httpx.AsyncClient(timeout=3) as capture_client:
            captured = (await capture_client.get(capture_url + "/capture")).json()
        stream_text, _ = await send(stream_factory, text="Find Celestia schedule", streaming=True)
        _, failed_state = await send(stream_factory, text="BLOCK restricted schedule", streaming=True)
        return {
            "unary": {"text": unary_text},
            "stream": {"text": stream_text},
            "failed": {"state": failed_state},
            "sent": {"traceparent": TOP_LEVEL_TRACEPARENT, "observe_traceparent": ACTIVITY_TRACEPARENT},
            "captured": captured,
            "expected_go_json_base64": base64.b64encode(EXPECTED_GO_JSON).decode(),
        }
    finally:
        await http_client.aclose()
        service.disconnect(connection)


if __name__ == "__main__":
    result = asyncio.run(run())
    Path("/probe/result.json").write_text(json.dumps(result) + "\n")
