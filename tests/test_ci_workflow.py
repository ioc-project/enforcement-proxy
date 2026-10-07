"""Static contract tests for the Go and image-publishing workflow."""

import unittest
from pathlib import Path


class CIWorkflowTest(unittest.TestCase):
    def test_controller_image_declares_the_ports_used_by_composed_e2e(self):
        root = Path(__file__).parents[1]
        dockerfile = (root / "deployments/docker/Dockerfile.enforcement-proxy-runtime-controller").read_text(
            encoding="utf-8"
        )

        self.assertIn("EXPOSE 8081 8082", dockerfile)

    def test_composed_e2e_waits_for_postgres_tcp_readiness(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts/integration/composed_envoy_e2e.py").read_text(encoding="utf-8")

        self.assertIn(
            'docker("exec", postgres, "pg_isready", "-h", "127.0.0.1"',
            script,
        )

    def test_ci_validates_internal_changes_and_publishes_only_from_main(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github" / "workflows" / "ci.yml").read_text(encoding="utf-8")

        self.assertIn("pull_request:", workflow)
        self.assertIn("push:", workflow)
        self.assertIn("workflow_dispatch:", workflow)
        self.assertNotIn("pull_request_target", workflow)
        self.assertNotIn("GHA_APP_ID", workflow)
        self.assertNotIn("GHA_APP_PRIVATE_KEY", workflow)
        self.assertIn("GITHUB_APP_ID | GITHUB_APP_ID", workflow)
        self.assertIn("GITHUB_APP_PRIVATE_KEY | GITHUB_APP_PRIVATE_KEY", workflow)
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
        self.assertIn("ioc-scaling-enforcement-proxy-wasm", workflow)
        self.assertIn("packages: write", workflow)
        self.assertIn("github.ref == 'refs/heads/main'", workflow)

    def test_shadi_hooks_build_and_tests_gate_main_only_publication(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        build, publish = workflow.split("  docker-build:\n", 1)[1].split("  publish:\n", 1)
        self.assertIn("github.event.pull_request.head.repo.fork == false", build)
        self.assertNotIn("push: true", build)
        self.assertNotIn("continue-on-error", build)
        self.assertIn("ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-shadi-hooks", workflow)
        test_step, runtime_step = build.split("- name: Test SHADi hooks image", 1)[1].split("- name: Build SHADi hooks image", 1)
        self.assertIn("target: test", test_step)
        self.assertIn("target: runtime", runtime_step)
        for step in (test_step, runtime_step):
            self.assertIn("file: deployments/docker/Dockerfile.ioc-shadi-hooks", step)
            self.assertIn("push: false", step)
            self.assertIn("secrets: github_token=${{ steps.cfn-token.outputs.token }}", step)
        self.assertIn("if: github.event_name == 'push' && github.ref == 'refs/heads/main'", publish)
        self.assertIn("needs: [lint, test, proto, wasm, docker-build, integration, shadi]", publish)
        self.assertNotIn("if: always()", publish)
        release = publish.split("- name: Publish SHADi hooks image", 1)[1]
        self.assertIn("file: deployments/docker/Dockerfile.ioc-shadi-hooks", release)
        self.assertIn("target: runtime", release)
        self.assertIn("push: true", release)
        self.assertIn("${{ env.SHADI_HOOKS_IMAGE }}:${{ steps.metadata.outputs.image_tag }}", release)
        self.assertIn("${{ env.SHADI_HOOKS_IMAGE }}:latest", release)

    def test_wasm_installer_builds_and_publishes_with_the_runtime_images(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        build, publish = workflow.split("  docker-build:\n", 1)[1].split("  publish:\n", 1)

        self.assertIn("WASM_IMAGE: ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-wasm", workflow)
        build_step = build.split("- name: Build Wasm installer image", 1)[1].split("  integration:\n", 1)[0]
        self.assertIn("file: deployments/docker/Dockerfile.traceparent-wasm", build_step)
        self.assertIn("push: false", build_step)
        release_step = publish.split("- name: Publish Wasm installer image", 1)[1].split("- name: Publish SHADi hooks image", 1)[0]
        self.assertIn("file: deployments/docker/Dockerfile.traceparent-wasm", release_step)
        self.assertIn("push: true", release_step)
        self.assertIn("${{ env.WASM_IMAGE }}:${{ steps.metadata.outputs.image_tag }}", release_step)

    def test_main_publication_packages_an_immutable_oci_helm_chart(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        publish = workflow.split("  publish:\n", 1)[1]

        self.assertIn("HELM_CHART_REGISTRY: oci://ghcr.io/cisco-eti/charts", workflow)
        self.assertIn("azure/setup-helm@v4", publish)
        self.assertIn("python3 scripts/prepare_helm_release.py", publish)
        self.assertIn("chart_base_version", publish)
        self.assertIn("--tag \"${{ steps.metadata.outputs.image_tag }}\"", publish)
        self.assertIn("--chart-version \"${{ steps.metadata.outputs.chart_version }}\"", publish)
        self.assertIn("--wasm-image \"${WASM_IMAGE}\"", publish)
        for image in ("CONTROLLER_IMAGE", "SIDECAR_IMAGE", "WASM_IMAGE"):
            self.assertIn(f"${{{{ env.{image} }}}}:${{{{ steps.metadata.outputs.image_tag }}}}", publish)
        self.assertIn("helm lint \"$chart_dir\"", publish)
        self.assertIn("helm package \"$chart_dir\" --destination \"$RUNNER_TEMP\"", publish)
        self.assertIn("helm push \"$package\" \"${HELM_CHART_REGISTRY}\"", publish)
        self.assertNotIn("latest", publish.split("- name: Package and publish Helm chart", 1)[1])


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
        self.assertIn("docker-build, integration, shadi]", publish)
        self.assertNotIn("live-cf]", publish)

    def test_shadi_flavour_has_its_own_pinned_host_and_activity_gate(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text()
        job = workflow.split("  shadi:\n", 1)[1].split("  publish:\n", 1)[0]
        self.assertIn("demos/shadi/financial-assistant/app", job)
        self.assertIn("python -m unittest discover -s tests", job)
        self.assertIn("shadi=https://github.com/agntcy/shadi.git#ae3be834c8203e339403c2600cd082d3d0f62a3d", job)
        self.assertIn("demos/shadi/financial-assistant/shadi/Dockerfile", job)
        self.assertNotIn("continue-on-error", job)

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

    def test_mcp_integration_uses_one_slim_network_and_endpoint(self):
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

            network = runner.prefix + "-slim"
            self.assertIn(("network", "create", network), docker_calls)
            self.assertFalse(any(call[:2] == ("network", "connect") for call in docker_calls))
            created = [call for call in docker_calls if call[:2] == ("create", "--name")]
            self.assertTrue(all("MCP_SLIM_URL=http://" + runner.prefix + "-slim:46357" in call for call in created))
            self.assertTrue(any("--network" in call and network in call for call in command_calls))
            self.assertEqual(len(test_calls), 2)

if __name__ == "__main__":
    unittest.main()
