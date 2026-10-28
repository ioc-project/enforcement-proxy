"""Github sync contracts."""
import importlib.util
import unittest
from pathlib import Path
import os
import subprocess
import tempfile


MODULE = Path(__file__).parents[2] / "scripts" / "beads" / "beads_github_sync.py"
SPEC = importlib.util.spec_from_file_location("beads_github_sync", MODULE)
sync = importlib.util.module_from_spec(SPEC)
assert SPEC.loader
SPEC.loader.exec_module(sync)
HELPER = Path(__file__).parents[2] / "scripts/beads/github_issue_edit_retry.sh"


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


class GitHubIssueEditRetryTests(unittest.TestCase):
    def run_edit(self, failures, error):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake = root / "gh"
            fake.write_text('''#!/usr/bin/env bash
count=$(cat "$CALL_COUNT" 2>/dev/null || echo 0)
count=$((count + 1))
echo "$count" > "$CALL_COUNT"
printf '%s\\n' "$@" > "$CALL_ARGS"
if [ "$count" -le "$FAILURES" ]; then
  echo "$FAILURE_MESSAGE" >&2
  exit 1
fi
echo updated
''')
            fake.chmod(0o755)
            sleeper = root / "sleep"
            sleeper.write_text("#!/usr/bin/env bash\nexit 0\n")
            sleeper.chmod(0o755)
            env = dict(os.environ, PATH=f"{root}:{os.environ['PATH']}",
                       CALL_COUNT=str(root / "count"), CALL_ARGS=str(root / "args"),
                       FAILURES=str(failures), FAILURE_MESSAGE=error)
            result = subprocess.run(
                ["bash", "-c", 'set -euo pipefail; source "$1"; github_issue_edit_with_retry 226 --add-label "beads:managed" --remove-label "beads:retired"',
                 "test", str(HELPER)], env=env, text=True, capture_output=True)
            count = int((root / "count").read_text()) if (root / "count").exists() else 0
            args = (root / "args").read_text() if (root / "args").exists() else ""
            return result, count, args

    def test_recovers_from_gateway_timeout_without_changing_arguments(self):
        result, count, args = self.run_edit(2, "HTTP 504: Gateway Timeout (https://api.github.com/graphql)")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "updated\n")
        self.assertEqual(count, 3)
        self.assertEqual(args.splitlines(), ["issue", "edit", "226", "--add-label", "beads:managed", "--remove-label", "beads:retired"])

    def test_recovers_from_the_gateway_error_format_gh_prints_for_rest_updates(self):
        message = ("failed to update https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/225: "
                   "non-200 OK status code: 502 Bad Gateway body: \"<html><title>502 Bad Gateway</title></html>\"")
        result, count, _ = self.run_edit(1, message)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(count, 2)

    def test_client_error_in_that_format_fails_immediately(self):
        result, count, _ = self.run_edit(10, "failed to update https://github.com/o/r/issues/225: non-200 OK status code: 403 Forbidden body: \"\"")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(count, 1)

    def test_persistent_server_failure_is_not_hidden(self):
        result, count, _ = self.run_edit(10, "HTTP 503: Service Unavailable")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(count, 4)
        self.assertIn("HTTP 503", result.stderr)

    def test_permission_error_fails_immediately(self):
        result, count, _ = self.run_edit(10, "HTTP 403: Resource not accessible by integration")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(count, 1)


if __name__ == "__main__":
    unittest.main()
