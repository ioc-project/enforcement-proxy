#!/usr/bin/env python3
"""Tests for native developer command targets."""

import unittest
import subprocess
import json
import re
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


if __name__ == "__main__":
    unittest.main()
