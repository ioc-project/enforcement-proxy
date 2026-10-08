import asyncio
import inspect
import sys
import types
import unittest


try:
    import httpx
except ImportError:
    # Core-only tests can run without third-party dependencies.
    sys.modules["httpx"] = types.SimpleNamespace(AsyncClient=object)
from app import core  # noqa: E402

try:
    from app import credit_mcp  # noqa: E402
except ImportError:
    credit_mcp = None


class FinancialMCPTests(unittest.TestCase):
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
