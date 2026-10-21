"""The NOA policy file is loaded by the published policy-ce, not by code in this repository, so the check runs it."""
import json
import os
import subprocess
import time
import unittest
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
POLICY = ROOT / "demos/docker-compose/noa/config/policy.json"


def policy_ce_image():
    # Standalone image check: use the published default or explicit shell settings.
    # Launcher tests cover the .env precedence; do not parse implementation text for a tag.
    registry = os.environ.get("CF_REGISTRY") or "ghcr.io/cisco-eti"
    tag = os.environ.get("CF_POLICY_CE_TAG") or "latest"
    return registry.rstrip("/") + "/ioc-scale-cf-demo-ce/policy-ce:" + tag


def docker(*args, timeout=120):
    return subprocess.run(["docker", *args], text=True, capture_output=True, timeout=timeout)


def image_available(image):
    try:
        return docker("image", "inspect", image).returncode == 0 or docker("pull", "-q", image, timeout=180).returncode == 0
    except (OSError, subprocess.TimeoutExpired):
        return False


class PolicyLoadsInPolicyCETest(unittest.TestCase):
    def started_line(self, image):
        name = "policy-check-" + uuid.uuid4().hex[:8]
        try:
            run = docker("run", "-d", "--name", name, "-v", f"{POLICY}:/etc/policy-ce/policy.json:ro",
                         "-e", "CFN_URL=http://127.0.0.1:1", "-e", "CE_MAS_FILE=/tmp/mas-id",
                         "-e", "OXP_API_URL=http://127.0.0.1:1", image)
            self.assertEqual(run.returncode, 0, run.stderr)
            for _ in range(30):
                logs = docker("logs", name)
                text = logs.stdout + logs.stderr
                if "policy-ce started" in text:
                    return next(line for line in text.splitlines() if "policy-ce started" in line)
                if docker("inspect", "-f", "{{.State.Status}}", name).stdout.strip() == "exited":
                    self.fail("policy-ce rejected the policy: " + text[-400:])
                time.sleep(.5)
            self.fail("policy-ce did not report its policy: " + text[-400:])
        finally:
            docker("rm", "-f", name)

    def test_the_shipped_policy_loads_in_the_current_policy_ce(self):
        image = policy_ce_image()
        if not image_available(image):
            self.skipTest(f"{image} cannot be pulled here")
        policy = json.loads(POLICY.read_text())
        self.assertFalse(any("evidence_by_profile" in r for r in policy["content_rules"]), "the CE reads one evidence per rule")
        line = self.started_line(image)
        self.assertIn(f"identity_rules={len(policy['rules'])}", line)
        self.assertIn(f"content_rules={len(policy['content_rules'])}", line)


if __name__ == "__main__":
    unittest.main()
