# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Verify completed native NOA specialist, LLM and MCP execution."""
SPECIALISTS = ("schedule_agent", "itinerary_agent", "concierge_agent")
SPECIALIST_SPANS = {name: {name + ".agent", name.removesuffix("_agent").title() + " Agent.agent"}
                    for name in SPECIALISTS}

def validate_native_execution(spans):
    completed = [span for span in spans if span.get("StatusCode") in ("Unset", "Ok", "OK")]
    successful = {span["SpanName"] for span in completed if span.get("ServiceName") == "noa-trip-planner-mas"}
    for name in SPECIALISTS:
        assert SPECIALIST_SPANS[name] & successful, f"No completed native specialist execution: {name}"
    assert "ChatOpenAI.chat" in successful, "No completed native LLM execution"
    assert any(span.get("ServiceName") == "noa-trip-planner-mcp" and span["SpanName"].endswith(".tool")
               for span in completed), "No completed tool execution at native MCP destination"


def native_execution_ready(spans):
    try:
        validate_native_execution(spans)
        return True
    except AssertionError:
        return False
