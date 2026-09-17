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
        self.assertIn("rustup toolchain install 1.91.1", workflow)
        self.assertIn("cargo +1.91.1 test --manifest-path wasm/Cargo.toml", workflow)
        self.assertIn("--locked", workflow)
        self.assertIn("wasm32-unknown-unknown", workflow)
        self.assertNotIn("dtolnay/rust-toolchain@", workflow)
        self.assertIn("ioc-scaling-enforcement-proxy-controller", workflow)
        self.assertIn("ioc-scaling-enforcement-proxy-sidecar", workflow)
        self.assertIn("packages: write", workflow)
        self.assertIn("github.ref == 'refs/heads/main'", workflow)

    def test_agentbridge_build_and_tests_gate_main_only_publication(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        build, publish = workflow.split("  docker-build:\n", 1)[1].split("  publish:\n", 1)
        self.assertIn("github.event.pull_request.head.repo.fork == false", build)
        self.assertNotIn("push: true", build)
        self.assertNotIn("continue-on-error", build)
        self.assertIn("ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-agentbridge", workflow)
        test_step, runtime_step = build.split("- name: Test AgentBridge image", 1)[1].split("- name: Build AgentBridge image", 1)
        self.assertIn("target: test", test_step)
        self.assertIn("target: runtime", runtime_step)
        for step in (test_step, runtime_step):
            self.assertIn("file: deployments/docker/Dockerfile.ioc-agentbridge", step)
            self.assertIn("push: false", step)
            self.assertIn("secrets: github_token=${{ steps.cfn-token.outputs.token }}", step)
        self.assertIn("if: github.event_name == 'push' && github.ref == 'refs/heads/main'", publish)
        self.assertIn("needs: [lint, test, proto, wasm, docker-build]", publish)
        self.assertNotIn("if: always()", publish)
        release = publish.split("- name: Publish AgentBridge image", 1)[1]
        self.assertIn("file: deployments/docker/Dockerfile.ioc-agentbridge", release)
        self.assertIn("target: runtime", release)
        self.assertIn("push: true", release)
        self.assertIn("${{ env.AGENTBRIDGE_IMAGE }}:${{ steps.metadata.outputs.date }}-${{ steps.metadata.outputs.short_sha }}", release)
        self.assertIn("${{ env.AGENTBRIDGE_IMAGE }}:latest", release)


if __name__ == "__main__":
    unittest.main()
