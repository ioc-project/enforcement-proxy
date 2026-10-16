"""Run declarative preparation against templates; no Envoy topology is built here."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "demos/docker-compose/noa/envoy-setup/config/prepare.py"


class EnvoyPrepareTest(unittest.TestCase):
    def run_prepare(self, directory, gateway):
        root = Path(directory)
        (root / "mas-id").write_text('current-mas\n')
        (root / "envoy.yaml").write_text('host: ${GATEWAY_HOST}\nauthority: ${GATEWAY_AUTHORITY}\nport: ${GATEWAY_PORT}\npath: ${GATEWAY_PATH}\n${GATEWAY_TLS}\n')
        (root / "sidecar-spec.yaml").write_text(json.dumps({"mediation": {"inbound": {"routes": [{
            "path": "/protected", "mas_id": "${MAS_ID}", "source_agent_id": "caller",
            "source_uri_san": "spiffe://test/caller", "destination_agent_id": "destination"}]}}}))
        result = subprocess.run(["python3", str(SCRIPT), "--config-dir", directory,
            "--root", str(root / "output"), "--mas-id-file", str(root / "mas-id")],
            env=dict(os.environ, AI_GATEWAY_BASE_URL=gateway, DEMO_CREDENTIAL_UID=str(os.getuid()),
                DEMO_CREDENTIAL_GID=str(os.getgid()), PYTHONDONTWRITEBYTECODE="1"), text=True, capture_output=True)
        return root, result

    def test_https_gateway_preserves_authority_port_path_and_tls_validation(self):
        with tempfile.TemporaryDirectory() as directory:
            root, result = self.run_prepare(directory, "https://gateway.example:9443/proxy/v1/")
            self.assertEqual(result.returncode, 0, result.stderr)
            rendered = (root / "output/envoy/envoy.yaml").read_text()
            self.assertIn('host: "gateway.example"', rendered)
            self.assertIn('authority: "gateway.example:9443"', rendered)
            self.assertIn('port: 9443', rendered)
            self.assertIn('path: "/proxy/v1/chat/completions"', rendered)
            socket = json.loads(rendered.split('transport_socket: ', 1)[1])
            tls = socket['typed_config']
            self.assertEqual(tls['sni'], 'gateway.example')
            self.assertEqual(tls['common_tls_context']['validation_context']['match_typed_subject_alt_names'],
                [{'san_type': 'DNS', 'matcher': {'exact': 'gateway.example'}}])
            import yaml
            routes = yaml.safe_load((root / "output/envoy/sidecar-spec.yaml").read_text())["mediation"]["inbound"]["routes"]
            self.assertEqual(routes[0]['mas_id'], 'current-mas')
            self.assertEqual(routes[0]['path'], '/protected')
            key = root / "output/caller/client.key"
            first = key.read_bytes()
            _, result = self.run_prepare(directory, "https://gateway.example:9443/proxy/v1/")
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(key.read_bytes(), first)
            self.assertEqual(key.stat().st_mode & 0o777, 0o600)

    def test_http_gateway_does_not_add_tls_or_rewrite_topology(self):
        with tempfile.TemporaryDirectory() as directory:
            root, result = self.run_prepare(directory, "http://gateway.example:8080/v1")
            self.assertEqual(result.returncode, 0, result.stderr)
            rendered = (root / "output/envoy/envoy.yaml").read_text()
            self.assertIn('port: 8080', rendered)
            self.assertNotIn('transport_socket', rendered)
            self.assertNotIn('static_resources', rendered)

    def test_invalid_gateway_is_rejected_without_writing_credentials(self):
        for gateway in ('ftp://gateway/v1', 'https://user:password@gateway/v1',
                'https://gateway/v1?key=secret', 'https://gateway/v1#fragment', 'https://gateway:bad/v1'):
            with self.subTest(gateway=gateway), tempfile.TemporaryDirectory() as directory:
                root, result = self.run_prepare(directory, gateway)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((root / "output").exists())
                self.assertNotIn(gateway, result.stderr)
