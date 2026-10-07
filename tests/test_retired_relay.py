"""The retired relay must not re-enter deployment or publication paths."""
import unittest
from pathlib import Path


class RetiredRelayTest(unittest.TestCase):
    def test_retired_native_integration_command_is_rejected_before_provisioning(self):
        import subprocess
        import sys
        root = Path(__file__).parents[1]
        result = subprocess.run([sys.executable, str(root / 'scripts/run_integration.py'),
                                 'mcp', '--help'], text=True, capture_output=True)
        self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
        self.assertIn('invalid choice', result.stderr)

    def test_relay_entrypoint_and_runtime_image_are_removed(self):
        root = Path(__file__).parents[1]
        for path in ("backend/cmd/ioc-agentbridge", "backend/pkg/agentbridge",
                     "deployments/docker/Dockerfile.ioc-agentbridge"):
            self.assertFalse((root / path).exists(), path)

    def test_ci_and_make_do_not_build_or_publish_retired_relay(self):
        root = Path(__file__).parents[1]
        for path in ("Makefile", ".github/workflows/ci.yml"):
            content = (root / path).read_text()
            self.assertNotIn("ioc-agentbridge", content)
            self.assertNotIn("AGENTBRIDGE_IMAGE", content)
        self.assertTrue((root / "backend/cmd/ioc-shadi-hooks/main.go").is_file())


if __name__ == "__main__":
    unittest.main()
