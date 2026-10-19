"""Offline Helm checks for deployment boundaries and secure defaults."""
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[1]
CHART = ROOT / "deployments/helm/ioc-enforcement-proxy"


class KubernetesChartTests(unittest.TestCase):
    def test_none_and_cfn_can_render_without_postgres(self):
        import yaml
        for mode in ("AUDIT_PERSISTENCE_MODE_NONE", "AUDIT_PERSISTENCE_MODE_CFN"):
            rendered = self.render(*self.shadi_args(), "--set", "postgres.enabled=false",
                                   "--set", f"mediationCore.auditPersistenceMode={mode}")
            documents = [item for item in yaml.safe_load_all(rendered) if item]
            self.assertFalse(any(item["metadata"]["name"].endswith("-postgres") for item in documents))
            core = next(item for item in documents if item.get("kind") == "Deployment"
                        and item["metadata"]["name"].endswith("-mediation-core"))
            pod = core["spec"]["template"]["spec"]
            self.assertFalse(pod.get("initContainers"))
            container = pod["containers"][0]
            self.assertFalse(any(item["name"].startswith("DB_") for item in container["env"]))
            self.assertEqual(container["readinessProbe"]["httpGet"]["path"], "/v1/settings")

    def test_mediation_core_settings_environment(self):
        import yaml
        def environment(*args):
            rendered = self.render(*self.shadi_args(), *args)
            core = next(item for item in yaml.safe_load_all(rendered)
                        if item and item.get("kind") == "Deployment"
                        and item["metadata"]["name"].endswith("-mediation-core"))
            return {item["name"]: item for item in core["spec"]["template"]["spec"]["containers"][0]["env"]}

        defaults = environment()
        self.assertEqual(defaults["AUDIT_PERSISTENCE_MODE"]["value"], "AUDIT_PERSISTENCE_MODE_INTERNAL")
        changed = environment("--set", "mediationCore.auditPersistenceMode=AUDIT_PERSISTENCE_MODE_NONE")
        self.assertEqual(changed["AUDIT_PERSISTENCE_MODE"]["value"], "AUDIT_PERSISTENCE_MODE_NONE")

    def test_published_defaults_and_local_images_render_separately(self):
        import yaml
        local_values = ROOT / "deployments/local/minikube/values.yaml"
        local_images = yaml.safe_load(local_values.read_text())["images"]
        repositories = {
            "mediationCore": "ioc-scaling-enforcement-mediation",
            "sidecar": "ioc-scaling-enforcement-proxy-sidecar",
            "wasm": "ioc-scaling-enforcement-proxy-wasm",
            "frontend": "ioc-scaling-enforcement-proxy-ui",
            "shadi": "ioc-scaling-enforcement-proxy-shadi-verifier",
        }
        for adapter in ("envoy", "shadi"):
            args = self.shadi_args() if adapter == "shadi" else (
                "--set", "proxy.cfAddress=cf.example.org:443",
                "--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml")
            args += ("--set", "frontend.enabled=true", "--set", "frontend.apiBaseUrl=https://bff.example.org")
            published = self.render(*args)
            local = self.render("-f", str(local_values), *args)
            names = ("mediationCore", "frontend", "shadi") if adapter == "shadi" else (
                "mediationCore", "frontend", "sidecar", "wasm")
            for name in names:
                ghcr_image = f"ghcr.io/cisco-eti/{repositories[name]}:latest"
                local_image = f"{local_images[name]['repository']}:{local_images[name]['tag']}"
                self.assertIn(f'image: "{ghcr_image}"', published)
                self.assertNotIn(f'image: "{local_image}"', published)
                self.assertIn(f'image: "{local_image}"', local)
                self.assertNotIn(f'image: "{ghcr_image}"', local)
            for rendered, policy in ((published, "Always"), (local, "IfNotPresent")):
                for document in yaml.safe_load_all(rendered):
                    if not document or document.get("kind") != "Deployment":
                        continue
                    spec = document["spec"]["template"]["spec"]
                    for container in spec.get("containers", []) + spec.get("initContainers", []):
                        if container["image"].startswith(("ghcr.io/cisco-eti/", "ioc-")):
                            self.assertEqual(container["imagePullPolicy"], policy)

    def shadi_args(self):
        return ("--set", "adapter=shadi", "--set", "proxy.cfAddress=cf.example.org:443",
                "--set", "shadi.tlsSecret=host-server",
                "--set-file", f"shadi.config={CHART}/examples/shadi-hosts.json")

    def test_shadi_renders_private_verifier_without_envoy(self):
        rendered = self.render(*self.shadi_args())
        for value in ("name: test-ioc-enforcement-proxy-shadi", "SHADI_VERIFIER_CONFIG",
                      "SHADI_VERIFIER_TLS_CA_FILE", "AUDIT_JOURNAL_TLS_CA_FILE",
                      "secretName: host-server", "secretName: test-ioc-enforcement-proxy-journal-client",
                      "checksum/config", "port: 8443", "runAsNonRoot: true"):
            self.assertIn(value, rendered)
        for value in ("name: envoy", "install-wasm", "install-sidecar", "sidecar-spec.yaml",
                      "kind: Secret", "ALLOW_INSECURE_LOCAL", "name: oxp", "name: fixture"):
            self.assertNotIn(value, rendered)
        self.assertIn('CF_ENFORCEMENT_ALLOW_PLAINTEXT, value: "false"', rendered)

    def test_shadi_keeps_shared_resources_and_optional_ui(self):
        rendered = self.render(*self.shadi_args(), "--set", "frontend.enabled=true",
                               "--set", "frontend.apiBaseUrl=https://bff.example.org")
        for name in ("mediation-core", "postgres", "frontend"):
            self.assertIn(f"name: test-ioc-enforcement-proxy-{name}", rendered)
        self.assertIn("kind: PersistentVolumeClaim", rendered)
        self.assertIn("name: http-bff", rendered)

    def test_invalid_adapter_is_rejected(self):
        self.assertIn("adapter", self.render("--set", "adapter=other", success=False))

    def test_make_helm_template_selects_shadi(self):
        result = subprocess.run(["make", "--no-print-directory", "helm-template", "adapter=shadi"],
                                cwd=ROOT, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("name: shadi-verifier", result.stdout)
        self.assertNotIn("name: envoy", result.stdout)

    def test_shadi_rejects_incompatible_runtime_settings(self):
        for setting in ("proxy.failurePosture=fail_open", "proxy.cfTimeout=4s",
                        "proxy.cfTimeout=4000ms", "proxy.cfTimeout=0s", "proxy.cfTimeout=nonsense",
                        "application.name=app,application.image=example/app:1"):
            with self.subTest(setting=setting):
                self.render(*self.shadi_args(), "--set", setting, success=False)
        for timeout in ("3.999s", "500ms"):
            self.render(*self.shadi_args(), "--set", f"proxy.cfTimeout={timeout}")

    def test_shadi_requires_server_secret_registry_and_cf(self):
        self.render("--set", "adapter=shadi", "--set", "proxy.cfAddress=cf.example.org:443",
                    "--set", "shadi.tlsSecret=host-server", success=False)
        for setting in ("shadi.tlsSecret=", "proxy.cfAddress="):
            with self.subTest(setting=setting):
                self.render(*self.shadi_args(), "--set", setting, success=False)

    def test_shadi_rejects_malformed_or_empty_registry(self):
        import tempfile
        for config in ("not-json", "[]", '{"hosts": [], "routes": []}'):
            with self.subTest(config=config), tempfile.TemporaryDirectory() as directory:
                path = Path(directory) / "registry.json"
                path.write_text(config)
                self.render(*self.shadi_args(), "--set-file", f"shadi.config={path}", success=False)

    def render(self, *args, success=True):
        result = subprocess.run(["helm", "template", "test", str(CHART), *args], text=True, capture_output=True)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        return result.stdout if success else result.stderr

    def test_unconfigured_install_fails(self):
        self.assertIn("proxy.envoyConfig is required", self.render(success=False))

    def test_secure_example_has_no_test_fixture_or_plaintext_journal(self):
        rendered = self.render("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                               "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                               "--set", "proxy.tlsSecret=workload-tls",
                               "--set", "proxy.cfAddress=cf.example.org:443")
        self.assertNotIn("name: fixture", rendered)
        self.assertNotIn("ALLOW_INSECURE_LOCAL", rendered)
        self.assertIn('value: "false"', rendered)
        self.assertIn("require_client_certificate: true", rendered)
        self.assertIn("BFF_GRPC_AUDIT_WRITER_IDENTITIES", rendered)
        self.assertIn("kind: PersistentVolumeClaim", rendered)
        self.assertIn("name: wait-for-postgres", rendered)
        self.assertIn("pg_isready", rendered)
        self.assertNotIn("kind: Secret", rendered)
        for kind in ("CustomResourceDefinition", "ClusterRole", "WasmPlugin", "EnvoyFilter", "DaemonSet"):
            self.assertNotIn("kind: " + kind, rendered)

    def test_explicit_application_composition(self):
        base = ("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                "--set", "proxy.cfAddress=cf.example.org:443")
        rendered = self.render(*base,
                               "--set", "application.name=my-app", "--set", "application.image=example/app:1")
        self.assertIn("name: my-app", rendered)
        self.assertIn("image: example/app:1", rendered)
        self.assertIn("name: envoy", rendered)
        self.assertIn("name: install-wasm", rendered)
        self.assertIn("application requires", self.render(*base,
                      "--set", "application.name=envoy", "--set", "application.image=example/app:1", success=False))

    def test_frontend_proxies_bff_on_same_origin_when_enabled(self):
        rendered = self.render("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                               "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                               "--set", "proxy.cfAddress=cf.example.org:443",
                               "--set", "frontend.enabled=true",
                               "--set", "frontend.apiBaseUrl=https://bff.example.org")
        self.assertIn("name: test-ioc-enforcement-proxy-frontend", rendered)
        self.assertIn("name: PUBLIC_API_BASE_URL", rendered)
        self.assertIn('value: "https://bff.example.org"', rendered)
        self.assertIn("name: API_UPSTREAM_URL", rendered)
        self.assertIn('value: "http://test-ioc-enforcement-proxy-mediation-core:8082"', rendered)
        self.assertIn("name: http-bff", rendered)
        self.assertIn("port: 8082", rendered)

    def test_frontend_defaults_to_same_origin_with_optional_upstream(self):
        args = (*self.shadi_args(), "--set", "frontend.enabled=true")
        rendered = self.render(*args)
        self.assertIn('name: PUBLIC_API_BASE_URL, value: "/api"', rendered)
        self.assertIn('name: API_UPSTREAM_URL, value: "http://test-ioc-enforcement-proxy-mediation-core:8082"', rendered)
        overridden = self.render(*args, "--set", "frontend.apiUpstreamUrl=http://custom-core:8082")
        self.assertIn('name: API_UPSTREAM_URL, value: "http://custom-core:8082"', overridden)

    def test_real_cf_address_is_required(self):
        error = self.render("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                            "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                            success=False)
        self.assertIn("proxy.cfAddress is required", error)

    def test_minikube_deploy_target_uses_explicit_context_and_inputs(self):
        result = subprocess.run(
            ["make", "-n", "minikube-deploy", "KUBERNETES_VALUES=/tmp/deployment-values.yaml"],
            cwd=ROOT, text=True, capture_output=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("MINIKUBE_PROFILE=minikube", result.stdout)
        self.assertIn("KUBERNETES_NAMESPACE=ioc-enforcement", result.stdout)
        self.assertIn("scripts/deploy/minikube-enforcement-proxy.sh deploy", result.stdout)

    def test_minikube_script_rejects_deploy_without_values(self):
        result = subprocess.run(
            ["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "deploy"],
            cwd=ROOT, text=True, capture_output=True, env={},
        )
        self.assertEqual(result.returncode, 2)
        self.assertIn("set KUBERNETES_VALUES", result.stderr)

    def test_minikube_rejects_invalid_adapter_before_external_commands(self):
        result = subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "build"],
                                env={"KUBERNETES_ADAPTER": "invalid"}, text=True, capture_output=True)
        self.assertEqual(result.returncode, 2)
        self.assertIn("KUBERNETES_ADAPTER", result.stderr)

    def test_minikube_shadi_builds_selected_adapter_and_ui(self):
        import os
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            docker = path / "docker"
            docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$COMMAND_LOG"\n')
            docker.chmod(0o755)
            log = path / "commands"
            result = subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "build"],
                                    env={**os.environ, "PATH": directory + ":" + os.environ["PATH"],
                                         "KUBERNETES_ADAPTER": "shadi", "GITHUB_TOKEN": "fixture",
                                         "COMMAND_LOG": str(log)}, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            commands = log.read_text()
            self.assertIn("Dockerfile.ioc-shadi-verifier", commands)
            self.assertIn("Dockerfile.enforcement-proxy-frontend", commands)
            self.assertNotIn("Dockerfile.enforcement-proxy-runtime-sidecar", commands)
            self.assertNotIn("Dockerfile.traceparent-wasm", commands)

    def test_minikube_shadi_deploy_does_not_require_envoy_files(self):
        import os
        import shutil
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            values = path / "values.yaml"
            values.write_text('proxy:\n  cfAddress: cf.example.org:443\nshadi:\n  tlsSecret: hosts\n  config: |\n' +
                              '\n'.join('    ' + line for line in (CHART / "examples/shadi-hosts.json").read_text().splitlines()) + '\n')
            log = path / "helm.log"
            helm = path / "helm"
            real_helm = shutil.which("helm")
            helm.write_text(f'#!/bin/sh\nif [ "$1" = template ]; then exec "{real_helm}" "$@"; fi\nprintf "%s\\n" "$*" >> "$COMMAND_LOG"\n')
            helm.chmod(0o755)
            result = subprocess.run(["make", "--no-print-directory", "minikube-deploy", "adapter=shadi",
                                     f"KUBERNETES_VALUES={values}", "KUBERNETES_ENVOY_CONFIG=/absent/envoy.yaml",
                                     "KUBERNETES_SIDECAR_SPEC=/absent/spec.yaml"], cwd=ROOT,
                                    env={**os.environ, "PATH": directory + ":" + os.environ["PATH"],
                                         "COMMAND_LOG": str(log)}, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            command = log.read_text()
            self.assertIn("--set adapter=shadi", command)
            self.assertIn("--kube-context minikube", command)
            self.assertIn(f"-f {ROOT / 'deployments/local/minikube/values.yaml'} -f {values}", command)
            self.assertNotIn("envoyConfig", command)


if __name__ == "__main__":
    unittest.main()
