#!/usr/bin/env python3
"""Tests for native developer command targets."""

import unittest
from pathlib import Path


class DevCommandsTest(unittest.TestCase):
    def test_makefile_exposes_native_controller_and_postgres_targets(self):
        makefile = (Path(__file__).parents[1] / "Makefile").read_text(encoding="utf-8")

        self.assertIn("run-dev-postgres:", makefile)
        self.assertIn("docker compose -f deployments/compose/enforcement-foundation.yaml up postgres", makefile)
        self.assertIn("run-dev-controller:", makefile)
        self.assertIn("go run ./cmd/ioc-proxy-controller/", makefile)
        self.assertNotIn("envoy-e2e:", makefile)
        self.assertNotIn("envoy-e2e-mocked:", makefile)


if __name__ == "__main__":
    unittest.main()
