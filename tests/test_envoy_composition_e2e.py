"""Negative checks for the composed E2E evidence assertions."""

import importlib.util
import unittest
from pathlib import Path
from unittest.mock import patch


def load_e2e_module():
    script = Path(__file__).parents[1] / "scripts" / "integration" / "envoy_composition_e2e.py"
    spec = importlib.util.spec_from_file_location("envoy_composition_e2e", script)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class EnvoyCompositionE2ETest(unittest.TestCase):
    def test_each_generated_traceparent_is_valid_and_unique(self):
        e2e = load_e2e_module()
        first = e2e.new_traceparent()
        second = e2e.new_traceparent()

        self.assertRegex(first, e2e.TRACEPARENT)
        self.assertRegex(second, e2e.TRACEPARENT)
        self.assertNotEqual(first, second)


    def test_denied_path_must_not_increment_any_upstream_counter(self):
        e2e = load_e2e_module()
        before = {"/inbound-allow": 1}
        e2e.assert_upstream_delta(before, dict(before), "/block", False)
        for after in ({"/inbound-allow": 1, "/block": 1}, {"/inbound-allow": 2}):
            with self.assertRaisesRegex(AssertionError, "independent upstream"):
                e2e.assert_upstream_delta(before, after, "/block", False)

    def test_allow_requires_exactly_one_call_on_the_expected_path(self):
        e2e = load_e2e_module()
        e2e.assert_upstream_delta({}, {"/inbound-allow": 1}, "/inbound-allow", True)
        for after in ({}, {"/inbound-allow": 2}, {"/outbound-allow": 1}):
            with self.assertRaises(AssertionError):
                e2e.assert_upstream_delta({}, after, "/inbound-allow", True)

    def test_final_record_rejects_wrong_upstream_or_fabricated_cf_identity(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time", "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED"}
        expected = {"upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED", "returnedDisposition": "DISPOSITION_ACTION_UNSPECIFIED"}
        e2e.assert_final_record(record, expected)
        for bad in ({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"},
                    {**record, "decidingCfIdentity": "invented"}):
            with self.assertRaises(AssertionError):
                e2e.assert_final_record(bad, expected)

    def test_attempted_transport_failure_cannot_be_reported_completed(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time",
                  "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
                  "appliedOutcome": "APPLIED_OUTCOME_ALLOWED",
                  "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_ATTEMPTED"}
        expected = {key: value for key, value in record.items()
                    if key not in ("auditRecordId", "recordedAt")}
        e2e.assert_final_record(record, expected)
        with self.assertRaisesRegex(AssertionError, "upstreamInvocation"):
            e2e.assert_final_record({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"}, expected)

    def test_duplicate_records_fail_even_if_outcome_matches(self):
        e2e = load_e2e_module()
        with patch.object(e2e, "records", return_value=[{}, {}]):
            with self.assertRaisesRegex(AssertionError, "duplicate"):
                e2e.wait_for_outcome("unused", e2e.new_traceparent(), "APPLIED_OUTCOME_BLOCKED")

    def test_missing_or_nonzero_journal_metrics_fail(self):
        e2e = load_e2e_module()
        zero = [{"name": "listener." + name, "value": 0} for name in e2e.JOURNAL_METRICS]
        with patch.object(e2e, "stats", return_value=zero):
            self.assertEqual(len(e2e.journal_metrics("unused")), 3)
        for bad in (zero[:-1], zero + [{"name": "other." + e2e.JOURNAL_METRICS[0], "value": 1}]):
            with patch.object(e2e, "stats", return_value=bad):
                with self.assertRaises(AssertionError):
                    e2e.journal_metrics("unused")

    def test_pagination_cannot_hide_extra_final_records(self):
        e2e = load_e2e_module()
        with patch.object(e2e, "read_json", return_value={"records": [], "nextPageToken": "more"}):
            with self.assertRaisesRegex(AssertionError, "more than one page"):
                e2e.records("http://unused")


if __name__ == "__main__":
    unittest.main()
