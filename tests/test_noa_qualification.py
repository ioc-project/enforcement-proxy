"""Reject uncorrelated or incomplete demo evidence, not just matching audits."""
import importlib.util
import sys
from pathlib import Path
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
VERIFICATION = ROOT / "demos/docker-compose/noa/verification"
sys.path.insert(0, str(VERIFICATION))


def load(name):
    spec = importlib.util.spec_from_file_location(name, VERIFICATION / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class DemoEvidenceTest(unittest.TestCase):
    def test_shadi_blocks_require_independent_ingress_and_a2a_evidence(self):
        enforcement = load("enforcement")
        snapshot = {"moderator": 1, "schedule-agent": 2, "itinerary-agent": 3,
                    "concierge-agent": 4}
        enforcement.assert_not_executed(snapshot, dict(snapshot))
        for changed in snapshot:
            with self.subTest(changed=changed):
                after = dict(snapshot, **{changed: snapshot[changed] + 1})
                with self.assertRaises(AssertionError):
                    enforcement.assert_not_executed(snapshot, after)
        with self.assertRaises(AssertionError):
            enforcement.assert_not_executed({k: v for k, v in snapshot.items() if k != "moderator"},
                                           {k: v for k, v in snapshot.items() if k != "moderator"})

    def test_a_blocked_request_may_run_the_moderator_but_never_a_specialist(self):
        enforcement = load("enforcement")
        before = {"moderator": 1, "schedule-agent": 2, "itinerary-agent": 3, "concierge-agent": 4}
        enforcement.assert_specialists_not_executed(before, dict(before, moderator=2))
        for role in ("schedule-agent", "itinerary-agent", "concierge-agent"):
            with self.subTest(role=role), self.assertRaises(AssertionError):
                enforcement.assert_specialists_not_executed(before, dict(before, **{role: before[role] + 1}))
        with self.assertRaises(AssertionError):
            enforcement.assert_specialists_not_executed({"moderator": 1}, {"moderator": 1})

    def test_positive_execution_needs_every_agent_to_have_run(self):
        audit = load("shadi_audit")
        before = {role: 1 for role in audit.COUNTERS}
        self.assertEqual(audit.validate_execution(before, {role: 2 for role in audit.COUNTERS}), {role: 1 for role in audit.COUNTERS})
        for role in audit.COUNTERS:
            with self.subTest(role=role), self.assertRaises(AssertionError):
                audit.validate_execution(before, dict({r: 2 for r in audit.COUNTERS}, **{role: 1}))

    def test_every_governed_route_needs_an_allow_authorization_and_a_linked_reply(self):
        audit = load("shadi_audit")

        def record(route, **fields):
            return {"sourceAgentId": route[0], "destinationAgentId": route[1],
                    "returnedDisposition": "DISPOSITION_ACTION_ALLOW", **fields}

        complete = []
        for route in audit.ROUTES:
            complete += [record(route, authorization={"x": 1}), record(route, responseObservation={"x": 1})]
        with patch.object(audit, "audit_records", return_value=complete):
            evidence = audit.qualify_shadi_audits(["a" * 32], {})
        self.assertEqual(evidence["pairs"], [list(route) for route in audit.ROUTES])
        for missing in audit.ROUTES:
            without_authorization = [r for r in complete if not (r.get("authorization") and
                                     (r["sourceAgentId"], r["destinationAgentId"]) == missing)]
            without_reply = [r for r in complete if not (r.get("responseObservation") and
                             (r["sourceAgentId"], r["destinationAgentId"]) == missing)]
            blocked = [dict(r, returnedDisposition="DISPOSITION_ACTION_BLOCK") if r.get("authorization") and
                       (r["sourceAgentId"], r["destinationAgentId"]) == missing else r for r in complete]
            for name, records in (("no authorization", without_authorization), ("no reply", without_reply), ("blocked", blocked)):
                with self.subTest(route=missing, case=name), patch.object(audit, "audit_records", return_value=records):
                    with self.assertRaises(AssertionError):
                        audit.qualify_shadi_audits(["a" * 32], {})


if __name__ == "__main__":
    unittest.main()
