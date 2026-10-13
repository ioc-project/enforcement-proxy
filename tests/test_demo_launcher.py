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
        (sample / "Dockerfile").write_text("FROM scratch\n")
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
            'if [ -n "$CF_PLATFORM_LOG" ]; then printf "%s\\n" "$NOA_CF_PLATFORM" >> "$CF_PLATFORM_LOG"; fi\n'
            'if [ -n "$STATE_LOG" ]; then printf "%s\\n" "$DEMO_STATE_VOLUME" >> "$STATE_LOG"; fi\n'
            'if [ -n "$SOURCE_LOG" ]; then printf "%s\\n" "$NOA_SAMPLE_SOURCE" >> "$SOURCE_LOG"; fi\n'
            'case "$*" in *"config --quiet"*) exit "${CONFIG_EXIT:-0}";; esac\n'
            'case "$*" in inspect*) printf "true\\n";; esac\n'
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

    def test_canonical_noa_selects_real_envoy_enforcement_stack(self):
        result = self.run_demo("name=noa", "adapter=envoy", "action=config", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        self.assertTrue(all("noa/compose/compose.envoy.yaml" in c for c in calls))
        self.assertFalse(any("financial-assistant/" in c for c in calls))
        self.assertTrue(all("/cf/docker-compose.yml" in c and "demos/shared/compose/compose.yaml" in c for c in calls))

    def test_noa_envoy_reloads_disk_configuration_before_clients_start(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false")
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        reloads = [i for i, call in enumerate(calls) if call.endswith("rm --stop --force demo-envoy")]
        starts = [i for i, call in enumerate(calls) if "up -d" in call and
                  call.endswith("demo-noa-ui enforcement-explorer-ui")]
        self.assertEqual(len(reloads), 1, "Envoy would keep the old on-disk listener configuration")
        self.assertEqual(len(starts), 1)
        self.assertLess(reloads[0], starts[0])
        self.assertFalse(any("--volumes" in call or "down -v" in call for call in calls))

    def test_noa_does_not_silently_ignore_unsupported_adapter_or_infra(self):
        for adapter, infra in (("typo", "docker"), ("envoy", "k8s")):
            result = self.run_demo("noa", "up", adapter, infra, DEMO_BUILD="false")
            self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_noa_shadi_selects_shared_verifier_and_own_topology(self):
        result = self.run_demo("noa", "config", "shadi", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(all("shared/compose/compose.shadi.yaml" in c and
            "noa/compose/compose.shadi.yaml" in c for c in self.calls()))
        self.assertFalse(any("compose.envoy.yaml" in c for c in self.calls()))

    def test_noa_builds_local_images_with_compose_tags_for_both_adapters(self):
        source = Path(self.directory.name) / "cfn"
        source.mkdir()
        common = ("ioc-scale-cfn-svc:demo", "ioc-scaling-enforcement-mediation:dev",
                  "ioc-enforcement-proxy-ui:dev", "ioc-scale-cf-deployment-demo-bootstrap",
                  "ioc-scale-cf-deployment-demo-fake-ce")
        for adapter, tags in (("envoy", ("ioc-demo-envoy-setup:dev", "ioc-financial-sidecar:dev", "ioc-financial-traceparent:dev")),
                              ("shadi", ("ioc-demo-shadi-host:dev", "ioc-enforcement-shadi-verifier:dev"))):
            result = self.run_demo("noa", "build", adapter, "docker", DEMO_CFN_SOURCE_ROOT=str(source),
                GITHUB_TOKEN="fixture", DEMO_OXP_API_IMAGE="registry.example/oxp-api:fixture")
            self.assertEqual(result.returncode, 0, result.stderr)
            calls = self.calls()
            for tag in (*common, *tags):
                self.assertTrue(any("-t " + tag + " " in call for call in calls), tag)
            self.assertTrue(any(call.endswith("build noa demo-noa-ui") for call in calls))
            self.assertFalse(any(":clean" in call for call in calls))
            self.assertFalse(any(call.startswith("build --platform") for call in calls))

    def test_noa_does_not_require_a_platform_setting(self):
        Path(self.env["DEMO_ENV_FILE"]).write_text("")
        result = self.run_demo("noa", "doctor", "envoy", "docker", DEMO_PLATFORM="")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_noa_preserves_cf_platform_configuration(self):
        log = self.log.with_name("platform.log")
        cf_log = self.log.with_name("cf-platform.log")
        result = self.run_demo("noa", "config", "envoy", "docker",
            DOCKER_DEFAULT_PLATFORM="linux/amd64", PLATFORM_LOG=str(log), CF_PLATFORM_LOG=str(cf_log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(set(log.read_text().splitlines()), {"x:"})
        self.assertEqual(set(cf_log.read_text().splitlines()), {"linux/amd64"})


    def test_noa_source_from_dotenv_is_not_overridden_by_default(self):
        config = Path(self.env["DEMO_ENV_FILE"])
        source = Path(self.directory.name) / "custom sample"
        source.mkdir()
        (source / "Dockerfile").write_text("FROM scratch\n")
        config.write_text(f'DEMO_PLATFORM=linux/amd64\nNOA_SAMPLE_SOURCE="{source}"\n')
        log = self.log.with_name("source.log")
        result = self.run_demo("noa", "doctor", "envoy", "docker", NOA_SAMPLE_SOURCE="", SOURCE_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(set(log.read_text().splitlines()), {str(source)})

    def test_local_oxp_build_requires_secrets_before_any_build(self):
        fixture = Path(self.directory.name)
        source = fixture / "cfn"
        source.mkdir()
        oxp = fixture / "oxp-lib/api"
        oxp.mkdir(parents=True)
        (oxp / "Dockerfile").write_text("FROM scratch\n")
        result = self.run_demo("sre", "build", "shadi", "docker",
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
        result = self.run_demo("sre", "build", "shadi", "docker",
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
        result = self.run_demo("sre", "build", "shadi", "docker",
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
        result = self.run_demo("sre", "config", "shadi", "docker", DOCKER_DEFAULT_PLATFORM="linux/arm64", PLATFORM_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(log.read_text().splitlines(), ["x:"])

    def test_make_normalizes_public_name_and_selects_envoy(self):
        result = self.run_demo("name=financial-assistant", "adapter=envoy", "infra=docker", "action=status", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("financial-assistant/compose.envoy.yaml" in call and call.endswith("ps --all") for call in self.calls()))
        self.assertFalse(any("shadi-host/compose.yaml" in call for call in self.calls()))

    def test_selected_demos_do_not_share_the_mas_state_volume(self):
        log = self.log.with_name("state.log")
        for name in ("sre", "financial-assistant"):
            result = self.run_demo("name=" + name, "adapter=envoy", "action=status", make=True,
                                   STATE_LOG=str(log), DEMO_STATE_VOLUME="")
            self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(log.read_text().splitlines(), ["ioc-scale-demo-sre-state", "ioc-scale-demo-financial-state"])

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

    def test_noa_reuses_images_when_build_is_disabled(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("--no-build" in call and "--wait-timeout 180" in call for call in self.calls()))
        self.assertFalse(any("--build" in call for call in self.calls()))

    def test_help_does_not_require_any_environment(self):
        result = self.run_demo("--help")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("action=", result.stdout)
        self.assertEqual(self.calls(), [])

    def test_help_does_not_offer_retired_noa_enforcement_actions(self):
        result = self.run_demo("--help")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("fail-closed", result.stdout)
        self.assertIn("NOA", result.stdout)
        self.assertEqual(self.calls(), [])

    def test_retired_lifecycle_targets_are_not_accepted(self):
        for target in ("demo-sre-up", "demo-financial-up", "demo-noa-a2a-up"):
            with self.subTest(target=target):
                result = subprocess.run(["make", "-n", target], cwd=ROOT, text=True, capture_output=True)
                self.assertNotEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
