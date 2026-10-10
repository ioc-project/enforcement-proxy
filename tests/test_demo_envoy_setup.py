"""Exercise each demo's real setup CLI, including generated mTLS bindings."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class DemoEnvoySetupTest(unittest.TestCase):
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
                result = subprocess.run(["python3", str(ROOT / "demos/docker-compose" / demo / "envoy/setup.py"),
                    "--root", str(root / "credentials"), "--mas-id-file", str(root / "mas-id")],
                    env=dict(os.environ, DEMO_CREDENTIAL_UID=str(os.getuid()), DEMO_CREDENTIAL_GID=str(os.getgid()),
                             PYTHONDONTWRITEBYTECODE="1"), text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                routes = json.loads((root / "credentials/envoy/sidecar-spec.json").read_text())["mediation"]["inbound"]["routes"]
                self.assertTrue(all(r["mas_id"] == "selected-mas" for r in routes))
                first = routes[0]
                self.assertEqual((first["source_agent_id"], first["destination_agent_id"]), (source, destination))
                if paths is not None:
                    self.assertEqual([r["path"] for r in routes], paths)
                else:
                    self.assertEqual(len(routes), 17)
                    self.assertEqual(len([r for r in routes if r["protocol"] == "llm"]), 4)
                    self.assertEqual(len([r for r in routes if r["protocol"] == "mcp"]), 6)
                    tool = next(r for r in routes if r["path"] == "/mcp-call/schedule_agent")
                    self.assertEqual(tool["source_uri_san"], "spiffe://noa-a2a-demo/noa-schedule-agent")
                    self.assertEqual(tool["item_kind"], "tool_call")
                    self.assertEqual(tool["destination_agent_id"], "noa-mcp")
                config = json.loads((root / "credentials/envoy/envoy.json").read_text())
                chain = config["static_resources"]["listeners"][0]["filter_chains"][0]
                self.assertTrue(chain["transport_socket"]["typed_config"]["require_client_certificate"])
                if demo == "agentbridge-sre":
                    endpoint = config["static_resources"]["clusters"][0]["load_assignment"]["endpoints"][0]["lb_endpoints"][0]["endpoint"]["address"]["socket_address"]
                    self.assertEqual(endpoint, {"address": "remediation-agent", "port_value": 8080})
                    self.assertEqual(first["protocol"], "http")
                    self.assertFalse((root / "credentials/triage/seed").exists())
                if demo == "noa":
                    forwarding = chain["filters"][0]["typed_config"]["route_config"]["virtual_hosts"][0]["routes"]
                    self.assertFalse(any("direct_response" in r for r in forwarding))
                    self.assertIn("/ingress/ask", {r["path"] for r in routes})
                    self.assertTrue(all(r["route"]["prefix_rewrite"] == "/mcp" for r in forwarding
                                        if r["match"].get("path", "").startswith("/mcp-")))
                self.assertEqual((root / "credentials" / source / "client.key").stat().st_mode & 0o777, 0o600)
                self.assertFalse((root / "credentials" / source / "ca.key").exists())
                subprocess.run(["openssl", "verify", "-x509_strict", "-purpose", "sslserver", "-CAfile",
                    str(root / "credentials/ca.crt"), str(root / "credentials/envoy/server.crt")], check=True, capture_output=True)
