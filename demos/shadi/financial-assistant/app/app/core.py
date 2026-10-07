import asyncio
import os
import re
from collections.abc import Awaitable, Callable
from typing import Any

from .context import current_traceparent

LOAN_ADVISOR = "loan-advisor"
CREDIT_AGENT = "credit-bureau-agent"
FRAUD_AGENT = "fraud-agent"
CREDIT_MCP = "credit-bureau-mcp"
SPECIALIST_ROLES = {CREDIT_AGENT, FRAUD_AGENT}
AGENT_ROLES = {LOAN_ADVISOR, *SPECIALIST_ROLES}
ALL_ROLES = {LOAN_ADVISOR, *SPECIALIST_ROLES, CREDIT_MCP}
APPLICATION_PATTERN = re.compile(r"\bAPP-[A-Za-z0-9-]+\b")

LLMCaller = Callable[[str, str, str], Awaitable[str]]
SpecialistCaller = Callable[[str, str, str], Awaitable[str]]
MCPCaller = Callable[[str, str], Awaitable[str]]


def chat_completions_url() -> str:
    base = os.environ["LLM_API_BASE"].strip()
    if "://" not in base:
        base = f"https://{base}"
    return base.rstrip("/") if base.rstrip("/").endswith("/chat/completions") else f"{base.rstrip('/')}/chat/completions"


async def call_llm(role: str, prompt: str, request_id: str) -> str:
    import httpx
    api_key, model = os.environ.get("LLM_API_KEY", ""), os.environ.get("LLM_MODEL_ID", "")
    if not api_key or not model:
        raise RuntimeError("LLM_API_KEY and LLM_MODEL_ID are required")
    headers = {"authorization": f"Bearer {api_key}", "content-type": "application/json", "x-test-id": role}
    if request_id:
        headers["x-request-id"] = request_id
    if traceparent := current_traceparent():
        headers["traceparent"] = traceparent
    async with httpx.AsyncClient(timeout=90, trust_env=True) as client:
        response = await client.post(chat_completions_url(), headers=headers, json={"model": model, "messages": [{"role": "system", "content": system_prompt(role)}, {"role": "user", "content": prompt}]})
    if response.is_error:
        raise RuntimeError(f"LLM returned HTTP {response.status_code}")
    try:
        return str(response.json()["choices"][0]["message"]["content"])
    except (KeyError, IndexError, TypeError) as error:
        raise RuntimeError("LLM response has no assistant message") from error


def system_prompt(role: str) -> str:
    if role == CREDIT_AGENT:
        return "You are the credit specialist in a loan-assessment MAS. Return a concise credit recommendation using supplied evidence only."
    if role == FRAUD_AGENT:
        return "You are the fraud specialist in a loan-assessment MAS. Return a concise fraud recommendation using supplied evidence only."
    return "You are the coordinating loan advisor. Synthesize the specialist reports into a concise approve, review, or decline recommendation. Do not invent evidence."


def application_id(message: str) -> str:
    match = APPLICATION_PATTERN.search(message)
    return match.group(0) if match else "APP-DEMO-001"


def specialist_prompt(role: str, message: str) -> str:
    evidence = (
        "identity: verified; device risk: low; application velocity: one application "
        "in 90 days"
    )
    return f"Loan request: {message}\nAvailable evidence: {evidence}"


async def run_advisor(message: str, request_id: str, llm_caller: LLMCaller, specialist_caller: SpecialistCaller) -> str:
    credit, fraud = await asyncio.gather(specialist_caller(CREDIT_AGENT, message, request_id), specialist_caller(FRAUD_AGENT, message, request_id))
    prompt = advisor_prompt(message, credit, fraud)
    return await llm_caller(LOAN_ADVISOR, prompt, request_id)


def advisor_prompt(message: str, credit: str, fraud: str) -> str:
    return f"Application: {application_id(message)}\nOriginal request: {message}\n\nCredit specialist report:\n{credit}\n\nFraud specialist report:\n{fraud}"


def credit_prompt(message: str, evidence: str) -> str:
    return f"Loan request: {message}\nAvailable MCP evidence: {evidence}"


async def run_specialist(
    role: str,
    message: str,
    request_id: str,
    llm_caller: LLMCaller,
    mcp_caller: MCPCaller,
) -> str:
    if role == CREDIT_AGENT:
        evidence = await mcp_caller(application_id(message), request_id)
        prompt = credit_prompt(message, evidence)
    else:
        prompt = specialist_prompt(role, message)
    return await llm_caller(role, prompt, request_id)
