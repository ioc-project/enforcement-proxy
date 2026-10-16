"""The NOA policy file is loaded by the published policy-ce, not by code in this repository, so the check runs it."""
import json
import re
import subprocess
import time
import unittest
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
POLICY = ROOT / "demos/docker-compose/noa/config/policy.json"
DEMO_SH = ROOT / "scripts/demos/demo.sh"


def pinned_image():
    tag = re.search(r'noa_ce_tag="\$\{CF_POLICY_CE_TAG:-([^}]+)\}"', DEMO_SH.read_text()).group(1)
    return "ghcr.io/cisco-eti/ioc-scale-cf-demo-ce/policy-ce:" + tag


def docker(*args, timeout=120):
    return subprocess.run(["docker", *args], text=True, capture_output=True, timeout=timeout)


def image_available(image):
    try:
        return docker("image", "inspect", image).returncode == 0 or docker("pull", "-q", image, timeout=180).returncode == 0
    except (OSError, subprocess.TimeoutExpired):
        return False


class PolicyLoadsInPolicyCETest(unittest.TestCase):
    def started_line(self, image, profile):
        name = "policy-check-" + uuid.uuid4().hex[:8]
        try:
            # tool_input evidence reads OXP, so the topology profile needs its address; the events profile does not.
            oxp = ["-e", "OXP_API_URL=http://127.0.0.1:1"] if profile == "topology" else []
            run = docker("run", "-d", "--name", name, "-v", f"{POLICY}:/etc/policy-ce/policy.json:ro",
                         "-e", f"CE_EVIDENCE={profile}", "-e", "CFN_URL=http://127.0.0.1:1", "-e", "CE_MAS_FILE=/tmp/mas-id", *oxp, image)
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

    def test_the_shipped_policy_loads_in_both_evidence_profiles(self):
        image = pinned_image()
        if not image_available(image):
            self.skipTest(f"{image} cannot be pulled here")
        policy = json.loads(POLICY.read_text())
        # topology applies the rules every profile shares; events adds the ones that only exist for events.
        every = [r for r in policy["content_rules"] if "topology" in (r.get("evidence_by_profile") or {"topology": 1})]
        for profile, expected in (("topology", len(every)), ("events", len(policy["content_rules"]))):
            with self.subTest(profile=profile):
                line = self.started_line(image, profile)
                self.assertIn(f"identity_rules={len(policy['rules'])}", line)
                self.assertIn(f"content_rules={expected}", line)
                self.assertIn(f"evidence={profile}", line)


if __name__ == "__main__":
    unittest.main()
