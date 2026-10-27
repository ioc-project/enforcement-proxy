"""Local rendering contracts for the opt-in operator chart (no cluster writes)."""
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).parents[1]
CHART = ROOT / "deployments/helm/ioc-enforcement-proxy"


@unittest.skipUnless(shutil.which("helm"), "Helm is required for manifest rendering")
class OperatorChartTest(unittest.TestCase):
    def render(self, *extra):
        return subprocess.run(["helm", "template", "test", str(CHART), "--namespace", "operator",
                               "-f", str(CHART / "tests/operator-values.yaml"), *extra],
                              capture_output=True, text=True)

    def test_optional_operator_keeps_casa_read_only_and_owns_no_runtime(self):
        result = self.render()
        self.assertEqual(result.returncode, 0, result.stderr)
        rendered = result.stdout
        self.assertIn("name: ioc-operator", rendered)
        self.assertIn("name: test-ioc-operator", rendered)
        self.assertNotIn("ioc-enforcement-operator", rendered)
        self.assertIn("RELEASE_BUNDLE_FILE", rendered)
        self.assertNotIn("ISTIO_PROXY_IMAGE", rendered)
        self.assertNotIn("GO_PLUGIN_IMAGE", rendered)
        self.assertNotIn("WASM_INSTALLER_IMAGE", rendered)
        self.assertNotIn("kind: Secret", rendered)
        self.assertNotIn("kind: StatefulSet", rendered)
        self.assertNotIn("kind: ClusterRole", rendered)
        self.assertIn("resources: [multiagentsystems]\n    verbs: [get, list, watch]", rendered)
        self.assertIn("kind: MediationBinding", rendered)
        self.assertIn("namespace: agents", rendered)

    def test_plaintext_requires_explicit_development_mode(self):
        result = self.render("--set", "operator.development.allowInsecure=false")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("requires development.allowInsecure", result.stderr)

    def test_namespace_scope_cannot_be_empty(self):
        result = self.render("--set-json", "operator.workloadNamespaces=[]")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("explicitly select", result.stderr)

    def test_empty_operator_tag_defaults_to_latest(self):
        result = self.render('--set-string', 'operator.image.tag=')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('ioc-scaling-enforcement-proxy-operator:latest', result.stdout)

    def test_disabled_operator_and_runtime_render_no_resources(self):
        result = self.render("--set", "operator.enabled=false")
        self.assertEqual(result.returncode, 0, result.stderr)
        import yaml
        self.assertEqual([d for d in yaml.safe_load_all(result.stdout) if d], [])

    def test_crd_can_be_existing_or_created_with_retention(self):
        import yaml
        for create in (True, False):
            with self.subTest(create=create):
                result = self.render("--set", f"operator.crd.create={str(create).lower()}")
                self.assertEqual(result.returncode, 0, result.stderr)
                crds = [d for d in yaml.safe_load_all(result.stdout) if d and d.get("kind") == "CustomResourceDefinition"]
                self.assertEqual(len(crds), int(create))
                if create:
                    self.assertEqual(crds[0]["metadata"]["annotations"]["helm.sh/resource-policy"], "keep")

    def test_operator_can_be_enabled_with_either_runtime_adapter(self):
        for adapter in ("envoy", "shadi"):
            args = ["--set", "runtime.enabled=true", "--set", f"adapter={adapter}", "--set", "proxy.cfAddress=cf.example.org:443"]
            if adapter == "envoy":
                args += ["--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml", "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml"]
            else:
                args += ["--set", "shadi.tlsSecret=server", "--set-file", f"shadi.config={CHART}/examples/shadi-hosts.json"]
            with self.subTest(adapter=adapter):
                result = self.render(*args)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("name: test-ioc-operator", result.stdout)
                self.assertIn("name: test-ioc-enforcement-proxy-mediation-core", result.stdout)

    def test_operator_requires_explicit_external_configuration(self):
        for key in ("release.bundleConfigMap", "istio.telemetryProvider", "runtime.CF_ENFORCEMENT_ADDRESS", "runtime.AUDIT_JOURNAL_ADDRESS", "runtime.OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"):
            with self.subTest(key=key):
                result = self.render("--set", f"operator.{key}=")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(key, result.stderr)

    def test_secure_operator_and_each_explicit_insecure_exception(self):
        flags = ("CF_ENFORCEMENT_ALLOW_PLAINTEXT", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL", "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL")
        secure = ["--set", "operator.development.allowInsecure=false"]
        for flag in flags:
            secure += ["--set-string", f"operator.runtime.{flag}=false"]
        result = self.render(*secure)
        self.assertEqual(result.returncode, 0, result.stderr)
        for flag in flags:
            with self.subTest(flag=flag):
                result = self.render(*secure, "--set-string", f"operator.runtime.{flag}=true")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(flag, result.stderr)

    def test_roles_are_scoped_to_selected_workload_namespaces(self):
        import yaml
        result = self.render("--set-json", 'operator.workloadNamespaces=["agents-a","agents-b"]')
        self.assertEqual(result.returncode, 0, result.stderr)
        roles = [d for d in yaml.safe_load_all(result.stdout) if d and d.get("kind") == "Role"]
        self.assertEqual({d["metadata"].get("namespace") for d in roles}, {None, "agents-a", "agents-b"})


if __name__ == "__main__":
    unittest.main()
