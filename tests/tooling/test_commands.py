# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Commands contracts."""
import unittest
import yaml
from tests.tooling.ci_workflow import workflow as ci_workflow
import subprocess
import sys
import json
import os
import re
import secrets
import shutil
import tempfile
from pathlib import Path




class DevCommandsTest(unittest.TestCase):
    def test_ci_checks_stacked_prs_and_limits_pushes_to_main(self):
        events = ci_workflow()[True]  # PyYAML's YAML 1.1 loader reads `on` as true.
        self.assertIn("pull_request", events)
        self.assertFalse((events["pull_request"] or {}).get("branches"))
        self.assertFalse((events["pull_request"] or {}).get("branches-ignore"))
        self.assertEqual(events["push"]["branches"], ["main"])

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
        self.assertEqual(mounts, [], "SHADi identity/config mounts must come from the controller")
        self.assertFalse({"postgres", "mediation-core"} & yaml.safe_load(compose)["services"].keys())
        self.assertNotIn("AUDIT_JOURNAL_", compose)
        self.assertIn("AUDIT_QUEUE_CAPACITY=256", sample)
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

    def test_image_builds_run_without_private_module_credentials(self):
        root = Path(__file__).parents[2]
        with tempfile.TemporaryDirectory() as directory:
            folder = Path(directory)
            log = folder / "builds.jsonl"
            docker = folder / "docker"
            docker.write_text('#!' + sys.executable + '\n' +
                'import json, os, sys\n' +
                'with open(os.environ["BUILD_LOG"], "a") as output:\n' +
                '    output.write(json.dumps(sys.argv[1:]) + "\\n")\n')
            docker.chmod(0o755)
            env = os.environ | {"PATH": directory + os.pathsep + os.environ["PATH"],
                                "GITHUB_TOKEN": "", "BUILD_LOG": str(log),
                                "INTEGRATION_IMAGES_PREBUILT": "0"}
            for target, count in (("sidecar-build", 1), ("shadi-verifier-image", 1),
                                  ("shadi-verifier-image-test", 1), ("openshell-middleware-image", 1),
                                  ("openshell-middleware-image-test", 1), ("node-guard-image", 1),
                                  ("integration-images", 1), ("integration-controller-image", 2)):
                with self.subTest(target=target):
                    log.unlink(missing_ok=True)
                    result = subprocess.run(["make", target], cwd=root, env=env,
                                            text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    builds = [json.loads(line) for line in log.read_text().splitlines()]
                    self.assertEqual(len(builds), count)
                    for args in builds:
                        self.assertEqual(args[0], "build")
                        self.assertNotIn("--secret", args)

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
    def test_optional_go_cache_export_is_bounded_and_discards_partial_results(self):
        root = Path(__file__).parents[2]
        workflow = ci_workflow()
        steps = [step for job in workflow['jobs'].values() for step in job.get('steps', [])
                 if step.get('name') == 'Extract Go compiler cache']
        self.assertTrue(steps)
        for step in steps:
            self.assertIn('timeout ', step['run'], 'optional exporter must not hold the image/integration gate')
            for outcome in ('success', 'failure', 'hang'):
                with self.subTest(outcome=outcome), tempfile.TemporaryDirectory() as temporary:
                    folder = Path(temporary)
                    docker = folder / 'docker'
                    docker.write_text('#!' + sys.executable + '\n' +
                        'import os, pathlib, sys\n' +
                        'cache = pathlib.Path(os.environ["RUNNER_TEMP"]) / "go-build-cache"\n' +
                        'cache.mkdir(exist_ok=True)\n(cache / "entry").write_text("cache")\n' +
                        'mode = os.environ["CACHE_TEST_OUTCOME"]\n' +
                        'if mode == "hang": os.execvp("sleep", ["sleep", "30"])\n' +
                        'sys.exit(23 if mode == "failure" else 0)\n')
                    docker.chmod(0o755)
                    command = step['run'].replace('120s', '1s')
                    result = subprocess.run(['bash', '-c', command], cwd=root,
                        env=os.environ | {'PATH': str(folder) + os.pathsep + os.environ['PATH'],
                            'RUNNER_TEMP': temporary, 'CACHE_TEST_OUTCOME': outcome},
                        text=True, capture_output=True, timeout=5)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual((folder / 'go-build-cache/entry').exists(), outcome == 'success')
                    self.assertEqual('::warning::' in result.stdout, outcome != 'success')

    def test_published_images_match_tested_builds_and_require_authorized_event(self):
        workflow = ci_workflow()
        build = workflow['jobs']['container-images']
        publish = workflow['jobs']['publish']
        self.assertIn("github.event_name == 'push' && github.ref == 'refs/heads/main'", publish['if'])
        self.assertIn("github.event_name == 'workflow_dispatch' && inputs.publish_images", publish['if'])
        self.assertIn('always()', publish['if'])
        gate = publish['steps'][1]
        self.assertEqual(gate['env']['NEEDS_JSON'], '${{ toJSON(needs) }}')
        self.assertIn("result", gate['run'])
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
        self.assertTrue(all("inputs.publish_images" in step['if'] for step in exports))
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
        self.assertEqual(len(releases), 11)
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

    def test_public_builds_have_no_private_credentials_and_manual_publish_is_opt_in(self):
        root = Path(__file__).parents[2]
        raw = yaml.safe_load((root / '.github/workflows/ci.yml').read_text())
        dispatch = raw.get('on', raw.get(True))['workflow_dispatch']['inputs']
        self.assertFalse(dispatch['publish_images']['default'])
        self.assertEqual(dispatch['publish_images']['type'], 'boolean')
        public_files = [root / '.github/workflows/ci.yml', *sorted((root / '.github/actions/ci').glob('*/action.yml')),
                        root / '.github/actions/export-native-image/action.yml']
        for path in public_files:
            source = path.read_text()
            for retired in ('PRIVATE_CFN_CI_ENABLED', 'cfn-token', 'vault-', 'GIT_CONFIG_GLOBAL', 'github_token='):
                self.assertNotIn(retired, source, str(path))
        publish_call = raw['jobs']['publish']['steps'][-1]
        self.assertEqual(publish_call['with']['update-latest'], "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' }}")
        self.assertEqual(raw['permissions'], {'contents': 'read'})
        for name, job in raw['jobs'].items():
            if name != 'publish':
                self.assertNotEqual(job.get('permissions', {}).get('packages'), 'write')

    def test_publication_requires_success_from_every_dependency(self):
        workflow = ci_workflow()
        publish = workflow['jobs']['publish']
        gate = next(step for step in publish['steps'] if step.get('name') == 'Require every publication gate to pass')
        passing = {name: {'result': 'success'} for name in publish['needs']}
        for state in ('success', 'failure', 'cancelled', 'skipped'):
            for name in publish['needs']:
                with self.subTest(name=name, state=state):
                    results = passing | {name: {'result': state}}
                    result = subprocess.run(['bash', '-c', gate['run']], text=True, capture_output=True,
                                            env=os.environ | {'NEEDS_JSON': json.dumps(results)})
                    self.assertEqual(result.returncode == 0, state == 'success', result.stderr)
        result = subprocess.run(['bash', '-c', gate['run']], text=True, capture_output=True,
                                env=os.environ | {'NEEDS_JSON': '{}'})
        self.assertNotEqual(result.returncode, 0)

    def test_integration_artifacts_are_run_scoped_and_override_global_mcp_tag(self):
        workflow = ci_workflow()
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
        workflow = ci_workflow()
        image = 'ghcr.io/ioc-project/ioc-scaling-enforcement-proxy-mcp-ingress-guard'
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
        publish = (root / ".github/actions/ci/publish/action.yml").read_text()

        self.assertIn("HELM_CHART_REGISTRY: oci://ghcr.io/ioc-project/charts", workflow)
        self.assertIn("azure/setup-helm@v4", publish)
        self.assertIn("python3 scripts/deploy/prepare_helm_release.py", publish)
        self.assertIn("chart_base_version", publish)
        self.assertIn("--tag \"${{ steps.metadata.outputs.image_tag }}\"", publish)
        self.assertIn("--chart-version \"${{ steps.metadata.outputs.chart_version }}\"", publish)
        self.assertIn("--wasm-image \"${WASM_IMAGE}\"", publish)
        for image in ("SIDECAR_IMAGE", "WASM_IMAGE"):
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
        config = yaml.safe_load(workflow)
        self.assertIn('merge_group', config.get('on', config.get(True)))
        for name, job in config['jobs'].items():
            if name not in ('live-cf', 'publish'):
                # No event/owner/trust exclusions on the mandatory PR gates.
                self.assertIn(job.get('if', 'success()'), ('success()', 'always()'), name)
        integration += (root / ".github/actions/ci/integration-suite/action.yml").read_text().replace("inputs.suite", "matrix.suite")
        self.assertIn("make integration-images", integration)
        self.assertIn("suite: [services, envoy, shadi, openshell]", integration)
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
