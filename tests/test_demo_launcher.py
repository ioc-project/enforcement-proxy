"""Exercise the public launcher without starting or stopping real containers."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts/demos/demo.sh"


class DemoLauncherTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        fixture = Path(self.directory.name)
        sample = fixture / "noa-sample"
        sample.mkdir()
        deployment = fixture / "cf"
        deployment.mkdir()
        (deployment / ".env").write_text("")
        (deployment / "docker-compose.yml").write_text("services: {}\n")
        config = fixture / "demo.env"
        config.write_text("DEMO_PLATFORM=linux/amd64\n")
        tools = fixture / "bin"
        tools.mkdir()
        self.log = fixture / "docker.log"
        docker = tools / "docker"
        docker.write_text(
            '#!/bin/sh\nprintf "%s\\n" "$*" >> "$DEMO_DOCKER_LOG"\n'
            'if [ -n "$PLATFORM_LOG" ]; then printf "%s:%s\\n" "${DOCKER_DEFAULT_PLATFORM+x}" "$DOCKER_DEFAULT_PLATFORM" >> "$PLATFORM_LOG"; fi\n'
            'case "$*" in *"config --quiet"*) exit "${CONFIG_EXIT:-0}";; esac\n'
        )
        docker.chmod(0o755)
        self.env = os.environ | {
            "PATH": f"{tools}:{os.environ['PATH']}",
            "DEMO_CFN_DEPLOYMENT_ROOT": str(deployment),
            "DEMO_CFN_SOURCE_ROOT": str(fixture / "missing-source"),
            "DEMO_ENV_FILE": str(config),
            "DEMO_DOCKER_LOG": str(self.log),
            "GITHUB_TOKEN": "",
            "DEMO_BUILD": "true",
            "NOA_SAMPLE_SOURCE": str(sample),
        }

    def run_demo(self, *args, make=False, **env):
        command = ["make", "--no-print-directory", "demo", *args] if make else ["bash", str(SCRIPT), *args]
        return subprocess.run(command, cwd=ROOT, env=self.env | env, text=True, capture_output=True)

    def calls(self):
        return self.log.read_text().splitlines() if self.log.exists() else []

    def test_canonical_noa_uses_shared_stack_and_selected_overlay(self):
        for adapter in ("shadi", "envoy"):
            self.log.unlink(missing_ok=True)
            result = self.run_demo("name=noa", "adapter=" + adapter, "action=config", make=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            calls = self.calls()
            self.assertTrue(any("/cf/docker-compose.yml" in c for c in calls))
            self.assertTrue(any("demos/shared/compose/compose.yaml" in c for c in calls))
            self.assertTrue(any("noa/compose/compose." + adapter + ".yaml" in c for c in calls))
            self.assertFalse(any("noa-trip-planner/" in c for c in calls))

    def test_local_oxp_build_requires_secrets_before_any_build(self):
        fixture = Path(self.directory.name)
        source = fixture / "cfn"
        source.mkdir()
        oxp = fixture / "oxp-lib/api"
        oxp.mkdir(parents=True)
        (oxp / "Dockerfile").write_text("FROM scratch\n")
        result = self.run_demo("noa", "build", "shadi", "docker",
            DEMO_CFN_SOURCE_ROOT=str(source), GITHUB_TOKEN="fixture",
            DEMO_OXP_SOURCE_ROOT=str(oxp.parent), DEMO_OXP_API_IMAGE="oxp-api:local",
            ARTIFACTORY_USERNAME="", ARTIFACTORY_PASSWORD="")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("ARTIFACTORY_USERNAME", result.stderr)
        self.assertFalse(any(call.startswith("build ") or call.endswith("build oxp-api") for call in self.calls()))

    def test_local_oxp_is_built_from_cf_compose(self):
        fixture = Path(self.directory.name)
        source = fixture / "cfn"
        source.mkdir()
        oxp = fixture / "oxp-lib/api"
        oxp.mkdir(parents=True)
        (oxp / "Dockerfile").write_text("FROM scratch\n")
        result = self.run_demo("noa", "build", "shadi", "docker",
            DEMO_CFN_SOURCE_ROOT=str(source), GITHUB_TOKEN="fixture",
            DEMO_OXP_SOURCE_ROOT=str(oxp.parent), DEMO_OXP_API_IMAGE="oxp-api:local",
            ARTIFACTORY_USERNAME="fixture-user", ARTIFACTORY_PASSWORD="fixture-password")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("/cf/docker-compose.yml" in call and call.endswith("build oxp-api") for call in self.calls()))
        self.assertNotIn("fixture-password", result.stdout + result.stderr + "\n".join(self.calls()))

    def test_shared_oxp_build_file_is_not_a_runtime_env_file(self):
        fixture = Path(self.directory.name)
        source = fixture / "cfn"
        source.mkdir()
        oxp = fixture / "oxp-lib/api"
        oxp.mkdir(parents=True)
        (oxp / "Dockerfile").write_text("FROM scratch\n")
        credentials = fixture / "cf/.env.build"
        credentials.write_text('ARTIFACTORY_USERNAME="fixture-user"\nARTIFACTORY_PASSWORD="fixture $password # with spaces"\n')
        result = self.run_demo("noa", "build", "shadi", "docker",
            DEMO_CFN_SOURCE_ROOT=str(source), DEMO_OXP_SOURCE_ROOT=str(oxp.parent),
            GITHUB_TOKEN="fixture", DEMO_OXP_API_IMAGE="oxp-api:local",
            ARTIFACTORY_USERNAME="", ARTIFACTORY_PASSWORD="")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call.endswith("build oxp-api") for call in self.calls()))
        self.assertNotIn(str(credentials), "\n".join(self.calls()))
        self.assertNotIn("fixture $password", result.stdout + result.stderr + "\n".join(self.calls()))

    def test_retired_noa_names_fail_before_docker(self):
        for name in ("noa-trip-planner", "noa-a2a"):
            self.assertNotEqual(self.run_demo(name, "status", "shadi", "docker").returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_compose_clears_conflicting_host_default_for_mixed_platform_services(self):
        log = self.log.with_name("platform.log")
        result = self.run_demo("noa", "config", "shadi", "docker", DOCKER_DEFAULT_PLATFORM="linux/arm64", PLATFORM_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(log.read_text().splitlines(), ["x:"])

    def test_make_normalizes_public_name_and_selects_envoy(self):
        result = self.run_demo("name=financial-assistant", "adapter=envoy", "infra=docker", "action=status", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("financial-assistant/compose.envoy.yaml" in call and call.endswith("ps --all") for call in self.calls()))
        self.assertFalse(any("shadi-host/compose.yaml" in call for call in self.calls()))

    def test_missing_name_and_unsupported_k8s_do_not_touch_docker(self):
        for args in ([], ["sre", "up", "shadi", "k8s"]):
            with self.subTest(args=args):
                result = self.run_demo(*args)
                self.assertNotEqual(result.returncode, 0)
        self.assertIn("not implemented", result.stderr)
        self.assertEqual(self.calls(), [])

    def test_invalid_adapter_and_action_fail_before_docker(self):
        for args in (["sre", "up", "typo", "docker"], ["sre", "typo", "envoy", "docker"]):
            with self.subTest(args=args):
                self.assertNotEqual(self.run_demo(*args).returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_logs_are_bounded_and_do_not_require_source_or_token(self):
        result = self.run_demo("sre", "logs", "shadi", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call.endswith("logs --follow --tail 100") for call in self.calls()))

    def test_doctor_validates_compose_without_building_or_starting(self):
        result = self.run_demo("noa", "doctor", "envoy", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call.endswith("config --quiet") for call in self.calls()))
        self.assertFalse(any(call.startswith("build ") or " up " in call for call in self.calls()))

    def test_reuse_images_starts_shared_stack_without_build_credentials(self):
        result = self.run_demo("name=sre", "adapter=envoy", "build=false", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any(call.startswith("build ") for call in self.calls()))
        self.assertTrue(any("CREATE DATABASE cfn_audit" in call for call in self.calls()))
        self.assertTrue(any("--wait-timeout 180" in call for call in self.calls()))

    def test_invalid_compose_prevents_any_start_or_build(self):
        result = self.run_demo("sre", "up", "envoy", "docker", DEMO_BUILD="false", CONFIG_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(call.startswith("build ") or " up " in call for call in self.calls()))

    def test_down_never_deletes_volumes(self):
        result = self.run_demo("sre", "down", "shadi", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call.endswith("down") for call in self.calls()))
        self.assertFalse(any("--volumes" in call or " -v" in call for call in self.calls()))

    def test_noa_a2a_reuses_images_when_build_is_disabled(self):
        result = self.run_demo("noa", "up", "shadi", "docker", DEMO_BUILD="false")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("--no-build" in call and "--wait-timeout 180" in call for call in self.calls()))
        self.assertFalse(any("--build" in call for call in self.calls()))

    def test_help_does_not_require_any_environment(self):
        result = self.run_demo("--help")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("action=", result.stdout)
        self.assertEqual(self.calls(), [])

    def test_retired_lifecycle_targets_are_not_accepted(self):
        for target in ("demo-sre-up", "demo-financial-up", "demo-noa-a2a-up"):
            with self.subTest(target=target):
                result = subprocess.run(["make", "-n", target], cwd=ROOT, text=True, capture_output=True)
                self.assertNotEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
