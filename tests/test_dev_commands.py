#!/usr/bin/env python3
"""Verify native developer command targets."""

import unittest
import subprocess
import json
import os
import re
import secrets
import shutil
import tempfile
from pathlib import Path


class DevCommandsTest(unittest.TestCase):
    def test_sidecar_init_preserves_loaded_plugin_when_republishing(self):
        dockerfile = Path(__file__).parents[1] / "deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar"
        command = json.loads(next(line[4:] for line in dockerfile.read_text().splitlines() if line.startswith("CMD ")))
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "source.so"
            destination = Path(directory) / "plugins"
            source.write_bytes(b"old-loaded-plugin")
            script = command[-1].replace("/etc/sidecar/plugins", str(destination)).replace("cp /ioc_sidecar_core.so ", f"cp {source} ")
            subprocess.run(command[:-1] + [script], check=True)
            plugin = destination / "ioc_sidecar_core.so"
            with plugin.open("rb") as loaded:
                source.write_bytes(b"replacement-plugin")
                subprocess.run(command[:-1] + [script], check=True)
                self.assertEqual(loaded.read(), b"old-loaded-plugin")
            self.assertEqual(plugin.read_bytes(), b"replacement-plugin")

    def test_makefile_exposes_only_the_current_runtime_targets(self):
        makefile = (Path(__file__).parents[1] / "Makefile").read_text(encoding="utf-8")

        self.assertNotIn("enforcement-foundation.yaml", makefile)
        self.assertNotIn("run-dev:", makefile)
        self.assertNotIn("envoy-e2e:", makefile)
        self.assertNotIn("envoy-e2e-mocked:", makefile)
        self.assertIn("python3 -m unittest discover -s tests", makefile)

    def test_enforcement_proxy_runtime_bootstrap_is_a_dedicated_script(self):
        root = Path(__file__).parents[1]
        script = root / "scripts" / "runtime" / "run-enforcement-proxy-runtime.sh"

        self.assertTrue(script.is_file())
        content = script.read_text(encoding="utf-8")
        self.assertIn("enforcement-proxy-runtime/compose.yaml", content)
        self.assertIn("externally available CF endpoint", content)
        self.assertIn("RUNTIME_BUILD", content)
        self.assertNotIn('up --build "$@"', content)
        self.assertIn("RUNTIME_FLAVOR", content)
        self.assertNotIn("ioc-scale-cf-deployment", content)
        self.assertIn("down", content)

    def test_makefile_delegates_enforcement_proxy_runtime_lifecycle_to_script(self):
        makefile = (Path(__file__).parents[1] / "Makefile").read_text(encoding="utf-8")

        self.assertIn("dev:", makefile)
        self.assertNotIn("enforcement-proxy-runtime-up:", makefile)
        self.assertNotIn("enforcement-proxy-runtime-down:", makefile)
        self.assertNotIn("enforcement-proxy-runtime-config:", makefile)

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

        self.assertIn("source: ${SIDECAR_SPEC:-./sidecar-spec.yaml}", compose)
        self.assertIn("target: /etc/sidecar/sidecar-spec.yaml", compose)
        self.assertIn("name: enforcement-proxy-runtime", compose)
        self.assertIn('"spec_path":"/etc/sidecar/sidecar-spec.yaml","direction":"inbound"', envoy)
        self.assertNotIn('"routes"', envoy)
        self.assertNotIn("mas_id=", sample)

    def test_enforcement_proxy_runtime_exposes_the_explorer_via_controller_bff(self):
        root = Path(__file__).parents[1]
        runtime = root / "deployments" / "compose" / "enforcement-proxy-runtime"
        compose = (runtime / "compose.yaml").read_text(encoding="utf-8")
        sample = (runtime / "integration.env.sample").read_text(encoding="utf-8")

        self.assertIn("  frontend:\n", compose)
        self.assertIn("container_name: enforcement-proxy-runtime-frontend", compose)
        self.assertIn("context: ../../../frontend", compose)
        self.assertIn("dockerfile: ../deployments/docker/Dockerfile.enforcement-proxy-frontend", compose)
        self.assertTrue((root / "deployments/docker/Dockerfile.enforcement-proxy-frontend").is_file())
        self.assertFalse((root / "frontend/Dockerfile").exists())
        self.assertIn("PUBLIC_API_BASE_URL: http://127.0.0.1:${BFF_HTTP_PORT:-8082}", compose)
        self.assertIn('"127.0.0.1:${FRONTEND_PORT:-5175}:80"', compose)
        self.assertIn("FRONTEND_PORT=5175", sample)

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

    def test_agentbridge_runtime_requires_operator_owned_mtls_configuration(self):
        root = Path(__file__).parents[1]
        runtime = root / "deployments" / "compose" / "enforcement-proxy-runtime"
        compose = (runtime / "compose.yaml").read_text(encoding="utf-8")
        sample = (runtime / "integration.env.sample").read_text(encoding="utf-8")

        self.assertIn("Dockerfile.ioc-shadi-verifier", compose)
        self.assertIn("SHADI_VERIFIER_TLS_CA_FILE:", compose)
        self.assertIn("SHADI_VERIFIER_TLS_CERT_FILE:", compose)
        self.assertIn("SHADI_VERIFIER_TLS_KEY_FILE:", compose)
        self.assertIn("create_host_path: false", compose)
        self.assertIn("SHADI_VERIFIER_CONFIG_DIR=", sample)
        self.assertNotIn("SLIM_URL", compose)
        self.assertNotIn("SLIM_SOURCE_SECRET", sample)

    def test_enforcement_proxy_runtime_builds_against_the_pinned_cf_contract(self):
        root = Path(__file__).parents[1]
        compose = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "compose.yaml").read_text(encoding="utf-8")
        script = (root / "scripts" / "runtime" / "run-enforcement-proxy-runtime.sh").read_text(encoding="utf-8")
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
            [str(root / "scripts" / "runtime" / "run-enforcement-proxy-runtime.sh"), "--help"],
            cwd=root,
            text=True,
            capture_output=True,
        )

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Usage:", result.stdout)

    def test_private_image_builds_fail_before_docker_without_token(self):
        root = Path(__file__).parents[1]
        for target in ("docker-build-backend", "sidecar-build"):
            result = subprocess.run(["make", target], cwd=root,
                                    env=os.environ | {"GITHUB_TOKEN": ""}, text=True, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("export GITHUB_TOKEN", result.stderr)

    def test_proto_generation_runs_as_the_host_user_with_a_writable_cache(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "proto" / "proto-generate.sh").read_text(encoding="utf-8")

        self.assertIn('--user "$(id -u):$(id -g)"', script)
        self.assertIn("-e HOME=/tmp", script)
        self.assertIn("-e XDG_CACHE_HOME=/tmp/.cache", script)

    def test_demo_launcher_prebuilds_shared_images_before_starting_compose(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demos" / "demo.sh").read_text(encoding="utf-8")

        self.assertIn("build_shared_runtime()", script)
        self.assertNotIn("compose --parallel 1 build", script)
        self.assertIn("compose up -d --no-build --force-recreate", script)
        self.assertIn("compose restart ioc-scale-cfn-svc", script)

    def test_demo_launcher_creates_cfn_audit_database_before_starting_cfn(self):
        root = Path(__file__).parents[1]
        script = root / "scripts" / "demos" / "demo.sh"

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
            override = fixture / "qualification.yaml"
            override.write_text("services: {}\n", encoding="utf-8")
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
                "DEMO_PLATFORM": "linux/amd64",
                "DEMO_COMPOSE_OVERRIDE": str(override),
                "GITHUB_TOKEN": "fixture-token",
                "DEMO_OXP_API_IMAGE": "fixture-published-oxp",
            }

            result = subprocess.run(
                ["bash", str(script), "sre", "up"],
                cwd=root,
                env=env,
                text=True,
                capture_output=True,
            )
            docker_calls = docker_log.read_text(encoding="utf-8").splitlines()

        self.assertEqual(result.returncode, 0, result.stderr)
        builds = [call for call in docker_calls if call.startswith("build ")]
        self.assertTrue(builds)
        self.assertTrue(all("--platform linux/amd64" in call for call in builds))
        self.assertTrue(all(f"-f {override}" in call for call in docker_calls if call.startswith("compose ") and call != "compose version"))
        database_start = next(i for i, call in enumerate(docker_calls) if call.endswith("up -d --wait ioc-scale-db"))
        database_create = next(i for i, call in enumerate(docker_calls) if "CREATE DATABASE cfn_audit" in call)
        demo_start = next(i for i, call in enumerate(docker_calls) if "up -d --no-build --force-recreate demo-triage-ui" in call)
        last_build = max(i for i, call in enumerate(docker_calls) if call.startswith("build "))
        self.assertLess(last_build, database_start)
        self.assertLess(database_start, database_create)
        self.assertLess(database_create, demo_start)

    def test_demos_do_not_require_the_sibling_poc_checkout(self):
        root = Path(__file__).parents[1]
        script = root / "scripts" / "demos" / "demo.sh"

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

        self.assertEqual(sre.returncode, 0, sre.stderr)
        self.assertEqual(financial.returncode, 0, financial.stderr)

    def test_sre_demo_builds_and_runs_remediation_in_shadi(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demos" / "demo.sh").read_text(encoding="utf-8")
        compose = (root / "demos" / "docker-compose" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        dockerfile = (root / "demos" / "docker-compose" / "agentbridge-sre" / "Dockerfile").read_text(encoding="utf-8")

        self.assertNotIn('ioc-slim-shadi-worker-runtime', script)
        self.assertIn('--target sre-agent-shadi-controller -t ioc-sre-agent-shadi:dev', script)
        self.assertIn("FROM ioc-demo-shadi-host:dev AS sre-agent-shadi-controller", dockerfile)
        self.assertIn("image: ioc-sre-agent-shadi:dev", compose)
        self.assertNotIn("IOC_SHADI_NET_ALLOW:", compose)
        self.assertIn("command: [--role, containment]", compose)

    def test_sre_demo_exposes_fail_closed_and_reset_commands(self):
        root = Path(__file__).parents[1]
        makefile = (root / "Makefile").read_text(encoding="utf-8")
        script = (root / "scripts" / "demos" / "demo.sh").read_text(encoding="utf-8")

        self.assertIn("demo:", makefile)
        self.assertIn("cf-stop) compose stop ioc-scale-cfn-svc", script)
        self.assertIn("compose up -d --wait --no-deps ioc-scale-cfn-svc", script)
        self.assertIn("compose restart demo-verifier", script)
        self.assertIn("TRUNCATE TABLE audit_records", script)

    def test_sre_cf_start_reconnects_agentbridge_after_cfn_is_healthy(self):
        root = Path(__file__).parents[1]
        script = root / "scripts" / "demos" / "demo.sh"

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
        self.assertTrue(docker_calls[1].endswith("restart demo-verifier"), docker_calls)

    def test_demo_launcher_and_services_use_the_configured_demo_platform(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demos" / "demo.sh").read_text(encoding="utf-8")
        sre_compose = (root / "demos" / "docker-compose" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        financial_compose = (root / "demos" / "docker-compose" / "financial-assistant" / "compose.yaml").read_text(encoding="utf-8")

        self.assertIn('demo_platform="${DEMO_PLATFORM:-$(awk', script)
        self.assertIn('docker build --platform "$demo_platform"', script)
        for compose in (sre_compose, financial_compose):
            self.assertIn("platform: ${DEMO_PLATFORM}", compose)
        common = (root / "demos/shared/compose/compose.yaml").read_text()
        self.assertIn("oxp-clickhouse-init:\n        condition: service_completed_successfully", common)
        self.assertRegex(common, r"postgres:\n(?:    [^\n]+\n){0,3}    platform: \$\{DEMO_PLATFORM\}")

    def test_demo_containers_do_not_keep_the_middle_relay(self):
        root = Path(__file__).parents[1]
        sre_compose = (root / "demos" / "docker-compose" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        financial_compose = (root / "demos" / "docker-compose" / "financial-assistant" / "compose.yaml").read_text(encoding="utf-8")

        for compose in (sre_compose, financial_compose):
            self.assertNotIn("demo-agentbridge:", compose)
            self.assertNotIn("demo-slim:", compose)

    def test_noa_authorization_alias_is_private_to_its_hosts(self):
        root = Path(__file__).parents[1]
        compose = (root / "demos/docker-compose/noa/compose/compose.shadi.yaml").read_text()
        self.assertIn("  noa-verifier:\n", compose)
        self.assertNotIn("  demo-verifier:\n", compose)
        self.assertIn("default: {aliases: [demo-verifier]}", compose)

    def test_demo_go_adapters_use_private_ipc_not_native_slim(self):
        root = Path(__file__).parents[1]
        backend_module = (root / "backend" / "go.mod").read_text(encoding="utf-8")
        adapter_module = (root / "demos" / "docker-compose" / "financial-assistant" / "adapter" / "go.mod").read_text(encoding="utf-8")
        sre_agent_module = (root / "demos" / "docker-compose" / "agentbridge-sre" / "agent" / "go.mod").read_text(encoding="utf-8")
        adapter_dockerfile = (root / "demos" / "docker-compose" / "financial-assistant" / "adapter" / "Dockerfile").read_text(encoding="utf-8")
        agentbridge_dockerfile = (root / "demos" / "docker-compose" / "agentbridge-sre" / "Dockerfile").read_text(encoding="utf-8")

        for module in (adapter_module, sre_agent_module):
            self.assertIn("demos/hostipc", module)
            self.assertNotIn("github.com/agntcy/slim", module)
        for dockerfile in (adapter_dockerfile, agentbridge_dockerfile):
            self.assertNotIn("slim-bindings-setup", dockerfile)


class FinancialAdapterTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(__file__).parents[1]
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        path = Path(self.tmp.name)
        sample = path / "noa-sample"
        sample.mkdir()
        (path / ".env").write_text("")
        (path / "demo.env").write_text("DEMO_PLATFORM=linux/arm64\n")
        (path / "docker-compose.yml").write_text("services: {}\n")
        self.log = path / "calls.jsonl"
        docker = path / "docker"
        docker.write_text('''#!/usr/bin/env python3
import json, os, sys
with open(os.environ["DOCKER_CALL_LOG"], "a") as f:
    f.write(json.dumps({"args": sys.argv[1:], "profiles": os.environ.get("COMPOSE_PROFILES")})+"\\n")
if "ps" in sys.argv:
    print(os.environ.get("EXISTING_SERVICES", ""))
    sys.exit(int(os.environ.get("PS_EXIT", "0")))
''')
        docker.chmod(0o755)
        self.env = dict(os.environ, PATH=str(path)+os.pathsep+os.environ["PATH"],
                        DEMO_CFN_DEPLOYMENT_ROOT=str(path), DEMO_CFN_SOURCE_ROOT=str(path),
                        DEMO_ENV_FILE=str(path / "demo.env"), DOCKER_CALL_LOG=str(self.log),
                        GITHUB_TOKEN="fixture-token", COMPOSE_PROFILES="*",
                        DEMO_OXP_API_IMAGE="fixture-published-oxp")
        self.env["NOA_SAMPLE_SOURCE"] = str(sample)
        for key in ("ADAPTER", "COMPOSE_ADAPTER", "DEMO_COMPOSE_OVERRIDE", "EXISTING_SERVICES", "PS_EXIT"):
            self.env.pop(key, None)

    def launch(self, action, adapter=None, demo="financial"):
        self.log.unlink(missing_ok=True)
        env = self.env.copy()
        if adapter is not None:
            env["ADAPTER"] = adapter
        result = subprocess.run(["bash", str(self.root / "scripts/demos/demo.sh"), demo, action],
                                env=env, capture_output=True, text=True)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return result, calls

    def test_invalid_adapter_and_unsupported_demo_fail_before_docker(self):
        for adapter, demo in (("both", "financial"), ("envoy", "unknown")):
            result, calls = self.launch("up", adapter, demo)
            self.assertEqual(result.returncode, 2)
            self.assertFalse(calls)

    def test_hosted_envoy_launches_select_only_the_http_overlays(self):
        for demo in ('sre',):
            result, calls = self.launch('config', 'envoy', demo)
            self.assertEqual(result.returncode, 0, result.stderr)
            files = calls[-1]['args']
            self.assertTrue(any(p.endswith('/shared/compose/compose.envoy.yaml') for p in files))
            self.assertTrue(any(p.endswith('/compose.envoy.yaml') and '/shared/' not in p for p in files))
            self.assertFalse(any('/shadi-host/' in p or p.endswith('/compose.shadi.yaml') for p in files))

    def test_up_waits_for_oxp_readiness_before_announcing_ready(self):
        result, calls = self.launch('up', 'envoy', 'noa')
        self.assertEqual(result.returncode, 0, result.stderr)
        ready = [c for c in calls if c['args'][-5:] == ['up', '-d', '--wait', '--no-deps', 'oxp-api']]
        self.assertEqual(len(ready), 1)

    def test_only_selected_adapter_is_built_and_default_is_shadi(self):
        for adapter in (None, "envoy"):
            result, calls = self.launch("build", adapter)
            self.assertEqual(result.returncode, 0, result.stderr)
            builds = "\n".join(" ".join(c["args"]) for c in calls)
            self.assertIn("runtime-controller", builds)
            self.assertIn("enforcement-proxy-frontend", builds)
            if adapter == "envoy":
                self.assertIn("runtime-sidecar", builds)
                self.assertIn("traceparent-wasm", builds)
                self.assertNotIn("Dockerfile.ioc-shadi-verifier", builds)
                self.assertNotIn("shared/shadi-host/Dockerfile", builds)
            else:
                self.assertIn("Dockerfile.ioc-shadi-verifier", builds)
                self.assertNotIn("runtime-sidecar", builds)

    def test_switch_removes_only_financial_path_preserving_shared_services_and_data(self):
        shared = {"controller", "postgres", "demo-fake-ce", "ioc-scale-cfn-svc", "unrelated"}
        common = {"loan-advisor", "credit-bureau-agent", "fraud-agent", "financial-a2a-adapter", "demo-chat-ui"}
        for adapter, previous in (("envoy", {"financial-ui", "demo-verifier", "demo-credentials"}),
                                  ("shadi", {"envoy", "sidecar-init", "traceparent-init", "envoy-credentials"})):
            self.env["EXISTING_SERVICES"] = "\n".join(shared | common | previous)
            result, calls = self.launch("up", adapter)
            self.assertEqual(result.returncode, 0, result.stderr)
            removed = {c["args"][-1] for c in calls if "rm" in c["args"]}
            self.assertEqual(removed, common | previous)
            for call in calls:
                self.assertNotIn("--volumes", call["args"])
                self.assertNotIn("--remove-orphans", call["args"])
                if call["args"][0] == "compose":
                    self.assertEqual(call["profiles"], "")
            last_remove = max(i for i, c in enumerate(calls) if "rm" in c["args"])
            first_start = min(i for i, c in enumerate(calls) if "up" in c["args"])
            self.assertLess(last_remove, first_start)

    def test_failed_inventory_never_starts_or_removes_services(self):
        self.env["PS_EXIT"] = "1"
        result, calls = self.launch("up", "envoy")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any("up" in c["args"] or "rm" in c["args"] for c in calls))

    def test_down_cleans_both_known_adapter_paths_without_deleting_volumes(self):
        self.env["EXISTING_SERVICES"] = "envoy\nfinancial-ui\ncontroller\n"
        result, calls = self.launch("down")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual({c["args"][-1] for c in calls if "rm" in c["args"]}, {"envoy", "financial-ui"})
        self.assertEqual(calls[-1]["args"][-1], "down")
        self.assertTrue(all("--volumes" not in c["args"] for c in calls))


class RuntimeFlavorTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(__file__).parents[1]
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.path = Path(self.tmp.name)
        self.env_file = self.path / "runtime.env"
        self.env_file.write_text("GITHUB_TOKEN=fixture-build-token\nCOMPOSE_PROFILES=envoy,agentbridge\n")
        self.spec = self.path / "custom-spec.yaml"
        self.log = self.path / "calls.jsonl"
        docker = self.path / "docker"
        docker.write_text('''#!/usr/bin/env python3
import json, os, sys
with open(os.environ["DOCKER_CALL_LOG"], "a") as f:
    f.write(json.dumps({"args":sys.argv[1:],"profiles":os.environ.get("COMPOSE_PROFILES"),"spec":os.environ.get("SIDECAR_SPEC")})+"\\n")
if "--format" in sys.argv:
    print(os.environ.get("CONFIG_MODEL", json.dumps({"services": {}, "networks": {}})))
if "network" in sys.argv:
    sys.exit(int(os.environ.get("NETWORK_EXIT", "0")))
if "ps" in sys.argv:
    print(os.environ.get("EXISTING_SERVICES", ""))
    sys.exit(int(os.environ.get("PS_EXIT", "0")))
''')
        docker.chmod(0o755)
        self.env = dict(os.environ, PATH=str(self.path)+os.pathsep+os.environ["PATH"], RUNTIME_ENV=str(self.env_file), SIDECAR_SPEC=str(self.spec), DOCKER_CALL_LOG=str(self.log), COMPOSE_PROFILES="*")
        for key in ("DEV_ADAPTER", "DEV_INFRA", "DEV_BUILD", "RUNTIME_FLAVOR", "RUNTIME_BUILD", "RUNTIME_WAIT_TIMEOUT", "GITHUB_TOKEN", "EXISTING_SERVICES", "PS_EXIT", "CONFIG_MODEL", "NETWORK_EXIT"):
            self.env.pop(key, None)

    def test_make_dev_defaults_to_shadi_and_reuses_images_when_build_false(self):
        result = subprocess.run(["make", "dev", "action=config", "build=false"], cwd=self.root,
                                env=self.env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()]
        self.assertEqual(calls[-1]["args"][-3:], ["--profile", "agentbridge", "config"])

    def test_make_dev_build_flag_controls_selected_startup(self):
        for build in ("true", "false"):
            self.log.unlink(missing_ok=True)
            result = subprocess.run(["make", "dev", "action=up", "build=" + build], cwd=self.root,
                                    env=self.env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            calls = [json.loads(line) for line in self.log.read_text().splitlines()]
            self.assertEqual("--build" in calls[-1]["args"], build == "true")
            self.assertIn("agentbridge", calls[-1]["args"])

    def test_public_adapter_and_invalid_infra_are_validated(self):
        self.env["DEV_ADAPTER"] = "envoy"
        self.spec.write_text("routes: []\n")
        result, calls = self.run_script("config")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("envoy", calls[-1]["args"])
        self.log.unlink()
        self.env["DEV_INFRA"] = "k8s"
        result, calls = self.run_script("up")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(calls, [])

    def test_status_and_logs_need_neither_adapter_spec_nor_build_token(self):
        for action, suffix in (("status", ["ps", "--all"]), ("logs", ["logs", "--follow", "--tail", "100"])):
            with self.subTest(action=action):
                result, calls = self.run_script(action)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls[-1]["args"][-len(suffix):], suffix)
                self.assertIn("*", calls[-1]["args"])

    def test_down_refuses_volume_deletion(self):
        result, calls = self.run_script("down", "--volumes")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(calls, [])

    def test_build_requires_token_and_selects_only_one_adapter(self):
        result, calls = self.run_script("build", flavor="agentbridge")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-3:], ["--profile", "agentbridge", "build"])
        self.env_file.write_text("")
        self.log.unlink()
        result, calls = self.run_script("build", flavor="agentbridge")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(calls, [])

    def test_doctor_checks_missing_verifier_files_without_starting_services(self):
        self.env["CONFIG_MODEL"] = json.dumps({"services": {"agentbridge": {"volumes": [
            {"type": "bind", "source": str(self.path), "target": "/run/shadi-verifier"}]}}, "networks": {}})
        result, calls = self.run_script("doctor", flavor="agentbridge")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("config.json", result.stderr)
        self.assertTrue(all("up" not in call["args"] for call in calls))

    def test_doctor_checks_external_network_without_printing_config_secrets(self):
        self.env["CONFIG_MODEL"] = json.dumps({"services": {}, "networks": {"cf": {"external": True, "name": "fixture-cf"}}, "secret": "never-print-me"})
        result, calls = self.run_script("doctor", flavor="agentbridge")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"], ["network", "inspect", "fixture-cf"])
        self.assertNotIn("never-print-me", result.stdout + result.stderr)
        self.env["NETWORK_EXIT"] = "1"
        result, calls = self.run_script("doctor", flavor="agentbridge")
        self.assertNotEqual(result.returncode, 0)

    def test_up_waits_with_bounded_timeout_and_rejects_invalid_values(self):
        self.env["RUNTIME_WAIT_TIMEOUT"] = "45"
        result, calls = self.run_script("up", flavor="agentbridge")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-3:], ["--wait", "--wait-timeout", "45"])
        self.log.unlink()
        self.env["RUNTIME_WAIT_TIMEOUT"] = "0"
        result, calls = self.run_script("up", flavor="agentbridge")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(calls, [])

    def run_script(self, action, *args, flavor=None):
        env = dict(self.env)
        if flavor is not None:
            env["RUNTIME_FLAVOR"] = flavor
        result = subprocess.run([str(self.root / "scripts/runtime/run-enforcement-proxy-runtime.sh"), action, *args], env=env, capture_output=True, text=True)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return result, calls

    def test_selection_is_explicit_and_single(self):
        for flavor in (None, "", "both", "envoy,agentbridge", "*"):
            with self.subTest(flavor=flavor):
                result, calls = self.run_script("up", flavor=flavor)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertIn("RUNTIME_FLAVOR", result.stderr)
                self.assertEqual(calls, [])

    def test_flavor_from_env_file_and_shell_override(self):
        self.env_file.write_text('RUNTIME_FLAVOR="agentbridge" # local choice\n')
        result, calls = self.run_script("up")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("agentbridge", calls[-1]["args"])
        self.spec.write_text("routes: []\n")
        result, calls = self.run_script("config", flavor="envoy")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-3:], ["--profile", "envoy", "config"])
        result, _ = self.run_script("up", flavor="")
        self.assertEqual(result.returncode, 2)

    def test_env_flavor_is_literal_and_validated(self):
        for value in ("both", "envoy,agentbridge", "$(touch sentinel)"):
            self.env_file.write_text("RUNTIME_FLAVOR=" + value + "\n")
            result, calls = self.run_script("up")
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertEqual(calls, [])
        self.env_file.write_text("export RUNTIME_FLAVOR = 'envoy'  # first\r\n RUNTIME_FLAVOR = agentbridge\r\n")
        result, calls = self.run_script("up")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("agentbridge", calls[-1]["args"])

    def test_agentbridge_needs_no_sidecar_spec_and_neutralizes_inherited_profiles(self):
        result, calls = self.run_script("up", flavor="agentbridge")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-5:], ["up", "-d", "--wait", "--wait-timeout", "120"])
        self.assertEqual(calls[-1]["args"][calls[-1]["args"].index("--profile")+1], "agentbridge")
        self.assertTrue(all(call["profiles"] == "" for call in calls))

    def test_envoy_requires_and_mounts_selected_spec(self):
        result, calls = self.run_script("up", flavor="envoy")
        self.assertEqual(result.returncode, 2)
        self.assertIn(str(self.spec), result.stderr)
        self.assertEqual(calls, [])
        self.spec.write_text("routes: []\n")
        result, calls = self.run_script("up", flavor="envoy")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["spec"], str(self.spec))
        self.assertEqual(calls[-1]["args"][calls[-1]["args"].index("--profile")+1], "envoy")

    def test_switch_refuses_existing_other_flavor_including_stopped_containers(self):
        self.spec.write_text("routes: []\n")
        for flavor, existing in (("agentbridge", "envoy"), ("agentbridge", "sidecar-installer"), ("envoy", "agentbridge")):
            with self.subTest(flavor=flavor, existing=existing):
                self.log.unlink(missing_ok=True)
                self.env["EXISTING_SERVICES"] = "postgres\ncontroller\n"+existing
                result, calls = self.run_script("up", flavor=flavor)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertIn("down", result.stderr)
                self.assertEqual(len(calls), 1)
                self.assertIn("--all", calls[0]["args"])
                self.assertNotIn("up", calls[0]["args"])

    def test_status_failure_never_starts_runtime(self):
        self.env["PS_EXIT"] = "1"
        result, calls = self.run_script("up", flavor="agentbridge")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(len(calls), 1)
        self.assertIn("ps", calls[0]["args"])

    def test_up_cannot_target_another_service(self):
        result, calls = self.run_script("up", "envoy", flavor="agentbridge")
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertEqual(calls, [])

    def test_config_is_offline_and_down_covers_all_profiles_without_selection(self):
        result, calls = self.run_script("config", "--services", flavor="agentbridge")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0]["args"][-2:], ["config", "--services"])
        self.log.unlink()
        result, calls = self.run_script("down")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("*", calls[0]["args"])
        self.assertNotIn("--volumes", calls[0]["args"])
        self.assertEqual(calls[0]["args"][-1], "down")

    def test_build_uses_only_selected_profile(self):
        self.env["RUNTIME_BUILD"] = "1"
        result, calls = self.run_script("up", flavor="agentbridge")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-6:], ["up", "-d", "--wait", "--wait-timeout", "120", "--build"])


class ComposeFlavorGraphTest(unittest.TestCase):
    def test_rendered_profiles_have_only_their_own_adapter_and_dependencies(self):
        if not shutil.which("docker"):
            self.skipTest("Docker Compose CLI required for offline graph validation")
        root = Path(__file__).parents[1]
        runtime = root / "deployments/compose/enforcement-proxy-runtime"
        env = dict(os.environ, COMPOSE_PROFILES="", DB_PASSWORD=secrets.token_hex(32))
        common = {"postgres", "controller", "frontend"}
        for flavor, expected in ((None, common), ("agentbridge", common | {"agentbridge"}), ("envoy", common | {"envoy", "sidecar-installer", "traceparent-wasm-installer", "upstream"})):
            with self.subTest(flavor=flavor):
                command = ["docker", "compose", "--env-file", str(runtime / "integration.env.sample"), "-f", str(runtime / "compose.yaml")]
                if flavor:
                    command += ["--profile", flavor]
                result = subprocess.run(command+["config", "--format", "json"], env=env, text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                model = json.loads(result.stdout)
                self.assertEqual(set(model["services"]), expected)
                self.assertEqual(set(model["services"]["frontend"]["depends_on"]), {"controller"})
                for service in model["services"].values():
                    self.assertTrue(set(service.get("depends_on", {})).issubset(expected))


if __name__ == "__main__":
    unittest.main()
