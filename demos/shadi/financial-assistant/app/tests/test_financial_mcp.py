import asyncio
import inspect
import sys
import types
import unittest


sys.modules.setdefault(
    "httpx",
    types.SimpleNamespace(AsyncClient=object),
)
# Retained legacy log helper is still covered until relay cleanup is qualified.
sys.modules.setdefault(
    "ioc_slim_worker",
    types.SimpleNamespace(
        current_request_id=lambda: "request-1",
        current_traceparent=lambda: "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01",
    ),
)

from app import core  # noqa: E402
from app import flow  # noqa: E402

try:
    from app import credit_mcp  # noqa: E402
except ImportError:
    credit_mcp = None


class FinancialMCPTests(unittest.TestCase):
    def test_flow_log_contains_correlation_without_payload(self):
        with self.assertLogs("financial-assistant", level="INFO") as captured:
            flow.log_flow(
                "financial-worker",
                "mcp_call",
                traceparent="00-0123456789abcdef0123456789abcdef-0123456789abcdef-01",
                request_id="request-1",
                workload="credit-bureau-agent",
                tool="summarize_credit_file",
            )

        line = captured.output[0]
        self.assertIn("trace_id=0123456789abcdef0123456789abcdef", line)
        self.assertIn("span_id=0123456789abcdef", line)
        self.assertIn("request_id=request-1", line)
        self.assertIn("tool=summarize_credit_file", line)
        self.assertNotIn("APP-7741", line)

    def test_credit_tool_summarizes_known_application(self):
        self.assertIsNotNone(credit_mcp, "credit_mcp module is required")
        result = credit_mcp.call_tool(
            "summarize_credit_file", {"application_id": "APP-7741"}
        )

        self.assertIn("Maya Chen", result)
        self.assertIn("approve from a credit perspective", result)

    def test_credit_specialist_uses_mcp_evidence(self):
        self.assertEqual(
            len(inspect.signature(core.run_specialist).parameters),
            5,
            "run_specialist must accept an MCP caller",
        )
        calls = []

        async def llm(role, prompt, request_id):
            calls.append((role, prompt, request_id))
            return "credit recommendation"

        async def mcp(application_id, request_id):
            self.assertEqual(application_id, "APP-7741")
            self.assertEqual(request_id, "request-1")
            return "MCP credit evidence"

        result = asyncio.run(
            core.run_specialist(
                core.CREDIT_AGENT,
                "Assess APP-7741 for an auto loan",
                "request-1",
                llm,
                mcp,
            )
        )

        self.assertEqual(result, "credit recommendation")
        self.assertEqual(len(calls), 1)
        self.assertIn("MCP credit evidence", calls[0][1])


if __name__ == "__main__":
    unittest.main()
