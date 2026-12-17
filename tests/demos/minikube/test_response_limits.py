# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Render the operator runtime ConfigMap from each demo's owner settings."""
import importlib.util
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[3]
CHART = ROOT / "deployments/helm/ioc-enforcement-proxy"


class ResponseLimitsTest(unittest.TestCase):
    def test_owner_limits_reach_rendered_envoy_runtime(self):
        overrides = {
            "A2A_RESPONSE_ENABLED": "true",
            "A2A_RESPONSE_HOLD_TIMEOUT": "20s",
            "A2A_RESPONSE_MAX_CONCURRENT": "1",
        }
        with tempfile.TemporaryDirectory() as directory:
            owner = Path(directory) / ".env"
            owner.write_text("".join(f"{k}={v}\n" for k, v in overrides.items()))
            for demo in ("noa/runtime", "example-mas/scripts"):
                with self.subTest(demo=demo):
                    module = importlib.util.spec_from_file_location(
                        "demo_settings", ROOT / "qualification/mini-kube" / demo / "settings.py"
                    )
                    settings = importlib.util.module_from_spec(module)
                    module.loader.exec_module(settings)
                    env = settings.environment(owner, environ={})
                    runtime = settings.runtime(env, "envoy")
                    values = {"operator": {"runtime": runtime, "workloadNamespaces": ["demo"],
                                           "development": {"allowInsecure": True}}}
                    rendered = subprocess.run(
                        ["helm", "template", "demo", str(CHART), "-f", "-",
                         "--show-only", "templates/operator/config.yaml"],
                        input=json.dumps(values), text=True, capture_output=True, check=True,
                    )
                    config = yaml.safe_load(rendered.stdout)
                    self.assertEqual(config["kind"], "ConfigMap")
                    self.assertEqual({k: config["data"].get(k) for k in overrides}, overrides)
                    other = settings.runtime(env, "openshell")
                    self.assertEqual(other["A2A_RESPONSE_ENABLED"], "false")
                    self.assertNotIn("A2A_RESPONSE_HOLD_TIMEOUT", other)
                    self.assertNotIn("A2A_RESPONSE_MAX_CONCURRENT", other)
