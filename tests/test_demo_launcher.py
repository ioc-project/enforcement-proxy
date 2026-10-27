"""Exercise the public launcher without starting or stopping real containers."""

import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


sys.path.insert(0, str(Path(__file__).parent))
from management_plane_fixture import ManagementPlane  # noqa: E402

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts/demos/demo.sh"


class DemoLauncherTest(unittest.TestCase):
    def test_both_adapters_reset_boundary_once_before_first_backend_start(self):
        for adapter,receiver in (('envoy','enforcement-envoy'),('shadi','noa-mcp-host')):
            with self.subTest(adapter=adapter):
                self.log.unlink(missing_ok=True)
                result=self.run_demo('noa','up',adapter,'docker',DEMO_BUILD='false')
                self.assertEqual(result.returncode,0,result.stderr)
                calls=self.calls()
                reset=[i for i,c in enumerate(calls) if c.endswith('rm --stop --force '+receiver+' noa-mcp mcp-ingress-guard')]
                self.assertEqual(len(reset),1,calls)
                backend=next(i for i,c in enumerate(calls) if ' up ' in c and c.endswith(' noa-mcp'))
                self.assertLess(reset[0],backend)
                self.assertFalse(any('rm --stop --force mcp-network' in c for c in calls))
                self.assertTrue(all('--volumes' not in c and '--remove-orphans' not in c for c in calls))

    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        fixture = Path(self.directory.name)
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
            'if [ -n "$STATE_LOG" ]; then printf "%s\\n" "$DEMO_STATE_VOLUME" >> "$STATE_LOG"; fi\n'
            'if [ -n "$IMAGE_LOG" ]; then printf "%s\\n" "$DEMO_MAS_IMAGE" >> "$IMAGE_LOG"; fi\n'
            'if [ -n "$CE_TAG_LOG" ]; then printf "%s\\n" "$CF_DEMO_CE_TAG" >> "$CE_TAG_LOG"; fi\n'
            'if [ -n "$ENFORCEMENT_IMAGE_LOG" ]; then printf "%s|%s|%s|%s|%s|%s|%s\\n" "$DEMO_MEDIATION_IMAGE" "$DEMO_EXPLORER_IMAGE" "$DEMO_SIDECAR_IMAGE" "$DEMO_WASM_IMAGE" "$DEMO_SHADI_VERIFIER_IMAGE" "$DEMO_SHADI_HOST_IMAGE" "$SLIM_MCP_HOST_IMAGE" >> "$ENFORCEMENT_IMAGE_LOG"; fi\n'
            'if [ -n "$CE_ENV_LOG" ]; then printf "%s|%s|%s\\n" "$COMPOSE_PROFILES" "$DEMO_CE_NAME" "$DEMO_CE_CONFIG_FILE" >> "$CE_ENV_LOG"; fi\n'
            'case "$*" in *"config --quiet"*) exit "${CONFIG_EXIT:-0}";; esac\n'
            'case "$*" in *"pull --policy always"*) exit "${PULL_EXIT:-0}";; esac\n'
            'case "$*" in *"ps --all --services"*) printf "%s\\n" "${EXISTING_SERVICES:-}";; esac\n'
            'case "$*" in inspect*) printf "true\\n";; esac\n'
        )
        docker.chmod(0o755)
        self.env = os.environ | {
            "PATH": f"{tools}:{os.environ['PATH']}",
            "DEMO_CFN_DEPLOYMENT_ROOT": str(deployment),
            "DEMO_ENV_FILE": str(config),
            "DEMO_DOCKER_LOG": str(self.log),
            "GITHUB_TOKEN": "",
            "DEMO_BUILD": "true",
            "SLIM_MCP_HOST_IMAGE": "",
            "DEMO_IMAGES": "",
            "EXISTING_SERVICES": "",
        }
        # Workflow image references must not override each test's image selection fixture.
        for key in ("MEDIATION_CORE_IMAGE", "FRONTEND_IMAGE", "SIDECAR_IMAGE", "TRACEPARENT_WASM_IMAGE",
                    "SHADI_VERIFIER_IMAGE", "SHADI_HOST_IMAGE", "DEMO_MEDIATION_IMAGE", "DEMO_EXPLORER_IMAGE",
                    "DEMO_SIDECAR_IMAGE", "DEMO_WASM_IMAGE", "DEMO_SHADI_VERIFIER_IMAGE", "DEMO_SHADI_HOST_IMAGE",
                    "CF_REGISTRY", "CF_DEMO_CE_TAG", "DEMO_MAS_IMAGE", "ENFORCEMENT_PROXY_MEDIATION_TAG",
                    "ENFORCEMENT_PROXY_UI_TAG", "ENFORCEMENT_SIDECAR_TAG", "ENFORCEMENT_WASM_TAG",
                    "ENFORCEMENT_SHADI_TAG", "ENFORCEMENT_SHADI_HOST_TAG", "ENFORCEMENT_SLIM_MCP_HOST_TAG",
                    "MCP_GUARD_IMAGE", "ENFORCEMENT_MCP_GUARD_TAG"):
            self.env.pop(key, None)
        # Never the real management plane on localhost:9000: the launcher's bootstrap talks to DEMO_MGMT_URL.
        self.env["DEMO_MGMT_URL"] = self.management_plane([])

    def run_demo(self, *args, make=False, **env):
        command = ["make", "--no-print-directory", "demo", *args] if make else ["bash", str(SCRIPT), *args]
        return subprocess.run(command, cwd=ROOT, env=self.env | env, text=True, capture_output=True)

    def calls(self):
        return self.log.read_text().splitlines() if self.log.exists() else []

    def test_pull_mode_uses_cf_registry_and_tags_with_demo_then_shell_precedence(self):
        cf_env = Path(self.env["DEMO_CFN_DEPLOYMENT_ROOT"]) / ".env"
        cf_env.write_text("CF_REGISTRY=registry.example/team\nENFORCEMENT_PROXY_MEDIATION_TAG=cf-core\n"
                          "ENFORCEMENT_SIDECAR_TAG=cf-sidecar\nENFORCEMENT_WASM_TAG=cf-wasm\n"
                          "ENFORCEMENT_SHADI_TAG=cf-verifier\nENFORCEMENT_SHADI_HOST_TAG=cf-host\n"
                          "ENFORCEMENT_SLIM_MCP_HOST_TAG=cf-mcp\n")
        Path(self.env["DEMO_ENV_FILE"]).write_text("DEMO_PLATFORM=linux/amd64\n"
                                                  "ENFORCEMENT_PROXY_MEDIATION_TAG=demo-core\n"
                                                  "ENFORCEMENT_PROXY_UI_TAG=demo-ui\n")
        log = self.log.with_name("enforcement-images.log")
        result = self.run_demo("name=noa", "images=pull", "action=config", make=True,
                               ENFORCEMENT_PROXY_UI_TAG="shell-ui", ENFORCEMENT_IMAGE_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        expected = [f"registry.example/team/{repo}:{tag}" for repo, tag in (
            ("ioc-scaling-enforcement-mediation", "demo-core"),
            ("ioc-scaling-enforcement-proxy-ui", "shell-ui"),
            ("ioc-scaling-enforcement-proxy-sidecar", "cf-sidecar"),
            ("ioc-scaling-enforcement-proxy-wasm", "cf-wasm"),
            ("ioc-scaling-enforcement-proxy-shadi-verifier", "cf-verifier"),
            ("ioc-scaling-enforcement-proxy-shadi-host", "cf-host"),
            ("ioc-scaling-enforcement-proxy-slim-mcp-host", "cf-mcp"))]
        self.assertEqual(set(log.read_text().splitlines()), {"|".join(expected)})

    def test_local_defaults_stay_dev_when_cf_config_selects_published_tags(self):
        (Path(self.env["DEMO_CFN_DEPLOYMENT_ROOT"]) / ".env").write_text(
            "ENFORCEMENT_PROXY_MEDIATION_TAG=latest\nENFORCEMENT_SIDECAR_TAG=release\n")
        log = self.log.with_name("enforcement-images.log")
        result = self.run_demo("noa", "config", "envoy", "docker", ENFORCEMENT_IMAGE_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(set(log.read_text().splitlines()), {
            "ioc-scaling-enforcement-mediation:dev|ioc-enforcement-proxy-ui:dev|"
            "ioc-enforcement-sidecar:dev|ioc-enforcement-traceparent:dev|"
            "ioc-enforcement-shadi-verifier:dev|ioc-enforcement-shadi-host:dev|ioc-enforcement-slim-mcp-host:dev"})

    def test_sample_configuration_allows_published_mcp_selection(self):
        Path(self.env["DEMO_ENV_FILE"]).write_text((ROOT / "demos/docker-compose/noa/.env.example").read_text())
        log = self.log.with_name("enforcement-images.log")
        result = self.run_demo("name=noa", "adapter=shadi", "images=pull", "build=false", make=True,
                               ENFORCEMENT_IMAGE_LOG=str(log), CF_REGISTRY="registry.example/team",
                               ENFORCEMENT_SLIM_MCP_HOST_TAG="selected")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual({line.split("|")[-1] for line in log.read_text().splitlines()},
                         {"registry.example/team/ioc-scaling-enforcement-proxy-slim-mcp-host:selected"})
        self.assertTrue(any("pull --policy always" in c and c.endswith("noa-mcp-host") for c in self.calls()))
        self.assertFalse(any(c.startswith("build ") for c in self.calls()))

    def test_pull_mode_downloads_only_selected_enforcement_adapter_and_builds_demo_helpers(self):
        for adapter, services in (("envoy", "enforcement-sidecar-init enforcement-traceparent-init"),
                                  ("shadi", "enforcement-shadi-verifier demo-credentials noa-mcp-host")):
            with self.subTest(adapter=adapter):
                self.log.unlink(missing_ok=True)
                result = self.run_demo("noa", "up", adapter, "docker", DEMO_IMAGES="pull")
                self.assertEqual(result.returncode, 0, result.stderr)
                calls = self.calls()
                pulls = [c for c in calls if "pull --policy always" in c]
                self.assertEqual(len(pulls), 1, calls)
                self.assertIn("enforcement-mediation-core enforcement-explorer-ui mcp-ingress-guard " + services, pulls[0])
                self.assertFalse(any('Dockerfile.mcp-ingress-guard' in c for c in calls if c.startswith('build ')))
                self.assertFalse(any("Dockerfile.ioc-" in c or "Dockerfile.enforcement-" in c or
                                     "Dockerfile.traceparent-wasm" in c for c in calls if c.startswith("build ")))
                self.assertTrue(any("-t ioc-noa-demo-ui:dev " in c for c in calls))
                helper = "ioc-demo-envoy-setup:dev" if adapter == "envoy" else "ioc-noa-mas-shadi:dev"
                self.assertTrue(any("-t " + helper + " " in c for c in calls))
                first_start = next(i for i, c in enumerate(calls) if " up " in c)
                self.assertLess(calls.index(pulls[0]), first_start)

    def test_pull_failure_prevents_any_start_or_build(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_IMAGES="pull", PULL_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(any("pull --policy always" in c for c in self.calls()))
        self.assertFalse(any(c.startswith("build ") or " up " in c for c in self.calls()))

    def test_pull_mode_can_reuse_demo_helpers_without_a_build_token(self):
        result = self.run_demo("name=noa", "images=pull", "build=false", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("pull --policy always" in c for c in self.calls()))
        self.assertFalse(any(c.startswith("build ") for c in self.calls()))

    def test_invalid_image_mode_fails_before_docker(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_IMAGES="typo")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("images must be local or pull", result.stderr)
        self.assertEqual(self.calls(), [])

    def test_demo_env_selects_image_mode_mas_and_ce_without_shell_exports(self):
        Path(self.env["DEMO_ENV_FILE"]).write_text("DEMO_IMAGES=pull\nDEMO_MAS_IMAGE=example.test/noa:demo\n"
                                                  "CF_DEMO_CE_TAG=demo-ce\n")
        image_log = self.log.with_name("image.log")
        ce_log = self.log.with_name("ce-tag.log")
        result = self.run_demo("noa", "config", "envoy", "docker", IMAGE_LOG=str(image_log), CE_TAG_LOG=str(ce_log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(set(image_log.read_text().splitlines()), {"example.test/noa:demo"})
        self.assertEqual(set(ce_log.read_text().splitlines()), {"demo-ce"})

    def test_quoted_commented_env_settings_resolve_without_executing_shell_code(self):
        marker = self.log.with_name("must-not-exist")
        Path(self.env["DEMO_ENV_FILE"]).write_text(
            'export DEMO_IMAGES = "pull" # choose published images\n'
            "CF_REGISTRY='registry.example/team' # registry\n"
            "ENFORCEMENT_PROXY_MEDIATION_TAG=old\n"
            'ENFORCEMENT_PROXY_MEDIATION_TAG="release" # last value wins\n'
            f"UNRELATED=$(touch {marker})\n")
        log = self.log.with_name("enforcement-images.log")
        result = self.run_demo("noa", "config", "envoy", "docker", ENFORCEMENT_IMAGE_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        images = log.read_text().splitlines()[0].split("|")
        self.assertEqual(images[0], "registry.example/team/ioc-scaling-enforcement-mediation:release")
        self.assertEqual(images[1], "registry.example/team/ioc-scaling-enforcement-proxy-ui:latest")
        self.assertFalse(marker.exists())

    def test_local_custom_tag_is_built_at_the_same_reference_passed_to_compose(self):
        Path(self.env["DEMO_ENV_FILE"]).write_text("DEMO_PLATFORM=linux/amd64\nENFORCEMENT_SIDECAR_TAG=local-test\n")
        log = self.log.with_name("enforcement-images.log")
        result = self.run_demo("noa", "build", "envoy", "docker", GITHUB_TOKEN="fixture", ENFORCEMENT_IMAGE_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("-t ioc-enforcement-sidecar:local-test " in c for c in self.calls()))
        self.assertIn("ioc-enforcement-sidecar:local-test", log.read_text().splitlines()[0].split("|"))

    def test_canonical_noa_selects_real_envoy_enforcement_stack(self):
        result = self.run_demo("name=noa", "adapter=envoy", "action=config", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        self.assertTrue(all("noa/compose/compose.envoy.yaml" in c for c in calls))
        self.assertTrue(all("/cf/docker-compose.yml" in c and "noa/compose/compose.yaml" in c for c in calls))

    def test_noa_envoy_reloads_disk_configuration_before_clients_start(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false")
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        reloads = [i for i, call in enumerate(calls) if call.endswith("rm --stop --force enforcement-envoy noa-mcp mcp-ingress-guard")]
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

    def test_noa_selects_restored_shadi_profile(self):
        result = self.run_demo("noa", "config", "shadi", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.calls())
        self.assertTrue(all("noa/compose/compose.shadi.yaml" in call for call in self.calls()))
        self.assertFalse(any("noa/compose/compose.envoy.yaml" in call for call in self.calls()))

    def test_retired_sre_name_fails_before_docker(self):
        result = self.run_demo("sre", "status", "envoy", "docker")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(self.calls(), [])

    def test_noa_builds_local_images_for_native_envoy(self):
        common = ("ioc-scaling-enforcement-mediation:dev",
                  "ioc-enforcement-proxy-ui:dev")
        for adapter, tags in (("envoy", ("ioc-demo-envoy-setup:dev", "ioc-enforcement-sidecar:dev", "ioc-enforcement-traceparent:dev")),):
            result = self.run_demo("noa", "build", adapter, "docker", GITHUB_TOKEN="fixture")
            self.assertEqual(result.returncode, 0, result.stderr)
            calls = self.calls()
            for tag in (*common, *tags):
                self.assertTrue(any("-t " + tag + " " in call for call in calls), tag)
            self.assertTrue(any(call.startswith("build --platform ") and call.endswith(" -t ioc-noa-demo-ui:dev " + str(ROOT / "demos/docker-compose/noa/ui")) for call in calls))
            self.assertFalse(any(":clean" in call for call in calls))
            # OXP and CFN come from the CF deployment's Compose, never from a local build.
            self.assertFalse(any("ioc-scale-cfn-svc" in call and call.startswith("build") for call in calls))
            self.assertFalse(any(call.endswith("build oxp-api") for call in calls))
            # The UI and kernel guard follow the deployment platform.
            platform_builds = [call for call in calls if call.startswith("build --platform")]
            self.assertEqual(len(platform_builds), 2, platform_builds)
            self.assertTrue(any(call.endswith(" -t ioc-noa-demo-ui:dev " + str(ROOT / "demos/docker-compose/noa/ui")) for call in platform_builds))
            self.assertTrue(any("-t ioc-mcp-ingress-guard:dev " in call for call in platform_builds))

    def test_noa_builds_the_selected_native_mcp_local_image(self):
        for image in ("", "local.example/mcp:selected"):
            with self.subTest(image=image):
                self.log.unlink(missing_ok=True)
                result = self.run_demo("noa", "build", "shadi", "docker",
                                       GITHUB_TOKEN="fixture", SLIM_MCP_HOST_IMAGE=image)
                self.assertEqual(result.returncode, 0, result.stderr)
                native = [call for call in self.calls() if "Dockerfile.ioc-slim-mcp-host" in call]
                self.assertEqual(len(native), 1)
                self.assertIn("-t " + (image or "ioc-enforcement-slim-mcp-host:dev") + " ", native[0])

    def test_native_mcp_digest_requires_pull_or_reuse_before_any_build(self):
        result = self.run_demo("noa", "build", "shadi", "docker", GITHUB_TOKEN="fixture",
                               SLIM_MCP_HOST_IMAGE="registry.example/mcp@sha256:" + "a" * 64)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("digest-pinned", result.stderr)
        self.assertFalse(any(c.startswith("build ") for c in self.calls()))

    def test_event_exporter_is_the_published_image_at_latest_and_is_not_built(self):
        result = self.run_demo("noa", "build", "envoy", "docker", GITHUB_TOKEN="fixture")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any("event-exporter" in c or "ioc-scaling-oxp" in c for c in self.calls() if c.startswith("build") or " build " in c))

    def test_noa_does_not_require_a_platform_setting(self):
        Path(self.env["DEMO_ENV_FILE"]).write_text("")
        result = self.run_demo("noa", "doctor", "envoy", "docker", DEMO_PLATFORM="")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_the_noa_runtime_builds_for_amd64_and_the_ui_for_the_demo_platform(self):
        # The SHADi runtime layers on the amd64-only application image and its services are pinned to linux/amd64, while
        # the other demo images follow DEMO_PLATFORM; Compose cannot build both under one DOCKER_DEFAULT_PLATFORM.
        result = self.run_demo("noa", "build", "shadi", "docker", GITHUB_TOKEN="fixture", DEMO_PLATFORM="linux/arm64")
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        runtime = [c for c in calls if c.endswith(" -t ioc-noa-mas-shadi:dev " + str(ROOT / "demos/docker-compose/noa/runtime"))]
        self.assertEqual(len(runtime), 1, calls)
        self.assertIn("--platform linux/amd64 --target shadi --build-arg MAS_IMAGE=", runtime[0])
        ui = [c for c in calls if c.endswith(" -t ioc-noa-demo-ui:dev " + str(ROOT / "demos/docker-compose/noa/ui"))]
        self.assertEqual(len(ui), 1, calls)
        self.assertIn("--platform linux/arm64", ui[0])
        self.assertFalse(any(c.startswith("build noa") or c.endswith("build noa") or c.endswith("build demo-noa-ui") for c in calls))

    def test_noa_leaves_the_cf_default_platform_to_compose(self):
        # The CF images take their platform from DOCKER_DEFAULT_PLATFORM in the CF .env;
        # every demo service sets platform explicitly, so the launcher must not blank it.
        log = self.log.with_name("platform.log")
        result = self.run_demo("noa", "config", "envoy", "docker",
            DOCKER_DEFAULT_PLATFORM="linux/amd64", PLATFORM_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(set(log.read_text().splitlines()), {"x:linux/amd64"})

    def test_the_application_is_the_published_image_at_latest_unless_overridden(self):
        for name, extra, check in (
            ("default", {}, lambda image: self.assertEqual(image, "ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest")),
            ("override", {"DEMO_MAS_IMAGE": "local/noa:dev"}, lambda image: self.assertEqual(image, "local/noa:dev")),
        ):
            with self.subTest(name):
                log = self.log.with_name("image.log")
                log.unlink(missing_ok=True)
                result = self.run_demo("noa", "config", "envoy", "docker", IMAGE_LOG=str(log), **extra)
                self.assertEqual(result.returncode, 0, result.stderr)
                images = set(log.read_text().splitlines())
                self.assertEqual(len(images), 1, images)
                check(images.pop())

    def test_the_ce_is_the_cf_demo_ce_at_latest_selected_by_its_profile(self):
        for name, extra, check in (
            ("default", {}, lambda tag: self.assertEqual(tag, "latest")),
            ("override", {"CF_DEMO_CE_TAG": "2026-10-19-7b576ae"}, lambda tag: self.assertEqual(tag, "2026-10-19-7b576ae")),
        ):
            with self.subTest(name):
                log = self.log.with_name("ce-tag.log")
                log.unlink(missing_ok=True)
                result = self.run_demo("noa", "config", "envoy", "docker", CE_TAG_LOG=str(log), **extra)
                self.assertEqual(result.returncode, 0, result.stderr)
                tags = set(log.read_text().splitlines())
                self.assertEqual(len(tags), 1, tags)
                check(tags.pop())
        built = self.run_demo("noa", "build", "envoy", "docker", GITHUB_TOKEN="fixture")
        self.assertEqual(built.returncode, 0, built.stderr)
        self.assertFalse(any("demo-ce" in c or "fake-ce" in c for c in self.calls() if " build " in c or c.startswith("build")))

    def test_the_cf_demo_ce_gets_its_profile_name_and_the_shipped_policy_unless_overridden(self):
        shipped = str(ROOT / "demos/docker-compose/noa/config/config.json")
        for name, extra, policy in (("default", {}, shipped), ("override", {"DEMO_CONTENT_CONFIG": "/tmp/custom.json"}, "/tmp/custom.json")):
            with self.subTest(name):
                log = self.log.with_name("ce-env.log")
                log.unlink(missing_ok=True)
                result = self.run_demo("noa", "config", "envoy", "docker", CE_ENV_LOG=str(log), **extra)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(set(log.read_text().splitlines()), {f"demo-ce|noa-demo-ce|{policy}"})

    def test_the_demo_does_not_need_a_checkout_of_the_sample_application(self):
        result = self.run_demo("noa", "doctor", "envoy", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any("NOA_SAMPLE_SOURCE" in c for c in self.calls()))
        self.assertNotIn("upstream NOA checkout", result.stderr)

    def test_retired_noa_names_fail_before_docker(self):
        for name in ("noa-trip-planner", "noa-a2a"):
            self.assertNotEqual(self.run_demo(name, "status", "shadi", "docker").returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_removed_financial_demo_fails_before_docker(self):
        for args in (["financial-assistant", "status", "envoy", "docker"], ["name=financial-assistant", "adapter=envoy", "action=status"]):
            result = self.run_demo(*args, make=args[0].startswith("name="))
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("removed", result.stderr)
        self.assertEqual(self.calls(), [])

    def test_make_selects_envoy_for_noa(self):
        result = self.run_demo("name=noa", "adapter=envoy", "infra=docker", "action=status", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any("noa/compose/compose.envoy.yaml" in call and call.endswith("ps --all") for call in self.calls()))
        self.assertFalse(any("compose.shadi.yaml" in call for call in self.calls()))

    def test_noa_has_its_own_mas_state_volume(self):
        log = self.log.with_name("state.log")
        result = self.run_demo("name=noa", "adapter=envoy", "action=status", make=True,
                               STATE_LOG=str(log), DEMO_STATE_VOLUME="")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(log.read_text().splitlines(), ["ioc-scale-demo-noa-state"])

    def test_missing_name_and_unsupported_k8s_do_not_touch_docker(self):
        for args in ([], ["noa", "up", "shadi", "k8s"]):
            with self.subTest(args=args):
                result = self.run_demo(*args)
                self.assertNotEqual(result.returncode, 0)
        self.assertIn("infra must be docker or mini-kube", result.stderr)
        self.assertEqual(self.calls(), [])

    def test_invalid_adapter_and_action_fail_before_docker(self):
        for args in (["noa", "up", "typo", "docker"], ["noa", "typo", "envoy", "docker"]):
            with self.subTest(args=args):
                self.assertNotEqual(self.run_demo(*args).returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_logs_are_bounded_and_do_not_require_source_or_token(self):
        result = self.run_demo("noa", "logs", "shadi", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call.endswith("logs --follow --tail 100") for call in self.calls()))

    def test_doctor_validates_compose_without_building_or_starting(self):
        result = self.run_demo("noa", "doctor", "envoy", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call.endswith("config --quiet") for call in self.calls()))
        self.assertFalse(any(call.startswith("build ") or " up " in call for call in self.calls()))

    def test_reuse_images_starts_shared_stack_without_build_credentials(self):
        result = self.run_demo("name=noa", "adapter=envoy", "build=false", make=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any(call.startswith("build ") for call in self.calls()))
        self.assertTrue(any("CREATE DATABASE cfn_audit" in call for call in self.calls()))
        self.assertTrue(any("--wait-timeout 180" in call for call in self.calls()))

    def test_invalid_compose_prevents_any_start_or_build(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false", CONFIG_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(call.startswith("build ") or " up " in call for call in self.calls()))

    def test_down_never_deletes_volumes(self):
        result = self.run_demo("noa", "down", "shadi", "docker")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(call.endswith("ps --all --services") for call in self.calls()))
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


    def management_plane(self, systems, workspace_cfn="cfn", nodes=None):
        """A fake management plane; the PUTs it received are in self.mgmt_puts and the POSTs in self.mgmt_posts."""
        plane = ManagementPlane(systems, workspace_cfn, nodes)
        self.addCleanup(plane.close)
        self.mgmt_puts, self.mgmt_posts = plane.puts, plane.posts
        return plane.url

    def test_invalid_bootstrap_value_fails_before_docker(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BOOTSTRAP="maybe")
        self.assertEqual(result.returncode, 2)
        self.assertIn("bootstrap must be yes or no", result.stderr)
        self.assertEqual(self.calls(), [])

    def test_bootstrap_defaults_to_yes_and_creates_the_mas_before_the_mas_workload(self):
        mgmt = self.management_plane([])
        result = self.run_demo("name=noa", "adapter=envoy", "build=false", make=True, DEMO_MGMT_URL=mgmt)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        # The bootstrap runs on the host: it creates the MAS with its agents and associates the registered CE ...
        self.assertEqual([path for path, _ in self.mgmt_posts], [
            "/api/workspaces/ws/multi-agentic-systems",
            "/api/workspaces/ws/multi-agentic-systems/created-mas/cognition-engines"])
        self.assertEqual(self.mgmt_posts[0][1]["name"], "ioc-noa-demo")
        self.assertEqual(self.mgmt_posts[1][1], {"ce_id": "ce"})
        # ... and the launcher writes its id to the state volume, then reloads the CFN, then starts the workload.
        write = next(i for i, c in enumerate(calls) if "MAS_ID=created-mas" in c and "/demo-state/mas-id" in c)
        restart = next(i for i, c in enumerate(calls) if c.endswith("restart ioc-scale-cfn-svc"))
        workload = next(i for i, c in enumerate(calls) if " up " in c and "demo-noa-ui" in c)
        self.assertLess(write, restart)
        self.assertLess(restart, workload)
        self.assertFalse(any("demo-bootstrap" in c for c in calls), "there is no bootstrap container")

    def test_the_cfn_name_of_the_cf_env_chooses_the_cfn_the_workspace_is_bound_to(self):
        (Path(self.env["DEMO_CFN_DEPLOYMENT_ROOT"]) / ".env").write_text('CFN_NAME="the chosen one"\n')
        mgmt = self.management_plane([], workspace_cfn=None, nodes=[
            {"id": "other", "name": "another node", "status": "online"},
            {"id": "cfn", "name": "the chosen one", "status": "online"}])
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false", DEMO_BOOTSTRAP="no", DEMO_MGMT_URL=mgmt)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.mgmt_puts, [("/api/workspaces/ws", {"cfn_id": "cfn"})])

    def test_bootstrap_no_starts_the_platform_only_and_skips_the_bootstrap(self):
        mgmt = self.management_plane([], workspace_cfn=None)
        result = self.run_demo("name=noa", "adapter=envoy", "build=false", "bootstrap=no", make=True,
                               DEMO_MGMT_URL=mgmt)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        # The CFN UI cannot bind the workspace, and the management plane refuses CE associations without it.
        self.assertEqual(self.mgmt_puts, [("/api/workspaces/ws", {"cfn_id": "cfn"})])
        self.assertTrue(any(c.endswith("restart ioc-scale-cfn-svc") for c in calls), "the CFN reads its workspace at startup")
        self.assertEqual(self.mgmt_posts, [], "the MAS and the CE association come from the CFN UI")
        # Creating the CE container without starting it only creates the state volume.
        self.assertFalse(any(" up " in c and "--no-start" not in c and ("demo-noa-ui" in c or "noa-mcp" in c or "ioc-scale-cf-demo-ce" in c) for c in calls))
        self.assertTrue(any("rm --stop --force ioc-scale-cf-demo-ce" in c for c in calls))
        self.assertTrue(any("rm -f /demo-state/mas-id" in c for c in calls), "a stale MAS ID must be cleared")
        self.assertTrue(any("ioc-scale-cfn-svc" in c and " up " in c for c in calls), "the CFN must be online for the UI")
        self.assertTrue(any("ioc-scale-cf-mgmt-plane-ui" in c and " up " in c for c in calls))
        self.assertTrue(any("enforcement-explorer-ui" in c and " up " in c for c in calls))
        self.assertIn("Platform ready (bootstrap=no)", result.stdout)

    def test_bootstrap_no_leaves_an_already_bound_workspace_alone(self):
        mgmt = self.management_plane([], workspace_cfn="cfn")
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false", DEMO_BOOTSTRAP="no", DEMO_MGMT_URL=mgmt)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.mgmt_puts, [])
        self.assertFalse(any(c.endswith("restart ioc-scale-cfn-svc") for c in self.calls()))

    def test_register_ce_starts_only_the_ce(self):
        result = self.run_demo("noa", "register-ce", "envoy", "docker", DEMO_BUILD="false")
        self.assertEqual(result.returncode, 0, result.stderr)
        ups = [c for c in self.calls() if " up " in c]
        self.assertEqual(len(ups), 1, ups)
        self.assertTrue(ups[0].endswith("ioc-scale-cf-demo-ce"))

    def test_attach_binds_the_ui_created_mas_and_starts_the_workload(self):
        mas = "0a0a0a0a-1111-2222-3333-444444444444"
        mgmt = self.management_plane([
            {"id": mas, "name": "from-the-ui", "agents": [], "cognition_engines": [{"ce_id": "ce"}]},
            {"id": "99999999-1111-2222-3333-444444444444", "name": "other", "agents": [], "cognition_engines": []}])
        result = self.run_demo("noa", "attach", "envoy", "docker", DEMO_BUILD="false", DEMO_MGMT_URL=mgmt,
                               DEMO_MAS_ID=mas)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        write = next(i for i, c in enumerate(calls) if f"MAS_ID={mas}" in c and "/demo-state/mas-id" in c)
        restart = next(i for i, c in enumerate(calls) if c.endswith("restart ioc-scale-cfn-svc"))
        workload = next(i for i, c in enumerate(calls) if " up " in c and "demo-noa-ui" in c)
        self.assertLess(write, restart)
        self.assertLess(restart, workload)
        self.assertTrue(any(" up " in c and c.endswith("noa-mcp") for c in calls))
        self.assertEqual(self.mgmt_posts, [], "attach never creates anything in the management plane")
        self.assertIn("from-the-ui", result.stderr)

    def test_attach_rejects_other_adapter_before_mutating_its_namespace(self):
        mas='0a0a0a0a-1111-2222-3333-444444444444'
        mgmt=self.management_plane([{'id':mas,'name':'from-the-ui','agents':[],'cognition_engines':[]}])
        for adapter,other in (('envoy','enforcement-shadi-verifier'),('shadi','enforcement-envoy')):
            with self.subTest(adapter=adapter):
                self.log.unlink(missing_ok=True)
                result=self.run_demo('noa','attach',adapter,'docker',DEMO_BUILD='false',DEMO_MGMT_URL=mgmt,
                                     DEMO_MAS_ID=mas,EXISTING_SERVICES=other+'\nnoa-mcp\nmcp-network\nmcp-ingress-guard')
                self.assertNotEqual(result.returncode,0)
                self.assertIn('action=up',result.stderr)
                self.assertTrue(all(c.endswith('ps --all --services') for c in self.calls()),self.calls())

    def test_attach_uses_the_only_mas_when_no_id_is_given(self):
        mas = "0a0a0a0a-1111-2222-3333-444444444444"
        mgmt = self.management_plane([{"id": mas, "name": "only", "agents": [], "cognition_engines": []}])
        result = self.run_demo("noa", "attach", "envoy", "docker", DEMO_BUILD="false", DEMO_MGMT_URL=mgmt)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(f"MAS_ID={mas}" in c for c in self.calls()))
        self.assertIn("warning: no Cognition Engine is associated", result.stderr)

    def test_attach_rejects_unknown_or_ambiguous_mas_before_touching_docker(self):
        one = {"id": "0a0a0a0a-1111-2222-3333-444444444444", "name": "one", "agents": [], "cognition_engines": []}
        two = {"id": "0b0b0b0b-1111-2222-3333-444444444444", "name": "two", "agents": [], "cognition_engines": []}
        for systems, mas_id, message in (
            ([one], "0c0c0c0c-1111-2222-3333-444444444444", "is not in the management plane"),
            ([one, two], "", "Pass mas_id=<uuid>"),
            ([one], "not-a-uuid", "must be the MAS UUID"),
        ):
            with self.subTest(mas_id=mas_id):
                self.log.unlink(missing_ok=True)
                result = self.run_demo("noa", "attach", "envoy", "docker", DEMO_BUILD="false",
                                       DEMO_MGMT_URL=self.management_plane(systems), DEMO_MAS_ID=mas_id)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(message, result.stderr)
                self.assertFalse(any(" up " in c or "restart" in c for c in self.calls()))

    def test_attach_reports_an_unreachable_management_plane(self):
        result = self.run_demo("noa", "attach", "envoy", "docker", DEMO_BUILD="false", DEMO_MGMT_URL="http://127.0.0.1:9")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Cannot read the MAS list", result.stderr)


if __name__ == "__main__":
    unittest.main()
