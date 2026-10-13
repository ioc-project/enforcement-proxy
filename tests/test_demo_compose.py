"""Verify rendered sender-host demos without external checkouts or credentials."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[1]


class DemoComposeTest(unittest.TestCase):

    def test_noa_envoy_uses_native_context_without_content_publication(self):
        services = self.render_noa_profile("envoy")
        ce = services["demo-fake-ce"]
        self.assertEqual(ce["environment"]["OXP_API_URL"], "")
        self.assertEqual(ce["environment"]["DEMO_CE_PROFILE"], "native")
        self.assertEqual(ce["environment"]["DEMO_CE_POLICY_FILE"], "/demo-config/policy.json")
        self.assertEqual(ce["environment"]["DEMO_CE_CONTENT_DESTINATION"], "")
        self.assertEqual(len(json.loads(ce["environment"]["DEMO_CE_NATIVE_SCOPE"])), 3)
        self.assertTrue(ce.get("volumes"))
        for agent in ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
            environment = services[agent]["environment"]
            self.assertFalse(any(key.startswith("OBSERVE_") for key in environment))
        ui = services["demo-noa-ui"]
        self.assertFalse(ui.get("volumes"))
        self.assertNotIn("demo-envoy", ui["depends_on"])
        self.assertIn("noa-ui", services["noa"]["networks"])
        self.assertNotIn("noa-ui", services["demo-envoy"]["networks"])
        self.assertNotIn("ports", services["demo-envoy"])

    def test_archived_noa_shadi_keeps_historical_fixture_configuration(self):
        ce = self.render_noa_profile("shadi")["demo-fake-ce"]
        self.assertEqual(ce["environment"]["OXP_API_URL"], "")
        self.assertEqual(ce["environment"]["DEMO_CE_POLICY_FILE"], "")
        self.assertFalse(ce.get("volumes"))

    def render_noa_profile(self, adapter, overrides=None):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "otel-collector", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce", "ioc-scale-db", "ioc-scale-db-init")))
            root = ROOT / "demos/docker-compose/noa"
            env = dict(os.environ, DEMO_ROOT=str(root), DEMO_PROXY_ROOT=str(ROOT),
                       DEMO_PLATFORM="linux/arm64", NOA_CF_PLATFORM="linux/amd64",
                       NOA_SAMPLE_SOURCE=directory, DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                       DEMO_CONTAINER_PREFIX="ioc-scale-demo-noa", COMPOSE_PROFILES="",
                       AI_GATEWAY_API_KEY="fixture", AI_GATEWAY_BASE_URL="https://gateway.example/v1")
            contract_keys = ("CF_ENFORCEMENT_ADDRESS", "CF_ENFORCEMENT_TIMEOUT", "AUDIT_JOURNAL_ADDRESS",
                             "AUDIT_JOURNAL_QUEUE_CAPACITY", "AUDIT_JOURNAL_RPC_TIMEOUT",
                             "MAX_MEDIATED_BODY_BYTES", "AUDIT_CAPTURE_MAX_BYTES", "AUDIT_REDACT_PATTERNS")
            for key in contract_keys:
                env.pop(key, None)
            settings = Path(directory) / "overrides.env"
            settings.write_text("".join(f"{key}={value}\n" for key, value in (overrides or {}).items()))
            files = [base, ROOT / "demos/shared/compose/compose.yaml"]
            if adapter == "shadi":
                files.append(ROOT / "demos/shared/compose/compose.shadi.yaml")
            files.append(ROOT / "tests/fixtures/noa_shadi_runtime/compose.shadi.yaml" if adapter == "shadi" else root / "compose/compose.envoy.yaml")
            command = ["docker", "compose", "--env-file", str(settings)]
            for path in files:
                command += ["-f", str(path)]
            result = subprocess.run(command + ["config", "--format", "json"],
                                    env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            return json.loads(result.stdout)["services"]

    def test_noa_runtime_defaults_and_decision_budget_reach_both_profiles(self):
        for adapter, runtime, capture_bytes in (("envoy", "demo-envoy", "65536"),
                                                ("shadi", "demo-verifier", "4096")):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                expected = {
                    "CF_ENFORCEMENT_ADDRESS": "ioc-scale-cfn-svc:9003", "CF_ENFORCEMENT_TIMEOUT": "2s",
                    "AUDIT_JOURNAL_ADDRESS": "mediation-core:8081", "AUDIT_JOURNAL_QUEUE_CAPACITY": "256",
                    "AUDIT_JOURNAL_RPC_TIMEOUT": "2s", "MAX_MEDIATED_BODY_BYTES": "65536",
                    "AUDIT_CAPTURE_MAX_BYTES": capture_bytes, "AUDIT_REDACT_PATTERNS": "[]",
                    "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true",
                    "ENFORCEMENT_FAILURE_POSTURE": "fail_closed",
                }
                for key, value in expected.items():
                    self.assertEqual(services[runtime]["environment"].get(key), value, key)
                self.assertEqual(services["mediation-core"]["environment"]["BFF_GRPC_ALLOW_INSECURE_LOCAL"], "true")
                if adapter == "shadi":
                    for agent in ("noa", "noa-moderator", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
                        self.assertEqual(services[agent]["environment"].get("NOA_DECISION_TIMEOUT"), "2s", agent)

    def test_noa_runs_native_mcp_and_routes_to_gateway_without_witnesses(self):
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                mcp = services["noa-mcp"]
                self.assertEqual(mcp["command"], ["/app/bin/mcp-server"])
                self.assertNotIn("ports", mcp)
                self.assertNotIn("noa-llm", services)
                if adapter == "envoy":
                    self.assertEqual(services["demo-config"]["environment"]["AI_GATEWAY_BASE_URL"], "https://gateway.example/v1")
                    self.assertNotIn("noa-moderator", services)
                    self.assertEqual(services["noa"]["environment"]["AGENT_ROLE"], "moderator")
                    self.assertNotIn("ports", services["noa"])
                    for agent in ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
                        self.assertEqual(services[agent]["command"], ["/app/bin/main"])
                        self.assertEqual(services[agent]["environment"]["A2A_TRANSPORT"], "http")
                        self.assertNotIn("OXP_API_URL", services[agent]["environment"])
                        self.assertNotIn("NOA_DECISION_TIMEOUT", services[agent]["environment"])
                else:
                    self.assertEqual(services["noa-moderator"]["environment"]["AI_GATEWAY_BASE_URL"], "https://gateway.example/v1")

    def test_noa_dotenv_overrides_reach_both_runtime_profiles(self):
        overrides = {
            "CF_ENFORCEMENT_ADDRESS": "fixture-cf:9103", "CF_ENFORCEMENT_TIMEOUT": "750ms",
            "AUDIT_JOURNAL_ADDRESS": "fixture-journal:8181", "AUDIT_JOURNAL_QUEUE_CAPACITY": "19",
            "AUDIT_JOURNAL_RPC_TIMEOUT": "350ms", "MAX_MEDIATED_BODY_BYTES": "32768",
            "AUDIT_CAPTURE_MAX_BYTES": "2048", "AUDIT_REDACT_PATTERNS": '["secret=[^ ]+", "token"]',
        }
        for adapter, runtime in (("envoy", "demo-envoy"), ("shadi", "demo-verifier")):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter, overrides)
                for key, value in overrides.items():
                    self.assertEqual(services[runtime]["environment"].get(key), value, key)
                agents = ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")
                if adapter == "shadi": agents += ("noa-moderator",)
                for agent in agents:
                    if adapter == "shadi":
                        self.assertEqual(services[agent]["environment"].get("NOA_DECISION_TIMEOUT"), "750ms", agent)
                    self.assertNotIn("platform", services[agent])
                self.assertEqual(services[runtime]["environment"]["ENFORCEMENT_FAILURE_POSTURE"], "fail_closed")
                if adapter == "shadi":
                    self.assertEqual(services["noa-moderator"]["environment"]["AI_GATEWAY_BASE_URL"], "https://gateway.example/v1")
                    self.assertEqual(services["noa-schedule-agent"]["environment"]["MCP_SERVER_URL"], "http://noa-mcp:8001/mcp")
                    self.assertEqual(len(json.loads(services["demo-credentials"]["environment"]["DEMO_ROUTES"])), 4)
                else:
                    for role in ("moderator", "schedule_agent", "itinerary_agent", "concierge_agent"):
                        service = "noa" if role == "moderator" else "noa-" + role.replace("_", "-")
                        self.assertEqual(services[service]["environment"]["AI_GATEWAY_BASE_URL"],
                                         f"https://envoy:8444/llm/{role}/v1")

    def test_noa_envoy_validates_configuration_before_governed_agents_start(self):
        services = self.render_noa_profile("envoy")
        envoy = services["demo-envoy"]
        self.assertEqual(envoy.get("restart"), "on-failure")
        self.assertEqual(envoy.get("healthcheck", {}).get("test"),
                         ["CMD", "/usr/local/bin/envoy", "--mode", "validate", "-c", "/etc/envoy/envoy.yaml"])
        for agent in ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
            self.assertEqual(services[agent]["depends_on"]["demo-envoy"]["condition"], "service_healthy", agent)

    def test_noa_enforcement_profiles_have_explicit_unique_container_names(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "otel-collector", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce", "ioc-scale-db", "ioc-scale-db-init")))
            root = ROOT / "demos/docker-compose/noa"
            env = dict(os.environ, DEMO_ROOT=str(root), DEMO_PROXY_ROOT=str(ROOT), DEMO_PLATFORM="linux/arm64",
                NOA_CF_PLATFORM="linux/amd64", NOA_SAMPLE_SOURCE=directory, DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                DEMO_CONTAINER_PREFIX="ioc-scale-demo-noa", AI_GATEWAY_API_KEY="fixture", AI_GATEWAY_BASE_URL="https://gateway.example/v1")
            for adapter in ("envoy", "shadi"):
                with self.subTest(adapter=adapter):
                    files = [base, ROOT / "demos/shared/compose/compose.yaml"]
                    if adapter == "shadi": files.append(ROOT / "demos/shared/compose/compose.shadi.yaml")
                    files.append(ROOT / "tests/fixtures/noa_shadi_runtime/compose.shadi.yaml" if adapter == "shadi" else root / "compose/compose.envoy.yaml")
                    command = ["docker", "compose"]
                    for path in files: command += ["-f", str(path)]
                    result = subprocess.run(command + ["config", "--format", "json"], env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    services = json.loads(result.stdout)["services"]
                    self.assert_named_services({k: v for k, v in services.items() if v["image"] != "fixture"})
                    self.assertEqual(services["noa"]["image"], "ioc-noa-mas:dev")
                    self.assertEqual(services["demo-noa-ui"]["image"], "ioc-noa-demo-ui:dev")
                    self.assertNotIn("platform", services["demo-noa-ui"])
                    for name in ("ioc-scale-cf-mgmt-svc", "ioc-scale-db", "ioc-scale-db-init"):
                        self.assertEqual(services[name]["platform"], "linux/amd64")
                    agents = ("noa", "noa-mcp", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")
                    if adapter == "shadi": agents += ("noa-moderator",)
                    for name in agents:
                        self.assertEqual(services[name]["image"], "ioc-noa-mas:dev")
                        self.assertNotIn("platform", services[name])
                    for name in ("mediation-core", "enforcement-explorer-ui", "oxp-api", "ioc-scale-cfn-svc", "demo-fake-ce", "demo-bootstrap"):
                        self.assertNotIn("platform", services[name])
                    if adapter == "shadi":
                        self.assertNotIn("demo-envoy", services)
                        self.assertEqual(services["noa-moderator"]["command"][-1], "noa_demo.shadi")
                        for name in ("noa", "noa-moderator", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
                            self.assertEqual(services[name]["user"], "65532:65532")
                            self.assertFalse(any(v["target"] == "/credentials" for v in services[name].get("volumes", [])))

    def test_selected_demo_owns_bootstrap_policy_and_state(self):
        source_services = yaml.safe_load((ROOT / "demos/shared/compose/compose.yaml").read_text())["services"]
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce")))
            for demo in ("agentbridge-sre", "financial-assistant"):
                with self.subTest(demo=demo):
                    demo_root = ROOT / "demos/docker-compose" / demo
                    env = dict(os.environ, DEMO_PLATFORM="linux/arm64", DEMO_ROOT=str(demo_root),
                               DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                               DEMO_STATE_VOLUME="fixture-" + demo, COMPOSE_PROFILES="")
                    config_root = demo_root / "config" if demo == "noa" else demo_root
                    env.update(DEMO_POLICY_CONFIG=str(config_root / "fake-ce/policy.json"),
                               DEMO_BOOTSTRAP_CONFIG_FILE=str(config_root / "bootstrap.json"))
                    result = subprocess.run(["docker", "compose", "-f", str(base),
                        "-f", str(ROOT / "demos/shared/compose/compose.yaml"),
                        "config", "--format", "json"], env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    config = json.loads(result.stdout)
                    for service_name, source, destination, variable in (
                        ("demo-bootstrap", config_root / "bootstrap.json", "/demo-config/bootstrap.json", "DEMO_BOOTSTRAP_CONFIG"),
                        ("demo-fake-ce", config_root / "fake-ce/policy.json", "/demo-config/policy.json", "DEMO_CE_POLICY_FILE"),
                    ):
                        service = config["services"][service_name]
                        self.assertEqual(service["environment"][variable], destination)
                        mount = next(v for v in service["volumes"] if v["target"] == destination)
                        self.assertEqual(mount["source"], str(source))
                        self.assertTrue(mount["read_only"])
                        # Compose v5 omits false-valued fields from JSON output.
                        self.assertFalse(mount.get("bind", {}).get("create_host_path", False))
                        declared = next(v for v in source_services[service_name]["volumes"]
                            if isinstance(v, dict) and v["target"] == destination)
                        self.assertIs(declared["bind"]["create_host_path"], False)
                    self.assertEqual(config["volumes"]["demo-state"]["name"], "fixture-" + demo)

    def test_sre_envoy_isolates_go_callers_from_destinations(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "otel-collector", "noa-trip-planner",
                             "ioc-scale-cfn-svc", "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce")))
            for demo, caller, receiver, ui in (
                ("agentbridge-sre", "demo-triage-api", "demo-remediation", "demo-triage-ui"),
            ):
                with self.subTest(demo=demo):
                    env = dict(os.environ, DEMO_PLATFORM="linux/arm64", DEMO_PROXY_ROOT=str(ROOT),
                               DEMO_ROOT=str(ROOT / "demos/docker-compose" / demo),
                               DEMO_SCENARIO="sre",
                               DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture", COMPOSE_PROFILES="")
                    result = subprocess.run(["docker", "compose", "-f", str(base),
                        "-f", str(ROOT / "demos/shared/compose/compose.yaml"),
                        "-f", str(ROOT / "demos/docker-compose" / demo / "compose.yaml"),
                        "-f", str(ROOT / "demos/shared/compose/compose.envoy.yaml"),
                        "-f", str(ROOT / "demos/docker-compose" / demo / "compose.envoy.yaml"),
                        "config", "--format", "json"], env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    services = json.loads(result.stdout)["services"]
                    self.assert_named_services({k: v for k, v in services.items() if v["image"] != "fixture"})
                    self.assertFalse({"demo-verifier", "demo-credentials", "triage", "remediation-agent",
                                      "noa-caller", "noa-planner"} & services.keys())
                    image = "ioc-sre-agent:dev"
                    self.assertEqual(services[caller]["image"], image)
                    self.assertEqual(services[receiver]["image"], image)
                    self.assertEqual(services[caller]["environment"]["ADAPTER"], "envoy")
                    self.assertFalse(set(services[caller]["networks"]) & set(services[receiver]["networks"]))
                    self.assertNotIn("ports", services[receiver])
                    self.assertTrue(set(services[caller]["networks"]) <= set(services[ui]["networks"]))
                    self.assertEqual(services["demo-envoy"]["environment"]["ENFORCEMENT_FAILURE_POSTURE"], "fail_closed")
                    self.assertEqual(services["demo-config"]["image"], "ioc-demo-envoy-setup:dev")
                    setup_mount = next(v for v in services["demo-config"]["volumes"] if v["target"] == "/opt/setup.py")
                    self.assertEqual(setup_mount["source"], str(ROOT / "demos/docker-compose" / demo / "envoy/setup.py"))

    def test_execution_mode_layout(self):
        for group in ("docker-compose", "k8s", "shared"):
            self.assertTrue((ROOT / "demos" / group / "README.md").is_file())
        self.assertFalse((ROOT / "demos/shadi/README.md").exists())

    def assert_named_services(self, services):
        names = []
        for name, service in services.items():
            self.assertTrue(service.get("container_name", "").startswith("ioc-scale-"), name)
            names.append(service["container_name"])
        self.assertEqual(len(names), len(set(names)))

    def test_envoy_financial_has_no_shadi_or_slim_dependencies(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "otel-collector",
                             "ioc-scale-cfn-svc", "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce")))
            env = dict(os.environ, DEMO_PLATFORM="linux/arm64",
                       DEMO_ROOT=str(ROOT / "demos/docker-compose/financial-assistant"),
                       DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                       LLM_API_BASE="https://fixture", LLM_API_KEY="fixture",
                       LLM_MODEL_ID="fixture", COMPOSE_PROFILES="")
            command = ["docker", "compose", "-f", str(base),
                       "-f", str(ROOT / "demos/shared/compose/compose.yaml"),
                       "-f", str(ROOT / "demos/docker-compose/financial-assistant/compose.envoy.yaml"),
                       "config", "--format", "json"]
            result = subprocess.run(command, env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            services = json.loads(result.stdout)["services"]
            self.assert_named_services({k: v for k, v in services.items()
                                        if v["image"] != "fixture"})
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
            self.assertEqual(services["envoy"]["environment"]["AUDIT_JOURNAL_ADDRESS"], "mediation-core:8081")
            self.assertEqual(services["envoy-credentials"]["image"], "ioc-demo-envoy-setup:dev")

    def test_direct_hosts_share_core_and_never_mount_other_identities(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "otel-collector", "noa-trip-planner", "ioc-scale-cfn-svc", "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce")))
            for demo, hosts, route_count in (
                ("agentbridge-sre", ["triage", "remediation-agent"], 1),
                ("financial-assistant", ["financial-ui", "loan-advisor", "credit-bureau-agent", "fraud-agent"], 3),
            ):
                with self.subTest(demo=demo):
                    env = dict(os.environ, DEMO_PLATFORM="linux/arm64", DEMO_ROOT=str(ROOT / "demos/docker-compose" / demo),
                        DEMO_AUDIT_DB_PASSWORD="fixture-only", CFN_NAME="fixture", COMPOSE_PROFILES="",
                        LLM_API_BASE="https://fixture", LLM_API_KEY="fixture-only", LLM_MODEL_ID="fixture")
                    command = ["docker", "compose", "-f", str(base), "-f", str(ROOT / "demos/shared/compose/compose.yaml"),
                               "-f", str(ROOT / "demos/shared/compose/compose.shadi.yaml"),
                               "-f", str(ROOT / "demos/docker-compose" / demo / "compose.yaml")]
                    if demo != "financial-assistant":
                        command += ["-f", str(ROOT / "demos/docker-compose" / demo / "compose.shadi.yaml")]
                    command += ["config", "--format", "json"]
                    result = subprocess.run(command, env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    services = json.loads(result.stdout)["services"]
                    self.assert_named_services({k: v for k, v in services.items()
                                                if v["image"] != "fixture"})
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
                    self.assertEqual(verifier["AUDIT_JOURNAL_ADDRESS"], "mediation-core:8081")
                    self.assertIn("SHADI_VERIFIER_TLS_CA_FILE", verifier)
                    self.assertNotIn("ports", services["demo-verifier"])
                    self.assertEqual(services["mediation-core"]["image"], "ioc-scaling-enforcement-mediation:dev")
                    self.assertEqual(services["enforcement-explorer-ui"]["environment"]["PUBLIC_API_BASE_URL"], "http://127.0.0.1:18082")
                    self.assertEqual(services["oxp-api"]["environment"]["CLICKHOUSE_DATABASE"], "default")
                    self.assertEqual(services["oxp-api"]["depends_on"]["oxp-clickhouse-init"]["condition"], "service_completed_successfully")
                    self.assertEqual(services["demo-fake-ce"]["environment"]["OXP_API_URL"], "http://oxp-api:8000")

    def test_clean_noa_has_upstream_mas_mcp_and_no_enforcement_stack(self):
        with tempfile.TemporaryDirectory() as directory:
            sample = Path(directory) / "upstream"
            env = dict(os.environ, COMPOSE_PROFILES="", NOA_SAMPLE_SOURCE=str(sample),
                       NOA_DEMO_ROOT=str(ROOT / "demos/docker-compose/noa"),
                       AI_GATEWAY_BASE_URL="https://fixture", AI_GATEWAY_API_KEY="fixture")
            result = subprocess.run(["docker", "compose", "-f", str(ROOT / "demos/docker-compose/noa/compose/compose.yaml"),
                                     "config", "--format", "json"], env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            config = json.loads(result.stdout)
            services = config["services"]
            self.assertEqual(set(services), {"noa", "noa-mcp", "slim", "demo-noa-ui"})
            self.assertEqual(services["noa"]["command"], ["/app/bin/main"])
            self.assertEqual(services["noa-mcp"]["command"], ["/app/bin/mcp-server"])
            self.assertEqual(services["noa"]["build"]["context"], str(sample))
            self.assertEqual(services["slim"]["volumes"][0]["source"], str(sample / "slim-config.yaml"))
            self.assertEqual(services["noa"]["environment"]["TOOL_TRANSPORT"], "mcp")
            self.assertEqual(services["noa-mcp"]["image"], services["noa"]["image"])
            for name in ("noa", "noa-mcp"):
                self.assertEqual(services[name]["environment"]["OTLP_HTTP_ENDPOINT"], "http://otel-collector:4318")
            self.assertTrue(config["networks"]["telemetry"]["external"])
            for service in services.values():
                self.assertTrue(set(service.get("depends_on", {})) <= services.keys())


if __name__ == "__main__":
    unittest.main()
