"""The retired relay must not re-enter deployment or publication paths."""
import unittest
from pathlib import Path


class RetiredRelayTest(unittest.TestCase):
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
