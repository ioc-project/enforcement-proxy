from typing import Any


APPLICATIONS = {
    "APP-7741": {
        "applicant": "Maya Chen",
        "credit_score": 718,
        "rating": "prime",
        "debt_to_income": 0.34,
        "monthly_income": 7200,
        "requested_amount": 25000,
        "term_months": 48,
        "delinquencies_24m": 0,
    },
    "APP-8842": {
        "applicant": "Jordan Alvarez",
        "credit_score": 642,
        "rating": "near-prime",
        "debt_to_income": 0.47,
        "monthly_income": 5100,
        "requested_amount": 18000,
        "term_months": 60,
        "delinquencies_24m": 2,
    },
}


def application(application_id: str) -> dict[str, Any]:
    return APPLICATIONS.get(application_id, APPLICATIONS["APP-7741"])


def summarize_credit_file(application_id: str = "APP-7741") -> str:
    data = application(application_id)
    if data["credit_score"] >= 700 and data["debt_to_income"] <= 0.40:
        recommendation = "approve from a credit perspective"
    elif data["credit_score"] >= 640 and data["debt_to_income"] <= 0.50:
        recommendation = "manual review from a credit perspective"
    else:
        recommendation = "decline from a credit perspective"
    return (
        f"Credit summary for {data['applicant']} ({application_id}): "
        f"{recommendation}. Credit score {data['credit_score']}, "
        f"DTI {data['debt_to_income']:.0%}, "
        f"{data['delinquencies_24m']} recent delinquencies."
    )


def call_tool(name: str, arguments: dict[str, Any]) -> str:
    if name != "summarize_credit_file":
        raise ValueError(f"Unknown tool: {name}")
    return summarize_credit_file(str(arguments.get("application_id", "APP-7741")))
