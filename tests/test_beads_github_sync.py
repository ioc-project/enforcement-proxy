import importlib.util
import unittest
from pathlib import Path


MODULE = Path(__file__).parents[1] / "scripts" / "beads" / "beads_github_sync.py"
SPEC = importlib.util.spec_from_file_location("beads_github_sync", MODULE)
sync = importlib.util.module_from_spec(SPEC)
assert SPEC.loader
SPEC.loader.exec_module(sync)


def bead(identifier, kind="task", status="open", labels=None, ref=None):
    return {"id": identifier, "issue_type": kind, "status": status, "priority": 1, "labels": labels or [], "external_ref": ref}


def issue(number, state="OPEN", labels=None):
    return {"number": number, "state": state, "labels": [{"name": name} for name in labels or []]}


class PublicationPlanTests(unittest.TestCase):
    repository = "cisco-eti/ioc-scaling-enforcement-proxy"

    def test_policy_selects_only_meaningful_open_work(self):
        beads = [
            bead("epic", kind="epic"),
            bead("risk", labels=["risk"]),
            bead("opt-in", labels=["publish:github"]),
            bead("task"),
            bead("closed", kind="epic", status="closed"),
        ]
        result = sync.plan(beads, [], self.repository, set(), False)
        self.assertEqual(result["candidate_ids"], ["epic", "risk", "opt-in"])

    def test_ineligible_open_link_is_retired_but_link_is_preserved(self):
        url = "https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/7"
        result = sync.plan([bead("task", ref=url)], [issue(7)], self.repository, set(), False)
        self.assertEqual(result["retire"], [{"id": "task", "number": 7, "close": True, "reason": "no longer eligible for automatic publication"}])

    def test_closed_unlinked_issue_requires_explicit_legacy_cleanup(self):
        legacy = issue(9, "CLOSED", ["type::task", "priority::high"])
        self.assertEqual(sync.plan([], [legacy], self.repository, set(), False)["retire"], [])
        self.assertEqual(sync.plan([], [legacy], self.repository, set(), True)["retire"][0]["number"], 9)

    def test_linked_closed_bead_remains_managed_history(self):
        url = "https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/10"
        result = sync.plan([bead("done", status="closed", ref=url)], [issue(10, "CLOSED")], self.repository, set(), False)
        self.assertEqual(result["managed"][0]["number"], 10)

    def test_scope_narrows_but_cannot_bypass_eligibility(self):
        beads = [bead("epic", kind="epic"), bead("task")]
        result = sync.plan(beads, [], self.repository, {"task"}, False)
        self.assertEqual(result["candidate_ids"], [])

    def test_scope_does_not_reconcile_unrelated_linked_beads(self):
        url = "https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/11"
        result = sync.plan([bead("task", ref=url)], [issue(11)], self.repository, {"other"}, False)
        self.assertEqual(result["retire"], [])

    def test_existing_external_ref_is_reused_instead_of_creating_a_duplicate(self):
        url = "https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/12"
        result = sync.plan([bead("epic", kind="epic", ref=url)], [issue(12)], self.repository, set(), False)
        self.assertEqual(result["candidate_ids"], ["epic"])
        self.assertEqual(result["managed"][0]["number"], 12)

    def test_candidates_are_batched_at_fifty(self):
        beads = [bead(f"epic-{number}", kind="epic") for number in range(51)]
        result = sync.plan(beads, [], self.repository, set(), False)
        self.assertEqual([len(batch) for batch in result["candidate_batches"]], [50, 1])

    def test_legacy_cleanup_never_runs_during_a_scoped_smoke_test(self):
        legacy = issue(13, "CLOSED", ["type::task", "priority::high"])
        result = sync.plan([], [legacy], self.repository, {"one-bead"}, True)
        self.assertEqual(result["retire"], [])


if __name__ == "__main__":
    unittest.main()
