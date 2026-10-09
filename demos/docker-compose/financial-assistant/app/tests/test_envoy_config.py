import importlib.util
import json
from pathlib import Path
import tempfile
import subprocess
import unittest
from unittest.mock import patch


source = Path(__file__).resolve().parents[2] / "envoy/setup.py"
if not source.is_file():
    source = Path("/opt/setup.py")
spec = importlib.util.spec_from_file_location("envoy_setup", source)
setup = importlib.util.module_from_spec(spec)
spec.loader.exec_module(setup)


class EnvoyConfigurationTests(unittest.TestCase):
    def test_noa_routes_bind_all_agents_and_keep_session_management_local(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(setup.os, "chown"):
            root = Path(directory)
            setup.configure_noa(root, "test-mas")
            subprocess.run(["openssl", "verify", "-x509_strict", "-purpose", "sslserver", "-CAfile", str(root / "ca.crt"), str(root / "envoy/server.crt")], check=True, capture_output=True)
            routes = json.loads((root / "envoy/sidecar-spec.json").read_text())["mediation"]["inbound"]["routes"]
            self.assertEqual(len(routes), 13)
            schedule_tool = next(r for r in routes if r["path"] == "/mcp-call/schedule_agent")
            self.assertEqual(schedule_tool["source_uri_san"], "spiffe://noa-a2a-demo/noa-schedule-agent")
            self.assertEqual(schedule_tool["item_kind"], "tool_call")
            self.assertEqual(schedule_tool["destination_agent_id"], "noa-mcp")
            self.assertEqual(len([r for r in routes if r["protocol"] == "llm"]), 4)
            self.assertEqual(len([r for r in routes if r["protocol"] == "a2a"]), 3)
            config = json.loads((root / "envoy/envoy.json").read_text())
            http = config["static_resources"]["listeners"][0]["filter_chains"][0]["filters"][0]["typed_config"]
            sessions = [r for r in http["route_config"]["virtual_hosts"][0]["routes"] if "direct_response" in r]
            self.assertEqual(len(sessions), 6)
            self.assertEqual({r["direct_response"]["status"] for r in sessions}, {202, 405})

    def test_go_sre_route_reuses_setup_without_shadi_identity(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(setup.os, "chown"):
            root = Path(directory)
            setup.configure(root, "test-mas", agents=["triage", "remediation-agent"],
                routes=[("remediation-agent", "triage", "remediation-agent")],
                uri_prefix="spiffe://sre-demo/", upstream_port=8080, protocol="http")
            route = json.loads((root / "envoy/sidecar-spec.json").read_text())["mediation"]["inbound"]["routes"][0]
            self.assertEqual(route["source_agent_id"], "triage")
            self.assertEqual(route["destination_agent_id"], "remediation-agent")
            self.assertEqual(route["source_uri_san"], "spiffe://sre-demo/triage")
            self.assertEqual(route["upstream_cluster"], "remediation-agent")
            config = json.loads((root / "envoy/envoy.json").read_text())
            cluster = config["static_resources"]["clusters"][0]
            endpoint = cluster["load_assignment"]["endpoints"][0]["lb_endpoints"][0]["endpoint"]["address"]["socket_address"]
            self.assertEqual(endpoint, {"address":"remediation-agent", "port_value":8080})
            self.assertFalse((root / "triage/seed").exists())

    def test_certificate_identity_and_destination_cluster_are_bound_on_every_route(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(setup.os, "chown"):
            root = Path(directory)
            setup.configure(root, "test-mas")
            routes = json.loads((root / "envoy/sidecar-spec.json").read_text())["mediation"]["inbound"]["routes"]
            self.assertEqual(len(routes), 3)
            for path, source, destination in setup.ROUTES:
                route = next(r for r in routes if r["path"] == "/" + path)
                self.assertEqual(route["mas_id"], "test-mas")
                self.assertEqual(route["source_agent_id"], source)
                self.assertEqual(route["source_uri_san"], "spiffe://financial-demo/" + source)
                self.assertEqual(route["destination_agent_id"], destination)
                self.assertEqual(route["upstream_cluster"], destination)
                self.assertFalse(route.get("allow_insecure_local"))
                self.assertEqual((root / source / "client.key").stat().st_mode & 0o777, 0o600)
                self.assertFalse((root / source / "ca.key").exists())
            config = json.loads((root / "envoy/envoy.json").read_text())
            chain = config["static_resources"]["listeners"][0]["filter_chains"][0]
            self.assertTrue(chain["transport_socket"]["typed_config"]["require_client_certificate"])
            http = chain["filters"][0]["typed_config"]
            self.assertEqual([f["name"] for f in http["http_filters"]],
                             ["envoy.filters.http.wasm", "envoy.filters.http.golang", "envoy.filters.http.router"])
            forwarding = http["route_config"]["virtual_hosts"][0]["routes"]
            self.assertEqual([r["match"] for r in forwarding], [{"path": "/" + p} for p, _, _ in setup.ROUTES])
            self.assertEqual([r["route"]["cluster"] for r in forwarding], [d for _, _, d in setup.ROUTES])
