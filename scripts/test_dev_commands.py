#!/usr/bin/env python3
"""Tests for native developer command targets."""

import unittest
import subprocess
import json
import os
import re
import tempfile
from pathlib import Path


class DevCommandsTest(unittest.TestCase):
    def test_makefile_exposes_only_the_current_runtime_targets(self):
        makefile = (Path(__file__).parents[1] / "Makefile").read_text(encoding="utf-8")

        self.assertNotIn("enforcement-foundation.yaml", makefile)
        self.assertNotIn("run-dev:", makefile)
        self.assertNotIn("envoy-e2e:", makefile)
        self.assertNotIn("envoy-e2e-mocked:", makefile)
        self.assertIn("python3 -m unittest tests/test_ci_workflow.py", makefile)

    def test_enforcement_proxy_runtime_bootstrap_is_a_dedicated_script(self):
        root = Path(__file__).parents[1]
        script = root / "scripts" / "run-enforcement-proxy-runtime.sh"

        self.assertTrue(script.is_file())
        content = script.read_text(encoding="utf-8")
        self.assertIn("enforcement-proxy-runtime/compose.yaml", content)
        self.assertIn("externally available CF endpoint", content)
        self.assertIn("RUNTIME_BUILD", content)
        self.assertNotIn('up --build "$@"', content)
        self.assertIn('compose_args=(docker compose --env-file "${runtime_env}" -f "${runtime_compose}" up -d)', content)
        self.assertNotIn("ioc-scale-cf-deployment", content)
        self.assertIn("down", content)

    def test_makefile_delegates_enforcement_proxy_runtime_lifecycle_to_script(self):
        makefile = (Path(__file__).parents[1] / "Makefile").read_text(encoding="utf-8")

        self.assertIn("enforcement-proxy-runtime-up:", makefile)
        self.assertIn("bash scripts/run-enforcement-proxy-runtime.sh up", makefile)
        self.assertIn("enforcement-proxy-runtime-down:", makefile)
        self.assertIn("bash scripts/run-enforcement-proxy-runtime.sh down", makefile)
        self.assertIn("enforcement-proxy-runtime-config:", makefile)
        self.assertIn("bash scripts/run-enforcement-proxy-runtime.sh config", makefile)

    def test_makefile_starts_the_sibling_cf_stack_from_its_own_project_directory(self):
        makefile = (Path(__file__).parents[1] / "Makefile").read_text(encoding="utf-8")

        self.assertIn("cf-stack-up:", makefile)
        self.assertIn("../ioc-scale-cf-deployment/.env", makefile)
        self.assertIn(
            "docker compose --project-directory ../ioc-scale-cf-deployment -f ../ioc-scale-cf-deployment/docker-compose.yml up -d",
            makefile,
        )
        self.assertIn("cf-stack-down:", makefile)
        self.assertIn(
            "docker compose --project-directory ../ioc-scale-cf-deployment -f ../ioc-scale-cf-deployment/docker-compose.yml down",
            makefile,
        )

    def test_enforcement_proxy_runtime_uses_external_sidecar_spec(self):
        root = Path(__file__).parents[1]
        runtime = root / "deployments" / "compose" / "enforcement-proxy-runtime"
        compose = (runtime / "compose.yaml").read_text(encoding="utf-8")
        envoy = (runtime / "envoy.yaml").read_text(encoding="utf-8")
        sample = (runtime / "integration.env.sample").read_text(encoding="utf-8")

        self.assertIn("sidecar-spec.yaml:/etc/sidecar/sidecar-spec.yaml:ro", compose)
        self.assertIn("name: enforcement-proxy-runtime", compose)
        self.assertIn('"spec_path":"/etc/sidecar/sidecar-spec.yaml","direction":"inbound"', envoy)
        self.assertNotIn('"routes"', envoy)
        self.assertNotIn("mas_id=", sample)

    def test_enforcement_proxy_runtime_sample_redacts_form_and_json_tokens(self):
        root = Path(__file__).parents[1]
        sample = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "integration.env.sample").read_text(encoding="utf-8")
        redactor_line = next(line for line in sample.splitlines() if line.startswith("AUDIT_REDACT_PATTERNS="))
        patterns = [re.compile(pattern) for pattern in json.loads(redactor_line.split("=", 1)[1])]

        for body in ("value=hello&token=secret", '{"message":"hello","token":"secret"}'):
            redacted = body
            for pattern in patterns:
                redacted = pattern.sub("[REDACTED]", redacted)
            self.assertNotIn("secret", redacted)

    def test_enforcement_proxy_runtime_sample_uses_standard_database_variables(self):
        root = Path(__file__).parents[1]
        sample = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "integration.env.sample").read_text(encoding="utf-8")

        self.assertNotIn("IOC_REQUEST_STORE_DSN", sample)
        self.assertIn("DB_HOST=postgres", sample)
        self.assertIn("DB_PORT=5432", sample)
        self.assertIn("DB_USERNAME=postgres", sample)
        self.assertIn("DB_NAME=ioc_enforcement_proxy", sample)
        self.assertIn("DB_PASSWORD=", sample)
        self.assertIn("GITHUB_TOKEN=", sample)

    def test_enforcement_proxy_runtime_builds_against_the_pinned_cf_contract(self):
        root = Path(__file__).parents[1]
        compose = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "compose.yaml").read_text(encoding="utf-8")
        script = (root / "scripts" / "run-enforcement-proxy-runtime.sh").read_text(encoding="utf-8")
        dockerfiles = [
            root / "deployments" / "docker" / "Dockerfile.enforcement-proxy-runtime-controller",
            root / "deployments" / "docker" / "Dockerfile.enforcement-proxy-runtime-sidecar",
        ]

        self.assertIn("Dockerfile.enforcement-proxy-runtime-controller", compose)
        self.assertIn("Dockerfile.enforcement-proxy-runtime-sidecar", compose)
        self.assertNotIn("LOCAL_CFN_SOURCE", compose)
        self.assertNotIn("additional_contexts", compose)
        self.assertNotIn("LOCAL_CFN_SOURCE", script)
        self.assertIn("github_token:", compose)
        self.assertIn("GITHUB_TOKEN", script)

        for dockerfile in dockerfiles:
            content = dockerfile.read_text(encoding="utf-8")
            self.assertNotIn("--from=cfn", content, dockerfile)
            self.assertNotIn("go mod edit -replace", content, dockerfile)
            self.assertIn("--mount=type=secret,id=github_token", content, dockerfile)

    def test_enforcement_proxy_runtime_requires_an_explicit_cf_address(self):
        root = Path(__file__).parents[1]
        compose = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "compose.yaml").read_text(encoding="utf-8")

        self.assertIn(
            "CF_ENFORCEMENT_ADDRESS: ${CF_ENFORCEMENT_ADDRESS:?set the external CF address in the local integration env file}",
            compose,
        )
        self.assertNotIn("CF_ENFORCEMENT_ADDRESS:-", compose)

    def test_enforcement_proxy_runtime_script_help_needs_no_local_env(self):
        root = Path(__file__).parents[1]
        result = subprocess.run(
            [str(root / "scripts" / "run-enforcement-proxy-runtime.sh"), "--help"],
            cwd=root,
            text=True,
            capture_output=True,
        )

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Usage:", result.stdout)

    def test_private_module_builds_configure_github_known_hosts(self):
        root = Path(__file__).parents[1]
        dockerfiles = [
            root / "deployments" / "docker" / "Dockerfile.enforcement-proxy-builder",
            root / "deployments" / "docker" / "Dockerfile.ioc-sidecar-core",
        ]

        for dockerfile in dockerfiles:
            content = dockerfile.read_text(encoding="utf-8")
            self.assertIn("ssh-keyscan github.com", content, dockerfile)

    def test_proto_generation_runs_as_the_host_user_with_a_writable_cache(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "proto-generate.sh").read_text(encoding="utf-8")

        self.assertIn('--user "$(id -u):$(id -g)"', script)
        self.assertIn("-e HOME=/tmp", script)
        self.assertIn("-e XDG_CACHE_HOME=/tmp/.cache", script)

    def test_demo_launcher_prebuilds_shared_images_before_starting_compose(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demo.sh").read_text(encoding="utf-8")

        self.assertIn("build_shared_runtime()", script)
        self.assertNotIn("compose --parallel 1 build", script)
        self.assertIn('up)\n    build_shared_runtime', script)
        self.assertIn("compose up --no-build --wait --force-recreate", script)

    def test_all_demos_require_the_slimshadi_checkout(self):
        root = Path(__file__).parents[1]
        script = root / "scripts" / "demo.sh"

        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            cfn_deployment = fixture / "ioc-scale-cf-deployment"
            cfn_source = fixture / "ioc-scale-cfn-svc"
            fake_bin = fixture / "bin"
            cfn_deployment.mkdir()
            cfn_source.mkdir()
            fake_bin.mkdir()
            (cfn_deployment / ".env").write_text("", encoding="utf-8")
            (cfn_deployment / "docker-compose.yml").write_text("services: {}\n", encoding="utf-8")
            demo_env = fixture / "demo.env"
            demo_env.write_text("DEMO_PLATFORM=linux/arm64\n", encoding="utf-8")
            fake_docker = fake_bin / "docker"
            fake_docker.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            fake_docker.chmod(0o755)
            missing_slim = fixture / "missing-slimshadi"
            env = os.environ | {
                "PATH": f"{fake_bin}:{os.environ['PATH']}",
                "DEMO_CFN_DEPLOYMENT_ROOT": str(cfn_deployment),
                "DEMO_CFN_SOURCE_ROOT": str(cfn_source),
                "DEMO_SLIM_ROOT": str(missing_slim),
                "DEMO_ENV_FILE": str(demo_env),
            }

            sre = subprocess.run(["bash", str(script), "sre", "config"], cwd=root, env=env, text=True, capture_output=True)
            financial = subprocess.run(["bash", str(script), "financial", "config"], cwd=root, env=env, text=True, capture_output=True)

        self.assertEqual(sre.returncode, 2, sre.stderr)
        self.assertEqual(financial.returncode, 2, financial.stderr)
        self.assertIn(str(missing_slim), sre.stderr)
        self.assertIn(str(missing_slim), financial.stderr)

    def test_sre_demo_builds_and_runs_remediation_in_shadi(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demo.sh").read_text(encoding="utf-8")
        compose = (root / "demos" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        dockerfile = (root / "demos" / "agentbridge-sre" / "Dockerfile").read_text(encoding="utf-8")

        self.assertIn('--target worker-runtime -t ioc-slim-shadi-worker-runtime:dev', script)
        self.assertIn('--target sre-agent-shadi-controller -t ioc-sre-agent-shadi:dev', script)
        self.assertIn("FROM ioc-slim-shadi-worker-runtime:dev AS sre-agent-shadi-controller", dockerfile)
        self.assertIn("target: sre-agent-shadi-controller", compose)
        self.assertNotIn("IOC_SHADI_NET_ALLOW:", compose)
        self.assertIn("command: [--role, containment]", compose)

    def test_sre_demo_exposes_fail_closed_and_reset_commands(self):
        root = Path(__file__).parents[1]
        makefile = (root / "Makefile").read_text(encoding="utf-8")
        script = (root / "scripts" / "demo.sh").read_text(encoding="utf-8")

        for target in ("demo-sre-cf-stop", "demo-sre-cf-start", "demo-sre-reset"):
            self.assertIn(f"{target}:", makefile)
        self.assertIn("cf-stop) compose stop ioc-scale-cfn-svc", script)
        self.assertIn("compose up -d --wait --no-deps ioc-scale-cfn-svc", script)
        self.assertIn("compose restart demo-agentbridge", script)
        self.assertIn("TRUNCATE TABLE audit_records", script)

    def test_sre_cf_start_reconnects_agentbridge_after_cfn_is_healthy(self):
        root = Path(__file__).parents[1]
        script = root / "scripts" / "demo.sh"

        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            cfn_deployment = fixture / "ioc-scale-cf-deployment"
            cfn_source = fixture / "ioc-scale-cfn-svc"
            slim = fixture / "ioc-scaling-enforcement-proxy-slimshadi"
            fake_bin = fixture / "bin"
            docker_log = fixture / "docker.log"
            for path in (cfn_deployment, cfn_source, slim, fake_bin):
                path.mkdir()
            (cfn_deployment / ".env").write_text("", encoding="utf-8")
            (cfn_deployment / "docker-compose.yml").write_text("services: {}\n", encoding="utf-8")
            demo_env = fixture / "demo.env"
            demo_env.write_text("DEMO_PLATFORM=linux/arm64\n", encoding="utf-8")
            fake_docker = fake_bin / "docker"
            fake_docker.write_text(
                '#!/bin/sh\nprintf "%s\\n" "$*" >> "$DEMO_DOCKER_LOG"\n',
                encoding="utf-8",
            )
            fake_docker.chmod(0o755)
            env = os.environ | {
                "PATH": f"{fake_bin}:{os.environ['PATH']}",
                "DEMO_CFN_DEPLOYMENT_ROOT": str(cfn_deployment),
                "DEMO_CFN_SOURCE_ROOT": str(cfn_source),
                "DEMO_SLIM_ROOT": str(slim),
                "DEMO_ENV_FILE": str(demo_env),
                "DEMO_DOCKER_LOG": str(docker_log),
            }

            result = subprocess.run(
                ["bash", str(script), "sre", "cf-start"],
                cwd=root,
                env=env,
                text=True,
                capture_output=True,
            )
            docker_calls = docker_log.read_text(encoding="utf-8").splitlines()

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(docker_calls), 2, docker_calls)
        self.assertTrue(docker_calls[0].endswith("up -d --wait --no-deps ioc-scale-cfn-svc"), docker_calls)
        self.assertTrue(docker_calls[1].endswith("restart demo-agentbridge demo-agentbridge-restricted"), docker_calls)

    def test_demo_launcher_and_services_use_the_configured_demo_platform(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demo.sh").read_text(encoding="utf-8")
        sre_compose = (root / "demos" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        financial_compose = (root / "demos" / "financial-assistant" / "compose.yaml").read_text(encoding="utf-8")

        self.assertIn('demo_platform="$(awk', script)
        self.assertIn('docker build --platform "$demo_platform"', script)
        for compose in (sre_compose, financial_compose):
            self.assertIn("platform: ${DEMO_PLATFORM}", compose)
            self.assertRegex(
                compose,
                r"postgres:\n(?:    [^\n]+\n){0,3}    platform: \$\{DEMO_PLATFORM\}",
            )

    def test_demo_containers_use_the_ioc_scale_naming_prefix(self):
        root = Path(__file__).parents[1]
        sre_compose = (root / "demos" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        financial_compose = (root / "demos" / "financial-assistant" / "compose.yaml").read_text(encoding="utf-8")

        for name in ("fake-ce", "bootstrap", "slim-node", "postgres", "controller", "agentbridge", "triage-ui", "remediation", "remediation-sandbox"):
            self.assertIn(f"container_name: ioc-scale-demo-{name}", sre_compose)
        for name in ("fake-ce", "bootstrap", "slim-node", "postgres", "controller", "agentbridge", "a2a-adapter", "chat-ui"):
            self.assertIn(f"container_name: ioc-scale-demo-financial-{name}", financial_compose)

    def test_demo_a2a_adapters_share_the_slim_v1_4_runtime(self):
        root = Path(__file__).parents[1]
        backend_module = (root / "backend" / "go.mod").read_text(encoding="utf-8")
        adapter_module = (root / "demos" / "financial-assistant" / "adapter" / "go.mod").read_text(encoding="utf-8")
        sre_agent_module = (root / "demos" / "agentbridge-sre" / "agent" / "go.mod").read_text(encoding="utf-8")
        adapter_dockerfile = (root / "demos" / "financial-assistant" / "adapter" / "Dockerfile").read_text(encoding="utf-8")
        agentbridge_dockerfile = (root / "demos" / "agentbridge-sre" / "Dockerfile").read_text(encoding="utf-8")

        for module in (backend_module, adapter_module, sre_agent_module):
            self.assertIn("github.com/agntcy/slim-a2a-go v0.2.0", module)
            self.assertIn("github.com/agntcy/slim-bindings-go v1.4.0", module)
            self.assertNotIn("slim-bindings-go/v2", module)
        for dockerfile in (adapter_dockerfile, agentbridge_dockerfile):
            self.assertIn("slim-bindings-go/cmd/slim-bindings-setup", dockerfile)
            self.assertNotIn("slim-bindings-go/v2/cmd/slim-bindings-setup", dockerfile)


if __name__ == "__main__":
    unittest.main()
