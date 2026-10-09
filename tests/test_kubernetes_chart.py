"""Offline Helm checks for deployment boundaries and secure defaults."""
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[1]
CHART = ROOT / "deployments/helm/ioc-enforcement-proxy"


class KubernetesChartTests(unittest.TestCase):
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

    def test_frontend_exposes_read_only_bff_when_enabled(self):
        rendered = self.render("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                               "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                               "--set", "proxy.cfAddress=cf.example.org:443",
                               "--set", "frontend.enabled=true",
                               "--set", "frontend.apiBaseUrl=https://bff.example.org")
        self.assertIn("name: test-ioc-enforcement-proxy-frontend", rendered)
        self.assertIn("name: PUBLIC_API_BASE_URL", rendered)
        self.assertIn('value: "https://bff.example.org"', rendered)
        self.assertIn("name: http-bff", rendered)
        self.assertIn("port: 8082", rendered)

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


if __name__ == "__main__":
    unittest.main()
