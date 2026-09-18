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
        self.assertIn("needs: [lint, test, proto, wasm, docker-build, integration]", publish)
        self.assertNotIn("if: always()", publish)
        release = publish.split("- name: Publish AgentBridge image", 1)[1]
        self.assertIn("file: deployments/docker/Dockerfile.ioc-agentbridge", release)
        self.assertIn("target: runtime", release)
        self.assertIn("push: true", release)
        self.assertIn("${{ env.AGENTBRIDGE_IMAGE }}:${{ steps.metadata.outputs.date }}-${{ steps.metadata.outputs.short_sha }}", release)
        self.assertIn("${{ env.AGENTBRIDGE_IMAGE }}:latest", release)


    def test_required_integration_and_real_cf_have_separate_gates(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text()
        integration, rest = workflow.split("  integration:\n", 1)[1].split("  live-cf:\n", 1)
        live, publish = rest.split("  publish:\n", 1)
        self.assertIn("github.event.pull_request.head.repo.fork == false", integration)
        self.assertIn("make integration-images", integration)
        self.assertIn("make integration-test", integration)
        self.assertNotIn("continue-on-error", integration)
        self.assertIn("actions/upload-artifact@v4", integration)
        self.assertIn("github.event_name == 'workflow_dispatch' && inputs.run_live_cf", live)
        self.assertIn("environment: integration-cf", live)
        self.assertIn("make integration-cf", live)
        self.assertIn("secrets.TEST_CF_ENFORCEMENT_ADDRESS", live)
        self.assertNotIn("ALLOW_PLAINTEXT", live)
        self.assertIn("docker-build, integration]", publish)
        self.assertNotIn("live-cf]", publish)

    def test_required_test_evidence_rejects_skips_missing_and_failures(self):
        import importlib.util
        root = Path(__file__).parents[1]
        spec = importlib.util.spec_from_file_location("run_integration", root / "scripts/run_integration.py")
        runner = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(runner)
        runner.require_pass([{"Test": "Required", "Action": "pass"}], "Required")
        runner.require_pass([{"Test": "Required/child", "Action": "pass"},
                             {"Test": "Required", "Action": "pass"},
                             {"Test": "RequiredOther/child", "Action": "skip"}], "Required")
        for events in ([], [{"Test": "Other", "Action": "pass"}],
                       [{"Test": "Required", "Action": "skip"}],
                       [{"Test": "Required", "Action": "fail"}],
                       [{"Test": "Required/child", "Action": "skip"}, {"Test": "Required", "Action": "pass"}],
                       [{"Test": "Required/child/nested", "Action": "fail"}, {"Test": "Required", "Action": "pass"}],
                       [{"Test": "Required", "Action": "pass"}, {"Test": "Required", "Action": "skip"}]):
            with self.subTest(events=events), self.assertRaises(RuntimeError):
                runner.require_pass(events, "Required")

    def test_failed_container_start_is_still_removed(self):
        import importlib.util
        import subprocess
        import tempfile
        from unittest.mock import patch

        root = Path(__file__).parents[1]
        spec = importlib.util.spec_from_file_location("run_integration", root / "scripts/run_integration.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            runner = module.Runner(Path(directory))
            name = runner.prefix + "-failed"
            # Docker can create the container then fail to start it (e.g. port conflict).
            with patch.object(runner, "docker", side_effect=subprocess.CalledProcessError(125, "docker run")):
                with self.assertRaises(subprocess.CalledProcessError):
                    runner.container("failed", "fixture:image")
            logs = subprocess.CompletedProcess([], 0, stdout="startup diagnostics", stderr="")
            with patch.object(module.subprocess, "run", return_value=logs) as run:
                runner.close()
            run.assert_any_call(["docker", "rm", "-f", "-v", name], capture_output=True)
            self.assertEqual((Path(directory) / (name + ".log")).read_text(), "startup diagnostics")

    def test_mcp_integration_uses_isolated_ingress_and_egress_networks(self):
        import importlib.util
        import tempfile

        root = Path(__file__).parents[1]
        spec = importlib.util.spec_from_file_location("run_integration", root / "scripts/run_integration.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            runner = module.Runner(Path(directory))
            docker_calls, command_calls, test_calls = [], [], []

            def docker(*args):
                docker_calls.append(args)
                return ""

            runner.docker = docker
            runner.command = lambda args, **kwargs: command_calls.append(args)
            runner._run_test = lambda *args, **kwargs: test_calls.append((args, kwargs))
            runner.mcp()

            ingress, egress = runner.prefix + "-ingress", runner.prefix + "-egress"
            self.assertIn(("network", "create", ingress), docker_calls)
            self.assertIn(("network", "create", egress), docker_calls)
            self.assertIn(("network", "connect", egress, runner.prefix + "-mcp-fail-open-false"), docker_calls)
            self.assertIn(("network", "connect", egress, runner.prefix + "-mcp-fail-open-true"), docker_calls)
            created = [call for call in docker_calls if call[:2] == ("create", "--name")]
            self.assertTrue(all("MCP_INGRESS_URL=http://" + runner.prefix + "-ingress:46357" in call for call in created))
            self.assertTrue(all("MCP_EGRESS_URL=http://" + runner.prefix + "-egress:46357" in call for call in created))
            self.assertTrue(any("--network" in call and ingress in call for call in command_calls))
            self.assertEqual(len(test_calls), 2)

if __name__ == "__main__":
    unittest.main()
