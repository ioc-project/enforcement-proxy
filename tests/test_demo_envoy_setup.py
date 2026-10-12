"""Exercise each demo's real setup CLI, including generated mTLS bindings."""
import json
import os
from pathlib import Path
import subprocess
from string import Template
import tempfile
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[1]


class DemoEnvoySetupTest(unittest.TestCase):

    def test_noa_declarative_routes_match_the_mediation_table(self):
        directory = ROOT / "demos/docker-compose/noa/envoy"
        config = yaml.safe_load(Template((directory / "envoy.yaml").read_text()).substitute(
            GATEWAY_HOST='"gateway.example.test"', GATEWAY_PORT="443",
            GATEWAY_AUTHORITY='"gateway.example.test"', GATEWAY_PATH='"/v1/chat/completions"', GATEWAY_TLS=""))
        listeners = config["static_resources"]["listeners"]
        self.assertEqual(len(listeners), 1, "Only calls emitted by the MAS are mediated")
        tables = yaml.safe_load((directory / "sidecar-spec.yaml").read_text())["mediation"]
        forwarding, bindings = [], []
        for listener in listeners:
            chain = listener["filter_chains"][0]
            self.assertTrue(chain["transport_socket"]["typed_config"]["require_client_certificate"])
            manager = chain["filters"][0]["typed_config"]
            self.assertEqual([f["name"] for f in manager["http_filters"]], [
                "envoy.filters.http.wasm", "envoy.filters.http.golang", "envoy.filters.http.router"])
            plugin = json.loads(manager["http_filters"][1]["typed_config"]["plugin_config"]["value"])
            direction = plugin["direction"]
            self.assertEqual(direction, "outbound")
            self.assertEqual(listener["address"]["socket_address"]["port_value"],
                             8444)
            routes = manager["route_config"]["virtual_hosts"][0]["routes"]
            selected = tables[direction]["routes"]
            expected_paths = (
                {f"/a2a/{name}/{operation}" for name in ("schedule_agent", "itinerary_agent", "concierge_agent")
                    for operation in ("message:send", "message:stream")} |
                {f"/mcp-{kind}/{name}" for name in ("schedule_agent", "itinerary_agent", "concierge_agent")
                    for kind in ("call", "control")} |
                {f"/llm/{name}/v1/chat/completions" for name in ("moderator", "schedule_agent", "itinerary_agent", "concierge_agent")})
            self.assertEqual({r["match"]["path"] for r in routes}, expected_paths)
            self.assertEqual({r["match"]["path"]: r["route"]["cluster"] for r in routes},
                             {r["path"]: r["upstream_cluster"] for r in selected})
            forwarding.extend(routes)
            bindings.extend(selected)
        self.assertEqual(len(bindings), 16)
        protected = forwarding
        self.assertEqual({r["match"]["path"]: r["route"]["cluster"] for r in protected},
            {r["path"]: r["upstream_cluster"] for r in bindings})
        for route in protected:
            path = route["match"]["path"]
            expected = ("/mcp" if path.startswith("/mcp-") else
                "/v1/chat/completions" if path.startswith("/llm/") else
                "/" + path.rsplit("/", 1)[1])
            self.assertEqual(route["route"]["prefix_rewrite"], expected)
            self.assertEqual(route["route"]["timeout"], "240s")
        self.assertTrue(all(r["source_uri_san"].startswith("spiffe://noa-a2a-demo/") and
            not r.get("allow_insecure_local", False) for r in bindings))

    def test_each_demo_generates_only_its_own_topology(self):
        for demo, source, destination, paths in (
            ("agentbridge-sre", "triage", "remediation-agent", ["/remediation-agent"]),
            ("financial-assistant", "chat-client", "loan-advisor", ["/loan", "/credit", "/fraud"]),
            ("noa", "noa-moderator", "noa-schedule-agent", None),
        ):
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                (root / "mas-id").write_text("selected-mas\n")
                # Setup owns files with the container UID; in tests retain the host UID.
                command = ["python3", str(ROOT / "demos/docker-compose" / demo / "envoy/setup.py")]
                if demo == "noa":
                    command = ["python3", str(ROOT / "demos/shared/envoy/config/prepare.py"),
                        "--config-dir", str(ROOT / "demos/docker-compose/noa/envoy")]
                result = subprocess.run([*command, "--root", str(root / "credentials"), "--mas-id-file", str(root / "mas-id")],
                    env=dict(os.environ, DEMO_CREDENTIAL_UID=str(os.getuid()), DEMO_CREDENTIAL_GID=str(os.getgid()),
                             PYTHONDONTWRITEBYTECODE="1", AI_GATEWAY_BASE_URL="https://gateway.example.test/v1"), text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                spec_file = "sidecar-spec.yaml" if demo == "noa" else "sidecar-spec.json"
                mediation = yaml.safe_load((root / "credentials/envoy" / spec_file).read_text())["mediation"]
                routes = ([r for direction in mediation.values() for r in direction["routes"]]
                          if demo == "noa" else mediation["inbound"]["routes"])
                self.assertTrue(all(r["mas_id"] == "selected-mas" for r in routes))
                first = next(r for r in routes if r["source_agent_id"] == source)
                self.assertEqual((first["source_agent_id"], first["destination_agent_id"]), (source, destination))
                if paths is not None:
                    self.assertEqual([r["path"] for r in routes], paths)
                else:
                    self.assertEqual(len(routes), 16)
                    self.assertEqual(len([r for r in routes if r["protocol"] == "llm"]), 4)
                    self.assertEqual(len([r for r in routes if r["protocol"] == "mcp"]), 6)
                    tool = next(r for r in routes if r["path"] == "/mcp-call/schedule_agent")
                    self.assertEqual(tool["source_uri_san"], "spiffe://noa-a2a-demo/noa-schedule-agent")
                    self.assertEqual(tool["item_kind"], "tool_call")
                    self.assertEqual(tool["destination_agent_id"], "noa-mcp")
                if demo == "noa":
                    rendered = (root / "credentials/envoy/envoy.yaml").read_text()
                    self.assertIn('require_client_certificate: true', rendered)
                    self.assertIn('prefix_rewrite: "/v1/chat/completions"', rendered)
                    self.assertIn('host_rewrite_literal: "gateway.example.test"', rendered)
                    self.assertNotIn('${GATEWAY_', rendered)
                    self.assertIn('spec_path":"/etc/envoy/sidecar-spec.yaml', rendered)
                    self.assertFalse((root / "credentials/envoy/envoy.json").exists())
                    self.assertEqual((root / "credentials" / source / "client.key").stat().st_mode & 0o777, 0o600)
                    subprocess.run(["openssl", "verify", "-x509_strict", "-purpose", "sslserver", "-CAfile",
                        str(root / "credentials/ca.crt"), str(root / "credentials/envoy/server.crt")], check=True, capture_output=True)
                    continue
                config = json.loads((root / "credentials/envoy/envoy.json").read_text())
                chain = config["static_resources"]["listeners"][0]["filter_chains"][0]
                self.assertTrue(chain["transport_socket"]["typed_config"]["require_client_certificate"])
                if demo == "agentbridge-sre":
                    endpoint = config["static_resources"]["clusters"][0]["load_assignment"]["endpoints"][0]["lb_endpoints"][0]["endpoint"]["address"]["socket_address"]
                    self.assertEqual(endpoint, {"address": "remediation-agent", "port_value": 8080})
                    self.assertEqual(first["protocol"], "http")
                    self.assertFalse((root / "credentials/triage/seed").exists())
                self.assertEqual((root / "credentials" / source / "client.key").stat().st_mode & 0o777, 0o600)
                self.assertFalse((root / "credentials" / source / "ca.key").exists())
                subprocess.run(["openssl", "verify", "-x509_strict", "-purpose", "sslserver", "-CAfile",
                    str(root / "credentials/ca.crt"), str(root / "credentials/envoy/server.crt")], check=True, capture_output=True)
