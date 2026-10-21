"""Image selection shared by the local launchers; no image builds or cluster changes."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
HELPER = ROOT / "scripts/lib/enforcement-images.sh"


class ImageSelectionTest(unittest.TestCase):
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
printf '%s\\n' "$MEDIATION_CORE_IMAGE" "$FRONTEND_IMAGE" "$SIDECAR_IMAGE" "$TRACEPARENT_WASM_IMAGE" "$SHADI_VERIFIER_IMAGE" "$SHADI_HOST_IMAGE" "${SLIM_MCP_HOST_IMAGE:-}"
''', "images", str(HELPER), str(base), str(local), mode], env=env, text=True, capture_output=True)

    def test_local_dev_defaults_ignore_inherited_published_tags(self):
        result = self.resolve(inherited="ENFORCEMENT_PROXY_MEDIATION_TAG=latest\nCF_REGISTRY=registry.example/team\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines(), [
            "ioc-scaling-enforcement-mediation:dev", "ioc-enforcement-proxy-ui:dev",
            "ioc-enforcement-sidecar:dev", "ioc-enforcement-traceparent:dev",
            "ioc-enforcement-shadi-verifier:dev", "ioc-enforcement-shadi-host:dev",
            "ioc-enforcement-slim-mcp-host:dev"])

    def test_native_mcp_uses_registry_tag_and_complete_digest_override(self):
        result = self.resolve("pull", settings="CF_REGISTRY=registry.example/team\nENFORCEMENT_SLIM_MCP_HOST_TAG=release\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[-1], "registry.example/team/ioc-scaling-enforcement-proxy-slim-mcp-host:release")
        pinned = "registry.example/mcp@sha256:" + "a" * 64
        result = self.resolve("pull", SLIM_MCP_HOST_IMAGE=pinned)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[-1], pinned)

    def test_published_registry_and_tags_follow_shell_then_local_then_inherited(self):
        result = self.resolve("pull", inherited="CF_REGISTRY=registry.example/team\nENFORCEMENT_PROXY_UI_TAG=base\n",
                              settings="ENFORCEMENT_PROXY_UI_TAG=local\nENFORCEMENT_SIDECAR_TAG=local-sidecar\n",
                              ENFORCEMENT_PROXY_UI_TAG="shell")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[:3], [
            "registry.example/team/ioc-scaling-enforcement-mediation:latest",
            "registry.example/team/ioc-scaling-enforcement-proxy-ui:shell",
            "registry.example/team/ioc-scaling-enforcement-proxy-sidecar:local-sidecar"])

    def test_full_image_override_and_digest_are_preserved(self):
        pinned = "registry.example/core@sha256:" + "a" * 64
        for mode in ("local", "pull"):
            result = self.resolve(mode, MEDIATION_CORE_IMAGE=pinned, ENFORCEMENT_PROXY_MEDIATION_TAG="ignored")
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.splitlines()[0], pinned)

    def test_literal_env_handles_quotes_comments_duplicates_and_empty_override(self):
        marker = self.path / "must-not-exist"
        result = self.resolve("pull", inherited="ENFORCEMENT_PROXY_UI_TAG=base\n", settings=(
            'export CF_REGISTRY = "registry.example/team" # location\r\n'
            'ENFORCEMENT_SIDECAR_TAG=old\nENFORCEMENT_SIDECAR_TAG="new" # last wins\n'
            'ENFORCEMENT_PROXY_UI_TAG=\n' + f'UNRELATED=$(touch {marker})\n'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines()[1:3], [
            "registry.example/team/ioc-scaling-enforcement-proxy-ui:latest",
            "registry.example/team/ioc-scaling-enforcement-proxy-sidecar:new"])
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
                    "KUBERNETES_FORWARD": "false", "KUBERNETES_DEV_CERT_DIR": str(self.path / "certs")}

    def launch(self, action, adapter="envoy", make=False, **extra):
        command = (["make", "--no-print-directory", f"minikube-{action}", f"adapter={adapter}", *extra.pop("make_args", [])]
                   if make else ["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), action])
        result = subprocess.run(command, cwd=ROOT, env=self.env | {"KUBERNETES_ADAPTER": adapter} | extra,
                                text=True, capture_output=True)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return result, calls

    def test_final_values_override_controls_both_build_and_load(self):
        self.values.write_text("images:\n  mediationCore:\n    repository: local/custom-core\n    tag: selected\n"
                               "  sidecar:\n    repository: local/custom-sidecar\n    tag: selected\n")
        result, calls = self.launch("build", GITHUB_TOKEN="fixture")
        self.assertEqual(result.returncode, 0, result.stderr)
        refs = [c["args"][c["args"].index("-t") + 1] for c in calls if c["tool"] == "docker"]
        self.assertIn("local/custom-core:selected", refs)
        self.assertIn("local/custom-sidecar:selected", refs)
        self.log.unlink()
        result, calls = self.launch("load")
        self.assertEqual(result.returncode, 0, result.stderr)
        loaded = next(c["args"] for c in calls if c["tool"] == "minikube" and c["args"][:2] == ["image", "load"])
        self.assertTrue(set(refs).issubset(loaded))

    def test_development_certificates_pass_strict_server_and_client_verification(self):
        result, _ = self.launch("secrets", "shadi")
        self.assertEqual(result.returncode, 0, result.stderr)
        certs = Path(self.env["KUBERNETES_DEV_CERT_DIR"])
        for name, purpose in (("shadi-server", "sslserver"), ("sender", "sslclient")):
            with self.subTest(name=name):
                verified = subprocess.run(["openssl", "verify", "-x509_strict", "-purpose", purpose,
                                           "-CAfile", str(certs / "ca.crt"), str(certs / f"{name}.crt")],
                                          text=True, capture_output=True)
                self.assertEqual(verified.returncode, 0, verified.stdout + verified.stderr)
        original = {name: (certs / name).read_bytes() for name in ("ca.crt", "ca.key", "shadi-server.crt", "sender.key")}
        result, _ = self.launch("secrets", "shadi")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(original, {name: (certs / name).read_bytes() for name in original})

    def test_pull_downloads_final_images_without_build_token_for_both_adapters(self):
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter):
                self.log.unlink(missing_ok=True)
                self.settings.write_text("CF_REGISTRY=registry.example/team\nENFORCEMENT_PROXY_MEDIATION_TAG=pinned\n")
                self.values.write_text("images:\n  frontend:\n    repository: registry.example/custom-ui\n    tag: selected\n")
                result, calls = self.launch("load", adapter, KUBERNETES_IMAGES="pull")
                self.assertEqual(result.returncode, 0, result.stderr)
                pulled = [c["args"][-1] for c in calls if c["tool"] == "docker" and c["args"][0] == "pull"]
                self.assertIn("registry.example/team/ioc-scaling-enforcement-mediation:pinned", pulled)
                self.assertIn("registry.example/custom-ui:selected", pulled)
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
            "deployment/custom-enforcement-mediation-core", "deployment/custom-enforcement-frontend",
            "deployment/custom-enforcement-shadi"})
        self.assertNotIn("postgres", " ".join(restarted_args))
        self.assertTrue(any("custom-enforcement-database" in c["args"] for c in calls if c["tool"] == "kubectl"))

    def test_disabled_frontend_is_not_built_or_loaded(self):
        self.values.write_text("frontend:\n  enabled: false\n")
        result, calls = self.launch("build", "shadi", GITHUB_TOKEN="fixture")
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
        self.values.write_text(f"images:\n  mediationCore:\n    repository: registry.example/core\n    tag: {ref_tag}\n")
        result, calls = self.launch("load", "shadi", KUBERNETES_IMAGES="pull")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(c["tool"] == "docker" and c["args"][-1] == f"registry.example/core:{ref_tag}" for c in calls))
        node_pulls = [c for c in calls if c["tool"] == "docker" and c["args"][0] == "pull"
                      and c["docker_host"] == "tcp://minikube-node:2376"]
        self.assertEqual([c["args"][-1] for c in node_pulls], [f"registry.example/core:{ref_tag}"])
        self.assertFalse(any("@sha256:" in arg for c in calls if c["tool"] == "minikube"
                             and c["args"][:2] == ["image", "load"] for arg in c["args"]))
        self.log.unlink()
        result, calls = self.launch("build", "shadi", GITHUB_TOKEN="fixture")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("digest", result.stderr)
        self.assertFalse(any(c["tool"] == "docker" and c["args"][0] == "build" for c in calls))

    def test_digest_node_inspection_failure_prevents_deploy(self):
        self.values.write_text("images:\n  mediationCore:\n    repository: registry.example/core\n    tag: release@sha256:" + "a" * 64 + "\n")
        result, calls = self.launch("run", "shadi", KUBERNETES_IMAGES="pull", NODE_INSPECT_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(c["tool"] == "helm" and c["args"][0] == "upgrade" for c in calls))

    def test_local_digest_reuse_does_not_pull_and_ignores_inherited_docker_context(self):
        self.values.write_text("images:\n  mediationCore:\n    repository: registry.example/core\n    tag: release@sha256:" + "a" * 64 + "\n")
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
        self.values.write_text("images:\n  mediationCore:\n    repository: registry.example/core\n    tag: release@sha256:" + "a" * 64 + "\n")
        result, calls = self.launch("run", "shadi", KUBERNETES_BUILD="false", NODE_INSPECT_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("images=pull", result.stderr)
        self.assertFalse(any(c["tool"] == "docker" and c["args"][0] == "pull" for c in calls))
        self.assertFalse(any(c["tool"] == "helm" and c["args"][0] == "upgrade" for c in calls))

    def test_failed_digest_pull_into_node_prevents_deploy(self):
        self.values.write_text("images:\n  mediationCore:\n    repository: registry.example/core\n    tag: release@sha256:" + "a" * 64 + "\n")
        result, calls = self.launch("run", "shadi", KUBERNETES_IMAGES="pull", NODE_PULL_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(any(c["tool"] == "docker" and c["args"][0] == "pull"
                            and c["docker_host"] == "tcp://minikube-node:2376" for c in calls))
        self.assertFalse(any(c["tool"] == "helm" and c["args"][0] == "upgrade" for c in calls))
