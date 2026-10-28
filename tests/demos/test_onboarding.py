"""Onboarding contracts."""
import json
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import copy
import re
from scripts.demos import check_cf_contract


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "demos/docker-compose/noa/bootstrap/bootstrap.py"
NOA_CONFIG = ROOT / "demos/docker-compose/noa/config/bootstrap.json"
CONFIG = {
    "workspace_name": "Default Workspace", "mas_name": "demo", "mas_description": "fixture",
    "ce_type": "CASA", "ce_address": "selected-ce:18001",
    "agents": [{"agent_id": "a", "name": "A"}, {"agent_id": "b", "name": "B", "url": "http://b"}],
}
CONTRACT = ROOT / "demos/docker-compose/noa/cf-contract.json"
CHECKER = ROOT / "scripts/demos/check_cf_contract.py"
sys.path.insert(0, str(ROOT / "scripts/demos"))


class Plane:
    """A management plane with state, and a log of the writes it received as (method, path, body)."""

    def __init__(self, workspace_cfn=None, nodes=None, systems=None, engines=None, associate_status=200):
        self.workspaces = [{"id": "ws", "name": "Default Workspace", "cfn_id": workspace_cfn}]
        self.nodes = nodes if nodes is not None else [{"id": "cfn", "name": "cfn-one", "status": "online"}]
        self.systems = systems if systems is not None else []
        self.engines = engines if engines is not None else [
            {"id": "other", "ce_type": "CASA", "enforcing_url": "elsewhere:18001"},
            {"id": "ce", "ce_type": "CASA", "enforcing_url": "selected-ce:18001"}]
        self.associate_status = associate_status
        self.writes = []
        plane = self

        class Handler(BaseHTTPRequestHandler):
            def reply(self, body, status=200):
                data = json.dumps(body).encode()
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def do_GET(self):
                if self.path == "/api/workspaces":
                    self.reply({"workspaces": plane.workspaces})
                elif self.path == "/api/cognition-fabric-nodes":
                    self.reply({"nodes": plane.nodes})
                elif self.path == "/api/cognition-engines":
                    self.reply({"cognition_engines": plane.engines})
                elif self.path == "/api/workspaces/ws/multi-agentic-systems":
                    self.reply({"systems": plane.systems})
                else:
                    self.send_error(404)

            def write(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                plane.writes.append((self.command, self.path, body))
                if self.path.endswith("/cognition-engines"):
                    self.reply({}, plane.associate_status)
                elif self.command == "POST":
                    self.reply({"id": "new-mas"}, 201)
                else:
                    self.reply({})

            do_PUT = do_POST = write

            def log_message(self, format, *args):
                pass

        self.server = HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()
        self.url = f"http://127.0.0.1:{self.server.server_port}"

    def close(self):
        self.server.shutdown()
        self.server.server_close()


class BootstrapTest(unittest.TestCase):
    def plane(self, **kwargs):
        plane = Plane(**kwargs)
        self.addCleanup(plane.close)
        return plane

    def run_script(self, command, plane, config=CONFIG, *extra, timeout="1"):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        path = Path(directory.name) / "bootstrap.json"
        path.write_text(config if isinstance(config, str) else json.dumps(config))
        return subprocess.run([sys.executable, str(SCRIPT), command, "--config", str(path), "--mgmt", plane.url,
                               "--timeout", timeout, *extra], text=True, capture_output=True)

    def test_bind_binds_the_workspace_to_the_online_cfn(self):
        plane = self.plane()
        result = self.run_script("bind", plane)
        self.assertEqual((result.returncode, result.stdout.strip()), (0, "bound"), result.stderr)
        self.assertEqual(plane.writes, [("PUT", "/api/workspaces/ws", {"cfn_id": "cfn"})])

    def test_bind_changes_nothing_when_the_workspace_is_already_bound(self):
        plane = self.plane(workspace_cfn="cfn")
        result = self.run_script("bind", plane)
        self.assertEqual((result.returncode, result.stdout.strip()), (0, "unchanged"), result.stderr)
        self.assertEqual(plane.writes, [])

    def test_cfn_name_chooses_among_several_online_cfns_and_none_chosen_is_an_error(self):
        nodes = [{"id": "c1", "name": "one", "status": "online"}, {"id": "c2", "name": "two", "status": "online"},
                 {"id": "c3", "name": "three", "status": "offline"}]
        plane = self.plane(nodes=nodes)
        result = self.run_script("bind", plane, CONFIG, "--cfn-name", "two")
        self.assertEqual((result.returncode, result.stdout.strip()), (0, "bound"), result.stderr)
        self.assertEqual(plane.writes, [("PUT", "/api/workspaces/ws", {"cfn_id": "c2"})])
        ambiguous = self.plane(nodes=nodes)
        result = self.run_script("bind", ambiguous)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("2 online CFNs", result.stderr)
        self.assertEqual(ambiguous.writes, [])

    def test_a_missing_workspace_or_cfn_fails_with_the_reason(self):
        for kwargs, config, reason in (({"nodes": []}, CONFIG, "0 online CFNs"),
                                       ({}, {**CONFIG, "workspace_name": "Other"}, "workspace 'Other' not found")):
            with self.subTest(reason=reason):
                result = self.run_script("ensure", self.plane(**kwargs), config)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(reason, result.stderr)

    def test_ensure_creates_the_mas_with_its_agents_and_associates_the_ce(self):
        plane = self.plane(workspace_cfn="cfn", systems=[{"id": "old", "name": "someone-elses"}])
        result = self.run_script("ensure", plane)
        self.assertEqual((result.returncode, result.stdout.strip()), (0, "new-mas"), result.stderr)
        self.assertEqual(plane.writes, [
            ("POST", "/api/workspaces/ws/multi-agentic-systems",
             {"name": "demo", "description": "fixture", "agents": CONFIG["agents"]}),
            ("POST", "/api/workspaces/ws/multi-agentic-systems/new-mas/cognition-engines", {"ce_id": "ce"})])

    def test_ensure_binds_an_unbound_workspace_before_anything_else(self):
        plane = self.plane()
        self.assertEqual(self.run_script("ensure", plane).returncode, 0)
        self.assertEqual(plane.writes[0], ("PUT", "/api/workspaces/ws", {"cfn_id": "cfn"}))

    def test_ensure_reuses_the_mas_of_its_own_name_and_keeps_the_others(self):
        systems = [{"id": "mas-other", "name": "other", "agents": []}, {"id": "mas-demo", "name": "demo", "agents": [
            {"agent_id": "a", "name": "A"}, {"agent_id": "by-hand", "name": "Added in the UI"}]}]
        plane = self.plane(workspace_cfn="cfn", systems=systems)
        result = self.run_script("ensure", plane)
        self.assertEqual((result.returncode, result.stdout.strip()), (0, "mas-demo"), result.stderr)
        # the agents it already had come first and unchanged, then only the missing one
        self.assertEqual(plane.writes[0], ("PUT", "/api/workspaces/ws/multi-agentic-systems/mas-demo", {"agents": [
            {"agent_id": "a", "name": "A"}, {"agent_id": "by-hand", "name": "Added in the UI"},
            {"agent_id": "b", "name": "B", "url": "http://b"}]}))
        self.assertEqual(len(plane.writes), 2)

    def test_ensure_does_not_update_the_mas_when_every_agent_is_listed(self):
        systems = [{"id": "mas-demo", "name": "demo", "agents": CONFIG["agents"]}]
        plane = self.plane(workspace_cfn="cfn", systems=systems)
        self.assertEqual(self.run_script("ensure", plane).returncode, 0)
        self.assertEqual([w[0] for w in plane.writes], ["POST"])
        self.assertTrue(plane.writes[0][1].endswith("/cognition-engines"))

    def test_an_association_that_already_exists_is_not_an_error(self):
        plane = self.plane(workspace_cfn="cfn", systems=[{"id": "mas-demo", "name": "demo", "agents": CONFIG["agents"]}],
                           associate_status=409)
        result = self.run_script("ensure", plane)
        self.assertEqual((result.returncode, result.stdout.strip()), (0, "mas-demo"), result.stderr)

    def test_an_unregistered_ce_fails_with_the_reason(self):
        plane = self.plane(workspace_cfn="cfn", engines=[{"id": "x", "ce_type": "CASA", "enforcing_url": "elsewhere:18001"}])
        result = self.run_script("ensure", plane)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("CE 'CASA' at 'selected-ce:18001' is not registered", result.stderr)

    def test_ce_selection_uses_enforcing_url_and_the_workspace_cfn(self):
        plane = self.plane(workspace_cfn="cfn", engines=[
            {"id": "old-cfn", "ce_type": "CASA", "enforcing_url": "selected-ce:18001", "cfn_id": "old", "status": "online"},
            {"id": "wrong-field", "ce_type": "CASA", "base_url": "selected-ce:18001", "cfn_id": "cfn", "status": "online"},
            {"id": "offline", "ce_type": "CASA", "enforcing_url": "selected-ce:18001", "cfn_id": "cfn", "status": "offline"},
            {"id": "current", "ce_type": "CASA", "enforcing_url": "selected-ce:18001", "cfn_id": "cfn", "status": "online"}])
        result = self.run_script("ensure", plane)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(plane.writes[-1], ("POST", "/api/workspaces/ws/multi-agentic-systems/new-mas/cognition-engines", {"ce_id": "current"}))

    def test_an_unreachable_management_plane_fails_after_the_timeout(self):
        plane = self.plane()
        plane.close()
        result = self.run_script("bind", plane)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("bootstrap failed", result.stderr)

    def test_incomplete_or_unknown_configuration_is_rejected_before_any_request(self):
        for name, config in (
            ("missing key", {k: v for k, v in CONFIG.items() if k != "ce_address"}),
            ("blank key", {**CONFIG, "mas_name": " "}),
            ("unknown field", {**CONFIG, "mas_id_file": "/demo-state/mas-id"}),
            ("agent without a name", {**CONFIG, "agents": [{"agent_id": "a"}]}),
            ("duplicate agent", {**CONFIG, "agents": [{"agent_id": "a", "name": "A"}, {"agent_id": "a", "name": "B"}]}),
        ):
            with self.subTest(name):
                plane = self.plane()
                result = self.run_script("ensure", plane, config)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(plane.writes, [])

    def test_the_noa_configuration_creates_its_mas_with_every_agent_the_proxy_submits(self):
        config = json.loads(NOA_CONFIG.read_text())
        plane = self.plane(workspace_cfn="cfn", engines=[{"id": "ce", "ce_type": config["ce_type"], "enforcing_url": config["ce_address"]}])
        result = self.run_script("ensure", plane, config)
        self.assertEqual((result.returncode, result.stdout.strip()), (0, "new-mas"), result.stderr)
        created = plane.writes[0][2]
        self.assertEqual(created["name"], "ioc-noa-demo")
        self.assertEqual([a["agent_id"] for a in created["agents"]], [a["agent_id"] for a in config["agents"]])
        self.assertGreaterEqual(len(created["agents"]), 6)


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
        problems = self.problems(lambda s: s["ioc-scale-cf-demo-ce"].update(profiles=["other"]))
        self.assertEqual(problems, ["ioc-scale-cf-demo-ce is no longer in profile demo-ce"])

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
                               "ioc-scale-cf-demo-ce"]:
            self.assertIn(name, self.contract["services"])

    def test_the_demo_validates_the_contract_on_every_preflight(self):
        launcher = (ROOT / "scripts/demos/demo.sh").read_text()
        preflight = launcher[launcher.index("preflight() {"):launcher.index("build_preflight() {")]
        self.assertIn('check_cf_contract.py" "$cf_contract"', preflight)
        self.assertIn('docker compose -p "$cf_project"', launcher)


if __name__ == "__main__":
    unittest.main()
