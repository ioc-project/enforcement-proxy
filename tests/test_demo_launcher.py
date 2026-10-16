"""Exercise the public launcher without starting or stopping real containers."""

import json
import os
import re
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import subprocess
import tempfile
import threading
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
            'if [ -n "$STATE_LOG" ]; then printf "%s\\n" "$DEMO_STATE_VOLUME" >> "$STATE_LOG"; fi\n'
            'if [ -n "$SKIP_LOG" ]; then printf "%s\\n" "$DEMO_BOOTSTRAP_SKIP" >> "$SKIP_LOG"; fi\n'
            'if [ -n "$SOURCE_LOG" ]; then printf "%s\\n" "$NOA_SAMPLE_SOURCE" >> "$SOURCE_LOG"; fi\n'
            'if [ -n "$EVIDENCE_LOG" ]; then printf "%s\\n" "$DEMO_CE_EVIDENCE" >> "$EVIDENCE_LOG"; fi\n'
            'case "$*" in *"config --quiet"*) exit "${CONFIG_EXIT:-0}";; esac\n'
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
        self.assertTrue(all("/cf/docker-compose.yml" in c and "demos/shared/compose/compose.yaml" in c for c in calls))

    def test_noa_envoy_reloads_disk_configuration_before_clients_start(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false")
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        reloads = [i for i, call in enumerate(calls) if call.endswith("rm --stop --force enforcement-envoy")]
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
                  "ioc-enforcement-proxy-ui:dev", "ioc-demo-bootstrap:dev",
                  "ioc-demo-fake-ce:dev")
        for adapter, tags in (("envoy", ("ioc-demo-envoy-setup:dev", "ioc-enforcement-sidecar:dev", "ioc-enforcement-traceparent:dev")),):
            result = self.run_demo("noa", "build", adapter, "docker", GITHUB_TOKEN="fixture")
            self.assertEqual(result.returncode, 0, result.stderr)
            calls = self.calls()
            for tag in (*common, *tags):
                self.assertTrue(any("-t " + tag + " " in call for call in calls), tag)
            self.assertTrue(any(call.endswith("build noa demo-noa-ui") for call in calls))
            self.assertFalse(any(":clean" in call for call in calls))
            # OXP and CFN come from the CF deployment's Compose, never from a local build.
            self.assertFalse(any("ioc-scale-cfn-svc" in call and call.startswith("build") for call in calls))
            self.assertFalse(any(call.endswith("build oxp-api") for call in calls))
            self.assertFalse(any(call.startswith("build --platform") for call in calls))

    def test_event_exporter_is_the_published_image_at_a_fixed_tag_and_is_not_built(self):
        result = self.run_demo("noa", "build", "envoy", "docker", GITHUB_TOKEN="fixture")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any("event-exporter" in c or "ioc-scaling-oxp" in c for c in self.calls() if c.startswith("build") or " build " in c))
        compose = (ROOT / "demos/docker-compose/noa/compose/compose.yaml").read_text()
        image = re.search(r"event-exporter:\n\s+image: \$\{DEMO_EVENT_EXPORTER_IMAGE:-([^}]+)\}", compose).group(1)
        self.assertEqual(image, "ghcr.io/cisco-eti/oxp/container-images/event-exporter:0.0.0-49-gac8dfca")
        self.assertNotIn(":latest", image)

    def test_noa_does_not_require_a_platform_setting(self):
        Path(self.env["DEMO_ENV_FILE"]).write_text("")
        result = self.run_demo("noa", "doctor", "envoy", "docker", DEMO_PLATFORM="")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_noa_leaves_the_cf_default_platform_to_compose(self):
        # The CF images take their platform from DOCKER_DEFAULT_PLATFORM in the CF .env;
        # every demo service sets platform explicitly, so the launcher must not blank it.
        log = self.log.with_name("platform.log")
        result = self.run_demo("noa", "config", "envoy", "docker",
            DOCKER_DEFAULT_PLATFORM="linux/amd64", PLATFORM_LOG=str(log))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(set(log.read_text().splitlines()), {"x:linux/amd64"})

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

    def test_sdk_events_select_the_events_evidence_profile_for_envoy_only(self):
        for name, adapter, extra, want in (
            ("default", "envoy", {}, "topology"),
            ("sdk events with envoy", "envoy", {"NOA_SDK_EVENTS": "true"}, "events"),
            ("sdk events with shadi, which has no such events", "shadi", {"NOA_SDK_EVENTS": "true"}, "topology"),
            ("explicit choice wins", "envoy", {"NOA_SDK_EVENTS": "true", "DEMO_CE_EVIDENCE": "topology"}, "topology"),
            ("explicit events", "shadi", {"DEMO_CE_EVIDENCE": "events"}, "events"),
        ):
            with self.subTest(name):
                log = self.log.with_name("evidence.log")
                log.unlink(missing_ok=True)
                result = self.run_demo("noa", "config", adapter, "docker", EVIDENCE_LOG=str(log), **extra)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(set(log.read_text().splitlines()), {want})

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
        self.assertIn("not implemented", result.stderr)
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


    def management_plane(self, systems, workspace_cfn="cfn"):
        """A fake management plane: one workspace, one online CFN, the given MAS list.

        Returns its URL; the PUTs it received are in self.mgmt_puts as (path, body)."""
        puts = self.mgmt_puts = []

        class Handler(BaseHTTPRequestHandler):
            def reply(self, body):
                data = json.dumps(body).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def do_GET(self):
                if self.path == "/api/workspaces":
                    self.reply({"workspaces": [{"id": "ws", "name": "Default Workspace", "cfn_id": workspace_cfn}]})
                elif self.path == "/api/cognition-fabric-nodes":
                    self.reply({"nodes": [{"id": "cfn", "name": "fixture-cfn", "status": "online"}]})
                elif self.path == "/api/workspaces/ws/multi-agentic-systems":
                    self.reply({"systems": systems})
                else:
                    self.send_error(404)

            def do_PUT(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                puts.append((self.path, body))
                self.reply({"id": "ws", **body})

            def log_message(self, format, *args):
                pass

        server = HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        return f"http://127.0.0.1:{server.server_port}"

    def test_invalid_bootstrap_value_fails_before_docker(self):
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BOOTSTRAP="maybe")
        self.assertEqual(result.returncode, 2)
        self.assertIn("bootstrap must be yes or no", result.stderr)
        self.assertEqual(self.calls(), [])

    def test_bootstrap_defaults_to_yes_and_runs_the_bootstrap_and_the_mas_workload(self):
        skip_log = Path(self.directory.name) / "skip.log"
        result = self.run_demo("name=noa", "adapter=envoy", "build=false", make=True, SKIP_LOG=str(skip_log))
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        self.assertTrue(any("--exit-code-from demo-bootstrap demo-bootstrap" in c for c in calls))
        self.assertTrue(any(c.endswith("demo-noa-ui enforcement-explorer-ui") or "demo-noa-ui enforcement-explorer-ui" in c for c in calls))
        self.assertEqual(set(skip_log.read_text().split()), {"0"})

    def test_bootstrap_no_starts_the_platform_only_and_skips_the_bootstrap(self):
        skip_log = Path(self.directory.name) / "skip.log"
        mgmt = self.management_plane([], workspace_cfn=None)
        result = self.run_demo("name=noa", "adapter=envoy", "build=false", "bootstrap=no", make=True,
                               SKIP_LOG=str(skip_log), DEMO_MGMT_URL=mgmt)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        # The CFN UI cannot bind the workspace, and the management plane refuses CE associations without it.
        self.assertEqual(self.mgmt_puts, [("/api/workspaces/ws", {"cfn_id": "cfn"})])
        self.assertTrue(any(c.endswith("restart ioc-scale-cfn-svc") for c in calls), "the CFN reads its workspace at startup")
        self.assertFalse(any("--exit-code-from demo-bootstrap" in c for c in calls))
        self.assertFalse(any(" up " in c and ("demo-noa-ui" in c or "noa-mcp" in c or "demo-fake-ce" in c) for c in calls))
        self.assertTrue(any("rm --stop --force demo-fake-ce demo-bootstrap" in c for c in calls))
        self.assertTrue(any("rm -f /demo-state/mas-id" in c for c in calls), "a stale MAS ID must be cleared")
        self.assertTrue(any("ioc-scale-cfn-svc" in c and " up " in c for c in calls), "the CFN must be online for the UI")
        self.assertTrue(any("ioc-scale-cf-mgmt-plane-ui" in c and " up " in c for c in calls))
        self.assertTrue(any("enforcement-explorer-ui" in c and " up " in c for c in calls))
        self.assertIn("Platform ready (bootstrap=no)", result.stdout)
        self.assertEqual(set(skip_log.read_text().split()), {"1"})

    def test_bootstrap_no_leaves_an_already_bound_workspace_alone(self):
        mgmt = self.management_plane([], workspace_cfn="cfn")
        result = self.run_demo("noa", "up", "envoy", "docker", DEMO_BUILD="false", DEMO_BOOTSTRAP="no", DEMO_MGMT_URL=mgmt)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.mgmt_puts, [])
        self.assertFalse(any(c.endswith("restart ioc-scale-cfn-svc") for c in self.calls()))

    def test_register_ce_starts_only_the_fake_ce(self):
        result = self.run_demo("noa", "register-ce", "envoy", "docker", DEMO_BUILD="false")
        self.assertEqual(result.returncode, 0, result.stderr)
        ups = [c for c in self.calls() if " up " in c]
        self.assertEqual(len(ups), 1, ups)
        self.assertTrue(ups[0].endswith("demo-fake-ce"))

    def test_attach_binds_the_ui_created_mas_and_starts_the_workload(self):
        mas = "0a0a0a0a-1111-2222-3333-444444444444"
        mgmt = self.management_plane([
            {"id": mas, "name": "from-the-ui", "agents": [], "cognition_engines": [{"ce_id": "ce"}]},
            {"id": "99999999-1111-2222-3333-444444444444", "name": "other", "agents": [], "cognition_engines": []}])
        skip_log = Path(self.directory.name) / "skip.log"
        result = self.run_demo("noa", "attach", "envoy", "docker", DEMO_BUILD="false", DEMO_MGMT_URL=mgmt,
                               DEMO_MAS_ID=mas, SKIP_LOG=str(skip_log))
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        write = next(i for i, c in enumerate(calls) if f"MAS_ID={mas}" in c and "/demo-state/mas-id" in c)
        restart = next(i for i, c in enumerate(calls) if c.endswith("restart ioc-scale-cfn-svc"))
        workload = next(i for i, c in enumerate(calls) if " up " in c and "demo-noa-ui" in c)
        self.assertLess(write, restart)
        self.assertLess(restart, workload)
        self.assertTrue(any(" up " in c and c.endswith("noa-mcp") for c in calls))
        self.assertFalse(any("--exit-code-from demo-bootstrap" in c for c in calls))
        self.assertEqual(set(skip_log.read_text().split()), {"1"})
        self.assertIn("from-the-ui", result.stderr)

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
