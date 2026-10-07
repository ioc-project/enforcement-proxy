#!/usr/bin/env python3
"""Tests for native developer command targets."""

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
    def test_noa_internal_profile_rejects_envoy_instead_of_silently_using_shadi(self):
        root = Path(__file__).parents[1]
        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            (fixture / '.env').write_text('')
            result = subprocess.run(['bash', str(root / 'scripts/demo-noa-a2a.sh'), 'config'],
                env=os.environ | {'ADAPTER': 'envoy', 'DEMO_CFN_DEPLOYMENT_ROOT': directory,
                                  'NOA_A2A_SAMPLE_ROOT': directory, 'DEMO_CREDENTIALS': directory},
                capture_output=True, text=True)
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertIn('supports ADAPTER=shadi only', result.stderr)

    def test_hosted_sre_initializes_oxp_before_enforcement_without_build(self):
        root = Path(__file__).parents[1]
        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            deployment = fixture / 'deployment'
            source = fixture / 'source'
            deployment.mkdir()
            source.mkdir()
            (deployment / '.env').write_text('')
            (deployment / 'docker-compose.yml').write_text('services: {}\n')
            demo_env = fixture / 'demo.env'
            demo_env.write_text('DEMO_PLATFORM=linux/arm64\n')
            fake_bin = fixture / 'bin'
            fake_bin.mkdir()
            log = fixture / 'docker.log'
            docker = fake_bin / 'docker'
            docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DEMO_DOCKER_LOG"\n')
            docker.chmod(0o755)
            env = os.environ | {'PATH': f"{fake_bin}:{os.environ['PATH']}",
                'DEMO_CFN_DEPLOYMENT_ROOT': str(deployment), 'DEMO_CFN_SOURCE_ROOT': str(source),
                'DEMO_ENV_FILE': str(demo_env), 'DEMO_CREDENTIALS': str(fixture / 'credentials'),
                'DEMO_SKIP_BUILD': 'true', 'DEMO_DOCKER_LOG': str(log)}
            for adapter, service in [('shadi', 'demo-agentbridge'), ('envoy', 'demo-envoy')]:
                with self.subTest(adapter=adapter):
                    log.write_text('')
                    result = subprocess.run(['bash', str(root / 'scripts/demo.sh'), 'sre', 'up'],
                        env=env | {'ADAPTER': adapter}, capture_output=True, text=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    calls = log.read_text().splitlines()
                    self.assertFalse(any(call.startswith('build ') for call in calls))
                    init = next(i for i, call in enumerate(calls) if call.endswith('run --rm oxp-clickhouse-init'))
                    start = next(i for i, call in enumerate(calls) if call.endswith('up -d --no-deps --remove-orphans --force-recreate ' + service))
                    self.assertLess(init, start)
                    self.assertTrue(all('compose.' + adapter + '.yaml' in call for call in calls if call.startswith('compose ')))
                    self.assertFalse(any('down -v' in call for call in calls))
                    if adapter == 'envoy':
                        self.assertFalse(any(call.endswith('demo-agentbridge') for call in calls))

    def test_financial_initializes_oxp_before_starting_enforcement(self):
        root = Path(__file__).parents[1]
        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            deployment = fixture / 'deployment'
            deployment.mkdir()
            (deployment / '.env').write_text('')
            (deployment / 'docker-compose.yml').write_text('services: {}\n')
            demo_env = fixture / 'demo.env'
            demo_env.write_text('DEMO_PLATFORM=linux/arm64\n')
            fake_bin = fixture / 'bin'
            fake_bin.mkdir()
            log = fixture / 'docker.log'
            docker = fake_bin / 'docker'
            docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DEMO_DOCKER_LOG"\n')
            docker.chmod(0o755)
            env = os.environ | {
                'PATH': f"{fake_bin}:{os.environ['PATH']}",
                'DEMO_CFN_DEPLOYMENT_ROOT': str(deployment),
                'DEMO_ENV_FILE': str(demo_env),
                'DEMO_CREDENTIALS': str(fixture / 'credentials'),
                'DEMO_SKIP_BUILD': 'true', 'DEMO_DOCKER_LOG': str(log),
            }
            result = subprocess.run(['bash', str(root / 'scripts/demo-financial.sh'), 'up'],
                                    env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            calls = log.read_text().splitlines()
            init = next((i for i, call in enumerate(calls) if call.endswith('run --rm oxp-clickhouse-init')), None)
            self.assertIsNotNone(init, 'OXP schema initializer was not run')
            enforcement = next(i for i, call in enumerate(calls)
                               if call.endswith('up -d --no-build --wait ioc-scale-cfn-svc postgres controller demo-fake-ce'))
            self.assertLess(init, enforcement)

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
        self.assertIn("RUNTIME_FLAVOR", content)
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

    def test_hosted_runtime_requires_hook_mtls(self):
        root = Path(__file__).parents[1]
        runtime = root / "deployments" / "compose" / "enforcement-proxy-runtime"
        compose = (runtime / "compose.yaml").read_text(encoding="utf-8")
        sample = (runtime / "integration.env.sample").read_text(encoding="utf-8")

        self.assertIn("SHADI_HOOK_TLS_CA_FILE: /credentials/ca.crt", compose)
        self.assertIn("SHADI_HOOK_CREDENTIALS_DIR=", sample)
        self.assertNotIn("AGENTBRIDGE_IMAGE", compose)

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
        self.assertIn('if [ "${DEMO_SKIP_BUILD:-false}" != true ]; then', script)
        self.assertIn("compose up -d --no-deps --force-recreate", script)
        self.assertIn("compose restart ioc-scale-cfn-svc", script)

    def test_demo_launcher_creates_cfn_audit_database_before_starting_cfn(self):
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
                "GITHUB_TOKEN": "fixture-token",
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
        database_start = next(i for i, call in enumerate(docker_calls) if call.endswith("up -d --wait ioc-scale-db"))
        database_create = next(i for i, call in enumerate(docker_calls) if "CREATE DATABASE cfn_audit" in call)
        demo_start = next(i for i, call in enumerate(docker_calls) if call.endswith("up -d --no-build --wait ioc-scale-cfn-svc postgres controller demo-fake-ce"))
        self.assertLess(database_start, database_create)
        self.assertLess(database_create, demo_start)

    def test_hosted_demos_do_not_require_the_slimshadi_checkout(self):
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

        self.assertEqual(sre.returncode, 0, sre.stderr)
        self.assertEqual(financial.returncode, 0, financial.stderr)
        self.assertNotIn(str(missing_slim), sre.stderr)
        self.assertNotIn(str(missing_slim), financial.stderr)

    def test_sre_demo_builds_and_runs_remediation_in_shadi(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demo.sh").read_text(encoding="utf-8")
        compose = (root / "demos" / "shadi" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        dockerfile = (root / "demos" / "shadi" / "agentbridge-sre" / "Dockerfile").read_text(encoding="utf-8")

        self.assertIn('demos/shared/shadi-host/Dockerfile', script)
        self.assertIn('ioc-demo-shadi-host:dev', compose)
        self.assertNotIn("IOC_SHADI_NET_ALLOW:", compose)
        self.assertIn("command: [python, /agent/hosted_api.py, sre, containment]", compose)

    def test_sre_demo_exposes_fail_closed_and_reset_commands(self):
        root = Path(__file__).parents[1]
        makefile = (root / "Makefile").read_text(encoding="utf-8")
        script = (root / "scripts" / "demo.sh").read_text(encoding="utf-8")

        for target in ("demo-sre-cf-stop", "demo-sre-cf-start", "demo-sre-reset"):
            self.assertIn(f"{target}:", makefile)
        self.assertIn("cf-stop) compose stop ioc-scale-cfn-svc", script)
        self.assertIn("compose up -d --wait --no-deps ioc-scale-cfn-svc", script)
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
        self.assertTrue(docker_calls[1].endswith("restart demo-agentbridge"), docker_calls)

    def test_demo_launcher_and_services_use_the_configured_demo_platform(self):
        root = Path(__file__).parents[1]
        script = (root / "scripts" / "demo.sh").read_text(encoding="utf-8")
        sre_compose = (root / "demos" / "shadi" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        financial_compose = (root / "demos" / "shadi" / "financial-assistant" / "compose.yaml").read_text(encoding="utf-8")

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
        sre_compose = (root / "demos" / "shadi" / "agentbridge-sre" / "compose.yaml").read_text(encoding="utf-8")
        financial_compose = (root / "demos" / "shadi" / "financial-assistant" / "compose.yaml").read_text(encoding="utf-8")

        for name in ("fake-ce", "bootstrap", "config", "postgres", "controller", "agentbridge", "triage-ui", "remediation", "remediation-sandbox"):
            self.assertIn(f"container_name: ioc-scale-demo-{name}", sre_compose)
        financial_script = (root / "scripts/demo-financial.sh").read_text(encoding="utf-8")
        self.assertIn('COMPOSE_PROJECT_NAME:-ioc-financial-enforcement', financial_script)
        self.assertIn('container_name: ioc-scale-demo-financial-controller', financial_compose)

    def test_demo_a2a_adapters_share_the_slim_v1_4_runtime(self):
        root = Path(__file__).parents[1]
        backend_module = (root / "backend" / "go.mod").read_text(encoding="utf-8")
        sre_agent_module = (root / "demos" / "shadi" / "agentbridge-sre" / "agent" / "go.mod").read_text(encoding="utf-8")
        agentbridge_dockerfile = (root / "demos" / "shadi" / "agentbridge-sre" / "Dockerfile").read_text(encoding="utf-8")

        for module in (backend_module, sre_agent_module):
            self.assertIn("github.com/agntcy/slim-a2a-go v0.2.0", module)
            self.assertIn("github.com/agntcy/slim-bindings-go v1.4.0", module)
            self.assertNotIn("slim-bindings-go/v2", module)
        for dockerfile in (agentbridge_dockerfile,):
            self.assertIn("slim-bindings-go/cmd/slim-bindings-setup", dockerfile)
            self.assertNotIn("slim-bindings-go/v2/cmd/slim-bindings-setup", dockerfile)


class RuntimeFlavorTest(unittest.TestCase):
    def test_retired_relay_selector_is_rejected(self):
        result, calls = self.run_script("up", flavor="agentbridge")
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertEqual(calls, [])

    def setUp(self):
        self.root = Path(__file__).parents[1]
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.path = Path(self.tmp.name)
        self.env_file = self.path / "runtime.env"
        self.env_file.write_text("GITHUB_TOKEN=fixture-build-token\nCOMPOSE_PROFILES=envoy,shadi\n")
        self.spec = self.path / "custom-spec.yaml"
        self.log = self.path / "calls.jsonl"
        docker = self.path / "docker"
        docker.write_text('''#!/usr/bin/env python3
import json, os, sys
with open(os.environ["DOCKER_CALL_LOG"], "a") as f:
    f.write(json.dumps({"args":sys.argv[1:],"profiles":os.environ.get("COMPOSE_PROFILES"),"spec":os.environ.get("SIDECAR_SPEC")})+"\\n")
if "ps" in sys.argv:
    print(os.environ.get("EXISTING_SERVICES", ""))
    sys.exit(int(os.environ.get("PS_EXIT", "0")))
''')
        docker.chmod(0o755)
        self.env = dict(os.environ, PATH=str(self.path)+os.pathsep+os.environ["PATH"], RUNTIME_ENV=str(self.env_file), SIDECAR_SPEC=str(self.spec), DOCKER_CALL_LOG=str(self.log), COMPOSE_PROFILES="*")
        for key in ("RUNTIME_FLAVOR", "RUNTIME_BUILD", "GITHUB_TOKEN", "EXISTING_SERVICES", "PS_EXIT"):
            self.env.pop(key, None)

    def run_script(self, action, *args, flavor=None):
        env = dict(self.env)
        if flavor is not None:
            env["RUNTIME_FLAVOR"] = flavor
        result = subprocess.run([str(self.root / "scripts/run-enforcement-proxy-runtime.sh"), action, *args], env=env, capture_output=True, text=True)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return result, calls

    def test_selection_is_explicit_and_single(self):
        for flavor in (None, "", "both", "envoy,shadi", "*"):
            with self.subTest(flavor=flavor):
                result, calls = self.run_script("up", flavor=flavor)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertIn("RUNTIME_FLAVOR", result.stderr)
                self.assertEqual(calls, [])

    def test_flavor_from_env_file_and_shell_override(self):
        self.env_file.write_text('RUNTIME_FLAVOR="shadi" # local choice\n')
        result, calls = self.run_script("up")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("shadi", calls[-1]["args"])
        self.spec.write_text("routes: []\n")
        result, calls = self.run_script("config", flavor="envoy")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-3:], ["--profile", "envoy", "config"])
        result, _ = self.run_script("up", flavor="")
        self.assertEqual(result.returncode, 2)

    def test_env_flavor_is_literal_and_validated(self):
        for value in ("both", "envoy,shadi", "$(touch sentinel)"):
            self.env_file.write_text("RUNTIME_FLAVOR=" + value + "\n")
            result, calls = self.run_script("up")
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertEqual(calls, [])
        self.env_file.write_text("export RUNTIME_FLAVOR = 'envoy'  # first\r\n RUNTIME_FLAVOR = shadi\r\n")
        result, calls = self.run_script("up")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("shadi", calls[-1]["args"])

    def test_shadi_needs_no_sidecar_spec_and_neutralizes_inherited_profiles(self):
        result, calls = self.run_script("up", flavor="shadi")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-2:], ["up", "-d"])
        self.assertEqual(calls[-1]["args"][calls[-1]["args"].index("--profile")+1], "shadi")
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
        for flavor, existing in (("shadi", "envoy"), ("shadi", "sidecar-installer"), ("envoy", "shadi-hooks")):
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
        result, calls = self.run_script("up", flavor="shadi")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(len(calls), 1)
        self.assertIn("ps", calls[0]["args"])

    def test_up_cannot_target_another_service(self):
        result, calls = self.run_script("up", "envoy", flavor="shadi")
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertEqual(calls, [])

    def test_config_is_offline_and_down_covers_all_profiles_without_selection(self):
        result, calls = self.run_script("config", "--services", flavor="shadi")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0]["args"][-2:], ["config", "--services"])
        self.log.unlink()
        result, calls = self.run_script("down")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("*", calls[0]["args"])
        self.assertNotIn("--volumes", calls[0]["args"])
        self.assertEqual(calls[0]["args"][-2:], ["down", "--remove-orphans"])

    def test_build_uses_only_selected_profile(self):
        self.env["RUNTIME_BUILD"] = "1"
        result, calls = self.run_script("up", flavor="shadi")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[-1]["args"][-3:], ["up", "-d", "--build"])


class ComposeFlavorGraphTest(unittest.TestCase):
    def test_rendered_profiles_have_only_their_own_adapter_and_dependencies(self):
        if not shutil.which("docker"):
            self.skipTest("Docker Compose CLI required for offline graph validation")
        root = Path(__file__).parents[1]
        runtime = root / "deployments/compose/enforcement-proxy-runtime"
        env = dict(os.environ, COMPOSE_PROFILES="", DB_PASSWORD=secrets.token_hex(32))
        common = {"postgres", "controller", "frontend"}
        for flavor, expected in ((None, common), ("shadi", common | {"shadi-hooks"}), ("envoy", common | {"envoy", "sidecar-installer", "traceparent-wasm-installer", "upstream"})):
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
