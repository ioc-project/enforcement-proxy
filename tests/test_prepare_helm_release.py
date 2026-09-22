"""Tests for staging a Helm OCI release with immutable image defaults."""

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


class PrepareHelmReleaseTest(unittest.TestCase):
    def run_prepare(self, destination: Path, tag: str = "2026-09-22-abcdef0"):
        root = Path(__file__).parents[1]
        return subprocess.run(
            [
                sys.executable,
                str(root / "scripts/prepare_helm_release.py"),
                "--source",
                str(root / "deployments/helm/ioc-enforcement-proxy"),
                "--destination",
                str(destination),
                "--controller-image",
                "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-controller",
                "--sidecar-image",
                "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-sidecar",
                "--wasm-image",
                "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-wasm",
                "--tag",
                tag,
                "--chart-version",
                "0.1.0-20260922.abcdef0",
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
            self.assertIn("repository: ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-controller", values)
            self.assertIn("repository: ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-sidecar", values)
            self.assertIn("repository: ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-wasm", values)
            self.assertEqual(values.count("tag: 2026-09-22-abcdef0"), 3)
            self.assertIn("version: 0.1.0-20260922.abcdef0", chart)
            self.assertIn('appVersion: "2026-09-22-abcdef0"', chart)

            source_values = (Path(__file__).parents[1] / "deployments/helm/ioc-enforcement-proxy/values.yaml").read_text(
                encoding="utf-8"
            )
            self.assertIn("repository: ioc-composed-controller, tag: integration", source_values)

    def test_rejects_mutable_latest_tag(self):
        with tempfile.TemporaryDirectory() as directory:
            result = self.run_prepare(Path(directory) / "chart", tag="latest")

            self.assertNotEqual(result.returncode, 0)
            self.assertIn("immutable", result.stderr)


if __name__ == "__main__":
    unittest.main()
