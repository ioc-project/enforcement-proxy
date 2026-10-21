"""The demo's contract with the CF stack: the checker finds each kind of drift, and the demo stays inside it."""
import copy
import json
import re
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CONTRACT = ROOT / "demos/docker-compose/noa/cf-contract.json"
CHECKER = ROOT / "scripts/demos/check_cf_contract.py"
sys.path.insert(0, str(ROOT / "scripts/demos"))
import check_cf_contract  # noqa: E402


def conforming(contract):
    """A rendered configuration that offers exactly what the contract asks for."""
    services = {name: {} for name in contract["services"]}
    for name, ports in contract["listens"].items():
        services[name].setdefault("ports", []).extend({"target": port, "published": "0"} for port in ports)
    for name, port in contract["host_ports"].items():
        services[name]["ports"] = [{"target": port, "published": str(port)}]
    for name, profiles in contract["profiles"].items():
        services[name]["profiles"] = list(profiles)
    for name, env in contract["environment"].items():
        services[name]["environment"] = dict(env)
    return {"services": services}


class CfContractTest(unittest.TestCase):
    def setUp(self):
        self.contract = json.loads(CONTRACT.read_text())

    def problems(self, mutate=None):
        config = conforming(self.contract)
        if mutate:
            mutate(config["services"])
        return check_cf_contract.violations(self.contract, config)

    def test_a_conforming_stack_has_no_violations(self):
        self.assertEqual(self.problems(), [])

    def test_a_missing_service_is_named(self):
        problems = self.problems(lambda s: s.pop("oxp-api"))
        self.assertEqual(problems, ["service oxp-api is missing from the CF stack"])

    def test_a_dropped_container_port_is_named(self):
        problems = self.problems(lambda s: s["ioc-scale-cfn-svc"].update(ports=[{"target": 9002, "published": "9002"}]))
        self.assertEqual(problems, ["ioc-scale-cfn-svc no longer publishes or exposes container port 9003"])

    def test_an_exposed_port_counts(self):
        def expose(services):
            services["otel-collector"].update(ports=[], expose=["4318"])
        self.assertEqual(self.problems(expose), [])

    def test_a_moved_host_port_is_named(self):
        problems = self.problems(lambda s: s["ioc-scale-cf-mgmt-svc"].update(ports=[{"target": 9000, "published": "9100"}]))
        self.assertEqual(problems, ["ioc-scale-cf-mgmt-svc no longer publishes host port 9000"])

    def test_a_changed_profile_is_named(self):
        problems = self.problems(lambda s: s["ioc-scale-cf-policy-ce"].update(profiles=["other"]))
        self.assertEqual(problems, ["ioc-scale-cf-policy-ce is no longer in profile policy-ce"])

    def test_a_wrong_environment_value_names_the_fix(self):
        problems = self.problems(lambda s: s["oxp-api"]["environment"].update(CACHE_ENABLED="true"))
        self.assertEqual(len(problems), 1)
        self.assertIn("CACHE_ENABLED", problems[0])
        self.assertIn("in the CF .env", problems[0])

    def test_every_drift_is_reported_at_once(self):
        def break_it(services):
            services.pop("norm")
            services["oxp-api"]["environment"]["POSTGRES_HOST"] = "elsewhere"
        self.assertEqual(len(self.problems(break_it)), 2)

    def run_checker(self, config):
        return subprocess.run([sys.executable, str(CHECKER), str(CONTRACT)], input=json.dumps(config),
                              text=True, capture_output=True)

    def test_the_command_exits_zero_when_conforming_and_two_when_not(self):
        self.assertEqual(self.run_checker(conforming(self.contract)).returncode, 0)
        broken = copy.deepcopy(conforming(self.contract))
        broken["services"].pop("mce")
        result = self.run_checker(broken)
        self.assertEqual(result.returncode, 2)
        self.assertIn("service mce is missing", result.stderr)
        self.assertIn("update the contract and the demo together", result.stderr)

    def test_an_empty_rendering_is_not_checked_but_a_malformed_one_fails(self):
        empty = subprocess.run([sys.executable, str(CHECKER), str(CONTRACT)], input="", text=True, capture_output=True)
        self.assertEqual(empty.returncode, 0)
        malformed = subprocess.run([sys.executable, str(CHECKER), str(CONTRACT)], input="{not json", text=True, capture_output=True)
        self.assertNotEqual(malformed.returncode, 0)

    def test_every_cf_service_the_launcher_names_is_in_the_contract(self):
        """A service added to demo.sh or an overlay without updating the contract would go unchecked."""
        launcher = (ROOT / "scripts/demos/demo.sh").read_text()
        workers = re.search(r"cf_platform_workers=\(([^)]*)\)", launcher).group(1).split()
        for name in workers + ["ioc-scale-cf-mgmt-plane-ui", "ioc-scale-db", "oxp-api", "oxp-rabbitmq-init",
                               "oxp-clickhouse-init", "clickhouse-server", "otel-collector",
                               "ioc-scale-cf-policy-ce", "ioc-scale-cf-demo-ce"]:
            self.assertIn(name, self.contract["services"])

    def test_the_demo_validates_the_contract_on_every_preflight(self):
        launcher = (ROOT / "scripts/demos/demo.sh").read_text()
        preflight = launcher[launcher.index("preflight() {"):launcher.index("build_preflight() {")]
        self.assertIn('check_cf_contract.py" "$cf_contract"', preflight)
        self.assertIn('docker compose -p "$cf_project"', launcher)


if __name__ == "__main__":
    unittest.main()
