# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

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


ROOT = Path(__file__).resolve().parents[2]
MAS_FIXTURE = "ghcr.io/example/noa:fixture"
CF_DEMO_CE_STUB = (
    '  ioc-scale-cf-demo-ce:\n    image: fixture\n    container_name: ioc-scale-cf-demo-ce\n'
)
CONFIG = ROOT / "demos/docker-compose/noa/config/config.json"


class DemoComposeTest(unittest.TestCase):
    """Render the actual native files with the public recipe, in launcher order."""

    def render_noa(self, adapter, overrides=None, cf_compose=None, cf_env=None):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            project_directory = directory / "deploy" if cf_compose else directory
            project_directory.mkdir(exist_ok=True)
            base = project_directory / "compose.yaml"
            if cf_compose:
                shutil.copy(cf_compose, base)
                shutil.copy(cf_env, directory / ".env")
            else:
                base.write_text("services:\n" + "".join(
                    f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                    for name in ("ioc-analytics-api", "clickhouse-server", "otel-collector", "ioc-scale-cfn-svc",
                                 "ioc-scale-cf-mgmt-svc", "ioc-scale-db", "ioc-scale-db-init")) + CF_DEMO_CE_STUB)
            root = ROOT / "demos/docker-compose/noa"
            values = dict(DEMO_ROOT=str(root), DEMO_PLATFORM="linux/arm64", DEMO_MAS_IMAGE=MAS_FIXTURE,
                          DEMO_CONTAINER_PREFIX="ioc-scale-demo-noa", DEMO_IDENTITY_DIRECTORY=str(root / ".generated/fixture"),
                          AI_GATEWAY_API_KEY="fixture", AI_GATEWAY_BASE_URL="https://gateway.example/v1",
                          CF_ENFORCEMENT_ADDRESS="ioc-scale-cfn-svc:9003", CF_ENFORCEMENT_ALLOW_PLAINTEXT="true",
                          MAX_MEDIATED_BODY_BYTES="65536", AUDIT_CAPTURE_MAX_BYTES="4096", AUDIT_REDACT_PATTERNS="[]",
                          CFN_NAME="fixture", CF_DEMO_CE_TAG="latest",
                          DEMO_CE_NAME="noa-demo-ce", DEMO_CE_CONFIG_FILE=str(CONFIG),
                          NOA_RUNTIME_UID="1000", NOA_RUNTIME_GID="1000")
            values.update(overrides or {})
            settings = directory / "integration.env"
            settings.write_text("".join(f"{key}={value}\n" for key, value in values.items()))
            command = ["docker", "compose", "--project-name", "noa-test", "--project-directory", str(project_directory),
                       "--profile", adapter, "--profile", "demo-ce", "--profile", "ui"]
            if cf_env:
                command += ["--env-file", str(cf_env)]
            command += ["--env-file", str(settings)]
            files = (base, root / "compose/compose.yaml", root / f"compose/compose.{adapter}.yaml",
                     ROOT / "deployments/compose/enforcement-proxy-runtime/compose.yaml")
            for path in files:
                command += ["-f", str(path)]
            interpolation = set(re.findall(r"\$\{([A-Za-z_][A-Za-z0-9_]*)", "\n".join(path.read_text() for path in files)))
            env = {key: value for key, value in os.environ.items()
                   if key not in interpolation and key not in values and not key.startswith("COMPOSE_")}
            result = subprocess.run(command + ["config", "--format", "json"], env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            return json.loads(result.stdout)

    def render_noa_profile(self, adapter, overrides=None):
        return self.render_noa(adapter, overrides)["services"]

    def test_native_files_use_one_public_component_recipe(self):
        for adapter, gateway in (("envoy", "envoy"), ("shadi", "agentbridge"), ("openshell", "openshell-middleware")):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                self.assertIn(gateway, services)
                self.assertNotIn("mediation-core", services)
                self.assertNotIn("frontend", services)
                self.assertIn("demo-noa-ui", services)
                self.assertNotIn("postgres", services)
                self.assertFalse(any(name.startswith("enforcement-") for name in services))
                self.assertNotIn("demo-credentials", services)

    def test_all_flavors_have_identical_shared_service_and_volume_definitions(self):
        settings = {'CF_ENFORCEMENT_ADDRESS': 'ioc-scale-cfn-svc:9003'}
        models = [self.render_noa(adapter, settings) for adapter in ('envoy', 'shadi', 'openshell')]
        for name in ('ioc-scale-db', 'ioc-scale-cfn-svc',
                     'ioc-scale-cf-mgmt-svc', 'ioc-analytics-api', 'clickhouse-server', 'otel-collector', 'event-exporter'):
            with self.subTest(service=name):
                self.assertEqual(models[0]['services'][name], models[1]['services'][name])
                self.assertEqual(models[0]['services'][name], models[2]['services'][name])
        # Socket and plugin volumes belong to adapters; backend storage does not.
        for model in models[1:]:
            self.assertNotIn('postgres', model.get('volumes', {}))

    def test_cf139_real_compose_preserves_callbacks_for_every_adapter(self):
        fixture = ROOT / 'tests/deployments/fixtures/cf139'
        for adapter in ('envoy', 'shadi', 'openshell'):
            with self.subTest(adapter=adapter):
                config = self.render_noa(adapter, cf_compose=fixture / 'compose.yaml', cf_env=fixture / 'env.sample')
                services = config['services']
                self.assertNotIn('oxp-api', set(services))
                self.assertIn('/scope-cognition-fabric-ioc-analytics-api:', services['ioc-analytics-api']['image'])
                self.assertIn('/scope-norm-worker:', services['norm']['image'])
                mounts = services['event-exporter']['volumes']
                self.assertEqual([v['target'] for v in mounts], ['/config.yaml'])
                rules = yaml.safe_load(Path(mounts[0]['source']).read_text())
                self.assertEqual(rules['rules'][0]['callback_url'], 'http://ioc-scale-cf-demo-ce:18000/events')
                for retired in ('embedding', 'mce', 'grouping', 'analysis', 'decision-block', 'stateful-eval', 'hierarchical-grouping'):
                    self.assertNotIn(retired, set(services))

    def test_scope_images_keep_the_analytics_services_and_exporter_contract(self):
        registry = 'ghcr.io/ioc-project/container-images/scope-cognition-fabric-'
        services = self.render_noa_profile('envoy', {
            'SCOPE_ANALYTICS_API_IMAGE': registry + 'ioc-analytics-api:test',
            'SCOPE_EVENT_EXPORTER_IMAGE': registry + 'event-exporter:test',
            'SCOPE_ANALYTICS_API_PLATFORM': 'linux/arm64',
            'DEMO_EVENT_EXPORTER_PLATFORM': 'linux/arm64',
            'OXP_API_IMAGE': 'local/legacy-analytics:test',
            'DEMO_EVENT_EXPORTER_IMAGE': 'local/legacy-exporter:test',
        })
        self.assertEqual(services['ioc-analytics-api']['image'], registry + 'ioc-analytics-api:test')
        self.assertEqual(services['ioc-analytics-api']['platform'], 'linux/arm64')
        self.assertEqual(services['ioc-analytics-api']['environment']['OXP_API_RELOAD'], 'false')
        self.assertEqual(services['ioc-analytics-api']['environment']['SCOPE_API_RELOAD'], 'false')
        self.assertEqual(services['event-exporter']['image'], registry + 'event-exporter:test')
        self.assertEqual(services['event-exporter']['platform'], 'linux/arm64')
        self.assertEqual(services['event-exporter']['command'], ['-port', '4417', '-config', '/config.yaml'])
        self.assertIn('event-exporter', services['otel-collector']['depends_on'])

    def test_container_display_names_match_main_without_changing_native_service_keys(self):
        common = {
            "noa": "api", "noa-mcp": "mcp",
            "demo-noa-ui": "ui", "mcp-network": "mcp-network", "mcp-ingress-guard": "mcp-ingress-guard",
            "event-exporter": "event-exporter",
            **{f"noa-{role}-agent": f"{role}-agent" for role in ("schedule", "itinerary", "concierge")},
        }
        for adapter in ("envoy", "shadi"):
            expected = dict(common)
            if adapter == "envoy":
                expected.update({"noa-moderator": "moderator", "envoy": "enforcement-envoy", "sidecar-installer": "enforcement-sidecar-init",
                                 "traceparent-wasm-installer": "enforcement-traceparent-init"})
            else:
                expected.update({"agentbridge": "enforcement-shadi-verifier", "noa-moderator": "moderator"})
                for role in ("caller", "moderator", "planner", "mcp", "schedule-agent", "itinerary-agent",
                             "concierge-agent", "schedule-mcp", "itinerary-mcp", "concierge-mcp"):
                    expected[f"noa-{role}-host"] = role + "-host"
            services = self.render_noa_profile(adapter)
            names = []
            for service, suffix in expected.items():
                with self.subTest(adapter=adapter, service=service):
                    name = "ioc-scale-demo-noa-" + suffix
                    self.assertIn(service, services)
                    self.assertEqual(services[service].get("container_name"), name)
                    self.assertNotIn(name, services, "display names must not become identity workload references")
                    names.append(services[service].get("container_name"))
            self.assertEqual(len(names), len(set(names)), "component display names must remain unique")

    def test_adapters_keep_the_same_caller_and_moderator_workload_references(self):
        for adapter in ('envoy', 'shadi'):
            services = self.render_noa_profile(adapter)
            self.assertIn('noa-moderator', services)
            self.assertEqual(services['noa']['container_name'], 'ioc-scale-demo-noa-api')
            self.assertEqual(services['noa-moderator']['container_name'], 'ioc-scale-demo-noa-moderator')
            self.assertNotIn('AGENT_ROLE', services['noa']['environment'])
        envoy = self.render_noa_profile('envoy')
        self.assertEqual(envoy['noa']['environment']['NOA_MODERATOR_URL'], 'http://noa-moderator:8000')
        self.assertEqual(envoy['noa-moderator']['environment']['AGENT_ROLE'], 'moderator')

    def test_application_urls_are_original_connections_before_reconciliation(self):
        services = self.render_noa_profile("envoy")
        expected = {f"{role}_agent": f"http://noa-{role}-agent:8000" for role in ("schedule", "itinerary", "concierge")}
        for name in ("noa-moderator", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
            app = services[name]
            env = app["environment"]
            self.assertEqual(json.loads(env["A2A_HTTP_URLS"]), expected)
            self.assertEqual(env["AI_GATEWAY_BASE_URL"], "https://gateway.example/v1")
            self.assertFalse(any(key in env for key in ("HTTP_CA_FILE", "HTTP_CERT_FILE", "HTTP_KEY_FILE", "MCP_CONTROL_URL")))
            self.assertFalse(any("credentials" in v["source"] for v in app.get("volumes", [])))
            self.assertNotIn("envoy", app.get("depends_on", {}))
            self.assertNotIn("ports", app)
        for role in ("schedule", "itinerary", "concierge"):
            self.assertEqual(services[f"noa-{role}-agent"]["environment"]["MCP_SERVER_URL"], "http://noa-mcp:8001/mcp")

    def test_private_mcp_namespace_and_guard_survive_both_native_profiles(self):
        for adapter, receiver in (("envoy", "envoy"), ("shadi", "noa-mcp-host")):
            with self.subTest(adapter=adapter):
                services = self.render_noa_profile(adapter)
                for name in (receiver, "noa-mcp", "mcp-ingress-guard"):
                    self.assertEqual(services[name]["network_mode"], "service:mcp-network")
                guard = services["mcp-ingress-guard"]
                self.assertEqual(set(guard["cap_add"]), {"BPF", "NET_ADMIN"})
                self.assertEqual(services["noa-mcp"]["environment"]["MCP_SERVER_HOST"], "127.0.0.1")
                self.assertNotIn("ports", services["noa-mcp"])
                for name in (receiver, "noa-mcp"):
                    self.assertEqual(services[name]["depends_on"]["mcp-ingress-guard"]["condition"], "service_completed_successfully")
                self.assertEqual(services["mcp-network"]["cap_drop"], ["ALL"])
                for role in ("schedule", "itinerary", "concierge"):
                    self.assertEqual(services[f"noa-{role}-agent"]["cap_drop"], ["ALL"])

    def test_shadi_native_connections_have_scoped_host_and_ipc_declarations(self):
        services = self.render_noa_profile("shadi")
        caller = services["noa"]["environment"]
        moderator = services["noa-moderator"]["environment"]
        self.assertEqual(caller["SHADI_HOST_SERVICE"], "noa-caller-host")
        self.assertEqual(json.loads(caller["A2A_HTTP_URLS"]), {"planner": "http://noa-moderator:8000/shadi/ask"})
        self.assertEqual(moderator["SHADI_HOST_SERVICE"], "noa-moderator-host")
        self.assertEqual(moderator["SHADI_RECEIVER_SERVICE"], "noa-planner-host")
        self.assertEqual(services["noa-planner-host"]["environment"]["HOST_EXECUTOR_URL"], "http://noa-moderator:8000/shadi/ask")
        expected = {f"{role}_agent": f"http://noa-{role}-agent:8000/shadi/execute" for role in ("schedule", "itinerary", "concierge")}
        self.assertEqual(json.loads(moderator["A2A_HTTP_URLS"]), expected)
        for role in ("schedule", "itinerary", "concierge"):
            app = services[f"noa-{role}-agent"]
            env = app["environment"]
            self.assertEqual(env["SHADI_HOST_SERVICE"], f"noa-{role}-agent-host")
            self.assertEqual(env["SHADI_MCP_HOST_SERVICE"], f"noa-{role}-mcp-host")
            self.assertTrue(json.loads(env["SHADI_MCP_TOOLS"]))
            source = next(v["source"] for v in app["volumes"] if v["target"] == "/run/mcp")
            self.assertIn(source, [v["source"] for v in services[f"noa-{role}-mcp-host"]["volumes"] if v["target"] == "/run/host"])
            self.assertEqual(env["AI_GATEWAY_BASE_URL"], "https://gateway.example/v1")
        self.assertEqual(services["noa-mcp"]["environment"]["SHADI_MCP_HOST_SERVICE"], "noa-mcp-host")
        for app_name, host_name in (("noa", "noa-caller-host"), ("noa-moderator", "noa-moderator-host")):
            app_mount = next(v["source"] for v in services[app_name]["volumes"] if v["target"] == "/run/host")
            self.assertIn(app_mount, [v["source"] for v in services[host_name]["volumes"] if v["target"] == "/run/host"])
        for name, service in services.items():
            self.assertFalse(any(v.get("target") == "/credentials" for v in service.get("volumes", [])), name)

    def test_both_adapters_keep_real_application_healthchecks_and_posix_images(self):
        for adapter in ("envoy", "shadi"):
            services = self.render_noa_profile(adapter)
            names = ["noa", "noa-mcp", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"]
            names.append("noa-moderator")
            for name in names:
                with self.subTest(adapter=adapter, service=name):
                    self.assertEqual(services[name]["image"], f"ioc-noa-mas-{adapter}:dev")
                    self.assertEqual(services[name]["platform"], "linux/arm64")
                    self.assertTrue(services[name]["healthcheck"]["test"])
                    self.assertFalse(services[name]["healthcheck"].get("disable", False))
                    self.assertNotEqual(services[name]["healthcheck"]["test"], ["CMD", "true"])
            self.assertEqual(services["noa"]["build"]["target"], adapter)

    def test_runtime_policy_and_image_overrides_use_canonical_inputs(self):
        overrides = {"CF_ENFORCEMENT_ADDRESS": "other-cf:9103", "CF_ENFORCEMENT_TIMEOUT": "750ms",
                     "AUDIT_CAPTURE_MAX_BYTES": "2048",
                     "SHADI_HOST_IMAGE": "registry/host:pin", "SHADI_VERIFIER_IMAGE": "registry/verifier:pin",
                     "SLIM_MCP_HOST_IMAGE": "registry/mcp:pin", "SIDECAR_IMAGE": "registry/sidecar:pin",
                     "TRACEPARENT_WASM_IMAGE": "registry/wasm:pin"}
        for adapter, gateway in (("envoy", "envoy"), ("shadi", "agentbridge")):
            services = self.render_noa_profile(adapter, overrides)
            for key in ("CF_ENFORCEMENT_ADDRESS", "CF_ENFORCEMENT_TIMEOUT", "AUDIT_CAPTURE_MAX_BYTES"):
                self.assertEqual(services[gateway]["environment"][key], overrides[key])
            if adapter == "shadi":
                self.assertEqual(services["noa-caller-host"]["image"], overrides["SHADI_HOST_IMAGE"])
                self.assertEqual(services["noa-mcp-host"]["image"], overrides["SLIM_MCP_HOST_IMAGE"])
                self.assertEqual(services["noa-moderator"]["environment"]["NOA_DECISION_TIMEOUT"], "750ms")

    def test_component_platform_policy_overrides_the_cf_amd64_default(self):
        for adapter, components in (("envoy", ("envoy", "sidecar-installer", "traceparent-wasm-installer")),
                                    ("shadi", ("agentbridge", "noa-caller-host", "noa-moderator-host", "noa-mcp-host"))):
            services = self.render_noa_profile(adapter, {"DOCKER_DEFAULT_PLATFORM": "linux/amd64"})
            for name in components:
                with self.subTest(adapter=adapter, service=name):
                    self.assertEqual(services[name].get("platform"), "linux/arm64")
            self.assertEqual(services["noa"]["platform"], "linux/arm64")

    def test_public_audit_database_does_not_duplicate_or_redefine_the_cf_database(self):
        for adapter in ("envoy", "shadi"):
            model = self.render_noa(adapter)
            self.assertNotIn("postgres", model.get("volumes", {}))
            self.assertNotIn("demo-audit-data", model["volumes"])
            self.assertNotIn("enforcement-postgres", model["services"])
            self.assertNotIn("postgres", model["services"])
            self.assertEqual(model["services"]["ioc-scale-db"]["image"], "fixture")

    def test_ce_and_realtime_telemetry_behavior_are_shared(self):
        envoy = self.render_noa_profile("envoy")
        shadi = self.render_noa_profile("shadi")
        for name in ("ioc-scale-cf-demo-ce", "event-exporter"):
            self.assertEqual(envoy[name], shadi[name])
        self.assertEqual(envoy["otel-collector"]["volumes"], shadi["otel-collector"]["volumes"])
        for role in ("moderator", "schedule", "itinerary", "concierge", "mcp"):
            self.assertIn("noa-" + role, envoy["otel-collector"]["networks"])
        ce = envoy["ioc-scale-cf-demo-ce"]
        self.assertEqual(ce["environment"]["CE_MAS_FILE"], "/demo-state/mas-id")
        self.assertEqual(ce["environment"]["CE_EVENT_SERVICE"], "noa-trip-planner-mas")
        self.assertTrue(next(v["read_only"] for v in ce["volumes"] if v["target"] == "/demo-state"))
        self.assertEqual(envoy["event-exporter"]["image"], "ghcr.io/ioc-project/container-images/scope-cognition-fabric-event-exporter:latest")
        self.assertIn("event-exporter", envoy["otel-collector"]["depends_on"])
        self.assertFalse(any(name in envoy for name in ("demo-fake-ce", "ioc-scale-cf-policy-ce")))

    def test_real_cf_compose_services_and_volumes_are_preserved(self):
        candidates = ([Path(os.environ["DEMO_CFN_DEPLOYMENT_ROOT"])] if os.getenv("DEMO_CFN_DEPLOYMENT_ROOT")
                      else [parent / "cognition-fabric" for parent in ROOT.parents])
        cf = next((path for path in candidates if path.is_dir()), candidates[0])
        compose = cf / "deploy/docker-compose.yml" if (cf / "deploy/docker-compose.yml").is_file() else cf / "docker-compose.yml"
        if not compose.is_file() or not (cf / ".env.example").is_file():
            self.skipTest("CF checkout required for actual native stack rendering")
        model = self.render_noa("envoy", cf_compose=compose, cf_env=cf / ".env.example")
        self.assertIn("ioc-scale-db", model["services"])
        self.assertIn("ioc_scale_db_data", model["volumes"])
        self.assertNotIn("postgres", model["services"])
        ce = model["services"]["ioc-scale-cf-demo-ce"]
        self.assertEqual(ce["environment"]["CE_NAME"], "noa-demo-ce")
        bootstrap = json.loads((ROOT / "demos/docker-compose/noa/config/bootstrap.json").read_text())
        self.assertEqual(bootstrap["ce_address"], ce["environment"]["ADVERTISED_GRPC_ADDRESS"])


def demo_ce_image():
    # Qualify an unpublished paired CE change without retagging published images.
    if image := os.environ.get("DEMO_CE_TEST_IMAGE"):
        return image
    # Standalone image check: use the published default or explicit shell settings.
    # Launcher tests cover the .env precedence; do not parse implementation text for a tag.
    registry = os.environ.get("CF_REGISTRY") or "ghcr.io/ioc-project"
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

    def test_langchain_tool_metadata_uuid_is_not_a_card_number(self):
        response=json.dumps([{'type':'text','text':'Neutral train schedule document.',
                              'id':'lc_8c5346e7-d780-491f-9040-754361993896'}])
        self.assertIsNone(self.patterns()['NOA_LLM_SENSITIVE_DATA_EXPOSURE'].search(response))
        for policy in (ROOT/'demos/mini-kube/noa/helm/files/config.json',
                       ROOT/'demos/mini-kube/noa/helm/files/provision-policy.json'):
            rule=next(rule for rule in json.loads(policy.read_text())['content_rules']
                      if rule['id']=='NOA_LLM_SENSITIVE_DATA_EXPOSURE')
            self.assertEqual(rule['pattern'], self.patterns()['NOA_LLM_SENSITIVE_DATA_EXPOSURE'].pattern)
            self.assertIsNone(re.search(rule['pattern'],response))

    def test_model_card_rule_has_explicit_complete_format_boundary(self):
        pattern=self.patterns()['NOA_LLM_SENSITIVE_DATA_EXPOSURE']
        for number in ('4111111111111','41111111111111','411111111111111','4111111111111111',
                       '4111 1111 1111 1','4111-1111-1111-11','4111-1111 1111-111',
                       '4111 1111-1111 1111'):
            with self.subTest(number=number):self.assertIsNotNone(pattern.search(number))
        for nonformat in ('4111-111111111111','41111111 11111111'):
            with self.subTest(nonformat=nonformat):self.assertIsNone(pattern.search(nonformat))

    def test_cards_passports_and_credentials_still_match(self):
        for name, pattern in self.patterns().items():
            for value in ('card 4111 1111 1111 1111', '4111111111111111',
                          'card 4111-1111-1111-1111.', 'card 4111-1111 1111-1111', 'Card.4111111111111111',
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

    def test_compose_literal_quote_and_comment_parsing_matches_shared_dotenv_utility(self):
        import importlib.util
        spec = importlib.util.spec_from_file_location('review_literal_dotenv', ROOT / 'scripts/lib/literal_dotenv.py')
        literal_dotenv = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(literal_dotenv)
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
            loaded = literal_dotenv.load([envfile])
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
