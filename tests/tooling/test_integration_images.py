# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Make contracts for reusing explicitly prepared integration images."""
import os
from pathlib import Path
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[2]


class IntegrationImagesTest(unittest.TestCase):
    def dry_run(self, target, *variables):
        env = os.environ.copy()
        for key in ("INTEGRATION_IMAGES_PREBUILT", "MAKEFLAGS", "MFLAGS",
                    "CONTROLLER_OPERATOR_DOCKER_IMAGE", "CONTROLLER_APPLICATION_IMAGE"):
            env.pop(key, None)
        result = subprocess.run(
            ["make", "--no-print-directory", "-n", target, *variables],
            cwd=ROOT, env=env, capture_output=True, text=True, check=True,
        )
        return result.stdout

    def test_envoy_ci_runs_response_barrier_with_loaded_images(self):
        commands = self.dry_run("integration-envoy", "INTEGRATION_IMAGES_PREBUILT=1",
                                "SIDECAR_IMAGE=registry.example/publish-sidecar",
                                "ENVOY_RUNTIME_IMAGE=registry.example/publish-envoy")
        barrier = next(line for line in commands.splitlines() if "noa_response_barrier.py" in line)
        self.assertIn('--plugin-image "ioc-composed-sidecar:integration"', barrier)
        self.assertIn('--envoy-image "envoyproxy/envoy:contrib-v1.38.0"', barrier)

    def test_prebuilt_suites_keep_all_qualification_drivers_without_builds(self):
        for adapter, first_driver in (
            ("envoy", "composed_envoy_e2e.py"),
        ):
            with self.subTest(adapter=adapter):
                commands = self.dry_run(
                    f"integration-{adapter}", "INTEGRATION_IMAGES_PREBUILT=1",
                )
                self.assertIn(f"python3 scripts/integration/{first_driver} --skip-build", commands)
                self.assertIn(f"canonical_controller_e2e.py --adapter {adapter}", commands)
                self.assertIn(f"canonical_mcp_e2e.py --adapter {adapter}", commands)
                self.assertNotIn("docker build", commands)
                self.assertNotIn("GITHUB_TOKEN", commands)
                self.assertIn("docker image inspect ioc-operator-docker:integration", commands)
                self.assertIn("docker image inspect ioc-controller-application:integration", commands)

    def test_default_suites_still_build_current_sources(self):
        for adapter, first_driver in (
            ("envoy", "composed_envoy_e2e.py"),
        ):
            for variables in ((), ("INTEGRATION_IMAGES_PREBUILT=0",)):
                with self.subTest(adapter=adapter, variables=variables):
                    commands = self.dry_run(f"integration-{adapter}", *variables)
                    self.assertIn(f"python3 scripts/integration/{first_driver}\n", commands)
                    self.assertNotIn("--skip-build", commands)
                    self.assertIn("--target docker-runtime", commands)
                    self.assertIn("--target posix-runtime", commands)
                    self.assertNotIn("GITHUB_TOKEN", commands)
                    self.assertNotIn("--secret", commands)

    def test_prebuilt_image_checks_honor_selected_tags(self):
        controller = self.dry_run(
            "integration-controller-image", "INTEGRATION_IMAGES_PREBUILT=1",
            "CONTROLLER_OPERATOR_DOCKER_IMAGE=local/operator:prepared",
            "CONTROLLER_APPLICATION_IMAGE=local/application:prepared",
        )
        self.assertEqual(controller.splitlines(), [
            "docker image inspect local/operator:prepared",
            "docker image inspect local/application:prepared",
        ])
