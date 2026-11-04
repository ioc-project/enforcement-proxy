"""Commands contracts."""
import unittest
import yaml
import subprocess
import sys
import json
import os
import re
import secrets
import shutil
import tempfile
from pathlib import Path
from tests.support.management_plane_fixture import ManagementPlane




class DevCommandsTest(unittest.TestCase):
    def test_sidecar_init_preserves_loaded_plugin_when_republishing(self):
        dockerfile = Path(__file__).parents[2] / "deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar"
        command = json.loads(next(line[4:] for line in dockerfile.read_text().splitlines() if line.startswith("CMD ")))
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "source.so"
            destination = Path(directory) / "plugins"
            source.write_bytes(b"old-loaded-plugin")
            script = command[-1].replace("/etc/sidecar/plugins", str(destination)).replace("cp /ioc_sidecar_core.so ", f"cp {source} ")
            subprocess.run(command[:-1] + [script], check=True)
            plugin = destination / "ioc_sidecar_core.so"
            with plugin.open("rb") as loaded:
                source.write_bytes(b"replacement-plugin")
                subprocess.run(command[:-1] + [script], check=True)
                self.assertEqual(loaded.read(), b"old-loaded-plugin")
            self.assertEqual(plugin.read_bytes(), b"replacement-plugin")

    def test_enforcement_proxy_runtime_sample_redacts_form_and_json_tokens(self):
        root = Path(__file__).parents[2]
        sample = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "integration.env.sample").read_text(encoding="utf-8")
        redactor_line = next(line for line in sample.splitlines() if line.startswith("AUDIT_REDACT_PATTERNS="))
        patterns = [re.compile(pattern) for pattern in json.loads(redactor_line.split("=", 1)[1])]

        for body in ("value=hello&token=secret", '{"message":"hello","token":"secret"}'):
            redacted = body
            for pattern in patterns:
                redacted = pattern.sub("[REDACTED]", redacted)
            self.assertNotIn("secret", redacted)

    def test_agentbridge_runtime_requires_operator_owned_mtls_configuration(self):
        root = Path(__file__).parents[2]
        runtime = root / "deployments" / "compose" / "enforcement-proxy-runtime"
        compose = (runtime / "compose.yaml").read_text(encoding="utf-8")
        sample = (runtime / "integration.env.sample").read_text(encoding="utf-8")

        self.assertIn("Dockerfile.ioc-shadi-verifier", compose)
        self.assertIn("SHADI_VERIFIER_TLS_CA_FILE:", compose)
        self.assertIn("SHADI_VERIFIER_TLS_CERT_FILE:", compose)
        self.assertIn("SHADI_VERIFIER_TLS_KEY_FILE:", compose)
        mounts = yaml.safe_load(compose)["services"]["agentbridge"].get("volumes", [])
        self.assertTrue(all(mount["target"] == "/run/journal/client" and mount["read_only"] for mount in mounts), "SHADi identity/config mounts must come from generated setup; external journal trust remains installation-owned")
        self.assertIn("RUNTIME_IDENTITY_FILE=identities.yaml", sample)
        self.assertIn("RUNTIME_ADAPTER=envoy", sample)
        self.assertNotIn("RUNTIME_SETUP=", sample)
        self.assertNotIn("SLIM_URL", compose)
        self.assertNotIn("SLIM_SOURCE_SECRET", sample)

    def test_enforcement_proxy_runtime_requires_an_explicit_cf_address(self):
        root = Path(__file__).parents[2]
        compose = (root / "deployments" / "compose" / "enforcement-proxy-runtime" / "compose.yaml").read_text(encoding="utf-8")

        value=yaml.safe_load(compose)["services"]["agentbridge"]["environment"]["CF_ENFORCEMENT_ADDRESS"]
        self.assertTrue(value.startswith("${CF_ENFORCEMENT_ADDRESS:?"))
        self.assertNotIn("CF_ENFORCEMENT_ADDRESS:-", compose)

    def test_enforcement_proxy_runtime_script_help_needs_no_local_env(self):
        root = Path(__file__).parents[2]
        result = subprocess.run(
            [str(root / "scripts" / "runtime" / "run-enforcement-proxy-runtime.sh"), "--help"],
            cwd=root,
            text=True,
            capture_output=True,
        )

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Usage:", result.stdout)

    def test_private_image_builds_fail_before_docker_without_token(self):
        root = Path(__file__).parents[2]
        for target in ("docker-build-backend", "sidecar-build"):
            result = subprocess.run(["make", target], cwd=root,
                                    env=os.environ | {"GITHUB_TOKEN": ""}, text=True, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("export GITHUB_TOKEN", result.stderr)

    def test_demo_launcher_creates_cfn_audit_database_before_starting_cfn(self):
        root = Path(__file__).parents[2]
        script = root / "scripts" / "demos" / "demo.sh"

        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            cfn_deployment = fixture / "ioc-scale-cf-deployment"
            slim = fixture / "ioc-scaling-enforcement-proxy-slimshadi"
            fake_bin = fixture / "bin"
            docker_log = fixture / "docker.log"
            for path in (cfn_deployment, slim, fake_bin):
                path.mkdir()
            (cfn_deployment / ".env").write_text("", encoding="utf-8")
            (cfn_deployment / "docker-compose.yml").write_text("services: {}\n", encoding="utf-8")
            demo_env = fixture / "demo.env"
            demo_env.write_text("DEMO_PLATFORM=linux/arm64\n", encoding="utf-8")
            override = fixture / "qualification.yaml"
            override.write_text("services: {}\n", encoding="utf-8")
            sample = fixture / "noa-sample"
            sample.mkdir()
            (sample / "Dockerfile").write_text("FROM scratch\n", encoding="utf-8")
            fake_docker = fake_bin / "docker"
            fake_docker.write_text(
                '#!/bin/sh\nprintf "%s\\n" "$*" >> "$DEMO_DOCKER_LOG"\n',
                encoding="utf-8",
            )
            fake_docker.chmod(0o755)
            # The launcher's bootstrap talks to DEMO_MGMT_URL: a fake plane, never the real one on localhost:9000.
            plane = ManagementPlane([])
            self.addCleanup(plane.close)
            env = os.environ | {
                "PATH": f"{fake_bin}:{os.environ['PATH']}",
                "DEMO_MGMT_URL": plane.url,
                "DEMO_CFN_DEPLOYMENT_ROOT": str(cfn_deployment),
                "DEMO_SLIM_ROOT": str(slim),
                "DEMO_ENV_FILE": str(demo_env),
                "DEMO_DOCKER_LOG": str(docker_log),
                "DEMO_PLATFORM": "linux/amd64",
                "DEMO_COMPOSE_OVERRIDE": str(override),
                "GITHUB_TOKEN": "fixture-token",
                "NOA_SAMPLE_SOURCE": str(sample),
            }

            result = subprocess.run(
                ["bash", str(script), "noa", "up", "envoy"],
                cwd=root,
                env=env,
                text=True,
                capture_output=True,
            )
            docker_calls = docker_log.read_text(encoding="utf-8").splitlines()

        self.assertEqual(result.returncode, 0, result.stderr)
        builds = [call for call in docker_calls if call.startswith("build ")]
        self.assertTrue(builds)
        self.assertTrue(all(f"-f {override}" in call for call in docker_calls if call.startswith("compose ") and call != "compose version"))
        database_start = next(i for i, call in enumerate(docker_calls) if call.endswith("up -d --wait ioc-scale-db"))
        database_create = next(i for i, call in enumerate(docker_calls) if "CREATE DATABASE cfn_audit" in call)
        demo_start = next(i for i, call in enumerate(docker_calls) if call.endswith("demo-noa-ui enforcement-explorer-ui") and "up -d --no-build" in call)
        last_build = max(i for i, call in enumerate(docker_calls) if call.startswith("build "))
        self.assertLess(last_build, database_start)
        self.assertLess(database_start, database_create)
        self.assertLess(database_create, demo_start)


    def test_demos_do_not_require_the_sibling_poc_checkout(self):
        root = Path(__file__).parents[2]
        script = root / "scripts" / "demos" / "demo.sh"

        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            cfn_deployment = fixture / "ioc-scale-cf-deployment"
            fake_bin = fixture / "bin"
            cfn_deployment.mkdir()
            fake_bin.mkdir()
            (cfn_deployment / ".env").write_text("", encoding="utf-8")
            (cfn_deployment / "docker-compose.yml").write_text("services: {}\n", encoding="utf-8")
            demo_env = fixture / "demo.env"
            demo_env.write_text("DEMO_PLATFORM=linux/arm64\n", encoding="utf-8")
            fake_docker = fake_bin / "docker"
            fake_docker.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            fake_docker.chmod(0o755)
            missing_slim = fixture / "missing-slimshadi"
            env = os.environ | {
                "PATH": f"{fake_bin}:{os.environ['PATH']}",
                "DEMO_CFN_DEPLOYMENT_ROOT": str(cfn_deployment),
                "DEMO_SLIM_ROOT": str(missing_slim),
                "DEMO_ENV_FILE": str(demo_env),
            }

            noa = subprocess.run(["bash", str(script), "noa", "config", "envoy"], cwd=root, env=env, text=True, capture_output=True)

        self.assertEqual(noa.returncode, 0, noa.stderr)



class NoaLauncherInventoryTest(unittest.TestCase):
    def test_partial_namespace_is_cleaned_even_before_receiver_creation(self):
        partial={'noa-mcp','mcp-network','mcp-ingress-guard'}
        shared={'enforcement-mediation-core','enforcement-postgres','ioc-scale-cfn-svc','oxp-api'}
        for adapter in ('envoy','shadi'):
            with self.subTest(adapter=adapter):
                self.env['EXISTING_SERVICES']='\n'.join(partial|shared)
                result,calls=self.launch('down',adapter)
                self.assertEqual(result.returncode,0,result.stderr)
                self.assertEqual({c['args'][-1] for c in calls if 'rm' in c['args']},partial)
                self.assertTrue(all('--volumes' not in c['args'] for c in calls))

    def test_absent_selected_receiver_cannot_remove_other_adapter_namespace(self):
        for selected,other in (('envoy','enforcement-shadi-verifier'),('shadi','enforcement-envoy')):
            with self.subTest(selected=selected):
                self.env['EXISTING_SERVICES']='\n'.join((other,'noa-mcp','mcp-network','mcp-ingress-guard','noa'))
                result,calls=self.launch('down',selected)
                self.assertEqual(result.returncode,0,result.stderr)
                self.assertFalse(any('rm' in c['args'] for c in calls))

    def setUp(self):
        self.root = Path(__file__).parents[2]
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        path = Path(self.tmp.name)
        (path / ".env").write_text("")
        (path / "demo.env").write_text("DEMO_PLATFORM=linux/arm64\n")
        (path / "docker-compose.yml").write_text("services: {}\n")
        (path / "noa-sample").mkdir()
        (path / "noa-sample" / "Dockerfile").write_text("FROM scratch\n")
        self.log = path / "calls.jsonl"
        docker = path / "docker"
        docker.write_text('''#!/usr/bin/env python3
import json, os, sys
with open(os.environ["DOCKER_CALL_LOG"], "a") as f:
    f.write(json.dumps({"args": sys.argv[1:], "profiles": os.environ.get("COMPOSE_PROFILES")})+"\\n")
if "ps" in sys.argv:
    print(os.environ.get("EXISTING_SERVICES", ""))
    sys.exit(int(os.environ.get("PS_EXIT", "0")))
''')
        docker.chmod(0o755)
        # The launcher's bootstrap talks to DEMO_MGMT_URL: a fake plane, never the real one on localhost:9000.
        plane = ManagementPlane([])
        self.addCleanup(plane.close)
        self.env = dict(os.environ, PATH=str(path)+os.pathsep+os.environ["PATH"],
                        DEMO_CFN_DEPLOYMENT_ROOT=str(path), DEMO_BUILD="false",
                        NOA_SAMPLE_SOURCE=str(path / "noa-sample"), DEMO_MGMT_URL=plane.url,
                        DEMO_ENV_FILE=str(path / "demo.env"), DOCKER_CALL_LOG=str(self.log),
                        GITHUB_TOKEN="fixture-token", COMPOSE_PROFILES="*")
        for key in ("ADAPTER", "COMPOSE_ADAPTER", "DEMO_COMPOSE_OVERRIDE", "EXISTING_SERVICES", "PS_EXIT"):
            self.env.pop(key, None)

    def launch(self, action, adapter=None, demo="noa"):
        self.log.unlink(missing_ok=True)
        env = self.env.copy()
        if adapter is not None:
            env["ADAPTER"] = adapter
        result = subprocess.run(["bash", str(self.root / "scripts/demos/demo.sh"), demo, action],
                                env=env, capture_output=True, text=True)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return result, calls

    def test_invalid_adapter_and_unsupported_demo_fail_before_docker(self):
        for adapter, demo in (("both", "noa"), ("envoy", "unknown"), ("envoy", "financial-assistant")):
            result, calls = self.launch("up", adapter, demo)
            self.assertEqual(result.returncode, 2)
            self.assertFalse(calls)

    def test_switch_removes_only_the_previous_adapter_path_preserving_shared_services_and_data(self):
        shared = {"enforcement-mediation-core", "enforcement-postgres", "ioc-scale-cf-demo-ce", "ioc-scale-cfn-svc", "unrelated"}
        previous = {"enforcement-shadi-verifier", "demo-credentials", "noa-caller-host", "noa-moderator-host"}
        self.env["EXISTING_SERVICES"] = "\n".join(shared | previous)
        result, calls = self.launch("up", "envoy")
        self.assertEqual(result.returncode, 0, result.stderr)
        removed = {c["args"][-1] for c in calls if "rm" in c["args"]}
        self.assertTrue(previous <= removed)
        self.assertFalse(shared & removed)
        for call in calls:
            self.assertNotIn("--volumes", call["args"])
            self.assertNotIn("--remove-orphans", call["args"])
            if call["args"][0] == "compose":
                # Whatever the shell exported ("*" here), the demo selects no profile or only the CF demo-ce one.
                self.assertIn(call["profiles"], ("", "demo-ce"))

    def test_failed_inventory_never_starts_or_removes_services(self):
        self.env["PS_EXIT"] = "1"
        result, calls = self.launch("up", "envoy")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any("up" in c["args"] or "rm" in c["args"] for c in calls))

    def test_down_removes_only_the_selected_adapter_path_without_deleting_volumes(self):
        self.env["EXISTING_SERVICES"] = "enforcement-envoy\nnoa\nmediation-core\n"
        result, calls = self.launch("down", "envoy")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual({c["args"][-1] for c in calls if "rm" in c["args"]}, {"enforcement-envoy", "noa"})
        self.assertTrue(all("--volumes" not in c["args"] for c in calls))



class ComposeFlavorGraphTest(unittest.TestCase):
    def test_runtime_components_require_controller_generated_configuration(self):
        import yaml
        root = Path(__file__).parents[2]
        config = yaml.safe_load((root / "deployments/compose/enforcement-proxy-runtime/compose.yaml").read_text())
        self.assertNotIn("upstream", config["services"])
        for name in ("envoy", "agentbridge"):
            for volume in config["services"][name].get("volumes", []):
                self.assertNotIn("./envoy.yaml", str(volume))
                self.assertNotIn("sidecar-spec.yaml", str(volume))
        self.assertNotIn("SIDECAR_SPEC", (root / "scripts/runtime/run-enforcement-proxy-runtime.sh").read_text())


class CIWorkflowTest(unittest.TestCase):
    def test_published_images_match_tested_builds_and_require_main(self):
        workflow = yaml.safe_load((Path(__file__).parents[2] / '.github/workflows/ci.yml').read_text())
        build = workflow['jobs']['container-images']
        publish = workflow['jobs']['publish']
        self.assertEqual(publish['if'], "github.event_name == 'push' && github.ref == 'refs/heads/main'")
        self.assertIn('docker-build', publish['needs'])
        image_jobs = [job for name, job in workflow['jobs'].items() if name.startswith('container-images')]
        images = {(image['file'], image.get('target') or ''): image for job in image_jobs for image in job['strategy']['matrix']['image']}
        # Both operator targets share one native matrix job and builder.
        shared = next(step for step in build['steps'] if step.get('with', {}).get('target') == 'docker-runtime')
        self.assertEqual(shared['if'], "matrix.image.name == 'operator'")
        self.assertEqual(shared['with']['platforms'], '${{ matrix.arch.platform }}')
        self.assertIn('scope=operator-runtime-', shared['with']['cache-to'])
        primary = next(step for step in build['steps'] if step.get('name') == 'Build runtime image')
        self.assertIn('scope=operator-runtime-', primary['with']['cache-from'])
        images[(shared['with']['file'], shared['with']['target'])] = shared['with']
        host = next(step for step in build['steps'] if step.get('with', {}).get('target') == 'shadi-runtime')
        self.assertEqual(host['if'], "matrix.image.name == 'operator'")
        self.assertIn('type=gha,scope=operator-${{ matrix.arch.name }}', host['with']['cache-from'])
        self.assertIn('type=gha,scope=operator-runtime-${{ matrix.arch.name }}', host['with']['cache-from'])
        images[(host['with']['file'], host['with']['target'])] = host['with']
        self.assertFalse(any(image['name'] == 'shadi-host' for job in image_jobs for image in job['strategy']['matrix']['image']))
        # Publication only copies qualified native archives; no build/cache/QEMU.
        self.assertFalse(any(step.get('uses', '').startswith(('docker/build-push-action@', 'docker/setup-qemu-action@')) for step in publish['steps']))
        exports = [step for step in build['steps'] if step.get('uses') == './.github/actions/export-native-image']
        self.assertEqual(len(exports), 3)
        self.assertTrue(all("github.event_name == 'push' && github.ref == 'refs/heads/main'" in step['if'] for step in exports))
        runtime_export = exports[0]['with']
        for field in ('context', 'file', 'target'):
            self.assertEqual(runtime_export[field], primary['with'][field])
        self.assertEqual(exports[1]['with']['target'], shared['with']['target'])
        self.assertEqual(exports[2]['with']['target'], host['with']['target'])
        action = yaml.safe_load((Path(__file__).parents[2] / '.github/actions/export-native-image/action.yml').read_text())
        export = next(step['with'] for step in action['runs']['steps'] if step.get('uses') == 'docker/build-push-action@v6')
        self.assertTrue(export['provenance'])
        self.assertTrue(export['sbom'])
        self.assertIn('type=oci,', export['outputs'])
        self.assertNotIn('cache-from', export)
        self.assertNotIn('push', export)
        releases = [step for step in publish['steps'] if '--name ' in step.get('run', '')]
        self.assertEqual(len(releases), 10)
        names = {step['run'].split('--name ', 1)[1].split()[0] for step in releases}
        self.assertEqual(names, {image['name'] for job in image_jobs for image in job['strategy']['matrix']['image']} | {'operator-docker', 'shadi-host'})
        self.assertEqual(export['labels'], primary['with']['labels'])
        self.assertEqual(export['labels'], shared['with']['labels'])
        self.assertEqual(export['labels'], host['with']['labels'])
        download = next(step for step in publish['steps'] if step.get('uses') == 'actions/download-artifact@v4')
        self.assertEqual(download['with']['pattern'], 'release-image-*-${{ github.sha }}')
        self.assertNotIn('run-id', download['with'])
        check = next(i for i, step in enumerate(publish['steps']) if '--check' in step.get('run', ''))
        self.assertTrue(all(check < publish['steps'].index(step) for step in releases))
        self.assertEqual({arch['platform'] for job in image_jobs for arch in job['strategy']['matrix']['arch']},
                         {'linux/amd64', 'linux/arm64'})

    def test_integration_artifacts_are_run_scoped_and_override_global_mcp_tag(self):
        workflow = yaml.safe_load((Path(__file__).parents[2] / '.github/workflows/ci.yml').read_text())
        integration = workflow['jobs']['integration-suites']
        self.assertIn('container-images', integration['needs'])
        self.assertIn('integration-fixtures', integration['needs'])
        self.assertNotIn('container-images-arm64', integration['needs'])
        self.assertNotIn('container-images-other', integration['needs'])
        self.assertEqual({arch['name'] for arch in workflow['jobs']['container-images']['strategy']['matrix']['arch']}, {'amd64'})
        self.assertEqual(set(workflow['jobs']['docker-build']['needs']), {'container-images','container-images-other','container-images-arm64'})
        download = next(step for step in integration['steps'] if step.get('uses', '').startswith('actions/download-artifact@'))
        self.assertEqual(download['with']['pattern'], 'integration-image-*-${{ github.sha }}')
        self.assertNotIn('run-id', download['with'])
        run = next(step for step in integration['steps'] if step.get('run') == 'make integration-${{ matrix.suite }}')
        self.assertEqual(run['env']['SLIM_MCP_HOST_IMAGE'], 'ioc-enforcement-slim-mcp-host:dev')
        self.assertIn('INTEGRATION_IMAGES_PREBUILT', run['env'])

    def test_mcp_guard_is_native_kernel_tested_and_published_by_trusted_workflow(self):
        root = Path(__file__).parents[2]
        workflow = yaml.safe_load((root / '.github/workflows/ci.yml').read_text())
        image = 'ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-mcp-ingress-guard'
        self.assertEqual(workflow['env'].get('MCP_GUARD_IMAGE'), image)
        build = workflow['jobs']['container-images-other']
        guard = next(entry for entry in build['strategy']['matrix']['image'] if entry['name'] == 'mcp-ingress-guard')
        self.assertEqual(guard['tag'], image)
        self.assertEqual(guard['file'], 'deployments/docker/Dockerfile.mcp-ingress-guard')
        self.assertFalse(guard['go'])
        kernel = next(step for step in build['steps'] if 'mcp_guard_e2e.py' in step.get('run', ''))
        self.assertEqual(kernel['if'], "matrix.image.name == 'mcp-ingress-guard'")
        self.assertIn('--python-image python:3.12-slim', kernel['run'])
        publish = workflow['jobs']['publish']
        step = next(step for step in publish['steps'] if step.get('id') == 'mcp_guard')
        self.assertIn('--name mcp-ingress-guard', step['run'])
        self.assertIn('${MCP_GUARD_IMAGE}', step['run'])
        self.assertIn('--mcp-guard-digest "${{ steps.mcp_guard.outputs.digest }}"', next(step['run'] for step in publish['steps'] if step.get('name') == 'Package and publish Helm chart'))

    def test_main_publication_packages_an_immutable_oci_helm_chart(self):
        root = Path(__file__).parents[2]
        workflow = (root / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        publish = workflow.split("  publish:\n", 1)[1]

        self.assertIn("HELM_CHART_REGISTRY: oci://ghcr.io/cisco-eti/charts", workflow)
        self.assertIn("azure/setup-helm@v4", publish)
        self.assertIn("python3 scripts/deploy/prepare_helm_release.py", publish)
        self.assertIn("chart_base_version", publish)
        self.assertIn("--tag \"${{ steps.metadata.outputs.image_tag }}\"", publish)
        self.assertIn("--chart-version \"${{ steps.metadata.outputs.chart_version }}\"", publish)
        self.assertIn("--wasm-image \"${WASM_IMAGE}\"", publish)
        for image in ("MEDIATION_CORE_IMAGE", "SIDECAR_IMAGE", "WASM_IMAGE"):
            self.assertIn(f'--image "${{{image}}}"', publish)
        self.assertIn("helm lint \"$chart_dir\"", publish)
        self.assertIn("helm package \"$chart_dir\" --destination \"$RUNNER_TEMP\"", publish)
        self.assertIn("helm push \"$package\" \"${HELM_CHART_REGISTRY}\"", publish)
        self.assertNotIn(":latest", publish.split("- name: Package and publish Helm chart", 1)[1])

    def test_required_integration_and_real_cf_have_separate_gates(self):
        root = Path(__file__).parents[2]
        workflow = (root / ".github/workflows/ci.yml").read_text()
        integration, rest = workflow.split("  integration-suites:\n", 1)[1].split("  live-cf:\n", 1)
        live, publish = rest.split("  publish:\n", 1)
        self.assertIn("github.event.pull_request.head.repo.fork == false", integration)
        self.assertIn("make integration-images", integration)
        self.assertIn("suite: [services, envoy, shadi]", integration)
        self.assertIn("make integration-${{ matrix.suite }}", integration)
        self.assertIn("needs: [integration-suites]", integration)
        self.assertIn('test "$RESULT" = success', integration)
        self.assertNotIn("continue-on-error", integration)
        self.assertIn("actions/upload-artifact@v4", integration)
        self.assertIn("github.event_name == 'workflow_dispatch' && inputs.run_live_cf", live)
        self.assertIn("environment: integration-cf", live)
        self.assertIn("make integration-cf", live)
        self.assertIn("secrets.TEST_CF_ENFORCEMENT_ADDRESS", live)
        self.assertNotIn("ALLOW_PLAINTEXT", live)
        self.assertIn("docker-build, integration]", publish)
        self.assertNotIn("live-cf]", publish)

    def test_required_test_evidence_rejects_skips_missing_and_failures(self):
        import importlib.util
        root = Path(__file__).parents[2]
        spec = importlib.util.spec_from_file_location("run_integration", root / "scripts/integration/run_integration.py")
        runner = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(runner)
        runner.require_pass([{"Test": "Required", "Action": "pass"}], "Required")
        runner.require_pass([{"Test": "Required/child", "Action": "pass"},
                             {"Test": "Required", "Action": "pass"},
                             {"Test": "RequiredOther/child", "Action": "skip"}], "Required")
        for events in ([], [{"Test": "Other", "Action": "pass"}],
                       [{"Test": "Required", "Action": "skip"}],
                       [{"Test": "Required", "Action": "fail"}],
                       [{"Test": "Required/child", "Action": "skip"}, {"Test": "Required", "Action": "pass"}],
                       [{"Test": "Required/child/nested", "Action": "fail"}, {"Test": "Required", "Action": "pass"}],
                       [{"Test": "Required", "Action": "pass"}, {"Test": "Required", "Action": "skip"}]):
            with self.subTest(events=events), self.assertRaises(RuntimeError):
                runner.require_pass(events, "Required")

    def test_failed_container_start_is_still_removed(self):
        import importlib.util
        import subprocess
        import tempfile
        from unittest.mock import patch

        root = Path(__file__).parents[2]
        spec = importlib.util.spec_from_file_location("run_integration", root / "scripts/integration/run_integration.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            runner = module.Runner(Path(directory))
            name = runner.prefix + "-failed"
            # Docker can create the container then fail to start it (e.g. port conflict).
            with patch.object(runner, "docker", side_effect=subprocess.CalledProcessError(125, "docker run")):
                with self.assertRaises(subprocess.CalledProcessError):
                    runner.container("failed", "fixture:image")
            logs = subprocess.CompletedProcess([], 0, stdout="startup diagnostics", stderr="")
            with patch.object(module.subprocess, "run", return_value=logs) as run:
                runner.close()
            run.assert_any_call(["docker", "rm", "-f", "-v", name], capture_output=True)
            self.assertEqual((Path(directory) / (name + ".log")).read_text(), "startup diagnostics")


if __name__ == "__main__":
    unittest.main()
