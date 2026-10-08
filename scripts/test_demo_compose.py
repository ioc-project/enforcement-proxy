"""Render sender-host demos without external checkouts or credentials."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class DemoComposeTest(unittest.TestCase):
    def test_envoy_financial_has_no_shadi_or_slim_dependencies(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "otel-collector",
                             "ioc-scale-cfn-svc", "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce")))
            env = dict(os.environ, DEMO_PLATFORM="linux/arm64",
                       DEMO_ROOT=str(ROOT / "demos/shadi/financial-assistant"),
                       DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                       LLM_API_BASE="https://fixture", LLM_API_KEY="fixture",
                       LLM_MODEL_ID="fixture", COMPOSE_PROFILES="")
            command = ["docker", "compose", "-f", str(base),
                       "-f", str(ROOT / "demos/shared/compose.yaml"),
                       "-f", str(ROOT / "demos/shadi/financial-assistant/compose.envoy.yaml"),
                       "config", "--format", "json"]
            result = subprocess.run(command, env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            services = json.loads(result.stdout)["services"]
            self.assertTrue({"envoy", "sidecar-init", "traceparent-init", "envoy-credentials"} <= services.keys())
            self.assertFalse({"demo-verifier", "demo-credentials", "financial-ui"} & services.keys())
            for service in services.values():
                self.assertNotIn("shadi", service["image"])
                self.assertNotIn("slim", service["image"])
                self.assertTrue(set(service.get("depends_on", {})) <= services.keys())
            for name in ("financial-a2a-adapter", "loan-advisor", "credit-bureau-agent", "fraud-agent"):
                self.assertEqual(services[name]["image"], "ioc-financial-http-agent:dev")
                self.assertNotIn("ports", services[name])
                self.assertNotIn("SLIM_URL", services[name]["environment"])
            self.assertNotIn("LLM_API_KEY", services["financial-a2a-adapter"]["environment"])
            self.assertEqual(services["envoy"]["environment"]["ENFORCEMENT_FAILURE_POSTURE"], "fail_closed")
            self.assertEqual(services["envoy"]["environment"]["AUDIT_JOURNAL_ADDRESS"], "controller:8081")

    def test_direct_hosts_share_core_and_never_mount_other_identities(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "otel-collector", "noa-trip-planner", "ioc-scale-cfn-svc", "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce")))
            for demo, hosts, route_count in (
                ("agentbridge-sre", ["triage", "remediation-agent"], 1),
                ("financial-assistant", ["financial-ui", "loan-advisor", "credit-bureau-agent", "fraud-agent"], 3),
                ("noa-trip-planner", ["noa-caller", "noa-planner"], 1),
            ):
                with self.subTest(demo=demo):
                    env = dict(os.environ, DEMO_PLATFORM="linux/arm64", DEMO_ROOT=str(ROOT / "demos/shadi" / demo),
                        DEMO_AUDIT_DB_PASSWORD="fixture-only", CFN_NAME="fixture", COMPOSE_PROFILES="",
                        LLM_API_BASE="https://fixture", LLM_API_KEY="fixture-only", LLM_MODEL_ID="fixture")
                    command = ["docker", "compose", "-f", str(base), "-f", str(ROOT / "demos/shared/compose.yaml"),
                               "-f", str(ROOT / "demos/shared/shadi-host/compose.yaml"),
                               "-f", str(ROOT / "demos/shadi" / demo / "compose.yaml"), "config", "--format", "json"]
                    result = subprocess.run(command, env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    services = json.loads(result.stdout)["services"]
                    self.assertNotIn("demo-agentbridge", services)
                    self.assertNotIn("demo-slim", services)
                    self.assertNotIn("demo-slim-observation-gateway", services)
                    self.assertNotIn("ioc-scale-cf-demo-ce", services)
                    setup = services["demo-credentials"]["environment"]
                    self.assertEqual(json.loads(setup["DEMO_HOSTS"]), hosts)
                    self.assertEqual(len(json.loads(setup["DEMO_ROUTES"])), route_count)
                    for host in hosts:
                        config = services[host]
                        self.assertEqual(config["image"], "ioc-demo-shadi-host:dev")
                        mounts = [v for v in config["volumes"] if v["target"] == "/credentials"]
                        self.assertEqual(len(mounts), 1)
                        self.assertTrue(mounts[0]["source"].endswith("/credentials/" + host))
                        self.assertTrue(mounts[0]["read_only"])
                        self.assertNotIn("ports", config)
                    verifier = services["demo-verifier"]["environment"]
                    self.assertEqual(verifier["ENFORCEMENT_FAILURE_POSTURE"], "fail_closed")
                    self.assertEqual(verifier["CF_ENFORCEMENT_ADDRESS"], "ioc-scale-cfn-svc:9003")
                    self.assertEqual(verifier["AUDIT_JOURNAL_ADDRESS"], "controller:8081")
                    self.assertIn("SHADI_VERIFIER_TLS_CA_FILE", verifier)
                    self.assertNotIn("ports", services["demo-verifier"])
                    self.assertEqual(services["controller"]["image"], "ioc-enforcement-proxy-controller:dev")
                    self.assertEqual(services["enforcement-explorer-ui"]["environment"]["PUBLIC_API_BASE_URL"], "http://127.0.0.1:18082")
                    self.assertEqual(services["oxp-api"]["environment"]["CLICKHOUSE_DATABASE"], "default")
                    self.assertEqual(services["oxp-api"]["depends_on"]["oxp-clickhouse-init"]["condition"], "service_completed_successfully")
                    self.assertEqual(services["demo-fake-ce"]["environment"]["OXP_API_URL"], "http://oxp-api:8000")


if __name__ == "__main__":
    unittest.main()
