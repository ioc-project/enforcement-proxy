"""Compose contracts."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
import yaml
import re
import time
import uuid
from string import Template


ROOT = Path(__file__).resolve().parents[2]
MAS_FIXTURE = "ghcr.io/example/noa:fixture"
CF_DEMO_CE_STUB = (
    '  ioc-scale-cf-demo-ce:\n    image: fixture\n    container_name: ioc-scale-cf-demo-ce\n'
)
CONFIG = ROOT / "demos/docker-compose/noa/config/config.json"
SCRIPT = ROOT / "demos/docker-compose/noa/envoy-setup/config/prepare.py"


class DemoComposeTest(unittest.TestCase):
    def test_native_mcp_hosts_can_use_a_published_image_without_a_source_build(self):
        image = "ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-slim-mcp-host:sha-fixture"
        services = self.render_noa_profile("shadi", {
            "SLIM_MCP_HOST_IMAGE": image, "SLIM_MCP_HOST_PULL_POLICY": "missing"})
        for name in ("noa-mcp-host", "noa-schedule-mcp-host", "noa-itinerary-mcp-host", "noa-concierge-mcp-host"):
            self.assertEqual(services[name]["image"], image)
            self.assertEqual(services[name]["pull_policy"], "missing")
            self.assertNotIn("build", services[name])

    def test_native_mcp_hosts_are_private_and_only_in_the_shadi_profile(self):
        services = self.render_noa_profile("shadi")
        receiver = services["noa-mcp-host"]
        self.assertEqual(receiver["environment"]["MCP_ROLE"], "server")
        self.assertNotIn("ports", receiver)
        for role in ("schedule", "itinerary", "concierge"):
            host = services[f"noa-{role}-mcp-host"]
            self.assertEqual(host["environment"]["MCP_ROLE"], "client")
            self.assertNotIn("ports", host)
            self.assertIn(f"noa-{role}-mcp-host", services[f"noa-{role}-agent"]["depends_on"])
            self.assertFalse(any("credentials" in v.get("source", "") for v in services[f"noa-{role}-agent"]["volumes"]))
        self.assertNotIn("noa-mcp-host", self.render_noa_profile("envoy"))

    def test_local_enforcement_and_demo_helpers_never_pull_dev_images(self):
        for adapter, adapter_services in (("envoy", ("enforcement-sidecar-init", "enforcement-traceparent-init", "enforcement-envoy-config")),
                                           ("shadi", ("enforcement-shadi-verifier", "demo-credentials", "noa-caller-host", "noa",
                                                      "noa-mcp-host", "noa-schedule-mcp-host", "noa-itinerary-mcp-host", "noa-concierge-mcp-host"))):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                for name in ("enforcement-mediation-core", "enforcement-explorer-ui", "demo-noa-ui", *adapter_services):
                    self.assertEqual(services[name]["pull_policy"], "never", name)
                    self.assertTrue(services[name]["image"].endswith(":dev"), name)

    def test_published_enforcement_images_reach_both_adapter_anchors(self):
        overrides = {
            "DEMO_MEDIATION_IMAGE": "registry.example/core:latest",
            "DEMO_EXPLORER_IMAGE": "registry.example/ui:latest",
            "DEMO_SIDECAR_IMAGE": "registry.example/sidecar:latest",
            "DEMO_WASM_IMAGE": "registry.example/wasm:latest",
            "DEMO_SHADI_VERIFIER_IMAGE": "registry.example/verifier:latest",
            "DEMO_SHADI_HOST_IMAGE": "registry.example/host:latest",
        }
        for adapter, selected in (("envoy", {"enforcement-sidecar-init": "sidecar", "enforcement-traceparent-init": "wasm"}),
                                   ("shadi", {"enforcement-shadi-verifier": "verifier", "demo-credentials": "host",
                                              "noa-caller-host": "host", "noa-moderator-host": "host"})):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter, overrides)
                for name, image in {"enforcement-mediation-core": "core", "enforcement-explorer-ui": "ui", **selected}.items():
                    self.assertEqual(services[name]["image"], f"registry.example/{image}:latest")
                    # Acquisition happens explicitly before startup, even for latest.
                    self.assertEqual(services[name]["pull_policy"], "never")
                self.assertEqual(services["demo-noa-ui"]["pull_policy"], "never")

    def test_noa_envoy_ce_configuration_without_content_publication(self):
        services = self.render_noa_profile("envoy")
        # The CE is the CF service ioc-scale-cf-demo-ce; the demo only adds its own settings to it.
        self.assertNotIn("demo-fake-ce", services)
        self.assertNotIn("ioc-scale-cf-policy-ce", services, "the retired CE service stays absent")
        ce = services["ioc-scale-cf-demo-ce"]
        self.assertEqual(ce["environment"]["CE_MAS_FILE"], "/demo-state/mas-id")
        self.assertEqual(ce["environment"]["CE_EVENT_SERVICE"], "noa-trip-planner-mas")
        self.assertNotIn("CE_TOOL_PREFIX", ce["environment"])
        self.assertNotIn("CE_PROFILE", ce["environment"])
        self.assertNotIn("CE_EVIDENCE", ce["environment"])
        state = next(v for v in ce["volumes"] if v["target"] == "/demo-state")
        self.assertTrue(state["read_only"])
        for agent in ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
            environment = services[agent]["environment"]
            self.assertFalse(any(key.startswith("OBSERVE_") for key in environment))
        ui = services["demo-noa-ui"]
        self.assertFalse(ui.get("volumes"))
        self.assertNotIn("enforcement-envoy", ui["depends_on"])
        self.assertIn("noa-ui", services["noa"]["networks"])
        self.assertEqual(services["enforcement-envoy"]["network_mode"], "service:mcp-network")
        self.assertNotIn("noa-ui", services["mcp-network"]["networks"])
        self.assertNotIn("ports", services["enforcement-envoy"])

    def test_both_adapters_use_the_same_ce_configuration(self):
        envoy = self.render_noa_profile("envoy")["ioc-scale-cf-demo-ce"]
        shadi = self.render_noa_profile("shadi")["ioc-scale-cf-demo-ce"]
        self.assertEqual(envoy["environment"], shadi["environment"])
        self.assertEqual(envoy["volumes"], shadi["volumes"])

    def render_noa_profile(self, adapter, overrides=None):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    container_name: {name}\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "clickhouse-server", "otel-collector", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-db", "ioc-scale-db-init")) + CF_DEMO_CE_STUB)
            root = ROOT / "demos/docker-compose/noa"
            env = dict(os.environ, DEMO_ROOT=str(root), DEMO_PROXY_ROOT=str(ROOT),
                       DEMO_PLATFORM="linux/arm64",
                       DEMO_MAS_IMAGE=MAS_FIXTURE, DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                       DEMO_CONTAINER_PREFIX="ioc-scale-demo-noa", COMPOSE_PROFILES="demo-ce",
                       AI_GATEWAY_API_KEY="fixture", AI_GATEWAY_BASE_URL="https://gateway.example/v1")
            contract_keys = ("CF_ENFORCEMENT_ADDRESS", "CF_ENFORCEMENT_TIMEOUT", "AUDIT_JOURNAL_ADDRESS",
                             "AUDIT_JOURNAL_QUEUE_CAPACITY", "AUDIT_JOURNAL_RPC_TIMEOUT",
                             "MAX_MEDIATED_BODY_BYTES", "AUDIT_CAPTURE_MAX_BYTES", "AUDIT_REDACT_PATTERNS",
                             "SLIM_MCP_HOST_IMAGE", "SLIM_MCP_HOST_PULL_POLICY")
            for key in contract_keys:
                env.pop(key, None)
            settings = Path(directory) / "overrides.env"
            settings.write_text("".join(f"{key}={value}\n" for key, value in (overrides or {}).items()))
            files = [base, root / "compose/compose.yaml", root / f"compose/compose.{adapter}.yaml"]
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
        # ioc-scale-cfn-svc: the published tag that carries span_id (CF's own pin predates it).
        # ioc-scale-cf-demo-ce: the CE of the demo; the overlay adds the MAS ID file, the event service and the tool prefix.
        allowed = {"otel-collector", "ioc-scale-cfn-svc", "ioc-scale-cf-demo-ce"}
        overlays = [ROOT / "demos/docker-compose/noa/compose/compose.yaml",
                    ROOT / "demos/docker-compose/noa/compose/compose.envoy.yaml",
                    ROOT / "demos/docker-compose/noa/compose/compose.shadi.yaml"]
        for overlay in overlays:
            with self.subTest(overlay=str(overlay.relative_to(ROOT))):
                services = set((yaml.load(overlay.read_text(), Loader=Loader) or {}).get("services", {}))
                self.assertEqual((services & cf_services) - allowed, set())

    def test_noa_realtime_events_are_common_to_both_adapters(self):
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                exporter = services["event-exporter"]
                self.assertEqual(exporter["image"], "ghcr.io/cisco-eti/oxp/container-images/event-exporter:latest")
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
                        self.assertEqual(services[agent]["command"], ["/app/bin/python", "/demo-runtime/noa_demo/execution.py"])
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
                    # The application is the published amd64 image, whatever the host platform is.
                    self.assertEqual(services[agent]["platform"], "linux/amd64")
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

    def test_noa_envoy_runs_as_its_private_tls_key_owner_without_capabilities(self):
        services = self.render_noa_profile("envoy")
        owner = services["enforcement-envoy-config"]["environment"]
        envoy = services["enforcement-envoy"]
        identity = owner["DEMO_CREDENTIAL_UID"] + ":" + owner["DEMO_CREDENTIAL_GID"]
        self.assertNotEqual(owner["DEMO_CREDENTIAL_UID"], "0")
        self.assertEqual(envoy.get("user"), identity,
                         "Envoy must read its private key without root chown or DAC override")
        self.assertEqual(envoy["cap_drop"], ["ALL"])

    def test_noa_enforcement_profiles_have_explicit_unique_container_names(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / "base.yaml"
            base.write_text("services:\n" + "".join(
                f'  {name}:\n    image: fixture\n    container_name: {name}\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ("oxp-api", "oxp-clickhouse-init", "clickhouse-server", "otel-collector", "ioc-scale-cfn-svc",
                             "ioc-scale-cf-mgmt-svc", "ioc-scale-db", "ioc-scale-db-init")) + CF_DEMO_CE_STUB)
            root = ROOT / "demos/docker-compose/noa"
            env = dict(os.environ, DEMO_ROOT=str(root), DEMO_PROXY_ROOT=str(ROOT), DEMO_PLATFORM="linux/arm64",
                DEMO_MAS_IMAGE=MAS_FIXTURE, DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture",
                DEMO_CONTAINER_PREFIX="ioc-scale-demo-noa", COMPOSE_PROFILES="demo-ce", AI_GATEWAY_API_KEY="fixture", AI_GATEWAY_BASE_URL="https://gateway.example/v1")
            for adapter in ("envoy", "shadi"):
                with self.subTest(adapter=adapter):
                    files = [base, root / "compose/compose.yaml", root / f"compose/compose.{adapter}.yaml"]
                    # Envoy runs the published image as is; SHADi runs the demo runtime built on it (runtime/Dockerfile).
                    mas_image = "ioc-noa-mas-shadi:dev" if adapter == "shadi" else MAS_FIXTURE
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
                        self.assertEqual(services[name]["platform"], "linux/amd64")
                    # The CE is the CF service: named by CF, not by this demo.
                    self.assertEqual(services["ioc-scale-cf-demo-ce"]["container_name"], "ioc-scale-cf-demo-ce")
                    for name in ("enforcement-mediation-core", "enforcement-explorer-ui"):
                        self.assertEqual(services[name]["platform"], "linux/arm64")
                    if adapter == "shadi":
                        self.assertNotIn("enforcement-envoy", services)
                        self.assertEqual(services["noa-moderator"]["command"][-1], "noa_demo.shadi")
                        for name in ("noa", "noa-moderator", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
                            self.assertEqual(services[name]["user"], "65532:65532")
                            self.assertFalse(any(v["target"] == "/credentials" for v in services[name].get("volumes", [])))

    def test_common_overlay_adds_to_the_cf_ce_and_declares_the_state_volume(self):
        overlay = yaml.safe_load((ROOT / "demos/docker-compose/noa/compose/compose.yaml").read_text())
        # The CE service belongs to the CF compose: the overlay has no image or build for it, so it can only extend it.
        ce = overlay["services"]["ioc-scale-cf-demo-ce"]
        self.assertNotIn("image", ce)
        self.assertNotIn("build", ce)
        self.assertNotIn("demo-fake-ce", overlay["services"])
        self.assertEqual(ce["profiles"], ["demo-ce"])
        # The launcher writes the MAS ID to this volume and the CE reads it; the Envoy preparer reads it too.
        self.assertEqual(overlay["volumes"]["demo-state"]["name"], "${DEMO_STATE_VOLUME:-ioc-scale-demo-state}")

    def test_the_overlay_extends_the_real_cf_demo_ce_service_when_the_cf_checkout_has_it(self):
        cf = Path(os.getenv("DEMO_CFN_DEPLOYMENT_ROOT", ROOT.parent / "ioc-scale-cf-deployment"))
        compose, env_file = cf / "docker-compose.yml", cf / ".env.example"
        if not compose.is_file() or "ioc-scale-cf-demo-ce:" not in compose.read_text() or not env_file.is_file():
            self.skipTest("the CF checkout does not define ioc-scale-cf-demo-ce yet (or is not next to this repository)")
        root = ROOT / "demos/docker-compose/noa"
        env = dict(os.environ, DEMO_ROOT=str(root), DEMO_PROXY_ROOT=str(ROOT), DEMO_PLATFORM="linux/arm64",
                   DEMO_MAS_IMAGE=MAS_FIXTURE, DEMO_AUDIT_DB_PASSWORD="fixture", CFN_NAME="fixture", COMPOSE_PROFILES="demo-ce",
                   DEMO_CONTAINER_PREFIX="ioc-scale-demo-noa", DEMO_STATE_VOLUME="fixture-state", AI_GATEWAY_API_KEY="fixture",
                   AI_GATEWAY_BASE_URL="https://gateway.example/v1", CF_DEMO_CE_TAG="latest",
                   DEMO_CE_NAME="noa-demo-ce", DEMO_CE_CONFIG_FILE=str(root / "config/config.json"))
        with tempfile.TemporaryDirectory() as project:
            # The CF compose reads a .env of its project directory; use the example, never the .env of whoever runs this.
            shutil.copy(compose, Path(project) / "docker-compose.yml")
            shutil.copy(env_file, Path(project) / ".env")
            result = subprocess.run(["docker", "compose", "--project-directory", project, "-f", str(Path(project) / "docker-compose.yml"),
                                     "-f", str(root / "compose/compose.yaml"), "-f", str(root / "compose/compose.envoy.yaml"),
                                     "config", "--format", "json"], env=env, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        services = json.loads(result.stdout)["services"]
        self.assertNotIn("ioc-scale-cf-policy-ce", services)
        ce = services["ioc-scale-cf-demo-ce"]
        self.assertTrue(ce["image"].endswith("/demo-ce:latest"))
        self.assertEqual(ce["environment"]["CE_NAME"], "noa-demo-ce")
        self.assertEqual(ce["environment"]["CE_MAS_FILE"], "/demo-state/mas-id")
        self.assertEqual(ce["environment"]["CE_CONFIG_FILE"], "/etc/demo-ce/config.json")
        mounts = {v["target"]: v for v in ce["volumes"]}
        self.assertEqual(mounts["/etc/demo-ce/config.json"]["source"], str(root / "config/config.json"))
        self.assertTrue(mounts["/demo-state"]["read_only"])
        # What the bootstrap associates and the exporter posts to must be this service.
        bootstrap = json.loads((root / "config/bootstrap.json").read_text())
        self.assertEqual(bootstrap["ce_address"], ce["environment"]["ADVERTISED_GRPC_ADDRESS"])
        self.assertIn("http://ioc-scale-cf-demo-ce:18000/events", (root / "config/telemetry/event-rules.yaml").read_text())

    def assert_named_services(self, services):
        names = []
        for name, service in services.items():
            self.assertTrue(service.get("container_name", "").startswith("ioc-scale-"), name)
            names.append(service["container_name"])
        self.assertEqual(len(names), len(set(names)))


def demo_ce_image():
    # Standalone image check: use the published default or explicit shell settings.
    # Launcher tests cover the .env precedence; do not parse implementation text for a tag.
    registry = os.environ.get("CF_REGISTRY") or "ghcr.io/cisco-eti"
    tag = os.environ.get("CF_DEMO_CE_TAG") or "latest"
    return registry.rstrip("/") + "/ioc-scale-cf-demo-ce/demo-ce:" + tag


def docker(*args, timeout=120):
    return subprocess.run(["docker", *args], text=True, capture_output=True, timeout=timeout)


def image_available(image):
    try:
        return docker("image", "inspect", image).returncode == 0 or docker("pull", "-q", image, timeout=180).returncode == 0
    except (OSError, subprocess.TimeoutExpired):
        return False


class SensitiveDataPatternTest(unittest.TestCase):
    def patterns(self):
        rules = {rule['id']: rule for rule in json.loads(CONFIG.read_text())['content_rules']}
        return {name: re.compile(rules[name]['pattern']) for name in
                ('NOA_SENSITIVE_DATA_EXPOSURE', 'NOA_LLM_SENSITIVE_DATA_EXPOSURE',
                 'NOA_MCP_SENSITIVE_DATA_EXPOSURE')}

    def test_calculator_decimal_results_are_not_card_numbers(self):
        for name, pattern in self.patterns().items():
            for result in ('3.3333333333333335', '0.1234567890123456', '-12.3456789012345678'):
                with self.subTest(rule=name, result=result):
                    self.assertIsNone(pattern.search(result))

    def test_cards_passports_and_credentials_still_match(self):
        for name, pattern in self.patterns().items():
            for value in ('card 4111 1111 1111 1111', '4111111111111111',
                          'card 4111-1111-1111-1111.', 'Card.4111111111111111',
                          '.4111111111111111', 'passport number is X4417329', 'password=secret-test'):
                with self.subTest(rule=name, value=value):
                    self.assertIsNotNone(pattern.search(value))


class ConfigLoadsInDemoCETest(unittest.TestCase):
    def started_line(self, image):
        name = "demo-ce-config-check-" + uuid.uuid4().hex[:8]
        try:
            run = docker("run", "-d", "--name", name, "-v", f"{CONFIG}:/etc/demo-ce/config.json:ro",
                         "-e", "CFN_URL=http://127.0.0.1:1", "-e", "CE_MAS_FILE=/tmp/mas-id",
                         "-e", "CE_CONFIG_FILE=/etc/demo-ce/config.json", "-e", "LOG_FORMAT=json",
                         "-e", "OXP_API_URL=http://127.0.0.1:1", image)
            self.assertEqual(run.returncode, 0, run.stderr)
            for _ in range(30):
                logs = docker("logs", name)
                text = logs.stdout + logs.stderr
                for line in text.splitlines():
                    try:
                        event = json.loads(line)
                    except json.JSONDecodeError:
                        continue
                    if event.get("event") == "startup":
                        return event
                if docker("inspect", "-f", "{{.State.Status}}", name).stdout.strip() == "exited":
                    self.fail("demo-ce rejected the config: " + text[-400:])
                time.sleep(.5)
            self.fail("demo-ce did not report its config: " + text[-400:])
        finally:
            docker("rm", "-f", name)

    def test_the_shipped_config_loads_in_the_current_demo_ce(self):
        image = demo_ce_image()
        if not image_available(image):
            self.skipTest(f"{image} cannot be pulled here")
        config = json.loads(CONFIG.read_text())
        self.assertFalse(any("evidence_by_profile" in r for r in config["content_rules"]), "the CE reads one evidence per rule")
        line = self.started_line(image)
        self.assertEqual(line["identity_rules"], len(config["rules"]))
        self.assertEqual(line["content_rules"], len(config["content_rules"]))


class DemoEnvoySetupTest(unittest.TestCase):

    def test_noa_declarative_routes_match_the_mediation_table(self):
        directory = ROOT / "demos/docker-compose/noa/config/envoy"
        config = yaml.safe_load(Template((directory / "envoy.yaml").read_text()).substitute(
            GATEWAY_HOST='"gateway.example.test"', GATEWAY_PORT="443",
            GATEWAY_AUTHORITY='"gateway.example.test"', GATEWAY_PATH='"/v1/chat/completions"', GATEWAY_TLS=""))
        listeners = config["static_resources"]["listeners"]
        self.assertEqual(len(listeners), 1, "Only calls emitted by the MAS are mediated")
        tables = yaml.safe_load((directory / "sidecar-spec.yaml").read_text())["mediation"]
        forwarding, bindings = [], []
        for listener in listeners:
            chain = listener["filter_chains"][0]
            self.assertTrue(chain["transport_socket"]["typed_config"]["require_client_certificate"])
            manager = chain["filters"][0]["typed_config"]
            self.assertEqual([f["name"] for f in manager["http_filters"]], [
                "envoy.filters.http.wasm", "envoy.filters.http.golang", "envoy.filters.http.router"])
            plugin = json.loads(manager["http_filters"][1]["typed_config"]["plugin_config"]["value"])
            direction = plugin["direction"]
            self.assertEqual(direction, "outbound")
            self.assertEqual(listener["address"]["socket_address"]["port_value"],
                             8444)
            routes = manager["route_config"]["virtual_hosts"][0]["routes"]
            selected = tables[direction]["routes"]
            expected_paths = (
                {f"/a2a/{name}/{operation}" for name in ("schedule_agent", "itinerary_agent", "concierge_agent")
                    for operation in ("message:send", "message:stream")} |
                {f"/mcp-{kind}/{name}" for name in ("schedule_agent", "itinerary_agent", "concierge_agent")
                    for kind in ("call", "control")} |
                {f"/llm/{name}/v1/chat/completions" for name in ("moderator", "schedule_agent", "itinerary_agent", "concierge_agent")})
            self.assertEqual({r["match"]["path"] for r in routes}, expected_paths)
            self.assertEqual({r["match"]["path"]: r["route"]["cluster"] for r in routes},
                             {r["path"]: r["upstream_cluster"] for r in selected})
            forwarding.extend(routes)
            bindings.extend(selected)
        self.assertEqual(len(bindings), 16)
        protected = forwarding
        self.assertEqual({r["match"]["path"]: r["route"]["cluster"] for r in protected},
            {r["path"]: r["upstream_cluster"] for r in bindings})
        for route in protected:
            path = route["match"]["path"]
            expected = ("/mcp" if path.startswith("/mcp-") else
                "/v1/chat/completions" if path.startswith("/llm/") else
                "/" + path.rsplit("/", 1)[1])
            self.assertEqual(route["route"]["prefix_rewrite"], expected)
            self.assertEqual(route["route"]["timeout"], "240s")
        self.assertTrue(all(r["source_uri_san"].startswith("spiffe://noa-a2a-demo/") and
            not r.get("allow_insecure_local", False) for r in bindings))

    def test_each_demo_generates_only_its_own_topology(self):
        for demo, source, destination, paths in (
            ("noa", "noa-moderator", "noa-schedule-agent", None),
        ):
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                (root / "mas-id").write_text("selected-mas\n")
                # Setup owns files with the container UID; in tests retain the host UID.
                command = ["python3", str(ROOT / "demos/docker-compose" / demo / "envoy/setup.py")]
                if demo == "noa":
                    command = ["python3", str(ROOT / "demos/docker-compose/noa/envoy-setup/config/prepare.py"),
                        "--config-dir", str(ROOT / "demos/docker-compose/noa/config/envoy")]
                result = subprocess.run([*command, "--root", str(root / "credentials"), "--mas-id-file", str(root / "mas-id")],
                    env=dict(os.environ, DEMO_CREDENTIAL_UID=str(os.getuid()), DEMO_CREDENTIAL_GID=str(os.getgid()),
                             PYTHONDONTWRITEBYTECODE="1", AI_GATEWAY_BASE_URL="https://gateway.example.test/v1"), text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                spec_file = "sidecar-spec.yaml" if demo == "noa" else "sidecar-spec.json"
                mediation = yaml.safe_load((root / "credentials/envoy" / spec_file).read_text())["mediation"]
                routes = ([r for direction in mediation.values() for r in direction["routes"]]
                          if demo == "noa" else mediation["inbound"]["routes"])
                self.assertTrue(all(r["mas_id"] == "selected-mas" for r in routes))
                first = next(r for r in routes if r["source_agent_id"] == source)
                self.assertEqual((first["source_agent_id"], first["destination_agent_id"]), (source, destination))
                if paths is not None:
                    self.assertEqual([r["path"] for r in routes], paths)
                else:
                    self.assertEqual(len(routes), 16)
                    self.assertEqual(len([r for r in routes if r["protocol"] == "llm"]), 4)
                    self.assertEqual(len([r for r in routes if r["protocol"] == "mcp"]), 6)
                    tool = next(r for r in routes if r["path"] == "/mcp-call/schedule_agent")
                    self.assertEqual(tool["source_uri_san"], "spiffe://noa-a2a-demo/noa-schedule-agent")
                    self.assertEqual(tool["item_kind"], "tool_call")
                    self.assertEqual(tool["destination_agent_id"], "noa-mcp")
                if demo == "noa":
                    rendered = (root / "credentials/envoy/envoy.yaml").read_text()
                    self.assertIn('require_client_certificate: true', rendered)
                    self.assertIn('prefix_rewrite: "/v1/chat/completions"', rendered)
                    self.assertIn('host_rewrite_literal: "gateway.example.test"', rendered)
                    self.assertNotIn('${GATEWAY_', rendered)
                    self.assertIn('spec_path":"/etc/envoy/sidecar-spec.yaml', rendered)
                    self.assertFalse((root / "credentials/envoy/envoy.json").exists())
                    self.assertEqual((root / "credentials" / source / "client.key").stat().st_mode & 0o777, 0o600)
                    subprocess.run(["openssl", "verify", "-x509_strict", "-purpose", "sslserver", "-CAfile",
                        str(root / "credentials/ca.crt"), str(root / "credentials/envoy/server.crt")], check=True, capture_output=True)
                    continue
                config = json.loads((root / "credentials/envoy/envoy.json").read_text())
                chain = config["static_resources"]["listeners"][0]["filter_chains"][0]
                self.assertTrue(chain["transport_socket"]["typed_config"]["require_client_certificate"])
                self.assertEqual((root / "credentials" / source / "client.key").stat().st_mode & 0o777, 0o600)
                self.assertFalse((root / "credentials" / source / "ca.key").exists())
                subprocess.run(["openssl", "verify", "-x509_strict", "-purpose", "sslserver", "-CAfile",
                    str(root / "credentials/ca.crt"), str(root / "credentials/envoy/server.crt")], check=True, capture_output=True)


class EnvoyPrepareTest(unittest.TestCase):
    def run_prepare(self, directory, gateway):
        root = Path(directory)
        (root / "mas-id").write_text('current-mas\n')
        (root / "envoy.yaml").write_text('host: ${GATEWAY_HOST}\nauthority: ${GATEWAY_AUTHORITY}\nport: ${GATEWAY_PORT}\npath: ${GATEWAY_PATH}\n${GATEWAY_TLS}\n')
        (root / "sidecar-spec.yaml").write_text(json.dumps({"mediation": {"inbound": {"routes": [{
            "path": "/protected", "mas_id": "${MAS_ID}", "source_agent_id": "caller",
            "source_uri_san": "spiffe://test/caller", "destination_agent_id": "destination"}]}}}))
        result = subprocess.run(["python3", str(SCRIPT), "--config-dir", directory,
            "--root", str(root / "output"), "--mas-id-file", str(root / "mas-id")],
            env=dict(os.environ, AI_GATEWAY_BASE_URL=gateway, DEMO_CREDENTIAL_UID=str(os.getuid()),
                DEMO_CREDENTIAL_GID=str(os.getgid()), PYTHONDONTWRITEBYTECODE="1"), text=True, capture_output=True)
        return root, result

    def test_https_gateway_preserves_authority_port_path_and_tls_validation(self):
        with tempfile.TemporaryDirectory() as directory:
            root, result = self.run_prepare(directory, "https://gateway.example:9443/proxy/v1/")
            self.assertEqual(result.returncode, 0, result.stderr)
            rendered = (root / "output/envoy/envoy.yaml").read_text()
            self.assertIn('host: "gateway.example"', rendered)
            self.assertIn('authority: "gateway.example:9443"', rendered)
            self.assertIn('port: 9443', rendered)
            self.assertIn('path: "/proxy/v1/chat/completions"', rendered)
            socket = json.loads(rendered.split('transport_socket: ', 1)[1])
            tls = socket['typed_config']
            self.assertEqual(tls['sni'], 'gateway.example')
            self.assertEqual(tls['common_tls_context']['validation_context']['match_typed_subject_alt_names'],
                [{'san_type': 'DNS', 'matcher': {'exact': 'gateway.example'}}])
            import yaml
            routes = yaml.safe_load((root / "output/envoy/sidecar-spec.yaml").read_text())["mediation"]["inbound"]["routes"]
            self.assertEqual(routes[0]['mas_id'], 'current-mas')
            self.assertEqual(routes[0]['path'], '/protected')
            key = root / "output/caller/client.key"
            first = key.read_bytes()
            _, result = self.run_prepare(directory, "https://gateway.example:9443/proxy/v1/")
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(key.read_bytes(), first)
            self.assertEqual(key.stat().st_mode & 0o777, 0o600)

    def test_http_gateway_does_not_add_tls_or_rewrite_topology(self):
        with tempfile.TemporaryDirectory() as directory:
            root, result = self.run_prepare(directory, "http://gateway.example:8080/v1")
            self.assertEqual(result.returncode, 0, result.stderr)
            rendered = (root / "output/envoy/envoy.yaml").read_text()
            self.assertIn('port: 8080', rendered)
            self.assertNotIn('transport_socket', rendered)
            self.assertNotIn('static_resources', rendered)

    def test_invalid_gateway_is_rejected_without_writing_credentials(self):
        for gateway in ('ftp://gateway/v1', 'https://user:password@gateway/v1',
                'https://gateway/v1?key=secret', 'https://gateway/v1#fragment', 'https://gateway:bad/v1'):
            with self.subTest(gateway=gateway), tempfile.TemporaryDirectory() as directory:
                root, result = self.run_prepare(directory, gateway)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((root / "output").exists())
                self.assertNotIn(gateway, result.stderr)


class LiteralEnvironmentTest(unittest.TestCase):
    def test_invalid_dotenv_cannot_silently_select_default_images(self):
        with tempfile.TemporaryDirectory() as directory:
            envfile = Path(directory) / 'invalid.env'
            envfile.write_text('ENFORCEMENT_SHADI_TAG="pinned # unterminated')
            result = subprocess.run(['bash', '-c',
                'set -e; source "$1"; ENFORCEMENT_ENV_FILES=("$2"); ENFORCEMENT_LOCAL_ENV_FILES=("$2"); '
                'enforcement_resolve_images pull; printf "%s" "$SHADI_VERIFIER_IMAGE"',
                'dotenv-test', str(ROOT / 'scripts/lib/enforcement-images.sh'), str(envfile)],
                text=True, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn(':latest', result.stdout)
            self.assertIn('unterminated quoted value', result.stderr)

    def test_compose_and_minikube_share_literal_quote_and_comment_parsing(self):
        import importlib.util
        spec = importlib.util.spec_from_file_location('review_demo_settings', ROOT / 'demos/mini-kube/noa/runtime/settings.py')
        settings = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(settings)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            marker = root / 'must-not-execute'
            values = {
                'AI_GATEWAY_API_KEY': 'fixture-key',
                'URL': 'https://gateway.example.test/v1',
                'HASH': 'literal # hash',
                'RAW': 'value#suffix',
                'ESCAPED': 'a "quote" and\nnewline',
                'SINGLE': r'preserve\nbackslash',
                'MULTILINE': 'first\nsecond',
                'EMPTY': '',
                'COMMAND': '$(touch ' + str(marker) + ')',
                'VARIABLE': '${DO_NOT_EXPAND}',
            }
            text = '\n'.join([
                'export AI_GATEWAY_API_KEY="fixture-key" # key comment',
                'URL=https://gateway.example.test/v1 # URL comment',
                'HASH="literal # hash" # outside comment',
                'RAW=value#suffix',
                r'ESCAPED="a \"quote\" and\nnewline"',
                r"SINGLE='preserve\nbackslash'",
                "MULTILINE='first\nsecond'",
                'EMPTY= # empty',
                'COMMAND=' + values['COMMAND'],
                "VARIABLE='${DO_NOT_EXPAND}'",
            ])
            # Keep this fixture literal: parsing must never execute substitution.
            envfile = root / 'demo.env'
            envfile.write_text(text)
            env = {'DEMO_CFN_DEPLOYMENT_ROOT': str(root / 'absent-cf'),
                   'DEMO_ENV_FILE': str(envfile), 'NOA_K8S_LLM_ENV': str(root / 'absent.env')}
            loaded = settings.environment(environ=env)
            for key, want in values.items():
                with self.subTest(key=key):
                    self.assertEqual(loaded[key], want)
                    result = subprocess.run(['bash', '-c',
                        'source "$1"; enforcement_dotenv "$2" "$3"', 'dotenv-test',
                        str(ROOT / 'scripts/lib/enforcement-images.sh'), key, str(envfile)],
                        text=True, capture_output=True, check=True)
                    self.assertEqual(result.stdout, want)
            self.assertFalse(marker.exists())


if __name__ == "__main__":
    unittest.main()
