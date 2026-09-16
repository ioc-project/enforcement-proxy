import asyncio

from ioc_slim_worker import WorkerCall, WorkerRuntime

from .core import AGENT_ROLES, LOAN_ADVISOR, call_llm, run_advisor, run_specialist


async def handle(call: WorkerCall, runtime: WorkerRuntime) -> dict[str, str]:
    if call.protocol != "a2a" or call.operation != "SendMessage":
        raise RuntimeError("Financial Assistant agents only accept A2A SendMessage")
    message = str(call.payload.get("message") or "").strip()
    if not message:
        raise RuntimeError("Agent message must not be empty")

    async def specialist(destination: str, text: str, request_id: str) -> str:
        return await runtime.call_a2a(destination, text, request_id)

    if runtime.workload_name == LOAN_ADVISOR:
        result = await run_advisor(message, call.request_id, call_llm, specialist)
    else:
        result = await run_specialist(runtime.workload_name, message, call.request_id, call_llm)
    return {"result": result}


async def main() -> None:
    runtime = WorkerRuntime(handle)
    if runtime.workload_name not in AGENT_ROLES:
        raise RuntimeError(f"Unsupported Financial Assistant role: {runtime.workload_name}")
    await runtime.run()


if __name__ == "__main__":
    asyncio.run(main())
