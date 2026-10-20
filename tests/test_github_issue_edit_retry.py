import os
import subprocess
import tempfile
import unittest
from pathlib import Path


HELPER = Path(__file__).parents[1] / "scripts/beads/github_issue_edit_retry.sh"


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
