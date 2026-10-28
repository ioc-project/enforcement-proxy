"""Commands contracts."""
import unittest
import subprocess
import sys
import json
import os
import re
import secrets
import shutil
import tempfile
from pathlib import Path
from tests.support.management_plane_fixture import ManagementPlane
import yaml


class DevCommandsTest(unittest.TestCase):
    def test_sidecar_init_preserves_loaded_plugin_when_republishing(self):
        dockerfile = Path(__file__).parents[2] / "deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar"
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

    def test_enforcement_proxy_runtime_sample_redacts_form_and_json_tokens(self):
        root = Path(__file__).parents[2]
        sample = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "integration.env.sample").read_text(encoding="utf-8")
        redactor_line = next(line for line in sample.splitlines() if line.startswith("AUDIT_REDACT_PATTERNS="))
        patterns = [re.compile(pattern) for pattern in json.loads(redactor_line.split("=", 1)[1])]

        for body in ("value=hello&token=secret", '{"message":"hello","token":"secret"}'):
            redacted = body
            for pattern in patterns:
                redacted = pattern.sub("[REDACTED]", redacted)
            self.assertNotIn("secret", redacted)

    def test_agentbridge_runtime_requires_operator_owned_mtls_configuration(self):
        root = Path(__file__).parents[2]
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

    def test_enforcement_proxy_runtime_requires_an_explicit_cf_address(self):
        root = Path(__file__).parents[2]
        compose = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "compose.yaml").read_text(encoding="utf-8")

        self.assertIn(
            "CF_ENFORCEMENT_ADDRESS: ${CF_ENFORCEMENT_ADDRESS:?set the external CF address in the local integration env file}",
            compose,
        )
        self.assertNotIn("CF_ENFORCEMENT_ADDRESS:-", compose)

    def test_enforcement_proxy_runtime_script_help_needs_no_local_env(self):
        root = Path(__file__).parents[2]
        result = subprocess.run(
            [str(root / "scripts" / "runtime" / "run-enforcement-proxy-runtime.sh"), "--help"],
            cwd=root,
            text=True,
            capture_output=True,
        )

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Usage:", result.stdout)

    def test_private_image_builds_fail_before_docker_without_token(self):
        root = Path(__file__).parents[2]
        for target in ("docker-build-backend", "sidecar-build"):
            result = subprocess.run(["make", target], cwd=root,
                                    env=os.environ | {"GITHUB_TOKEN": ""}, text=True, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("export GITHUB_TOKEN", result.stderr)

    def test_demo_launcher_creates_cfn_audit_database_before_starting_cfn(self):
        root = Path(__file__).parents[2]
        script = root / "scripts" / "demos" / "demo.sh"

        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            cfn_deployment = fixture / "ioc-scale-cf-deployment"
            slim = fixture / "ioc-scaling-enforcement-proxy-slimshadi"
            fake_bin = fixture / "bin"
            docker_log = fixture / "docker.log"
            for path in (cfn_deployment, slim, fake_bin):
                path.mkdir()
            (cfn_deployment / ".env").write_text("", encoding="utf-8")
            (cfn_deployment / "docker-compose.yml").write_text("services: {}\n", encoding="utf-8")
            demo_env = fixture / "demo.env"
            demo_env.write_text("DEMO_PLATFORM=linux/arm64\n", encoding="utf-8")
            override = fixture / "qualification.yaml"
            override.write_text("services: {}\n", encoding="utf-8")
            sample = fixture / "noa-sample"
            sample.mkdir()
            (sample / "Dockerfile").write_text("FROM scratch\n", encoding="utf-8")
            fake_docker = fake_bin / "docker"
            fake_docker.write_text(
                '#!/bin/sh\nprintf "%s\\n" "$*" >> "$DEMO_DOCKER_LOG"\n',
                encoding="utf-8",
            )
            fake_docker.chmod(0o755)
            # The launcher's bootstrap talks to DEMO_MGMT_URL: a fake plane, never the real one on localhost:9000.
            plane = ManagementPlane([])
            self.addCleanup(plane.close)
            env = os.environ | {
                "PATH": f"{fake_bin}:{os.environ['PATH']}",
                "DEMO_MGMT_URL": plane.url,
                "DEMO_CFN_DEPLOYMENT_ROOT": str(cfn_deployment),
                "DEMO_SLIM_ROOT": str(slim),
                "DEMO_ENV_FILE": str(demo_env),
                "DEMO_DOCKER_LOG": str(docker_log),
                "DEMO_PLATFORM": "linux/amd64",
                "DEMO_COMPOSE_OVERRIDE": str(override),
                "GITHUB_TOKEN": "fixture-token",
                "NOA_SAMPLE_SOURCE": str(sample),
            }

            result = subprocess.run(
                ["bash", str(script), "noa", "up", "envoy"],
                cwd=root,
                env=env,
                text=True,
                capture_output=True,
            )
            docker_calls = docker_log.read_text(encoding="utf-8").splitlines()

        self.assertEqual(result.returncode, 0, result.stderr)
        builds = [call for call in docker_calls if call.startswith("build ")]
        self.assertTrue(builds)
        self.assertTrue(all(f"-f {override}" in call for call in docker_calls if call.startswith("compose ") and call != "compose version"))
        database_start = next(i for i, call in enumerate(docker_calls) if call.endswith("up -d --wait ioc-scale-db"))
        database_create = next(i for i, call in enumerate(docker_calls) if "CREATE DATABASE cfn_audit" in call)
        demo_start = next(i for i, call in enumerate(docker_calls) if call.endswith("demo-noa-ui enforcement-explorer-ui") and "up -d --no-build" in call)
        last_build = max(i for i, call in enumerate(docker_calls) if call.startswith("build "))
        self.assertLess(last_build, database_start)
        self.assertLess(database_start, database_create)
        self.assertLess(database_create, demo_start)

    def test_demos_do_not_require_the_sibling_poc_checkout(self):
        root = Path(__file__).parents[2]
        script = root / "scripts" / "demos" / "demo.sh"

        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            cfn_deployment = fixture / "ioc-scale-cf-deployment"
            fake_bin = fixture / "bin"
            cfn_deployment.mkdir()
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
                "DEMO_SLIM_ROOT": str(missing_slim),
                "DEMO_ENV_FILE": str(demo_env),
            }

            noa = subprocess.run(["bash", str(script), "noa", "config", "envoy"], cwd=root, env=env, text=True, capture_output=True)

        self.assertEqual(noa.returncode, 0, noa.stderr)


class NoaLauncherInventoryTest(unittest.TestCase):
    def test_partial_namespace_is_cleaned_even_before_receiver_creation(self):
        partial={'noa-mcp','mcp-network','mcp-ingress-guard'}
        shared={'enforcement-mediation-core','enforcement-postgres','ioc-scale-cfn-svc','oxp-api'}
        for adapter in ('envoy','shadi'):
            with self.subTest(adapter=adapter):
                self.env['EXISTING_SERVICES']='\n'.join(partial|shared)
                result,calls=self.launch('down',adapter)
                self.assertEqual(result.returncode,0,result.stderr)
                self.assertEqual({c['args'][-1] for c in calls if 'rm' in c['args']},partial)
                self.assertTrue(all('--volumes' not in c['args'] for c in calls))

    def test_absent_selected_receiver_cannot_remove_other_adapter_namespace(self):
        for selected,other in (('envoy','enforcement-shadi-verifier'),('shadi','enforcement-envoy')):
            with self.subTest(selected=selected):
                self.env['EXISTING_SERVICES']='\n'.join((other,'noa-mcp','mcp-network','mcp-ingress-guard','noa'))
                result,calls=self.launch('down',selected)
                self.assertEqual(result.returncode,0,result.stderr)
                self.assertFalse(any('rm' in c['args'] for c in calls))

    def setUp(self):
        self.root = Path(__file__).parents[2]
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        path = Path(self.tmp.name)
        (path / ".env").write_text("")
        (path / "demo.env").write_text("DEMO_PLATFORM=linux/arm64\n")
        (path / "docker-compose.yml").write_text("services: {}\n")
        (path / "noa-sample").mkdir()
        (path / "noa-sample" / "Dockerfile").write_text("FROM scratch\n")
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
        # The launcher's bootstrap talks to DEMO_MGMT_URL: a fake plane, never the real one on localhost:9000.
        plane = ManagementPlane([])
        self.addCleanup(plane.close)
        self.env = dict(os.environ, PATH=str(path)+os.pathsep+os.environ["PATH"],
                        DEMO_CFN_DEPLOYMENT_ROOT=str(path), DEMO_BUILD="false",
                        NOA_SAMPLE_SOURCE=str(path / "noa-sample"), DEMO_MGMT_URL=plane.url,
                        DEMO_ENV_FILE=str(path / "demo.env"), DOCKER_CALL_LOG=str(self.log),
                        GITHUB_TOKEN="fixture-token", COMPOSE_PROFILES="*")
        for key in ("ADAPTER", "COMPOSE_ADAPTER", "DEMO_COMPOSE_OVERRIDE", "EXISTING_SERVICES", "PS_EXIT"):
            self.env.pop(key, None)

    def launch(self, action, adapter=None, demo="noa"):
        self.log.unlink(missing_ok=True)
        env = self.env.copy()
        if adapter is not None:
            env["ADAPTER"] = adapter
        result = subprocess.run(["bash", str(self.root / "scripts/demos/demo.sh"), demo, action],
                                env=env, capture_output=True, text=True)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return result, calls

    def test_invalid_adapter_and_unsupported_demo_fail_before_docker(self):
        for adapter, demo in (("both", "noa"), ("envoy", "unknown"), ("envoy", "financial-assistant")):
            result, calls = self.launch("up", adapter, demo)
            self.assertEqual(result.returncode, 2)
            self.assertFalse(calls)

    def test_switch_removes_only_the_previous_adapter_path_preserving_shared_services_and_data(self):
        shared = {"enforcement-mediation-core", "enforcement-postgres", "ioc-scale-cf-demo-ce", "ioc-scale-cfn-svc", "unrelated"}
        previous = {"enforcement-shadi-verifier", "demo-credentials", "noa-caller-host", "noa-moderator-host"}
        self.env["EXISTING_SERVICES"] = "\n".join(shared | previous)
        result, calls = self.launch("up", "envoy")
        self.assertEqual(result.returncode, 0, result.stderr)
        removed = {c["args"][-1] for c in calls if "rm" in c["args"]}
        self.assertTrue(previous <= removed)
        self.assertFalse(shared & removed)
        for call in calls:
            self.assertNotIn("--volumes", call["args"])
            self.assertNotIn("--remove-orphans", call["args"])
            if call["args"][0] == "compose":
                # Whatever the shell exported ("*" here), the demo selects no profile or only the CF demo-ce one.
                self.assertIn(call["profiles"], ("", "demo-ce"))

    def test_failed_inventory_never_starts_or_removes_services(self):
        self.env["PS_EXIT"] = "1"
        result, calls = self.launch("up", "envoy")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any("up" in c["args"] or "rm" in c["args"] for c in calls))

    def test_down_removes_only_the_selected_adapter_path_without_deleting_volumes(self):
        self.env["EXISTING_SERVICES"] = "enforcement-envoy\nnoa\nmediation-core\n"
        result, calls = self.launch("down", "envoy")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual({c["args"][-1] for c in calls if "rm" in c["args"]}, {"enforcement-envoy", "noa"})
        self.assertTrue(all("--volumes" not in c["args"] for c in calls))


class RuntimeFlavorTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(__file__).parents[2]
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
    f.write(json.dumps({"args":sys.argv[1:],"profiles":os.environ.get("COMPOSE_PROFILES"),"spec":os.environ.get("SIDECAR_SPEC"),"images":{key:os.environ.get(key) for key in ("MEDIATION_CORE_IMAGE","FRONTEND_IMAGE","SIDECAR_IMAGE","TRACEPARENT_WASM_IMAGE","SHADI_VERIFIER_IMAGE")}})+"\\n")
if "pull" in sys.argv:
    sys.exit(int(os.environ.get("PULL_EXIT", "0")))
if "up" in sys.argv and "--force-recreate" not in sys.argv:
    sys.exit(int(os.environ.get("PREPARE_EXIT", "0")))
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
        for key in ("DEV_ADAPTER", "DEV_INFRA", "DEV_BUILD", "DEV_IMAGES", "RUNTIME_IMAGES", "RUNTIME_FLAVOR", "RUNTIME_BUILD", "RUNTIME_WAIT_TIMEOUT", "GITHUB_TOKEN", "EXISTING_SERVICES", "PS_EXIT", "CONFIG_MODEL", "NETWORK_EXIT", "MEDIATION_CORE_IMAGE", "FRONTEND_IMAGE", "SIDECAR_IMAGE", "TRACEPARENT_WASM_IMAGE", "SHADI_VERIFIER_IMAGE"):
            self.env.pop(key, None)

    def test_published_runtime_pulls_selected_images_before_start_without_a_token(self):
        self.env_file.write_text("RUNTIME_IMAGES=pull\nCF_REGISTRY=registry.example/team\nENFORCEMENT_PROXY_MEDIATION_TAG=pinned\n")
        for flavor, selected in (("agentbridge", ["agentbridge"]),
                                  ("envoy", ["sidecar-installer", "traceparent-wasm-installer"])):
            with self.subTest(flavor=flavor):
                self.log.unlink(missing_ok=True)
                self.spec.write_text("routes: []\n")
                result, calls = self.run_script("up", flavor=flavor)
                self.assertEqual(result.returncode, 0, result.stderr)
                pulls = [c for c in calls if "pull" in c["args"]]
                self.assertEqual(len(pulls), 1)
                self.assertEqual(pulls[0]["args"][-len(selected)-5:], ["pull", "--policy", "always", "mediation-core", "frontend", *selected])
                self.assertEqual(pulls[0]["images"]["MEDIATION_CORE_IMAGE"], "registry.example/team/ioc-scaling-enforcement-mediation:pinned")
                self.assertIn("--no-build", calls[-1]["args"])
                self.assertNotIn("--build", calls[-1]["args"])

    def test_runtime_pull_failure_prevents_startup_and_make_forwards_selector(self):
        self.env_file.write_text("")
        result = subprocess.run(["make", "--no-print-directory", "dev", "images=pull"], cwd=self.root,
                                env=self.env | {"PULL_EXIT": "1"}, text=True, capture_output=True)
        self.assertNotEqual(result.returncode, 0)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()]
        self.assertTrue(any("pull" in c["args"] for c in calls))
        self.assertFalse(any("up" in c["args"] or "build" in c["args"] for c in calls))

    def test_runtime_full_image_setting_overrides_registry_and_tag(self):
        self.env_file.write_text("RUNTIME_IMAGES=pull\nMEDIATION_CORE_IMAGE=example.test/core:exact\n"
                                  "ENFORCEMENT_PROXY_MEDIATION_TAG=ignored\n")
        result, calls = self.run_script("config", flavor="agentbridge")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[0]["images"]["MEDIATION_CORE_IMAGE"], "example.test/core:exact")

    def test_envoy_reloads_assets_after_preparation_without_recreating_database(self):
        self.spec.write_text("routes: []\n")
        for mode, build in (("local", "false"), ("local", "true"), ("pull", "false")):
            with self.subTest(mode=mode, build=build):
                self.log.unlink(missing_ok=True)
                self.env.update(RUNTIME_IMAGES=mode, DEV_BUILD=build)
                result, calls = self.run_script("up", flavor="envoy")
                self.assertEqual(result.returncode, 0, result.stderr)
                starts = [c["args"] for c in calls if "up" in c["args"]]
                self.assertEqual(len(starts), 2)
                prepare, envoy = starts
                self.assertEqual(prepare[-1], "--build" if build == "true" else "--no-build")
                self.assertNotIn("--force-recreate", prepare)
                self.assertIn("--build" if build == "true" else "--no-build", prepare)
                self.assertEqual(envoy[-4:], ["--no-build", "--no-deps", "--force-recreate", "envoy"])
                self.assertIn("--wait", envoy)

    def test_failed_envoy_asset_preparation_never_recreates_envoy(self):
        self.spec.write_text("routes: []\n")
        self.env["PREPARE_EXIT"] = "1"
        result, calls = self.run_script("up", flavor="envoy")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any("--force-recreate" in c["args"] for c in calls))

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
        self.assertEqual(calls[-1]["args"][-4:], ["--wait", "--wait-timeout", "45", "--no-build"])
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
        self.assertEqual(calls[-1]["args"][-6:], ["up", "-d", "--wait", "--wait-timeout", "120", "--no-build"])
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
                self.env["EXISTING_SERVICES"] = "postgres\nmediation-core\n"+existing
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
        root = Path(__file__).parents[2]
        runtime = root / "deployments/compose/enforcement-proxy-runtime"
        env = dict(os.environ, COMPOSE_PROFILES="", DB_PASSWORD=secrets.token_hex(32))
        common = {"postgres", "mediation-core", "frontend"}
        for flavor, expected in ((None, common), ("agentbridge", common | {"agentbridge"}), ("envoy", common | {"envoy", "sidecar-installer", "traceparent-wasm-installer", "upstream"})):
            with self.subTest(flavor=flavor):
                command = ["docker", "compose", "--env-file", str(runtime / "integration.env.sample"), "-f", str(runtime / "compose.yaml")]
                if flavor:
                    command += ["--profile", flavor]
                result = subprocess.run(command+["config", "--format", "json"], env=env, text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                model = json.loads(result.stdout)
                self.assertEqual(set(model["services"]), expected)
                self.assertEqual(set(model["services"]["frontend"]["depends_on"]), {"mediation-core"})
                for service in model["services"].values():
                    self.assertTrue(set(service.get("depends_on", {})).issubset(expected))


class CIWorkflowTest(unittest.TestCase):
    def test_published_images_match_tested_builds_and_require_main(self):
        workflow = yaml.safe_load((Path(__file__).parents[2] / '.github/workflows/ci.yml').read_text())
        build = workflow['jobs']['container-images']
        publish = workflow['jobs']['publish']
        self.assertEqual(publish['if'], "github.event_name == 'push' && github.ref == 'refs/heads/main'")
        self.assertIn('docker-build', publish['needs'])
        images = {image['file']: image for image in build['strategy']['matrix']['image']}
        releases = [step['with'] for step in publish['steps'] if step.get('with', {}).get('push')]
        self.assertEqual({release['file'] for release in releases}, images.keys())
        self.assertEqual({arch['platform'] for arch in build['strategy']['matrix']['arch']},
                         {'linux/amd64', 'linux/arm64'})
        for release in releases:
            with self.subTest(dockerfile=release['file']):
                if release.get('target'):
                    self.assertEqual(release['target'], images[release['file']].get('target'))
                self.assertEqual(release['platforms'], 'linux/amd64,linux/arm64')
                self.assertTrue(release['provenance'])
                self.assertTrue(release['sbom'])
                self.assertIn('steps.metadata.outputs.image_tag', release['tags'])

    def test_mcp_guard_is_native_kernel_tested_and_published_by_trusted_workflow(self):
        root = Path(__file__).parents[2]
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

    def test_main_publication_packages_an_immutable_oci_helm_chart(self):
        root = Path(__file__).parents[2]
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

    def test_required_integration_and_real_cf_have_separate_gates(self):
        root = Path(__file__).parents[2]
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
        root = Path(__file__).parents[2]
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

        root = Path(__file__).parents[2]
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


if __name__ == "__main__":
    unittest.main()
