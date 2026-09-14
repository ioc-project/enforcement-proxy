"""Unit tests for the composition E2E request identities."""

import importlib.util
import unittest
from pathlib import Path


def load_e2e_module():
    script = Path(__file__).parents[1] / "scripts" / "envoy_composition_e2e.py"
    spec = importlib.util.spec_from_file_location("envoy_composition_e2e", script)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class EnvoyCompositionE2ETest(unittest.TestCase):
    def test_each_generated_traceparent_is_valid_and_unique(self):
        e2e = load_e2e_module()
        first = e2e.new_traceparent()
        second = e2e.new_traceparent()

        self.assertRegex(first, e2e.TRACEPARENT)
        self.assertRegex(second, e2e.TRACEPARENT)
        self.assertNotEqual(first, second)


if __name__ == "__main__":
    unittest.main()
