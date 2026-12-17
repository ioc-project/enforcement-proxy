# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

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
from scripts.qualification import check_cf_contract


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "qualification/docker-compose/noa/bootstrap/bootstrap.py"
NOA_CONFIG = ROOT / "qualification/docker-compose/noa/config/bootstrap.json"
CONFIG = {
    "workspace": "default", "mas_name": "demo", "mas_description": "fixture",
    "ce_type": "CASA", "ce_address": "selected-ce:18001",
}
CONTRACT = ROOT / "qualification/docker-compose/noa/cf-contract.json"
CHECKER = ROOT / "scripts/qualification/check_cf_contract.py"
sys.path.insert(0, str(ROOT / "scripts/qualification"))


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

    def test_missing_default_workspace_or_cfn_fails_without_creating_records(self):
        result = self.run_script("bind", self.plane(nodes=[]))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("0 online CFNs", result.stderr)

    def test_only_fixed_default_workspace_and_known_provisioning_fields_are_accepted(self):
        for config in ({**CONFIG, "workspace": "other"},
                       {**CONFIG, "workspace_name": "Other"},
                       {**CONFIG, "agents": [{"agent_id": "alias", "name": "Alias"}]},
                       {key: value for key, value in CONFIG.items() if key != "ce_address"}):
            with self.subTest(config=config):
                plane = self.plane()
                result = self.run_script("bind", plane, config)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(plane.writes, [])

    def test_legacy_ensure_command_is_rejected_without_any_writes(self):
        plane = self.plane()
        result = self.run_script("ensure", plane)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(plane.writes, [])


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
        problems = self.problems(lambda s: s.pop("ioc-analytics-api"))
        self.assertEqual(problems, ["service ioc-analytics-api is missing from the CF stack"])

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
        problems = self.problems(lambda s: s["ioc-analytics-api"]["environment"].update(CACHE_ENABLED="true"))
        self.assertEqual(len(problems), 1)
        self.assertIn("CACHE_ENABLED", problems[0])
        self.assertIn("in the CF .env", problems[0])

    def test_every_drift_is_reported_at_once(self):
        def break_it(services):
            services.pop("norm")
            services["ioc-analytics-api"]["environment"]["POSTGRES_HOST"] = "elsewhere"
        self.assertEqual(len(self.problems(break_it)), 2)

    def run_checker(self, config):
        return subprocess.run([sys.executable, str(CHECKER), str(CONTRACT)], input=json.dumps(config),
                              text=True, capture_output=True)

    def test_the_command_exits_zero_when_conforming_and_two_when_not(self):
        self.assertEqual(self.run_checker(conforming(self.contract)).returncode, 0)
        broken = copy.deepcopy(conforming(self.contract))
        broken["services"].pop("norm")
        result = self.run_checker(broken)
        self.assertEqual(result.returncode, 2)
        self.assertIn("service norm is missing", result.stderr)
        self.assertIn("update the contract and the demo together", result.stderr)

    def test_an_empty_rendering_is_not_checked_but_a_malformed_one_fails(self):
        empty = subprocess.run([sys.executable, str(CHECKER), str(CONTRACT)], input="", text=True, capture_output=True)
        self.assertEqual(empty.returncode, 0)
        malformed = subprocess.run([sys.executable, str(CHECKER), str(CONTRACT)], input="{not json", text=True, capture_output=True)
        self.assertNotEqual(malformed.returncode, 0)



if __name__ == "__main__":
    unittest.main()
