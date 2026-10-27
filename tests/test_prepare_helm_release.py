"""Tests for staging a Helm OCI release with immutable image defaults."""

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


class PrepareHelmReleaseTest(unittest.TestCase):
    def test_guard_digest_is_recorded_and_pinned_without_enabling_boundary(self):
        import json
        import yaml
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / 'chart'
            repository = 'ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-mcp-ingress-guard'
            digest = 'sha256:' + 'c'*64
            result = self.run_prepare(destination, extra=('--mcp-guard-image', repository, '--mcp-guard-digest', digest))
            self.assertEqual(result.returncode, 0, result.stderr)
            values = yaml.safe_load((destination / 'values.yaml').read_text())
            self.assertEqual(values['images']['mcpGuard']['tag'], '2026-09-22-abcdef0@' + digest)
            self.assertFalse(values['mcpIngressGuard']['enabled'])
            evidence = json.loads((destination / 'release.json').read_text())
            self.assertEqual(evidence['images']['mcp-guard'], repository + ':2026-09-22-abcdef0@' + digest)

    def run_prepare(self, destination: Path, tag: str = "2026-09-22-abcdef0", extra=()):
        root = Path(__file__).parents[1]
        return subprocess.run(
            [
                sys.executable,
                str(root / "scripts/deploy/prepare_helm_release.py"),
                "--source",
                str(root / "deployments/helm/ioc-enforcement-proxy"),
                "--destination",
                str(destination),
                "--mediation-core-image",
                "ghcr.io/cisco-eti/ioc-scaling-enforcement-mediation",
                "--sidecar-image",
                "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-sidecar",
                "--wasm-image",
                "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-wasm",
                "--tag",
                tag,
                "--chart-version",
                "0.1.0-20260922.abcdef0",
                *extra,
            ],
            text=True,
            capture_output=True,
        )

    def test_stages_immutable_ghcr_images_without_mutating_source(self):
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / "chart"
            result = self.run_prepare(destination)

            self.assertEqual(result.returncode, 0, result.stderr)
            values = (destination / "values.yaml").read_text(encoding="utf-8")
            chart = (destination / "Chart.yaml").read_text(encoding="utf-8")
            self.assertIn("repository: ghcr.io/cisco-eti/ioc-scaling-enforcement-mediation", values)
            self.assertIn("repository: ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-sidecar", values)
            self.assertIn("repository: ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-wasm", values)
            self.assertEqual(values.count("tag: 2026-09-22-abcdef0"), 3)
            self.assertIn("version: 0.1.0-20260922.abcdef0", chart)
            self.assertIn('appVersion: "2026-09-22-abcdef0"', chart)

            source_values = (Path(__file__).parents[1] / "deployments/helm/ioc-enforcement-proxy/values.yaml").read_text(
                encoding="utf-8"
            )
            self.assertIn("repository: ghcr.io/cisco-eti/ioc-scaling-enforcement-mediation, tag: latest", source_values)

    def test_rejects_mutable_latest_tag(self):
        with tempfile.TemporaryDirectory() as directory:
            result = self.run_prepare(Path(directory) / "chart", tag="latest")

            self.assertNotEqual(result.returncode, 0)
            self.assertIn("immutable", result.stderr)

    def test_release_pins_all_published_images_and_records_digest_evidence(self):
        import json
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / "chart"
            digest = "sha256:" + "a" * 64
            result = self.run_prepare(destination, extra=(
                "--frontend-image", "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-ui",
                "--mediation-core-digest", digest, "--sidecar-digest", digest,
                "--wasm-digest", digest, "--frontend-digest", digest,
                "--shadi-image", "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-shadi-verifier",
                "--shadi-digest", digest,
                "--operator-image", "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-operator",
                "--operator-digest", digest,
                "--revision", "b" * 40,
            ))
            self.assertEqual(result.returncode, 0, result.stderr)
            values = (destination / "values.yaml").read_text()
            self.assertEqual(values.count("@" + digest), 6)
            evidence = json.loads((destination / "release.json").read_text())
            self.assertEqual(evidence["revision"], "b" * 40)
            self.assertEqual(len(evidence["images"]), 6)
            self.assertEqual(evidence["images"]["mediation-core"], "ghcr.io/cisco-eti/ioc-scaling-enforcement-mediation:2026-09-22-abcdef0@" + digest)
            self.assertEqual(evidence["images"]["frontend"], "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-ui:2026-09-22-abcdef0@" + digest)
            source = Path(__file__).parents[1] / "deployments/helm/ioc-enforcement-proxy"
            render = subprocess.run([
                "helm", "template", "release", str(destination),
                "--set", "proxy.cfAddress=cf.example.org:443",
                "--set-file", f"proxy.envoyConfig={source}/examples/envoy.yaml",
                "--set-file", f"proxy.sidecarSpec={source}/examples/sidecar-spec.yaml",
                "--set", "frontend.enabled=true",
                "--set", "frontend.apiBaseUrl=https://bff.example.org",
            ], text=True, capture_output=True)
            self.assertEqual(render.returncode, 0, render.stderr)
            for name in ("mediation-core", "sidecar", "wasm", "frontend"):
                self.assertIn(evidence["images"][name], render.stdout)
            shadi = subprocess.run([
                "helm", "template", "release", str(destination),
                "--set", "adapter=shadi", "--set", "proxy.cfAddress=cf.example.org:443",
                "--set", "shadi.tlsSecret=host-server",
                "--set-file", f"shadi.config={source}/examples/shadi-hosts.json",
            ], text=True, capture_output=True)
            self.assertEqual(shadi.returncode, 0, shadi.stderr)
            self.assertIn(evidence["images"]["shadi"], shadi.stdout)
            import yaml
            operator_values = yaml.safe_load((source / 'tests/operator-values.yaml').read_text())
            operator_values['operator'].pop('image', None)
            with tempfile.NamedTemporaryFile('w', suffix='.json') as fixture:
                json.dump(operator_values, fixture)
                fixture.flush()
                operator = subprocess.run([
                    "helm", "template", "release", str(destination), "-f", fixture.name,
                ], text=True, capture_output=True)
            self.assertEqual(operator.returncode, 0, operator.stderr)
            self.assertIn(evidence['images']['operator'], operator.stdout)

    def test_invalid_digest_leaves_no_partial_chart(self):
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / "chart"
            result = self.run_prepare(destination, extra=("--mediation-core-digest", "sha256:invalid"))
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(destination.exists())


if __name__ == "__main__":
    unittest.main()
