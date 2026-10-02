"""Same financial prompts over SHADi generic stdio; no networking or enforcement SDK."""
import json
import sys

from sandbox_stdio import serve
from app.core import LOAN_ADVISOR, CREDIT_AGENT, FRAUD_AGENT, advisor_prompt, application_id, credit_prompt, specialist_prompt, system_prompt


def execute(role, prompt):
    request = json.loads(prompt)
    message = request["message"]
    if role == LOAN_ADVISOR:
        if request["stage"] == "start":
            return {"action": "specialists"}
        text = advisor_prompt(message, request["credit"], request["fraud"])
    elif role == CREDIT_AGENT:
        if request["stage"] == "start":
            return {"action": "mcp", "application_id": application_id(message)}
        text = credit_prompt(message, request["evidence"])
    elif role == FRAUD_AGENT:
        text = specialist_prompt(role, message)
    else:
        raise ValueError("unknown financial role")
    return {"action": "llm", "system": system_prompt(role), "prompt": text}


if __name__ == "__main__":
    serve(lambda prompt: execute(sys.argv[1], prompt))
