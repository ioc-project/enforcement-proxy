# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Images contracts."""
import json
import importlib.util
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
import yaml
from scripts.deploy.minikube_images import canonical
import sys


ROOT = Path(__file__).resolve().parents[2]
HELPER = ROOT / "scripts/lib/enforcement-images.sh"


class PublishedImageCatalogueTest(unittest.TestCase):
    def test_consumers_and_release_promotion_match_all_ci_repositories(self):
        from scripts.deploy.promote_release import IMAGES

        workflow = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text())
        published = {key: value for key, value in workflow['env'].items()
                     if key.endswith('_IMAGE')}
        expected = {'ghcr.io/ioc-project/' + name for name in IMAGES}
        self.assertEqual(len(expected), 11)
        self.assertEqual(set(published.values()), expected)
        self.assertTrue(all(name.startswith('ioc-') and
                            not name.startswith('ioc-scaling-') for name in IMAGES))
        for job in workflow['jobs'].values():
            for entry in job.get('strategy', {}).get('matrix', {}).get('include', []):
                if 'tag' in entry:
                    self.assertIn(entry['tag'], expected)

        # Execute both the source and installed CLI resolvers, rather than only
        # checking their text. Explicit overrides have separate coverage below.
        for helper in (HELPER, ROOT / 'cli/src/ioc_scaling/assets/proxy/scripts/lib/enforcement-images.sh'):
            with self.subTest(helper=helper):
                script = '''set -euo pipefail
source "$1"
ENFORCEMENT_ENV_FILES=(/dev/null)
ENFORCEMENT_LOCAL_ENV_FILES=(/dev/null)
enforcement_resolve_images pull
OPERATOR_DOCKER_IMAGE="$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-operator-docker)"
WASM_IMAGE="$TRACEPARENT_WASM_IMAGE"
shift
for key in "$@"; do printf '%s=%s\\n' "$key" "${!key}"; done
'''
                result = subprocess.run(['bash', '-c', script, 'catalogue', str(helper), *published],
                                        env={'PATH': os.environ['PATH']}, text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(dict(line.split('=', 1) for line in result.stdout.splitlines()),
                                 {key: value + ':latest' for key, value in published.items()})

        for chart in (ROOT / 'deployments/helm/ioc-enforcement-proxy',
                      ROOT / 'cli/src/ioc_scaling/assets/proxy/deployments/helm/ioc-enforcement-proxy'):
            with self.subTest(chart=chart):
                values = yaml.safe_load((chart / 'values.yaml').read_text())
                self.assertEqual(values['images']['envoy']['repository'], 'envoyproxy/envoy')
                owned = [image for name, image in values['images'].items() if name != 'envoy']
                for image in [*owned, values['operator']['image']]:
                    self.assertIn(image['repository'], expected)


class OperatorImageValuesTest(unittest.TestCase):
    def test_generated_adapter_images_are_selected_from_protected_runtime(self):
        rendered = '''kind: Deployment
metadata:
  name: test-ioc-operator
spec:
        - name: operator
          image: "registry.example/operator:release"
---
kind: ConfigMap
metadata:
  name: test-ioc-operator-runtime
data:
  SHADI_HOST_IMAGE: "registry.example/host@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  SHADI_MCP_HOST_IMAGE: "registry.example/mcp@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  SHADI_VERIFIER_IMAGE: "registry.example/verifier@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
  MCP_GUARD_IMAGE: ""
'''
        images = self.bridge.references(rendered)
        self.assertEqual(images['shadiHost'], 'registry.example/host@sha256:' + 'a' * 64)
        self.assertEqual(images['slimMcpHost'], 'registry.example/mcp@sha256:' + 'b' * 64)
        self.assertEqual(images['shadi'], 'registry.example/verifier@sha256:' + 'c' * 64)
        self.assertNotIn('mcpGuard', images)
        self.assertEqual(images['_deployments'], ['deployment/test-ioc-operator'])
        unrelated = rendered.replace('name: test-ioc-operator-runtime', 'name: arbitrary-identity')
        self.assertNotIn('shadiHost', self.bridge.references(unrelated))

    def test_native_guard_daemonset_matches_operator_and_rejects_conflicts(self):
        rendered = """kind: Deployment
metadata:
  name: test-operator
spec:
        - name: operator
          image: "registry/operator:release"
---
kind: ConfigMap
metadata:
  name: test-operator-runtime
data:
  IOC_NODE_GUARD_IMAGE: "registry/guard@sha256:aaaa"
---
kind: DaemonSet
metadata:
  name: test-node-guard
spec:
  selector:
    matchLabels: {app.kubernetes.io/component: ioc-node-guard}
  template:
    spec:
      containers:
        - name: install
          image: "registry/guard@sha256:aaaa"
"""
        images = self.bridge.references(rendered)
        self.assertEqual(images["nodeGuard"], "registry/guard@sha256:aaaa")
        self.assertIn("daemonset/test-node-guard", images["_deployments"])
        with self.assertRaisesRegex(ValueError, "conflicting rendered image"):
            self.bridge.references(rendered.replace('IOC_NODE_GUARD_IMAGE: "registry/guard@sha256:aaaa"',
                                                    'IOC_NODE_GUARD_IMAGE: "registry/other@sha256:bbbb"'))

    def test_openshell_runtime_images_are_acquired_only_for_enabled_adapter(self):
        rendered = """kind: Deployment
metadata:
  name: test-operator
spec:
        - name: operator
          image: "registry/operator:release"
---
kind: ConfigMap
metadata:
  name: test-operator-runtime
data:
  OPENSHELL_CNI_QUALIFIED: "true"
  OPENSHELL_CLIENT_IMAGE: "registry/operator@sha256:aaaa"
  OPENSHELL_MIDDLEWARE_IMAGE: "registry/middleware@sha256:bbbb"
  OPENSHELL_GATEWAY_IMAGE: "registry/gateway@sha256:cccc"
  OPENSHELL_SANDBOX_IMAGE: "registry/sandbox@sha256:dddd"
  OPENSHELL_SUPERVISOR_IMAGE: "registry/supervisor@sha256:eeee"
"""
        images = self.bridge.references(rendered)
        self.assertEqual(len([key for key in images if key.startswith("openshell")]), 5)
        disabled = self.bridge.references(rendered.replace('  OPENSHELL_CNI_QUALIFIED: "true"\n', ''))
        self.assertFalse(any(key.startswith("openshell") for key in disabled))

    def test_guard_image_is_selected_only_when_rendered(self):
        rendered = '''kind: Deployment
metadata:
  name: custom-runtime-proxy
spec:
        - name: mcp-ingress-guard
          image: "registry.example/guard:release"
        - name: install-sidecar
          image: "registry.example/filter:release"
'''
        actual = self.bridge.references(rendered)
        self.assertEqual(actual['mcpGuard'], 'registry.example/guard:release')
        self.assertEqual(actual['_fullname'], 'custom-runtime')
        without_guard = rendered.replace('        - name: mcp-ingress-guard\n          image: "registry.example/guard:release"\n', '')
        self.assertNotIn('mcpGuard', self.bridge.references(without_guard))

    def test_operator_names_exclude_static_persistence_components(self):
        result = subprocess.run(['helm', 'template', 'ep', str(ROOT / 'deployments/helm/ioc-enforcement-proxy'),
                                 '-f', str(ROOT / 'deployments/helm/ioc-enforcement-proxy/tests/operator-values.yaml')], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        actual = self.bridge.references(result.stdout)
        self.assertEqual(actual['_deployments'], ['deployment/ioc-enforcement-proxy-operator'])
        self.assertNotIn('_mediationCoreService', actual)
        self.assertIsNone(actual['_fullname'])

    def setUp(self):
        spec = importlib.util.spec_from_file_location("image_values", ROOT / "scripts/deploy/image_values.py")
        self.bridge = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.bridge)


class ImageSelectionTest(unittest.TestCase):
    def test_proxy_registry_can_differ_from_cf_platform_registry(self):
        result = self.resolve('pull', settings='CF_REGISTRY=ghcr.io/cisco-eti\nENFORCEMENT_REGISTRY=ghcr.io/ioc-project\n')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(all(image.startswith('ghcr.io/ioc-project/') for image in result.stdout.splitlines()))

    def test_mcp_guard_uses_shared_local_published_and_digest_selection(self):
        script = '''source "$1"
ENFORCEMENT_ENV_FILES=()
ENFORCEMENT_LOCAL_ENV_FILES=()
enforcement_resolve_images "$2"
printf '%s' "${MCP_GUARD_IMAGE:-}"
'''
        for mode, extra, expected in (
            ('local', {}, 'ioc-mcp-ingress-guard:dev'),
            ('pull', {'CF_REGISTRY': 'registry.example/team', 'ENFORCEMENT_MCP_GUARD_TAG': 'release'}, 'registry.example/team/ioc-mcp-ingress-guard:release'),
            ('pull', {'MCP_GUARD_IMAGE': 'registry.example/guard@sha256:' + 'b'*64}, 'registry.example/guard@sha256:' + 'b'*64)):
            with self.subTest(mode=mode, extra=extra):
                result = subprocess.run(['bash', '-c', script, 'guard', str(HELPER), mode], env={'PATH': os.environ['PATH'], **extra}, capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout, expected)

    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.path = Path(self.directory.name)

    def resolve(self, mode="local", settings="", inherited="", **overrides):
        local = self.path / "local.env"
        base = self.path / "base.env"
        local.write_text(settings)
        base.write_text(inherited)
        env = {"PATH": os.environ["PATH"], **overrides}
        return subprocess.run(["bash", "-c", '''
set -euo pipefail
source "$1"
ENFORCEMENT_ENV_FILES=("$2" "$3")
ENFORCEMENT_LOCAL_ENV_FILES=("$3")
enforcement_resolve_images "$4"
printf '%s\\n' "$OPERATOR_IMAGE" "$SIDECAR_IMAGE" "$TRACEPARENT_WASM_IMAGE" "$SHADI_VERIFIER_IMAGE" "$SHADI_HOST_IMAGE" "${SLIM_MCP_HOST_IMAGE:-}"
''', "images", str(HELPER), str(base), str(local), mode], env=env, text=True, capture_output=True)

    def test_local_dev_defaults_ignore_inherited_published_tags(self):
        result = self.resolve(inherited="ENFORCEMENT_OPERATOR_TAG=latest\nCF_REGISTRY=registry.example/team\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines(), [
            "ioc-operator:dev", "ioc-enforcement-sidecar:dev", "ioc-enforcement-traceparent:dev",
            "ioc-enforcement-shadi-verifier:dev", "ioc-enforcement-shadi-host:dev",
            "ioc-enforcement-slim-mcp-host:dev"])

    def test_native_mcp_uses_registry_tag_and_complete_digest_override(self):
        result = self.resolve("pull", settings="CF_REGISTRY=registry.example/team\nENFORCEMENT_SLIM_MCP_HOST_TAG=release\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[-1], "registry.example/team/ioc-slim-mcp-host:release")
        pinned = "registry.example/mcp@sha256:" + "a" * 64
        result = self.resolve("pull", SLIM_MCP_HOST_IMAGE=pinned)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[-1], pinned)

    def test_published_registry_and_tags_follow_shell_then_local_then_inherited(self):
        result = self.resolve("pull", inherited="CF_REGISTRY=registry.example/team\nENFORCEMENT_OPERATOR_TAG=base\n",
                              settings="ENFORCEMENT_OPERATOR_TAG=local\nENFORCEMENT_SIDECAR_TAG=local-sidecar\n",
                              ENFORCEMENT_OPERATOR_TAG="shell")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[:2], [
            "registry.example/team/ioc-operator:shell",
            "registry.example/team/ioc-sidecar:local-sidecar"])

    def test_full_image_override_and_digest_are_preserved(self):
        pinned = "registry.example/operator@sha256:" + "a" * 64
        for mode in ("local", "pull"):
            result = self.resolve(mode, OPERATOR_IMAGE=pinned, ENFORCEMENT_OPERATOR_TAG="ignored")
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.splitlines()[0], pinned)

    def test_literal_env_handles_quotes_comments_duplicates_and_empty_override(self):
        marker = self.path / "must-not-exist"
        result = self.resolve("pull", inherited="ENFORCEMENT_OPERATOR_TAG=base\n", settings=(
            'export CF_REGISTRY = "registry.example/team" # location\r\n'
            'ENFORCEMENT_SIDECAR_TAG=old\nENFORCEMENT_SIDECAR_TAG="new" # last wins\n'
            'ENFORCEMENT_OPERATOR_TAG=\n' + f'UNRELATED=$(touch {marker})\n'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[:2], [
            "registry.example/team/ioc-operator:latest",
            "registry.example/team/ioc-sidecar:new"])
        self.assertFalse(marker.exists())

    def test_invalid_source_is_rejected(self):
        result = self.resolve("typo")
        self.assertEqual(result.returncode, 2)
        self.assertIn("images must be local or pull", result.stderr)


class MinikubeImageSelectionTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.path = Path(self.directory.name)
        self.log = self.path / "calls.jsonl"
        self.values = self.path / "values.yaml"
        self.values.write_text("{}\n")
        self.settings = self.path / "images.env"
        self.settings.write_text("")
        real_helm = shutil.which("helm")
        self.assertIsNotNone(real_helm)
        for tool in ("docker", "minikube", "kubectl", "helm"):
            binary = self.path / tool
            binary.write_text('''#!/usr/bin/env python3
import json, os, sys
tool = os.path.basename(sys.argv[0])
args = sys.argv[1:]
with open(os.environ['COMMAND_LOG'], 'a') as out:
    out.write(json.dumps({'tool': tool, 'args': args, 'docker_host': os.environ.get('DOCKER_HOST'),
                          'docker_context': os.environ.get('DOCKER_CONTEXT')}) + '\\n')
if tool == 'helm' and args[0] == 'template':
    os.execv(os.environ['REAL_HELM'], ['helm', *args])
if tool == 'docker' and args[0] == 'pull':
    if os.environ.get('DOCKER_HOST') == 'tcp://minikube-node:2376':
        sys.exit(int(os.environ.get('NODE_PULL_EXIT', '0')))
    sys.exit(int(os.environ.get('PULL_EXIT', '0')))
if tool == 'minikube' and args[0] == 'docker-env':
    print(json.dumps({'DOCKER_HOST': 'tcp://minikube-node:2376', 'DOCKER_TLS_VERIFY': '1',
                      'DOCKER_CERT_PATH': '/minikube/certs'}))
if tool == 'minikube' and args[:2] == ['image', 'ls']:
    calls = [json.loads(line) for line in open(os.environ['COMMAND_LOG'])]
    refs = [arg for call in calls if call['tool'] == 'minikube' and call['args'][:2] == ['image', 'load']
            for arg in call['args'][2:] if ':' in arg]
    print(json.dumps([{'repoTags': refs if not os.environ.get('MISSING_NODE_IMAGE') else [], 'repoDigests': []}]))
if tool == 'docker' and args[:2] == ['image', 'inspect']:
    code = int(os.environ.get('NODE_INSPECT_EXIT', '0'))
    if not code: print('sha256:fixture')
    sys.exit(code)
''')
            binary.chmod(0o755)
        self.env = {"PATH": f"{self.path}:{os.environ['PATH']}", "REAL_HELM": real_helm,
                    "COMMAND_LOG": str(self.log), "KUBERNETES_VALUES": str(self.values),
                    "KUBERNETES_ENV": str(self.settings), "KUBERNETES_CF_ADDRESS": "cf.example.org:9003",
                    "KUBERNETES_DEV_CERT_DIR": str(self.path / "certs")}

    def launch(self, action, adapter="envoy", make=False, **extra):
        command = (["make", "--no-print-directory", f"minikube-{action}", f"adapter={adapter}", *extra.pop("make_args", [])]
                   if make else ["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), action])
        result = subprocess.run(command, cwd=ROOT, env=self.env | {"KUBERNETES_ADAPTER": adapter} | extra,
                                text=True, capture_output=True)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return result, calls

    def test_final_values_override_controls_build_and_load_without_token(self):
        self.values.write_text("operator:\n  image:\n    repository: local/custom-operator\n    tag: selected\n"
                               "images:\n  sidecar:\n    repository: local/custom-sidecar\n    tag: selected\n")
        result, calls = self.launch("build")
        self.assertEqual(result.returncode, 0, result.stderr)
        for call in calls:
            self.assertNotIn("--secret", call["args"])
        refs = [c["args"][c["args"].index("-t") + 1] for c in calls if c["tool"] == "docker"]
        self.assertIn("local/custom-operator:selected", refs)
        self.assertNotIn("ioc-operator:dev", refs)
        self.assertNotIn("local/custom-sidecar:selected", refs)
        self.log.unlink()
        result, calls = self.launch("load")
        self.assertEqual(result.returncode, 0, result.stderr)
        loaded = next(c["args"] for c in calls if c["tool"] == "minikube" and c["args"][:2] == ["image", "load"])
        self.assertTrue(set(refs).issubset(loaded))

    def test_generated_shadi_images_are_pulled_and_qualified_on_node(self):
        refs = {key: 'registry.example/' + key.lower() + '@sha256:' + letter * 64
                for key, letter in (('SHADI_HOST_IMAGE', 'a'),
                                    ('SHADI_MCP_HOST_IMAGE', 'b'),
                                    ('SHADI_VERIFIER_IMAGE', 'c'))}
        self.values.write_text(yaml.safe_dump({'operator': {'runtime': refs}}))
        result, calls = self.launch('run', KUBERNETES_IMAGES='pull', KUBERNETES_BUILD='false')
        self.assertEqual(result.returncode, 0, result.stderr)
        for ref in refs.values():
            with self.subTest(ref=ref):
                self.assertTrue(any(c['tool'] == 'docker' and c['args'][0] == 'pull'
                                    and ref in c['args'] and c['docker_host'] == 'tcp://minikube-node:2376'
                                    for c in calls))
                self.assertTrue(any(c['tool'] == 'docker' and c['args'][:2] == ['image', 'inspect']
                                    and ref in c['args'] and c['docker_host'] == 'tcp://minikube-node:2376'
                                    for c in calls))

    def operator_values(self, generated_adapters=True, override=""):
        document = yaml.safe_load((ROOT / "deployments/helm/ioc-enforcement-proxy/tests/operator-values.yaml").read_text())
        document["fullnameOverride"] = "custom-runtime"
        document["operator"]["image"] = (yaml.safe_load("operator:\n" + override)["operator"]["image"]
                                            if override else {})
        if generated_adapters:
            document["operator"]["runtime"]["SHADI_VERIFIER_IMAGE"] = "ioc-generated-shadi:dev"
        self.values.write_text(yaml.safe_dump(document))

    def test_make_image_refs_follow_generated_adapters_and_image_modes(self):
        for generated_adapters in (False, True):
            for mode in ("local", "pull"):
                with self.subTest(generated_adapters=generated_adapters, mode=mode):
                    self.log.unlink(missing_ok=True)
                    self.operator_values(generated_adapters)
                    result, calls = self.launch("image-refs", make=True, make_args=[f"images={mode}"],
                                                CF_REGISTRY="registry.example/team")
                    self.assertEqual(result.returncode, 0, result.stderr)
                    refs = [line for line in result.stdout.splitlines() if line.startswith(("ioc-", "registry.example/"))]
                    operator = "ioc-operator:dev" if mode == "local" else "registry.example/team/ioc-operator:latest"
                    self.assertIn(operator, refs)
                    self.assertEqual(len(refs), 2 if generated_adapters else 1)
                    self.assertFalse(any(c["tool"] in {"docker", "kubectl"} for c in calls))
                    self.log.unlink(missing_ok=True)

    def test_operator_only_build_uses_canonical_dockerfile_and_selected_tag(self):
        self.operator_values(False, "  image: {repository: local/operator, tag: chosen}\n")
        result, calls = self.launch("build")
        self.assertEqual(result.returncode, 0, result.stderr)
        builds = [c["args"] for c in calls if c["tool"] == "docker"]
        self.assertEqual(len(builds), 1)
        self.assertIn(str(ROOT / "deployments/docker/Dockerfile.ioc-operator"), builds[0])
        self.assertEqual(builds[0][builds[0].index("-t") + 1], "local/operator:chosen")

    def test_disabled_operator_override_never_builds_or_loads_operator(self):
        pinned = "registry.example/operator@sha256:" + "b" * 64
        self.values.write_text("operator:\n  enabled: false\n")
        result, calls = self.launch("build", OPERATOR_IMAGE=pinned)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("no enforcement images", result.stderr)
        self.assertFalse(any("Dockerfile.ioc-operator" in " ".join(c["args"]) for c in calls))
        self.log.unlink()
        result, calls = self.launch("load", KUBERNETES_IMAGES="pull", OPERATOR_IMAGE=pinned)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("no enforcement images", result.stderr)
        self.assertFalse(any("registry.example/operator" in " ".join(c["args"]) for c in calls))

    def test_make_operator_digest_and_values_override_survive_both_image_modes(self):
        pinned = "registry.example/operator@sha256:" + "b" * 64
        normalized = "registry.example/operator:latest@sha256:" + "b" * 64
        for generated_adapters in (False, True):
            for mode in ("local", "pull"):
                for override, expected in (("", normalized), ("  image: {repository: local/custom-operator, tag: selected}\n", "local/custom-operator:selected")):
                    with self.subTest(generated_adapters=generated_adapters, mode=mode, override=bool(override)):
                        self.log.unlink(missing_ok=True)
                        self.operator_values(generated_adapters, override)
                        result, calls = self.launch("image-refs", make=True, make_args=[f"images={mode}"], OPERATOR_IMAGE=pinned)
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertIn(expected, result.stdout.splitlines())
                        self.assertFalse(any(c["tool"] in {"docker", "kubectl"} for c in calls))

    def test_controller_pull_load_restart_uses_name_override(self):
        for generated_adapters in (False, True):
            with self.subTest(generated_adapters=generated_adapters):
                self.log.unlink(missing_ok=True)
                self.operator_values(generated_adapters, "  image: {repository: registry.example/operator, tag: chosen}\n")
                result, calls = self.launch("run", KUBERNETES_IMAGES="pull", KUBERNETES_RELEASE="selected")
                self.assertEqual(result.returncode, 0, result.stderr)
                pulled = [c["args"][-1] for c in calls if c["tool"] == "docker" and c["args"][0] == "pull"]
                self.assertIn("registry.example/operator:chosen", pulled)
                loaded = next(c["args"] for c in calls if c["tool"] == "minikube" and c["args"][:2] == ["image", "load"])
                self.assertIn("registry.example/operator:chosen", loaded)
                restart = next(c["args"] for c in calls if c["tool"] == "kubectl" and "restart" in c["args"])
                self.assertIn("deployment/custom-runtime-operator", restart)
                if not generated_adapters:
                    self.assertEqual(pulled, ["registry.example/operator:chosen"])
                    self.assertEqual({a for a in restart if a.startswith("deployment/")}, {"deployment/custom-runtime-operator"})
                    self.assertFalse(any("secret" in c["args"] for c in calls if c["tool"] == "kubectl"))
                    self.assertFalse(any("port-forward" in c["args"] for c in calls if c["tool"] == "kubectl"))
                    self.assertFalse(Path(self.env["KUBERNETES_DEV_CERT_DIR"]).exists())
                self.log.unlink(missing_ok=True)

    def test_operator_digest_override_is_pulled_without_retagging_and_never_built(self):
        pinned = "registry.example/operator@sha256:" + "b" * 64
        self.operator_values(False)
        result, calls = self.launch("load", KUBERNETES_IMAGES="pull", OPERATOR_IMAGE=pinned)
        self.assertEqual(result.returncode, 0, result.stderr)
        normalized = "registry.example/operator:latest@sha256:" + "b" * 64
        self.assertEqual([c["args"][-1] for c in calls if c["tool"] == "docker" and c["args"][0] == "pull"], [normalized, normalized])
        self.assertFalse(any(c["tool"] == "minikube" and c["args"][:2] == ["image", "load"] for c in calls))
        self.log.unlink()
        result, calls = self.launch("build", OPERATOR_IMAGE=pinned)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("digest", result.stderr)
        self.assertFalse(any(c["tool"] == "docker" and c["args"][0] == "build" for c in calls))

    def test_pull_downloads_final_images_without_build_token_for_both_adapters(self):
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter):
                self.log.unlink(missing_ok=True)
                self.settings.write_text("CF_REGISTRY=registry.example/team\nENFORCEMENT_OPERATOR_TAG=pinned\n")
                self.values.write_text("operator:\n  image:\n    repository: registry.example/custom-operator\n    tag: selected\n")
                result, calls = self.launch("load", adapter, KUBERNETES_IMAGES="pull")
                self.assertEqual(result.returncode, 0, result.stderr)
                pulled = [c["args"][-1] for c in calls if c["tool"] == "docker" and c["args"][0] == "pull"]
                self.assertIn("registry.example/custom-operator:selected", pulled)
                self.assertFalse(any(c["tool"] == "docker" and c["args"][0] == "build" for c in calls))
                loaded = next(c["args"] for c in calls if c["tool"] == "minikube" and c["args"][:2] == ["image", "load"])
                self.assertTrue(set(pulled).issubset(loaded))

    def test_pull_failure_never_loads_or_changes_cluster(self):
        result, calls = self.launch("run", KUBERNETES_IMAGES="pull", PULL_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(any(c["tool"] == "docker" and c["args"][0] == "pull" for c in calls))
        self.assertFalse(any(c["tool"] == "kubectl" or (c["tool"] == "minikube" and c["args"][:2] == ["image", "load"])
                             or (c["tool"] == "helm" and c["args"][0] == "upgrade") for c in calls))

    def test_make_forwards_public_images_selector(self):
        result, calls = self.launch("load", "shadi", make=True, make_args=["images=pull"])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(c["tool"] == "docker" and c["args"][0] == "pull" for c in calls))

    def test_build_false_reuses_local_images_and_loads_before_deploy(self):
        self.values.write_text("fullnameOverride: custom-enforcement\n")
        result, calls = self.launch("run", "shadi", make=True, make_args=["build=false"])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any(c["tool"] == "docker" and c["args"][0] in {"build", "pull"} for c in calls))
        loaded = next(i for i,c in enumerate(calls) if c["tool"] == "minikube" and c["args"][:2] == ["image", "load"])
        deployed = next(i for i,c in enumerate(calls) if c["tool"] == "helm" and c["args"][0] == "upgrade")
        restarted = next(i for i,c in enumerate(calls) if c["tool"] == "kubectl" and "restart" in c["args"])
        self.assertLess(loaded, deployed)
        self.assertLess(deployed, restarted)
        restarted_args = calls[restarted]["args"]
        self.assertEqual({a for a in restarted_args if a.startswith("deployment/")}, {
            "deployment/custom-enforcement-operator"})
        self.assertNotIn("postgres", " ".join(restarted_args))
        self.assertFalse(any("database" in " ".join(c["args"]) or "secret" in c["args"] for c in calls if c["tool"] == "kubectl"))

    def test_proxy_frontend_is_not_built_or_loaded(self):
        result, calls = self.launch("build", "shadi")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any("Dockerfile.enforcement-proxy-frontend" in " ".join(c["args"]) for c in calls))
        self.log.unlink()
        result, calls = self.launch("load", "shadi", KUBERNETES_IMAGES="pull")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any("proxy-ui:" in " ".join(c["args"]) for c in calls))

    def test_invalid_mode_fails_before_external_commands(self):
        result, calls = self.launch("run", KUBERNETES_IMAGES="typo")
        self.assertEqual(result.returncode, 2)
        self.assertIn("images must be local or pull", result.stderr)
        self.assertEqual(calls, [])

    def test_digest_pinned_override_is_loaded_without_retagging_and_cannot_be_built(self):
        ref_tag = "release@sha256:" + "a" * 64
        self.values.write_text(f"operator:\n  image:\n    repository: registry.example/operator\n    tag: {ref_tag}\n")
        result, calls = self.launch("load", "shadi", KUBERNETES_IMAGES="pull")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(c["tool"] == "docker" and c["args"][-1] == f"registry.example/operator:{ref_tag}" for c in calls))
        node_pulls = [c for c in calls if c["tool"] == "docker" and c["args"][0] == "pull"
                      and c["docker_host"] == "tcp://minikube-node:2376"]
        self.assertEqual([c["args"][-1] for c in node_pulls], [f"registry.example/operator:{ref_tag}"])
        self.assertFalse(any("@sha256:" in arg for c in calls if c["tool"] == "minikube"
                             and c["args"][:2] == ["image", "load"] for arg in c["args"]))
        self.log.unlink()
        result, calls = self.launch("build", "shadi")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("digest", result.stderr)
        self.assertFalse(any(c["tool"] == "docker" and c["args"][0] == "build" for c in calls))

    def test_digest_node_inspection_failure_prevents_deploy(self):
        self.values.write_text("operator:\n  image:\n    repository: registry.example/operator\n    tag: release@sha256:" + "a" * 64 + "\n")
        result, calls = self.launch("run", "shadi", KUBERNETES_IMAGES="pull", NODE_INSPECT_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(c["tool"] == "helm" and c["args"][0] == "upgrade" for c in calls))

    def test_local_digest_reuse_does_not_pull_and_ignores_inherited_docker_context(self):
        self.values.write_text("operator:\n  image:\n    repository: registry.example/operator\n    tag: release@sha256:" + "a" * 64 + "\n")
        result, calls = self.launch("load", "shadi", DOCKER_CONTEXT="host-context")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any(c["tool"] == "docker" and c["args"][0] == "pull" for c in calls))
        inspections = [c for c in calls if c["tool"] == "docker" and c["args"][:2] == ["image", "inspect"]]
        self.assertTrue(inspections)
        self.assertTrue(all(c["docker_context"] is None for c in inspections))

    def test_silent_tag_import_failure_prevents_deploy(self):
        result, calls = self.launch("run", "shadi", KUBERNETES_BUILD="false", MISSING_NODE_IMAGE="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("not available", result.stderr)
        self.assertFalse(any(c["tool"] == "helm" and c["args"][0] == "upgrade" for c in calls))

    def test_missing_local_digest_never_pulls_or_deploys(self):
        self.values.write_text("operator:\n  image:\n    repository: registry.example/operator\n    tag: release@sha256:" + "a" * 64 + "\n")
        result, calls = self.launch("run", "shadi", KUBERNETES_BUILD="false", NODE_INSPECT_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("images=pull", result.stderr)
        self.assertFalse(any(c["tool"] == "docker" and c["args"][0] == "pull" for c in calls))
        self.assertFalse(any(c["tool"] == "helm" and c["args"][0] == "upgrade" for c in calls))

    def test_failed_digest_pull_into_node_prevents_deploy(self):
        self.values.write_text("operator:\n  image:\n    repository: registry.example/operator\n    tag: release@sha256:" + "a" * 64 + "\n")
        result, calls = self.launch("run", "shadi", KUBERNETES_IMAGES="pull", NODE_PULL_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(any(c["tool"] == "docker" and c["args"][0] == "pull"
                            and c["docker_host"] == "tcp://minikube-node:2376" for c in calls))
        self.assertFalse(any(c["tool"] == "helm" and c["args"][0] == "upgrade" for c in calls))


class MinikubeImageNamesTest(unittest.TestCase):
    def test_docker_hub_aliases_match_runtime_names(self):
        for name in ("core:dev", "docker.io/core:dev", "docker.io/library/core:dev",
                     "index.docker.io/core:dev", "index.docker.io/library/core:dev"):
            with self.subTest(name=name):
                self.assertEqual(canonical(name), "library/core:dev")
        self.assertEqual(canonical("team/core:dev"), canonical("docker.io/team/core:dev"))

    def test_private_registries_and_ports_remain_distinct(self):
        for name in ("ghcr.io/team/core:dev", "localhost:5000/core:dev", "registry:5000/team/core:dev"):
            with self.subTest(name=name):
                self.assertEqual(canonical(name), name)


class PrepareHelmReleaseTest(unittest.TestCase):
    def test_guard_digest_is_recorded_and_pinned_without_enabling_boundary(self):
        import json
        import yaml
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / 'chart'
            repository = 'ghcr.io/ioc-project/ioc-mcp-ingress-guard'
            digest = 'sha256:' + 'c'*64
            result = self.run_prepare(destination, extra=('--mcp-guard-image', repository, '--mcp-guard-digest', digest))
            self.assertEqual(result.returncode, 0, result.stderr)
            values = yaml.safe_load((destination / 'values.yaml').read_text())
            self.assertEqual(values['images']['mcpGuard']['tag'], '2026-09-22-abcdef0@' + digest)
            self.assertNotIn("mcpIngressGuard", values)
            evidence = json.loads((destination / 'release.json').read_text())
            self.assertEqual(evidence['images']['mcp-guard'], repository + ':2026-09-22-abcdef0@' + digest)

    def run_prepare(self, destination: Path, tag: str = "2026-09-22-abcdef0", extra=()):
        root = Path(__file__).parents[2]
        return subprocess.run(
            [
                sys.executable,
                str(root / "scripts/deploy/prepare_helm_release.py"),
                "--source",
                str(root / "deployments/helm/ioc-enforcement-proxy"),
                "--destination",
                str(destination),
                "--operator-image",
                "ghcr.io/ioc-project/ioc-operator",
                "--sidecar-image",
                "ghcr.io/ioc-project/ioc-sidecar",
                "--wasm-image",
                "ghcr.io/ioc-project/ioc-wasm",
                "--tag",
                tag,
                "--chart-version",
                "0.1.0-20260922.abcdef0",
                *extra,
            ],
            text=True,
            capture_output=True,
        )

    def test_stages_immutable_ghcr_images_without_mutating_source(self):
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / "chart"
            result = self.run_prepare(destination)

            self.assertEqual(result.returncode, 0, result.stderr)
            values = (destination / "values.yaml").read_text(encoding="utf-8")
            chart = (destination / "Chart.yaml").read_text(encoding="utf-8")
            self.assertIn("repository: ghcr.io/ioc-project/ioc-operator", values)
            self.assertIn("repository: ghcr.io/ioc-project/ioc-sidecar", values)
            self.assertIn("repository: ghcr.io/ioc-project/ioc-wasm", values)
            self.assertEqual(values.count("tag: 2026-09-22-abcdef0"), 3)
            self.assertIn("version: 0.1.0-20260922.abcdef0", chart)
            self.assertIn('appVersion: "2026-09-22-abcdef0"', chart)

            source_values = (Path(__file__).parents[2] / "deployments/helm/ioc-enforcement-proxy/values.yaml").read_text(
                encoding="utf-8"
            )
            self.assertEqual(yaml.safe_load(source_values)["operator"]["image"]["tag"], "latest")

    def test_rejects_mutable_latest_tag(self):
        with tempfile.TemporaryDirectory() as directory:
            result = self.run_prepare(Path(directory) / "chart", tag="latest")

            self.assertNotEqual(result.returncode, 0)
            self.assertIn("immutable", result.stderr)

    def test_release_pins_all_published_images_and_records_digest_evidence(self):
        import json
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / "chart"
            digest = "sha256:" + "a" * 64
            result = self.run_prepare(destination, extra=(
                "--sidecar-digest", digest,
                "--wasm-digest", digest,
                "--shadi-image", "ghcr.io/ioc-project/ioc-shadi-verifier",
                "--shadi-digest", digest,
                "--operator-image", "ghcr.io/ioc-project/ioc-operator",
                "--operator-digest", digest,
                "--mcp-guard-image", "ghcr.io/ioc-project/ioc-mcp-ingress-guard",
                "--mcp-guard-digest", digest,
                "--node-guard-image", "ghcr.io/ioc-project/ioc-node-guard",
                "--node-guard-digest", digest,
                "--envoy-runtime-image", "ghcr.io/ioc-project/ioc-envoy-runtime",
                "--envoy-runtime-digest", digest,
                "--shadi-host-image", "ghcr.io/ioc-project/ioc-shadi-host",
                "--shadi-host-digest", digest,
                "--slim-mcp-host-image", "ghcr.io/ioc-project/ioc-slim-mcp-host",
                "--slim-mcp-host-digest", digest,
                "--openshell-middleware-image", "ghcr.io/ioc-project/ioc-openshell-middleware",
                "--openshell-middleware-digest", digest,
                "--operator-docker-image", "ghcr.io/ioc-project/ioc-operator-docker",
                "--operator-docker-digest", digest,
                "--revision", "b" * 40,
            ))
            self.assertEqual(result.returncode, 0, result.stderr)
            values = (destination / "values.yaml").read_text()
            self.assertEqual(values.count("@" + digest), 13)
            evidence = json.loads((destination / "release.json").read_text())
            self.assertEqual(evidence["revision"], "b" * 40)
            self.assertEqual(len(evidence["images"]), 11)
            runtime_images = yaml.safe_load(values)['operator']['runtime']
            for key, image in (('OPENSHELL_CLIENT_IMAGE', 'operator'),
                               ('OPENSHELL_MIDDLEWARE_IMAGE', 'openshell-middleware'),
                               ('SHADI_VERIFIER_IMAGE', 'shadi'),
                               ('SHADI_HOST_IMAGE', 'shadi-host'),
                               ('SHADI_MCP_HOST_IMAGE', 'slim-mcp-host'),
                               ('IOC_NODE_GUARD_IMAGE', 'node-guard')):
                self.assertEqual(runtime_images[key], evidence['images'][image])
            runtime = yaml.safe_load(values)["images"]["envoyRuntime"]
            self.assertEqual(runtime["repository"] + ":" + runtime["tag"], evidence["images"]["envoy-runtime"])
            self.assertEqual(evidence["images"]["envoy-runtime"], "ghcr.io/ioc-project/ioc-envoy-runtime:2026-09-22-abcdef0@" + digest)
            self.assertEqual(evidence["images"]["operator"], "ghcr.io/ioc-project/ioc-operator:2026-09-22-abcdef0@" + digest)
            source = Path(__file__).parents[2] / "deployments/helm/ioc-enforcement-proxy"
            render = subprocess.run([
                "helm", "template", "release", str(destination),
                "--set", "operator.installationID=release-test",
                "--set", "operator.workloadNamespaces={application}",
                "--set", "operator.release.bundleConfigMap=qualified-release",
                "--set", "operator.istio.telemetryProvider=otel",
                "--set-string", "operator.runtime.BOUNDARY_ACTIVITY_ENABLED=false",
                "--set", "operator.runtime.CF_ENFORCEMENT_ADDRESS=cf.example.org:443",
            ], text=True, capture_output=True)
            self.assertEqual(render.returncode, 0, render.stderr)
            for name in ("operator",):
                self.assertIn(evidence["images"][name], render.stdout)
            # Adapter artifacts are immutable release inputs; the controller
            # creates their per-MAS resources, rather than static Helm proxies.
            self.assertNotIn("name: proxy\n", render.stdout)
            self.assertNotIn("name: shadi-verifier\n", render.stdout)

    def test_invalid_digest_leaves_no_partial_chart(self):
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / "chart"
            result = self.run_prepare(destination, extra=("--operator-digest", "sha256:invalid"))
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(destination.exists())

    def test_new_runtime_images_require_digests_before_staging(self):
        for name in ('shadi-host', 'slim-mcp-host', 'openshell-middleware', 'operator-docker'):
            with self.subTest(image=name), tempfile.TemporaryDirectory() as directory:
                destination = Path(directory) / 'chart'
                result = self.run_prepare(destination, extra=(f'--{name}-image', 'registry.example/' + name))
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('immutable digest', result.stderr)
                self.assertFalse(destination.exists())


if __name__ == "__main__":
    unittest.main()
