"""Static contract tests for the Go and image-publishing workflow."""

import unittest
from pathlib import Path


class CIWorkflowTest(unittest.TestCase):
    def test_ci_validates_internal_changes_and_publishes_only_from_main(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github" / "workflows" / "ci.yml").read_text(encoding="utf-8")

        self.assertIn("pull_request:", workflow)
        self.assertIn("push:", workflow)
        self.assertIn("workflow_dispatch:", workflow)
        self.assertNotIn("pull_request_target", workflow)
        self.assertIn("GHA_APP_ID", workflow)
        self.assertIn("GHA_APP_PRIVATE_KEY", workflow)
        self.assertNotIn("CFN_MODULE_APP_ID", workflow)
        self.assertNotIn("CFN_MODULE_APP_PRIVATE_KEY", workflow)
        self.assertIn("ioc-scale-cfn-svc", workflow)
        self.assertIn("make test", workflow)
        self.assertIn("make proto-lint", workflow)
        self.assertIn("make proto-generate", workflow)
        self.assertIn("Rust/Wasm test", workflow)
        self.assertTrue((root / "wasm" / "Cargo.lock").is_file())
        self.assertIn("cargo test --manifest-path wasm/Cargo.toml", workflow)
        self.assertIn("--locked", workflow)
        self.assertIn("wasm32-unknown-unknown", workflow)
        self.assertNotIn("dtolnay/rust-toolchain@master", workflow)
        self.assertRegex(workflow, r"dtolnay/rust-toolchain@[0-9a-f]{40}")
        self.assertIn("ioc-scaling-enforcement-proxy-controller", workflow)
        self.assertIn("ioc-scaling-enforcement-proxy-sidecar", workflow)
        self.assertIn("packages: write", workflow)
        self.assertIn("github.ref == 'refs/heads/main'", workflow)


if __name__ == "__main__":
    unittest.main()
