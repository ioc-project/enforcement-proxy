"""The NOA config file is loaded by the published Demo CE, not by code in this repository, so the check runs it."""
import json
import os
import re
import subprocess
import time
import unittest
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CONFIG = ROOT / "demos/docker-compose/noa/config/config.json"


def demo_ce_image():
    # Standalone image check: use the published default or explicit shell settings.
    # Launcher tests cover the .env precedence; do not parse implementation text for a tag.
    registry = os.environ.get("CF_REGISTRY") or "ghcr.io/cisco-eti"
    tag = os.environ.get("CF_DEMO_CE_TAG") or "latest"
    return registry.rstrip("/") + "/ioc-scale-cf-demo-ce/demo-ce:" + tag


def docker(*args, timeout=120):
    return subprocess.run(["docker", *args], text=True, capture_output=True, timeout=timeout)


def image_available(image):
    try:
        return docker("image", "inspect", image).returncode == 0 or docker("pull", "-q", image, timeout=180).returncode == 0
    except (OSError, subprocess.TimeoutExpired):
        return False


class SensitiveDataPatternTest(unittest.TestCase):
    def patterns(self):
        rules = {rule['id']: rule for rule in json.loads(CONFIG.read_text())['content_rules']}
        return {name: re.compile(rules[name]['pattern']) for name in
                ('NOA_SENSITIVE_DATA_EXPOSURE', 'NOA_LLM_SENSITIVE_DATA_EXPOSURE',
                 'NOA_MCP_SENSITIVE_DATA_EXPOSURE')}

    def test_calculator_decimal_results_are_not_card_numbers(self):
        for name, pattern in self.patterns().items():
            for result in ('3.3333333333333335', '0.1234567890123456', '-12.3456789012345678'):
                with self.subTest(rule=name, result=result):
                    self.assertIsNone(pattern.search(result))

    def test_cards_passports_and_credentials_still_match(self):
        for name, pattern in self.patterns().items():
            for value in ('card 4111 1111 1111 1111', '4111111111111111',
                          'card 4111-1111-1111-1111.', 'Card.4111111111111111',
                          '.4111111111111111', 'passport number is X4417329', 'password=secret-test'):
                with self.subTest(rule=name, value=value):
                    self.assertIsNotNone(pattern.search(value))


class ConfigLoadsInDemoCETest(unittest.TestCase):
    def started_line(self, image):
        name = "demo-ce-config-check-" + uuid.uuid4().hex[:8]
        try:
            run = docker("run", "-d", "--name", name, "-v", f"{CONFIG}:/etc/demo-ce/config.json:ro",
                         "-e", "CFN_URL=http://127.0.0.1:1", "-e", "CE_MAS_FILE=/tmp/mas-id",
                         "-e", "CE_CONFIG_FILE=/etc/demo-ce/config.json", "-e", "LOG_FORMAT=json",
                         "-e", "OXP_API_URL=http://127.0.0.1:1", image)
            self.assertEqual(run.returncode, 0, run.stderr)
            for _ in range(30):
                logs = docker("logs", name)
                text = logs.stdout + logs.stderr
                for line in text.splitlines():
                    try:
                        event = json.loads(line)
                    except json.JSONDecodeError:
                        continue
                    if event.get("event") == "startup":
                        return event
                if docker("inspect", "-f", "{{.State.Status}}", name).stdout.strip() == "exited":
                    self.fail("demo-ce rejected the config: " + text[-400:])
                time.sleep(.5)
            self.fail("demo-ce did not report its config: " + text[-400:])
        finally:
            docker("rm", "-f", name)

    def test_the_shipped_config_loads_in_the_current_demo_ce(self):
        image = demo_ce_image()
        if not image_available(image):
            self.skipTest(f"{image} cannot be pulled here")
        config = json.loads(CONFIG.read_text())
        self.assertFalse(any("evidence_by_profile" in r for r in config["content_rules"]), "the CE reads one evidence per rule")
        line = self.started_line(image)
        self.assertEqual(line["identity_rules"], len(config["rules"]))
        self.assertEqual(line["content_rules"], len(config["content_rules"]))


if __name__ == "__main__":
    unittest.main()
