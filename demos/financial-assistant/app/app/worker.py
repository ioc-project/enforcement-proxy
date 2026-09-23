import asyncio
import logging

from ioc_slim_worker import WorkerCall, WorkerRuntime, current_traceparent

from .core import ALL_ROLES, CREDIT_MCP, LOAN_ADVISOR, call_llm, run_advisor, run_specialist
from .credit_mcp import call_tool
from .flow import log_flow


async def handle(call: WorkerCall, runtime: WorkerRuntime) -> dict[str, str]:
    log_flow(
        "financial-worker",
        "received",
        traceparent=call.traceparent,
        request_id=call.request_id,
        workload=runtime.workload_name,
        protocol=call.protocol,
        operation=call.operation,
    )
    if runtime.workload_name == CREDIT_MCP:
        if call.protocol != "mcp" or call.operation != "tools/call":
            raise RuntimeError("Credit MCP only accepts tools/call")
        tool = str(call.payload.get("tool") or "")
        log_flow(
            "financial-worker",
            "mcp_call",
            traceparent=call.traceparent,
            request_id=call.request_id,
            workload=runtime.workload_name,
            tool=tool,
        )
        result = call_tool(tool, call.payload.get("arguments") or {})
        log_flow(
            "financial-worker",
            "executed",
            traceparent=call.traceparent,
            request_id=call.request_id,
            workload=runtime.workload_name,
            protocol="mcp",
            outcome="ALLOW",
        )
        return {"result": result}

    if call.protocol != "a2a" or call.operation != "SendMessage":
        raise RuntimeError("Financial Assistant agents only accept A2A SendMessage")
    message = str(call.payload.get("message") or "").strip()
    if not message:
        raise RuntimeError("Agent message must not be empty")

    async def specialist(destination: str, text: str, request_id: str) -> str:
        log_flow(
            "financial-worker",
            "send",
            traceparent=current_traceparent(),
            request_id=request_id,
            workload=runtime.workload_name,
            protocol="a2a",
            destination=destination,
        )
        result = await runtime.call_a2a(destination, text, request_id)
        log_flow(
            "financial-worker",
            "response",
            traceparent=current_traceparent(),
            request_id=request_id,
            workload=runtime.workload_name,
            protocol="a2a",
            outcome="ALLOW",
        )
        return result

    async def mcp(application_id: str, request_id: str) -> str:
        log_flow(
            "financial-worker",
            "send",
            traceparent=current_traceparent(),
            request_id=request_id,
            workload=runtime.workload_name,
            protocol="mcp",
            destination=CREDIT_MCP,
            tool="summarize_credit_file",
        )
        result = await runtime.call_mcp(
            CREDIT_MCP,
            "summarize_credit_file",
            {"application_id": application_id},
            request_id,
        )
        log_flow(
            "financial-worker",
            "response",
            traceparent=current_traceparent(),
            request_id=request_id,
            workload=runtime.workload_name,
            protocol="mcp",
            outcome="ALLOW",
        )
        return result

    if runtime.workload_name == LOAN_ADVISOR:
        result = await run_advisor(message, call.request_id, call_llm, specialist)
    else:
        result = await run_specialist(runtime.workload_name, message, call.request_id, call_llm, mcp)
    log_flow(
        "financial-worker",
        "executed",
        traceparent=call.traceparent,
        request_id=call.request_id,
        workload=runtime.workload_name,
        protocol=call.protocol,
        outcome="ALLOW",
    )
    return {"result": result}


async def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    runtime = WorkerRuntime(handle)
    if runtime.workload_name not in ALL_ROLES:
        raise RuntimeError(f"Unsupported Financial Assistant role: {runtime.workload_name}")
    await runtime.run()


if __name__ == "__main__":
    asyncio.run(main())
