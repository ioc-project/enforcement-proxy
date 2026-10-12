import importlib.util
import json
import os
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
    def test_certificate_identity_and_destination_cluster_are_bound_on_every_route(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, DEMO_CREDENTIAL_UID=str(os.getuid()), DEMO_CREDENTIAL_GID=str(os.getgid())):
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
