# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Github sync contracts."""
import json
import sys
import importlib.util
import unittest
from pathlib import Path
import os
import subprocess
import tempfile

import yaml


MODULE = Path(__file__).parents[2] / "scripts" / "beads" / "beads_github_sync.py"
SPEC = importlib.util.spec_from_file_location("beads_github_sync", MODULE)
sync = importlib.util.module_from_spec(SPEC)
assert SPEC.loader
SPEC.loader.exec_module(sync)
HELPER = Path(__file__).parents[2] / "scripts/beads/github_issue_edit_retry.sh"


def bead(identifier, kind="task", status="open", labels=None, ref=None):
    return {"id": identifier, "title": identifier, "issue_type": kind, "status": status, "priority": 1, "labels": labels or [], "external_ref": ref}


def issue(number, state="OPEN", labels=None):
    return {"number": number, "state": state, "labels": [{"name": name} for name in labels or []]}


class PublicationPlanTests(unittest.TestCase):
    repository = "cisco-eti/ioc-scaling-enforcement-proxy"

    def plan(self, beads, issues=(), scope=()):
        return sync.plan(beads, list(issues), self.repository, set(scope))

    def test_unlinked_work_is_internal_without_explicit_publication(self):
        result = self.plan([bead("epic", kind="epic"), bead("risk", labels=["risk"]),
                            bead("opt-in", labels=["publish:github"]), bead("task")])
        self.assertEqual(result["candidate_ids"], ["opt-in"])

    def test_linked_completed_work_closes_even_if_old_github_state_is_open(self):
        done = bead("done", status="closed", ref=f"https://github.com/{self.repository}/issues/7")
        result = self.plan([done], [issue(7)])
        self.assertEqual([(x["number"], x["state"]) for x in result["managed"]], [(7, "closed")])
        self.assertEqual(result["candidate_ids"], [])

    def test_active_linked_internal_tasks_are_updated_without_republication(self):
        active = bead("task", status="in_progress", ref=f"https://github.com/{self.repository}/issues/8")
        result = self.plan([active], [issue(8)])
        self.assertEqual([(x["number"], x["state"]) for x in result["managed"]], [(8, "open")])
        self.assertEqual(result["retire"], [])

    def test_deferred_work_does_not_reopen_a_closed_issue(self):
        delayed = bead("later", status="deferred", ref=f"https://github.com/{self.repository}/issues/9")
        self.assertEqual(self.plan([delayed], [issue(9, "CLOSED")])["managed"][0]["state"], "closed")

    def test_scoped_dispatch_does_not_touch_unrelated_issues(self):
        done = bead("done", status="closed", ref=f"https://github.com/{self.repository}/issues/10")
        result = self.plan([done, bead("new", labels=["publish:github"])], [issue(10)], ["new"])
        self.assertEqual(result["managed"], [])
        self.assertEqual(result["candidate_ids"], ["new"])

    def test_publication_marker_reuses_issue_without_dolt_external_ref(self):
        published = issue(11)
        published["body"] = "<!-- beads-github-sync:id=published -->"
        result = self.plan([bead("published", labels=["publish:github"])], [published])
        self.assertEqual(result["candidate_ids"], [])
        self.assertEqual(result["managed"][0]["number"], 11)

    def test_missing_linked_issue_does_not_create_a_replacement(self):
        linked = bead("missing", labels=["publish:github"], ref=f"https://github.com/{self.repository}/issues/12")
        with self.assertRaisesRegex(ValueError, "linked GitHub issue is missing"):
            self.plan([linked])

    def test_conflicting_markers_abort_before_any_plan_can_be_applied(self):
        one, two = issue(13), issue(14)
        one["body"] = two["body"] = "<!-- beads-github-sync:id=same -->"
        with self.assertRaisesRegex(ValueError, "duplicate publication marker"):
            self.plan([bead("same")], [one, two])

    def test_external_ref_and_marker_cannot_point_to_different_issues(self):
        existing = issue(15)
        existing["body"] = "<!-- beads-github-sync:id=task -->"
        linked = bead("task", ref=f"https://github.com/{self.repository}/issues/16")
        with self.assertRaisesRegex(ValueError, "conflicting publication links"):
            self.plan([linked], [existing, issue(16)])

    def test_open_snapshot_does_not_resurrect_a_historically_closed_issue(self):
        row = bead("history", ref=f"https://github.com/{self.repository}/issues/18")
        result = self.plan([row], [issue(18, "CLOSED")])
        self.assertEqual(result["managed"][0]["state"], "closed")
        self.assertFalse(result["managed"][0]["change_state"])

    def test_last_published_closed_state_survives_skipped_main_runs(self):
        row = bead("resumed", ref=f"https://github.com/{self.repository}/issues/19")
        row["description"] = "Updated description"
        old_issue = issue(19, "CLOSED")
        old_issue.update(title="resumed", body="Old description\n<!-- beads-github-sync:id=resumed -->\n<!-- beads-github-sync:state=closed -->")
        # Push A was skipped after main advanced. Push B has the same Bead:
        # both changes must remain pending against the last published state.
        result = self.plan([row], [old_issue])
        self.assertEqual(result["managed"][0]["state"], "open")
        self.assertTrue(result["managed"][0]["change_state"])
        self.assertTrue(result["managed"][0]["edit"])

    def test_explicit_publication_intent_reactivates_a_linked_legacy_issue(self):
        row = bead("resumed", labels=["publish:github"], ref=f"https://github.com/{self.repository}/issues/19")
        self.assertEqual(self.plan([row], [issue(19, "CLOSED")])["managed"][0]["state"], "open")

    def test_rollout_does_not_rewrite_current_legacy_text_for_format_only(self):
        row = bead("history", ref=f"https://github.com/{self.repository}/issues/22")
        row["description"] = "Current description"
        old_issue = issue(22)
        old_issue.update(title="history", body="Current description")
        self.assertFalse(self.plan([row], [old_issue])["managed"][0]["edit"])

    def test_description_change_survives_a_superseded_push(self):
        row = bead("updated", ref=f"https://github.com/{self.repository}/issues/23")
        row["description"] = "Current description"
        old_issue = issue(23)
        old_issue.update(title="updated", body="Previous description")
        result = self.plan([row], [old_issue])
        self.assertTrue(result["managed"][0]["edit"])
        self.assertIn("Current description", result["managed"][0]["body"])

    def test_new_acceptance_criteria_are_published_on_a_legacy_description(self):
        row = bead("criteria", ref=f"https://github.com/{self.repository}/issues/27")
        row.update(description="Current description", acceptance_criteria="New acceptance condition")
        old_issue = issue(27)
        old_issue.update(title="criteria", body="Current description")
        result = self.plan([row], [old_issue])
        self.assertTrue(result["managed"][0]["edit"])
        self.assertIn("New acceptance condition", result["managed"][0]["body"])

    def test_closed_unlinked_work_is_never_created(self):
        self.assertEqual(self.plan([bead("done", status="closed", labels=["publish:github"])])["candidate_ids"], [])


class ExportPublicationCLITests(unittest.TestCase):
    def run_projection(self, records, issues, apply=False):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            export = root / "issues.jsonl"
            export.write_text("".join(json.dumps(x) + "\n" for x in records))
            github = root / "github.json"
            github.write_text(json.dumps(issues))
            calls = root / "calls.jsonl"
            fake = root / "gh"
            fake.write_text("#!" + sys.executable + "\n" + '''import json,os,sys
from pathlib import Path
args=sys.argv[1:]
body=Path(args[args.index("--body-file")+1]).read_text() if "--body-file" in args else None
with open(os.environ["CALLS"],"a") as out:out.write(json.dumps({"args":args,"body":body})+"\\n")
if args[:2]==["issue","create"]:print("https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/99")
''')
            fake.chmod(0o755)
            args = [sys.executable, str(MODULE), "--export", str(export), "--issues", str(github),
                    "--repository", PublicationPlanTests.repository]
            if apply:
                args.append("--apply")
            result = subprocess.run(args, text=True, capture_output=True,
                                    env=dict(os.environ, PATH=f"{root}:{os.environ['PATH']}", CALLS=str(calls)))
            operations = [json.loads(x) for x in calls.read_text().splitlines()] if calls.exists() else []
            return result, operations

    def test_dry_run_uses_committed_closed_state_without_any_remote_write(self):
        row = bead("done", status="closed", ref=f"https://github.com/{PublicationPlanTests.repository}/issues/20")
        result, calls = self.run_projection([row], [issue(20)])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, [])
        self.assertEqual(json.loads(result.stdout)["managed"][0]["state"], "closed")

    def test_apply_closes_from_export_and_never_creates_unmarked_work(self):
        row = bead("done", status="closed", ref=f"https://github.com/{PublicationPlanTests.repository}/issues/21")
        result, calls = self.run_projection([row, bead("private", kind="bug")], [issue(21)], apply=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        operations = [x["args"][:2] for x in calls]
        self.assertIn(["issue", "close"], operations)
        self.assertNotIn(["issue", "reopen"], operations)
        self.assertNotIn(["issue", "create"], operations)

    def test_closure_intent_is_persisted_before_closing_the_issue(self):
        row = bead("done", status="closed", ref=f"https://github.com/{PublicationPlanTests.repository}/issues/24")
        result, calls = self.run_projection([row], [issue(24)], apply=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        operations = [x["args"][:2] for x in calls]
        self.assertLess(operations.index(["issue", "edit"]), operations.index(["issue", "close"]))
        edit = next(x for x in calls if x["args"][:2] == ["issue", "edit"])
        self.assertIn("<!-- beads-github-sync:state=closed -->", edit["body"])

    def test_reopening_keeps_closed_marker_until_state_change_succeeds(self):
        row = bead("resume", ref=f"https://github.com/{PublicationPlanTests.repository}/issues/26")
        old_issue = issue(26, "CLOSED")
        old_issue["body"] = "<!-- beads-github-sync:id=resume -->\n<!-- beads-github-sync:state=closed -->"
        result, calls = self.run_projection([row], [old_issue], apply=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        operations = [x["args"][:2] for x in calls]
        self.assertLess(operations.index(["issue", "reopen"]), operations.index(["issue", "edit"]))

    def test_explicit_creation_embeds_the_durable_identity_marker(self):
        result, calls = self.run_projection([bead("public", labels=["publish:github"])], [], apply=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        created = [x for x in calls if x["args"][:2] == ["issue", "create"]]
        self.assertEqual(len(created), 1)
        self.assertIn("<!-- beads-github-sync:id=public -->", created[0]["body"])

    def test_second_push_reuses_marker_instead_of_creating_again(self):
        published = issue(99)
        published["body"] = "<!-- beads-github-sync:id=public -->"
        result, calls = self.run_projection([bead("public", labels=["publish:github"])], [published], apply=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn(["issue", "create"], [x["args"][:2] for x in calls])

    def test_identical_second_push_makes_no_github_writes(self):
        row = bead("done", status="closed", ref=f"https://github.com/{PublicationPlanTests.repository}/issues/28")
        result, calls = self.run_projection([row], [issue(28)], apply=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        published_body = next(x["body"] for x in calls if x["args"][:2] == ["issue", "edit"])
        published = issue(28, "CLOSED")
        published.update(title="done", body=published_body)
        result, repeated = self.run_projection([row], [published], apply=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(repeated, [])

    def test_duplicate_export_ids_fail_before_any_remote_write(self):
        result, calls = self.run_projection([bead("same"), bead("same")], [], apply=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("duplicate Beads ID", result.stderr)
        self.assertEqual(calls, [])


class WorkflowPublicationTests(unittest.TestCase):
    def run_workflow(self, paused="", dry="false", latest="current", status="closed", github_state="OPEN", explicit=False):
        workflow = Path(__file__).parents[2] / ".github/workflows/beads-github-sync.yml"
        steps = yaml.safe_load(workflow.read_text())["jobs"]["sync"]["steps"]
        command = next(step["run"] for step in steps if step.get("name") == "Publish the committed Beads state")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "scripts/beads").mkdir(parents=True)
            (root / "scripts/beads/beads_github_sync.py").write_bytes(MODULE.read_bytes())
            (root / ".beads").mkdir()
            row = bead("done", status=status, labels=["publish:github"] if explicit else [], ref=f"https://github.com/{PublicationPlanTests.repository}/issues/25")
            (root / ".beads/issues.jsonl").write_text(json.dumps(row) + "\n")
            calls = root / "calls"
            fake = root / "gh"
            fake.write_text("#!" + sys.executable + "\n" + '''import json,os,sys
args=sys.argv[1:]
if args[0]=="api":
 if "--slurp" in args and any(flag in args for flag in ("--jq", "-q", "--template", "-t")):
  sys.exit("the --slurp option is not supported with --jq or --template")
 if "commits/main" in args[1]:print(os.environ["LATEST"])
 else:
  pages = [
   [{"number":24,"state":"closed","title":"unrelated","body":"","labels":[]},
    {"number":26,"state":"open","title":"pull request","body":"","labels":[],"pull_request":{}}],
   [{"number":25,"state":os.environ["ISSUE_STATE"].lower(),"title":"done","body":"","labels":[]}],
  ]
  print(json.dumps(pages if "--slurp" in args else pages[0]))
else:
 with open(os.environ["CALLS"],"a") as out:out.write(json.dumps(args)+"\\n")
''')
            fake.chmod(0o755)
            # An accidental reintroduction of the CI Dolt dependency must fail.
            bd = root / "bd"
            bd.write_text("#!/bin/sh\necho unexpected-dolt-dependency >&2\nexit 98\n")
            bd.chmod(0o755)
            env = dict(os.environ, PATH=f"{root}:{Path(sys.executable).parent}:{os.environ['PATH']}",
                       CALLS=str(calls), LATEST=latest, PAUSED=paused, DRY_RUN=dry,
                       ONLY_ISSUES="", ISSUE_STATE=github_state, GITHUB_SHA="current", GITHUB_REPOSITORY=PublicationPlanTests.repository,
                       RUNNER_TEMP=str(root), GITHUB_STEP_SUMMARY=str(root / "summary"))
            result = subprocess.run(["bash", "-c", command], cwd=root, env=env, text=True, capture_output=True)
            writes = [json.loads(x) for x in calls.read_text().splitlines()] if calls.exists() else []
            if result.returncode == 0:
                # Exercise the real workflow's page flattening, PR filtering and
                # REST state normalization before the publisher reads its input.
                self.assertEqual(json.loads((root / "github-issues.json").read_text()), [
                    {"number":24,"state":"CLOSED","title":"unrelated","body":"","labels":[]},
                    {"number":25,"state":github_state,"title":"done","body":"","labels":[]},
                ])
            return result, writes

    def test_push_automatically_closes_from_the_committed_export(self):
        result, writes = self.run_workflow()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(["issue", "close", "25", "--repo", PublicationPlanTests.repository], writes)

    def test_push_reopens_explicitly_published_work_automatically(self):
        result, writes = self.run_workflow(status="open", github_state="CLOSED", explicit=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(["issue", "reopen", "25", "--repo", PublicationPlanTests.repository], writes)

    def test_push_does_not_resurrect_unmarked_historical_closures(self):
        result, writes = self.run_workflow(status="open", github_state="CLOSED")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn(["issue", "reopen", "25", "--repo", PublicationPlanTests.repository], writes)

    def test_emergency_pause_prevents_all_writes(self):
        result, writes = self.run_workflow(paused="true")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(writes, [])

    def test_manual_dry_run_prevents_all_writes(self):
        result, writes = self.run_workflow(dry="true")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(writes, [])

    def test_queued_superseded_commit_cannot_publish_old_state(self):
        result, writes = self.run_workflow(latest="newer-main")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(writes, [])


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
