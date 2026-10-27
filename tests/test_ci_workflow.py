"""Static contract tests for the Go and image-publishing workflow."""

import unittest
from pathlib import Path

import yaml


class CIWorkflowTest(unittest.TestCase):
    def test_mcp_guard_is_native_kernel_tested_and_published_by_trusted_workflow(self):
        root = Path(__file__).parents[1]
        workflow = yaml.safe_load((root / '.github/workflows/ci.yml').read_text())
        image = 'ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-mcp-ingress-guard'
        self.assertEqual(workflow['env'].get('MCP_GUARD_IMAGE'), image)
        build = workflow['jobs']['container-images']
        guard = next(entry for entry in build['strategy']['matrix']['image'] if entry['name'] == 'mcp-ingress-guard')
        self.assertEqual(guard['tag'], image)
        self.assertEqual(guard['file'], 'deployments/docker/Dockerfile.mcp-ingress-guard')
        self.assertFalse(guard['go'])
        kernel = next(step for step in build['steps'] if 'mcp_guard_e2e.py' in step.get('run', ''))
        self.assertEqual(kernel['if'], "matrix.image.name == 'mcp-ingress-guard'")
        self.assertIn('--python-image python:3.12-slim', kernel['run'])
        publish = workflow['jobs']['publish']
        step = next(step for step in publish['steps'] if step.get('id') == 'mcp_guard')
        self.assertEqual(step['with']['platforms'], 'linux/amd64,linux/arm64')
        self.assertTrue(step['with']['push'])
        self.assertTrue(step['with']['provenance'])
        self.assertTrue(step['with']['sbom'])
        self.assertIn('--mcp-guard-digest "${{ steps.mcp_guard.outputs.digest }}"', next(step['run'] for step in publish['steps'] if step.get('name') == 'Package and publish Helm chart'))

    def test_native_mcp_image_publication_is_versioned_dual_arch_and_main_only(self):
        root = Path(__file__).parents[1]
        workflow = yaml.safe_load((root / ".github/workflows/ci.yml").read_text())
        repository = "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-slim-mcp-host"
        self.assertEqual(workflow["env"]["SLIM_MCP_HOST_IMAGE"], repository)
        publish = workflow["jobs"]["publish"]
        self.assertEqual(publish["if"], "github.event_name == 'push' && github.ref == 'refs/heads/main'")
        step = next(step for step in publish["steps"] if step.get("id") == "slim_mcp_host")
        self.assertEqual(step["with"]["file"], "deployments/docker/Dockerfile.ioc-slim-mcp-host")
        self.assertEqual(step["with"]["platforms"], "linux/amd64,linux/arm64")
        self.assertTrue(step["with"]["push"])
        self.assertTrue(step["with"]["provenance"])
        self.assertTrue(step["with"]["sbom"])
        for tag in ("image_tag", "sha_tag"):
            self.assertIn("${{ env.SLIM_MCP_HOST_IMAGE }}:${{ steps.metadata.outputs." + tag + " }}", step["with"]["tags"])
        dockerfile = (root / step["with"]["file"]).read_text()
        self.assertIn("ARG TARGETARCH", dockerfile)
        self.assertIn("id=ioc-enforcement-mcp-rust198-bookworm-${TARGETARCH},sharing=locked", dockerfile)

    def test_standalone_mcp_host_checks_gate_container_publication(self):
        root = Path(__file__).parents[1]
        jobs = yaml.safe_load((root / ".github/workflows/ci.yml").read_text())["jobs"]
        build = jobs["container-images"]
        image = next(image for image in build["strategy"]["matrix"]["image"]
                     if image["name"] == "slim-mcp-host")
        self.assertEqual(image["file"], "deployments/docker/Dockerfile.ioc-slim-mcp-host")
        self.assertFalse(image["go"])
        self.assertEqual({arch["platform"] for arch in build["strategy"]["matrix"]["arch"]},
                         {"linux/amd64", "linux/arm64"})
        dockerfile = (root / image["file"]).read_text()
        manifest = "--manifest-path crates/ioc-slim-mcp-host/Cargo.toml"
        self.assertIn(f"cargo fmt {manifest} --check", dockerfile)
        self.assertIn(f"cargo test --locked {manifest} --all-targets", dockerfile)
        self.assertIn(f"cargo clippy --locked {manifest} --all-targets -- -D warnings", dockerfile)
        self.assertIn(f"cargo build --locked {manifest}", dockerfile)
        self.assertIn("container-images", jobs["docker-build"]["needs"])
        self.assertIn("docker-build", jobs["publish"]["needs"])
        self.assertNotIn("continue-on-error", build)

    def test_sender_checks_are_additive_to_envoy_and_generated_contract_gates(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text()
        makefile = (root / "Makefile").read_text()
        self.assertIn("make shadi-test", workflow)
        # The Rust workspace runs on its own, keeps its Cargo directories between runs and gates the publish.
        self.assertIn("  shadi-rust:\n", workflow)
        self.assertIn("shadi-cargo-v1-", workflow)
        self.assertIn("wasm, shadi-rust, frontend", workflow)
        self.assertIn("SHADI_CACHE_MOUNTS ?=", makefile)
        # The container runs as root: without this the cache cannot be read and is silently never saved.
        self.assertIn('sudo chown -R "$(id -u):$(id -g)" "$RUNNER_TEMP/shadi-cargo"', workflow)
        # The integration test reuses the SHADi host image that CI built with a layer cache that survives between runs.
        self.assertIn("cache-from: type=gha,scope=shadi-host-dev", workflow)
        self.assertIn("SHADI_HOST_IMAGE_PREBUILT: ${{ matrix.suite == 'shadi'", workflow)
        self.assertIn("SHADI_HOST_IMAGE_PREBUILT", (root / "scripts/integration/shadi_verifier_e2e.py").read_text())
        self.assertIn("make frontend-generate", workflow)
        self.assertIn("python3 scripts/integration/shadi_verifier_e2e.py", makefile)
        self.assertIn("python3 scripts/integration/composed_envoy_e2e.py", makefile)
        self.assertIn("python3 scripts/integration/run_integration.py all", makefile)

    def test_controller_image_declares_the_ports_used_by_composed_e2e(self):
        root = Path(__file__).parents[1]
        dockerfile = (root / "deployments/docker/Dockerfile.ioc-mediation-core").read_text(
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
        auth = (root / ".github/actions/cfn-token/action.yml").read_text()
        self.assertIn("GITHUB_APP_ID | GITHUB_APP_ID", auth)
        self.assertIn("GITHUB_APP_PRIVATE_KEY | GITHUB_APP_PRIVATE_KEY", auth)
        self.assertNotIn("CFN_MODULE_APP_ID", workflow)
        self.assertNotIn("CFN_MODULE_APP_PRIVATE_KEY", workflow)
        self.assertIn("repositories: ioc-scale-cfn-svc", auth)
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
        jobs = yaml.safe_load(workflow)["jobs"]
        repository = "ghcr.io/cisco-eti/ioc-scaling-enforcement-mediation"
        self.assertEqual(yaml.safe_load(workflow)["env"]["MEDIATION_CORE_IMAGE"], repository)
        image = next(image for image in jobs["container-images"]["strategy"]["matrix"]["image"]
                     if image["name"] == "mediation-core")
        self.assertEqual(image["tag"], repository)
        self.assertIn("ioc-scaling-enforcement-proxy-sidecar", workflow)
        self.assertIn("ioc-scaling-enforcement-proxy-wasm", workflow)
        self.assertIn("packages: write", workflow)
        self.assertIn("github.ref == 'refs/heads/main'", workflow)

    def test_shadi_authorization_build_and_tests_gate_main_only_publication(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        build, publish = workflow.split("  container-images:\n", 1)[1].split("  publish:\n", 1)
        self.assertIn("github.event.pull_request.head.repo.fork == false", build)
        self.assertNotIn("push: true", build)
        self.assertNotIn("continue-on-error", build)
        self.assertIn("ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-shadi-verifier", workflow)
        jobs = yaml.safe_load(workflow)["jobs"]
        images = jobs["container-images"]
        shadi = next(image for image in images["strategy"]["matrix"]["image"]
                     if image["name"] == "shadi-verifier")
        self.assertEqual(shadi["file"], "deployments/docker/Dockerfile.ioc-shadi-verifier")
        self.assertEqual(shadi["target"], "runtime")
        test_step = next(step for step in images["steps"]
                         if step.get("name") == "Test SHADi authorization image")
        runtime_step = next(step for step in images["steps"]
                            if step.get("name") == "Build runtime image")
        self.assertEqual(test_step["if"], "matrix.image.name == 'shadi-verifier'")
        self.assertEqual(test_step["with"]["target"], "test")
        self.assertEqual(runtime_step["with"]["target"], "${{ matrix.image.target }}")
        for step in (test_step, runtime_step):
            self.assertEqual(step["with"]["file"], "${{ matrix.image.file }}")
            self.assertFalse(step["with"]["push"])
            self.assertIn("steps.cfn-token.outputs.token", step["with"]["secrets"])
        gate = jobs["docker-build"]
        self.assertEqual(gate["name"], "Container build")
        self.assertEqual(gate["needs"], ["container-images"])
        self.assertIn("always()", gate["if"])
        self.assertEqual(gate["steps"][0]["env"]["RESULT"], "${{ needs.container-images.result }}")
        self.assertEqual(gate["steps"][0]["run"], 'test "$RESULT" = success')
        self.assertIn("if: github.event_name == 'push' && github.ref == 'refs/heads/main'", publish)
        self.assertIn("needs: [tooling, lint, test, proto, wasm, shadi-rust, frontend, helm, platform-validation, docker-build, integration]", publish)
        self.assertNotIn("if: always()", publish)
        release = publish.split("- name: Publish SHADi authorization image", 1)[1]
        self.assertIn("file: deployments/docker/Dockerfile.ioc-shadi-verifier", release)
        self.assertIn("target: runtime", release)
        self.assertIn("push: true", release)
        self.assertIn("${{ env.SHADI_VERIFIER_IMAGE }}:${{ steps.metadata.outputs.image_tag }}", release)
        self.assertIn("${{ env.SHADI_VERIFIER_IMAGE }}:latest", release)

    def test_shadi_race_check_is_native_amd64_and_normal_tests_cover_both_platforms(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text()
        jobs = yaml.safe_load(workflow)["jobs"]
        build = jobs["container-images"]
        self.assertEqual(build["runs-on"], "${{ matrix.arch.runner }}")
        arch = build["strategy"]["matrix"]["arch"]
        self.assertEqual({entry["platform"]: entry["runner"] for entry in arch},
                         {"linux/amd64": "ubuntu-24.04", "linux/arm64": "ubuntu-24.04-arm"})
        self.assertFalse(any(step.get("uses", "").startswith("docker/setup-qemu")
                             for step in build["steps"]))
        race = next(step for step in build["steps"]
                    if step.get("name") == "Race-test SHADi authorization image")
        self.assertEqual(race["if"], "matrix.image.name == 'shadi-verifier' && matrix.arch.name == 'amd64'")
        self.assertEqual(race["with"]["platforms"], "${{ matrix.arch.platform }}")
        self.assertEqual(race["with"]["target"], "race-test")
        normal = next(step for step in build["steps"]
                      if step.get("name") == "Test SHADi authorization image")
        self.assertEqual(normal["if"], "matrix.image.name == 'shadi-verifier'")
        self.assertEqual(normal["with"]["platforms"], "${{ matrix.arch.platform }}")
        self.assertEqual(normal["with"]["target"], "test")
        dockerfile = (root / "deployments/docker/Dockerfile.ioc-shadi-verifier").read_text()
        normal_stage, race_stage = dockerfile.split("FROM test-source AS test\n", 1)[1].split("FROM test-source AS race-test\n", 1)
        self.assertIn("go test -count=1", normal_stage)
        self.assertNotIn("-race", normal_stage)
        self.assertIn("go test -race -count=1", race_stage)

    def test_wasm_installer_builds_and_publishes_with_the_runtime_images(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        jobs = yaml.safe_load(workflow)["jobs"]
        build = jobs["container-images"]
        publish = workflow.split("  publish:\n", 1)[1]

        self.assertIn("WASM_IMAGE: ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-wasm", workflow)
        wasm = next(image for image in build["strategy"]["matrix"]["image"]
                    if image["name"] == "wasm")
        self.assertEqual(wasm["file"], "deployments/docker/Dockerfile.traceparent-wasm")
        self.assertEqual(wasm["tag"], "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-wasm")
        build_step = next(step for step in build["steps"] if step.get("name") == "Build runtime image")
        self.assertEqual(build_step["with"]["file"], "${{ matrix.image.file }}")
        self.assertFalse(build_step["with"]["push"])
        release_step = publish.split("- name: Publish Wasm installer image", 1)[1].split("- name: Publish SHADi authorization image", 1)[0]
        self.assertIn("file: deployments/docker/Dockerfile.traceparent-wasm", release_step)
        self.assertIn("push: true", release_step)
        self.assertIn("${{ env.WASM_IMAGE }}:${{ steps.metadata.outputs.image_tag }}", release_step)

    def test_main_publication_packages_an_immutable_oci_helm_chart(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        publish = workflow.split("  publish:\n", 1)[1]

        self.assertIn("HELM_CHART_REGISTRY: oci://ghcr.io/cisco-eti/charts", workflow)
        self.assertIn("azure/setup-helm@v4", publish)
        self.assertIn("python3 scripts/deploy/prepare_helm_release.py", publish)
        self.assertIn("chart_base_version", publish)
        self.assertIn("--tag \"${{ steps.metadata.outputs.image_tag }}\"", publish)
        self.assertIn("--chart-version \"${{ steps.metadata.outputs.chart_version }}\"", publish)
        self.assertIn("--wasm-image \"${WASM_IMAGE}\"", publish)
        for image in ("MEDIATION_CORE_IMAGE", "SIDECAR_IMAGE", "WASM_IMAGE"):
            self.assertIn(f"${{{{ env.{image} }}}}:${{{{ steps.metadata.outputs.image_tag }}}}", publish)
        self.assertIn("helm lint \"$chart_dir\"", publish)
        self.assertIn("helm package \"$chart_dir\" --destination \"$RUNNER_TEMP\"", publish)
        self.assertIn("helm push \"$package\" \"${HELM_CHART_REGISTRY}\"", publish)
        self.assertNotIn(":latest", publish.split("- name: Package and publish Helm chart", 1)[1])


    def test_operator_is_built_and_published_from_the_same_dockerfile(self):
        workflow = yaml.safe_load((Path(__file__).parents[1] / '.github/workflows/ci.yml').read_text())
        jobs = workflow['jobs']
        built = next(i for i in jobs['container-images']['strategy']['matrix']['image'] if i['name'] == 'operator')
        published = next(s for s in jobs['publish']['steps'] if s.get('id') == 'operator')
        self.assertEqual(built['file'], published['with']['file'])
        self.assertTrue(published['with']['push'])
        self.assertIn('${{ env.OPERATOR_IMAGE }}:latest', published['with']['tags'])

    def test_required_integration_and_real_cf_have_separate_gates(self):
        root = Path(__file__).parents[1]
        workflow = (root / ".github/workflows/ci.yml").read_text()
        integration, rest = workflow.split("  integration-suites:\n", 1)[1].split("  live-cf:\n", 1)
        live, publish = rest.split("  publish:\n", 1)
        self.assertIn("github.event.pull_request.head.repo.fork == false", integration)
        self.assertIn("make integration-images", integration)
        self.assertIn("suite: [services, envoy, shadi]", integration)
        self.assertIn("make integration-${{ matrix.suite }}", integration)
        self.assertIn("needs: [integration-suites]", integration)
        self.assertIn('test "$RESULT" = success', integration)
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
        spec = importlib.util.spec_from_file_location("run_integration", root / "scripts/integration/run_integration.py")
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
        spec = importlib.util.spec_from_file_location("run_integration", root / "scripts/integration/run_integration.py")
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

    def test_retired_relay_does_not_remain_a_build_or_test_dependency(self):
        root = Path(__file__).parents[1]
        makefile = (root / "Makefile").read_text()
        runner = (root / "scripts/integration/run_integration.py").read_text()
        self.assertNotIn("Dockerfile.ioc-agentbridge", makefile)
        self.assertNotIn("internal/agentbridge", runner)
        self.assertFalse((root / "backend/cmd/ioc-agentbridge/main.go").exists())
        self.assertIn("composed_envoy_e2e.py", makefile)
        self.assertIn("shadi_verifier_e2e.py", makefile)

if __name__ == "__main__":
    unittest.main()
