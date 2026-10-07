import hashlib
import json
import unittest
from unittest.mock import MagicMock, patch

from opentelemetry.sdk.trace.export import SpanExportResult
from app import activity

PARENT = "00-0123456789abcdef0123456789abcdef-1111111111111111-00"


class ActivityTests(unittest.TestCase):
    def setUp(self):
        self.env = patch.dict(activity.os.environ, {
            "OXP_OTLP_URL": "http://collector:4318", "OXP_API_URL": "http://oxp:8000"})
        self.env.start()
        self.addCleanup(self.env.stop)

    def publish(self, export_result=SpanExportResult.SUCCESS, status=200):
        exporter = MagicMock()
        exporter.export.return_value = export_result
        client = MagicMock()
        client.__enter__.return_value.get.return_value.status_code = status
        with patch.object(activity.Path, "read_text", return_value="mas-financial"), \
                patch.object(activity, "OTLPSpanExporter", return_value=exporter), \
                patch.object(activity.httpx, "Client", return_value=client):
            result = activity.publish("loan-advisor", "credit-bureau-agent", "safe", PARENT,
                lambda carrier: {"message": "safe", "activity_traceparent": carrier})
        return result, exporter, client

    def test_real_sdk_activity_binds_scope_and_exact_payload(self):
        (carrier, message), exporter, client = self.publish()
        span = exporter.export.call_args.args[0][0]
        self.assertEqual(f"{span.context.trace_id:032x}", PARENT.split("-")[1])
        self.assertEqual(span.parent.span_id, int("1111111111111111", 16))
        self.assertNotEqual(span.context.span_id, span.parent.span_id)
        self.assertEqual(carrier.split("-")[2], f"{span.context.span_id:016x}")
        self.assertTrue(span.context.trace_flags.sampled, "unsampled inbound parents still need decision evidence")
        attrs = span.attributes
        self.assertEqual(attrs["demo.mas_id"], "mas-financial")
        self.assertEqual(attrs["demo.source_agent_id"], "loan-advisor")
        self.assertEqual(attrs["demo.destination_agent_id"], "credit-bureau-agent")
        self.assertEqual(json.loads(attrs["demo.activity.message"]), message)
        self.assertEqual(attrs["demo.activity.sha256"], hashlib.sha256(attrs["demo.activity.message"].encode()).hexdigest())
        client.__enter__.return_value.get.assert_called_once_with("http://oxp:8000/api/v1/spans/" + carrier.split("-")[2])
        exporter.shutdown.assert_called_once()

    def test_edges_have_distinct_activities_within_one_trace(self):
        first = self.publish()[0][0]
        second = self.publish()[0][0]
        self.assertEqual(first.split("-")[1], second.split("-")[1])
        self.assertNotEqual(first.split("-")[2], second.split("-")[2])

    def test_failed_export_and_failed_lookup_prevent_dispatch(self):
        for result, status, error in ((SpanExportResult.FAILURE, 200, "export failed"),
                (SpanExportResult.SUCCESS, 503, "lookup failed")):
            with self.subTest(result=result, status=status), self.assertRaisesRegex(RuntimeError, error):
                self.publish(result, status)

    def test_reference_is_mandatory_and_nonzero(self):
        for parent in ("", PARENT.split("-")[1], PARENT.replace("1111111111111111", "0" * 16)):
            with self.subTest(parent=parent), self.assertRaises(ValueError):
                activity.validate_parent(parent)

    def test_visibility_timeout_is_bounded_and_prevents_dispatch(self):
        with patch.object(activity.time, "monotonic", side_effect=[0, 0, 4]), \
                patch.object(activity.time, "sleep"), \
                self.assertRaisesRegex(RuntimeError, "not visible"):
            self.publish(status=404)


class HTTPActivityTests(unittest.IsolatedAsyncioTestCase):
    async def test_sdk_metadata_and_published_message_use_the_same_activity(self):
        from a2a.types import Message, Part, Role
        from google.protobuf.json_format import MessageToDict
        message = Message(message_id="message-1", role=Role.ROLE_USER, parts=[Part(text="safe")])
        carrier = PARENT.replace("1111111111111111", "2222222222222222")
        def publish(source, destination, text, parent, bind):
            self.assertEqual((source, destination, text, parent), ("src", "dst", "safe", PARENT))
            return carrier, bind(carrier)
        with patch.object(activity, "publish", side_effect=publish):
            got = await activity.publish_http("src", "dst", message, "safe", PARENT)
        self.assertEqual(got, carrier)
        self.assertEqual(MessageToDict(message)["metadata"]["observe"]["traceparent"], carrier)
