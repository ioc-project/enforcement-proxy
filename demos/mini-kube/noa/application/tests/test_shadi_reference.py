# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import unittest

from opentelemetry.sdk.trace import TracerProvider

from noa_demo.shadi import _activity_traceparent
from noa_demo.shadi_evidence import Governance


class ReferenceTest(unittest.IsolatedAsyncioTestCase):
    """The reference is the active span; nothing is published and OXP is not asked."""

    async def test_reference_is_the_active_span_context(self):
        tracer = TracerProvider().get_tracer("test")
        with tracer.start_as_current_span("a2a_shadi_send") as span:
            context = span.get_span_context()
            reference = await Governance("noa-moderator", tls=False).reference("noa-schedule-agent", b"{}")
        # Trace flags are not an authorization input; only the two IDs identify the activity.
        self.assertTrue(reference.startswith(f"00-{context.trace_id:032x}-{context.span_id:016x}-"), reference)

    async def test_explicit_parent_overrides_the_active_span(self):
        parent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        tracer = TracerProvider().get_tracer("test")
        with tracer.start_as_current_span("ingress"):
            reference = await Governance("noa-caller", tls=False).reference("noa-planner", b"{}", parent=parent)
        self.assertEqual(reference, parent)

    async def test_missing_or_invalid_context_fails_closed(self):
        governance = Governance("noa-moderator", tls=False)
        with self.assertRaisesRegex(RuntimeError, "context unavailable"):
            await governance.reference("noa-schedule-agent", b"{}")
        for parent in ("garbage", "00-" + "0" * 32 + "-" + "b" * 16 + "-01", "00-" + "a" * 32 + "-" + "0" * 16 + "-01"):
            with self.subTest(parent=parent), self.assertRaisesRegex(RuntimeError, "context unavailable"):
                await governance.reference("noa-planner", b"{}", parent=parent)

    async def test_ingress_without_context_gets_a_fresh_reference_but_specialists_do_not(self):
        reference = await Governance("noa-caller", tls=False).reference("noa-planner", b"{}")
        self.assertRegex(reference, r"^00-[0-9a-f]{32}-[0-9a-f]{16}-01$")
        self.assertNotEqual(reference, await Governance("noa-caller", tls=False).reference("noa-planner", b"{}"))
        with self.assertRaisesRegex(RuntimeError, "context unavailable"):
            await Governance("noa-moderator", tls=False).reference("noa-schedule-agent", b"{}")

    async def test_oversized_or_non_json_bodies_are_rejected_before_any_reference(self):
        governance = Governance("noa-moderator", tls=False)
        parent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        with self.assertRaises(ValueError):
            await governance.reference("noa-schedule-agent", b"x" * 65537, parent=parent)
        with self.assertRaises(ValueError):
            await governance.reference("noa-schedule-agent", b"not json", parent=parent)


if __name__ == "__main__":
    unittest.main()


class ActivityTraceparentTest(unittest.TestCase):
    """The send runs in a task span under the delegation tool span; the tool span is the activity."""

    def test_the_activity_is_the_parent_tool_span_of_the_send_task_span(self):
        tracer = TracerProvider().get_tracer("test")
        with tracer.start_as_current_span("schedule_agent.tool") as tool:
            with tracer.start_as_current_span("a2a_shadi_send.task") as task:
                reference = _activity_traceparent()
        tool_context, task_context = tool.get_span_context(), task.get_span_context()
        self.assertNotEqual(tool_context.span_id, task_context.span_id)
        self.assertTrue(reference.startswith(f"00-{tool_context.trace_id:032x}-{tool_context.span_id:016x}-"), reference)

    def test_without_a_parent_span_there_is_no_override(self):
        tracer = TracerProvider().get_tracer("test")
        with tracer.start_as_current_span("root"):
            self.assertEqual(_activity_traceparent(), "")
        self.assertEqual(_activity_traceparent(), "")
