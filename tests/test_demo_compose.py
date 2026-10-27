"""Verify rendered sender-host demos without external checkouts or credentials."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[1]
MAS_FIXTURE = "ghcr.io/example/noa:fixture"
# The CF service identity inherited by the overlay. The overlay adds its own demo-ce profile
# for manual onboarding. Image, ports, registration and health check belong to the CF Compose.
CF_DEMO_CE_STUB = (
    '  ioc-scale-cf-demo-ce:\n    image: fixture\n    container_name: ioc-scale-cf-demo-ce\n'
)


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

    def test_execution_mode_layout(self):
        for group in ("docker-compose", "mini-kube"):
            self.assertTrue((ROOT / "demos" / group / "README.md").is_file())
        self.assertFalse((ROOT / "demos/shadi/README.md").exists())
        self.assertFalse((ROOT / "demos/shared").exists())

    def assert_named_services(self, services):
        names = []
        for name, service in services.items():
            self.assertTrue(service.get("container_name", "").startswith("ioc-scale-"), name)
            names.append(service["container_name"])
        self.assertEqual(len(names), len(set(names)))
