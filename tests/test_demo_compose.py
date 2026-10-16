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

    def test_noa_envoy_ce_configuration_without_content_publication(self):
        services = self.render_noa_profile("envoy")
        ce = services["demo-fake-ce"]
        self.assertEqual(ce["environment"]["OXP_API_URL"], "http://oxp-api:8000")
        self.assertNotIn("CE_PROFILE", ce["environment"])
        self.assertEqual(ce["environment"]["CE_POLICY_FILE"], "/demo-config/policy.json")
        self.assertEqual(ce["environment"]["CE_MAS_FILE"], "/demo-state/mas-id")
        self.assertEqual(ce["environment"]["OXP_API_URL"], "http://oxp-api:8000")
        self.assertTrue(ce.get("volumes"))
        for agent in ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
            environment = services[agent]["environment"]
            self.assertFalse(any(key.startswith("OBSERVE_") for key in environment))
        ui = services["demo-noa-ui"]
        self.assertFalse(ui.get("volumes"))
        self.assertNotIn("enforcement-envoy", ui["depends_on"])
        self.assertIn("noa-ui", services["noa"]["networks"])
        self.assertNotIn("noa-ui", services["enforcement-envoy"]["networks"])
        self.assertNotIn("ports", services["enforcement-envoy"])

    def test_both_adapters_use_the_same_ce_configuration(self):
        envoy = self.render_noa_profile("envoy")["demo-fake-ce"]
        shadi = self.render_noa_profile("shadi")["demo-fake-ce"]
        self.assertEqual(envoy["environment"], shadi["environment"])
        self.assertEqual(envoy["volumes"], shadi["volumes"])
        self.assertEqual(envoy["healthcheck"], shadi["healthcheck"])
        self.assertEqual(shadi["environment"]["OXP_API_URL"], "http://oxp-api:8000")
        self.assertEqual(shadi["environment"]["CE_POLICY_FILE"], "/demo-config/policy.json")
        self.assertIn("readyz", " ".join(shadi["healthcheck"]["test"]))
        self.assertIn("fake-ce", shadi["networks"]["default"]["aliases"])

    def render_noa_profile(self, adapter, overrides=None):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    container_name: {name}\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "clickhouse-server", "otel-collector", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce", "ioc-scale-db", "ioc-scale-db-init")))
            root = ROOT / "demos/docker-compose/noa"
            env = dict(os.environ, DEMO_ROOT=str(root), DEMO_PROXY_ROOT=str(ROOT),
                       DEMO_PLATFORM="linux/arm64",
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
            files = [base, ROOT / "demos/shared/compose/compose.yaml", root / "compose/compose.yaml"]
            if adapter == "shadi":
                files.append(ROOT / "demos/shared/compose/compose.shadi.yaml")
            files.append(root / f"compose/compose.{adapter}.yaml")
            command = ["docker", "compose", "--env-file", str(settings)]
            for path in files:
                command += ["-f", str(path)]
            result = subprocess.run(command + ["config", "--format", "json"],
                                    env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            return json.loads(result.stdout)["services"]

    def test_demo_overlays_only_override_cf_services_they_need(self):
        """The CF deployment owns its services; demos add enforcement services on top."""
        cf_compose = ROOT.parent / "ioc-scale-cf-deployment/docker-compose.yml"
        if not cf_compose.exists():
            self.skipTest("sibling ioc-scale-cf-deployment checkout required")

        class Loader(yaml.SafeLoader):
            pass

        for tag in ("!reset", "!override"):
            Loader.add_constructor(tag, lambda loader, node: None)
        cf_services = set(yaml.load(cf_compose.read_text(), Loader=Loader)["services"])
        # otel-collector: the demo's collector config and network reach for the event exporter.
        # ioc-scale-cf-demo-ce: switched off, the shared demo CE replaces it.
        # ioc-scale-cfn-svc: the published tag that carries span_id (CF's own pin predates it).
        allowed = {"otel-collector", "ioc-scale-cf-demo-ce", "ioc-scale-cfn-svc"}
        overlays = [ROOT / "demos/shared/compose/compose.yaml", ROOT / "demos/shared/compose/compose.shadi.yaml",
                    ROOT / "demos/docker-compose/noa/compose/compose.envoy.yaml",
                    ROOT / "demos/docker-compose/noa/compose/compose.shadi.yaml"]
        for overlay in overlays:
            with self.subTest(overlay=str(overlay.relative_to(ROOT))):
                services = set((yaml.load(overlay.read_text(), Loader=Loader) or {}).get("services", {}))
                self.assertEqual((services & cf_services) - allowed, set())

    def test_noa_ce_policy_defaults_to_the_shipped_file_and_follows_demo_policy_config(self):
        shipped = str(ROOT / "demos/docker-compose/noa/config/fake-ce/policy.json")
        chosen = str(ROOT / "demos/docker-compose/noa/config/fake-ce/custom-policy.json")
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter):
                default = self.render_noa_profile(adapter)["demo-fake-ce"]["volumes"]
                self.assertEqual([v["source"] for v in default if v["target"] == "/demo-config/policy.json"], [shipped])
                selected = self.render_noa_profile(adapter, {"DEMO_POLICY_CONFIG": chosen})["demo-fake-ce"]["volumes"]
                self.assertEqual([v["source"] for v in selected if v["target"] == "/demo-config/policy.json"], [chosen])

    def test_noa_ce_reads_a2a_content_from_the_session_unless_the_events_profile_is_selected(self):
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter):
                self.assertEqual(self.render_noa_profile(adapter)["demo-fake-ce"]["environment"]["CE_EVIDENCE"], "topology")
                selected = self.render_noa_profile(adapter, {"DEMO_CE_EVIDENCE": "events"})
                self.assertEqual(selected["demo-fake-ce"]["environment"]["CE_EVIDENCE"], "events")

    def test_noa_realtime_events_are_common_to_both_adapters(self):
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                exporter = services["event-exporter"]
                self.assertEqual(exporter["image"], "ghcr.io/cisco-eti/oxp/container-images/event-exporter:0.0.0-49-gac8dfca")
                self.assertEqual(exporter["platform"], "linux/amd64")
                self.assertNotIn("pull_policy", exporter)
                self.assertEqual(exporter["environment"]["CLICKHOUSE_HOST"], "clickhouse-server")
                self.assertEqual(exporter["environment"]["CLICKHOUSE_DATABASE"], "default")
                self.assertEqual(exporter["depends_on"]["clickhouse-server"]["condition"], "service_healthy")
                self.assertNotIn("ports", exporter)
                collector = services["otel-collector"]
                self.assertIn("event-exporter", collector["depends_on"])
                self.assertIn("/etc/otel-collector-config.yaml", [v["target"] for v in collector["volumes"]])

    def test_noa_runtime_defaults_and_decision_budget_reach_both_profiles(self):
        for adapter, runtime, capture_bytes in (("envoy", "enforcement-envoy", "65536"),
                                                ("shadi", "enforcement-shadi-verifier", "4096")):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                expected = {
                    "CF_ENFORCEMENT_ADDRESS": "ioc-scale-cfn-svc:9003", "CF_ENFORCEMENT_TIMEOUT": "2s",
                    "AUDIT_JOURNAL_ADDRESS": "enforcement-mediation-core:8081", "AUDIT_JOURNAL_QUEUE_CAPACITY": "256",
                    "AUDIT_JOURNAL_RPC_TIMEOUT": "2s", "MAX_MEDIATED_BODY_BYTES": "65536",
                    "AUDIT_CAPTURE_MAX_BYTES": capture_bytes, "AUDIT_REDACT_PATTERNS": "[]",
                    "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true",
                    "ENFORCEMENT_FAILURE_POSTURE": "fail_closed",
                }
                for key, value in expected.items():
                    self.assertEqual(services[runtime]["environment"].get(key), value, key)
                self.assertEqual(services["enforcement-mediation-core"]["environment"]["BFF_GRPC_ALLOW_INSECURE_LOCAL"], "true")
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
                    self.assertEqual(services["enforcement-envoy-config"]["environment"]["AI_GATEWAY_BASE_URL"], "https://gateway.example/v1")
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
        for adapter, runtime in (("envoy", "enforcement-envoy"), ("shadi", "enforcement-shadi-verifier")):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter, overrides)
                for key, value in overrides.items():
                    self.assertEqual(services[runtime]["environment"].get(key), value, key)
                agents = ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")
                if adapter == "shadi": agents += ("noa-moderator",)
                for agent in agents:
                    if adapter == "shadi":
                        self.assertEqual(services[agent]["environment"].get("NOA_DECISION_TIMEOUT"), "750ms", agent)
                    self.assertEqual(services[agent]["platform"], "linux/arm64")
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
        envoy = services["enforcement-envoy"]
        self.assertEqual(envoy.get("restart"), "on-failure")
        self.assertEqual(envoy.get("healthcheck", {}).get("test"),
                         ["CMD", "/usr/local/bin/envoy", "--mode", "validate", "-c", "/etc/envoy/envoy.yaml"])
        for agent in ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
            self.assertEqual(services[agent]["depends_on"]["enforcement-envoy"]["condition"], "service_healthy", agent)

    def test_noa_enforcement_profiles_have_explicit_unique_container_names(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    container_name: {name}\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "clickhouse-server", "otel-collector", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce", "ioc-scale-db", "ioc-scale-db-init")))
            root = ROOT / "demos/docker-compose/noa"
            env = dict(os.environ, DEMO_ROOT=str(root), DEMO_PROXY_ROOT=str(ROOT), DEMO_PLATFORM="linux/arm64",
                NOA_SAMPLE_SOURCE=directory, DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                DEMO_CONTAINER_PREFIX="ioc-scale-demo-noa", AI_GATEWAY_API_KEY="fixture", AI_GATEWAY_BASE_URL="https://gateway.example/v1")
            for adapter in ("envoy", "shadi"):
                with self.subTest(adapter=adapter):
                    files = [base, ROOT / "demos/shared/compose/compose.yaml", root / "compose/compose.yaml"]
                    if adapter == "shadi": files.append(ROOT / "demos/shared/compose/compose.shadi.yaml")
                    files.append(root / f"compose/compose.{adapter}.yaml")
                    mas_image = "ioc-noa-mas-shadi:dev" if adapter == "shadi" else "ioc-noa-mas:dev"
                    command = ["docker", "compose"]
                    for path in files: command += ["-f", str(path)]
                    result = subprocess.run(command + ["config", "--format", "json"], env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    services = json.loads(result.stdout)["services"]
                    self.assert_named_services({k: v for k, v in services.items() if v["image"] != "fixture"})
                    self.assertEqual(services["noa"]["image"], mas_image)
                    self.assertEqual(services["demo-noa-ui"]["image"], "ioc-noa-demo-ui:dev")
                    self.assertEqual(services["demo-noa-ui"]["platform"], "linux/arm64")
                    agents = ("noa", "noa-mcp", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")
                    if adapter == "shadi": agents += ("noa-moderator",)
                    for name in agents:
                        self.assertEqual(services[name]["image"], mas_image)
                        self.assertEqual(services[name]["platform"], "linux/arm64")
                    for name in ("enforcement-mediation-core", "enforcement-explorer-ui", "demo-fake-ce", "demo-bootstrap"):
                        self.assertEqual(services[name]["platform"], "linux/arm64")
                    if adapter == "shadi":
                        self.assertNotIn("enforcement-envoy", services)
                        self.assertEqual(services["noa-moderator"]["command"][-1], "noa_demo.shadi")
                        for name in ("noa", "noa-moderator", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
                            self.assertEqual(services[name]["user"], "65532:65532")
                            self.assertFalse(any(v["target"] == "/credentials" for v in services[name].get("volumes", [])))

    def test_selected_demo_owns_bootstrap_policy_and_state(self):
        source_services = yaml.safe_load((ROOT / "demos/shared/compose/compose.yaml").read_text())["services"]
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    container_name: {name}\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-cf-demo-ce")))
            for demo in ("noa",):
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
                        ("demo-fake-ce", config_root / "fake-ce/policy.json", "/demo-config/policy.json", "CE_POLICY_FILE"),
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
